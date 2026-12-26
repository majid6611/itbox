"""Run via python3 -B scripts/test-recovery.py --mixed-load on its disposable bridge."""
import base64
import hashlib
import json
import math
import secrets
import time
import urllib.error
import urllib.request
from collections import defaultdict
from concurrent.futures import ThreadPoolExecutor

ROUNDS = 60


def exercise(hosts, users, prefix, docker, sql, faults=False):
    assert len(users) == 30
    sessions = {}
    timings = defaultdict(list)
    services = [prefix+"-"+s for s in ("api", "db", "wiki", "chat", "ldap-openldap-openldap-1",
                                      "fileshare-webdav-webdav-1")]
    folders = docker("run", "--rm", "--network", "none", "--volumes-from", services[-1]+":ro",
                     "busybox", "ls", "-1", "/data").splitlines()
    missing = set(users).difference(folders)
    assert not missing, f"Missing WebDAV folders: {sorted(missing)}"
    opener = urllib.request.build_opener(urllib.request.ProxyHandler({}))

    def call(name, service, path, body=None, expect=200):
        dav = service == "dav"
        port = 6065 if dav else 8080
        headers = {}
        if dav:
            token = base64.b64encode(f"{name}:{users[name]}".encode()).decode()
            headers["Authorization"] = "Basic "+token
        else:
            headers["Content-Type"] = "application/json"
            headers["Cookie"] = sessions.get(name, "")
            if body is not None:
                body = json.dumps(body).encode()
        method = "GET" if body is None else ("PUT" if dav else "POST")
        req = urllib.request.Request(f"http://{hosts[service]}:{port}/{path}", body, headers, method=method)
        start = time.perf_counter()
        try:
            response = opener.open(req, timeout=15)
        except urllib.error.HTTPError as exc:
            response = exc
        with response:
            raw = response.read()
            if response.status != expect:
                raise RuntimeError(f"{name} {method} {path}: HTTP {response.status}")
            if path.endswith("/login"):
                sessions[name] = response.headers["Set-Cookie"].split(";")[0]
            result = raw if dav or not raw else json.loads(raw)
        return result, (time.perf_counter()-start)*1000

    def login(name):
        data, _ = call(name, "api", "api/portal/login", dict(username=name, password=users[name]))
        assert data["username"] == name

    def logout(name):
        call(name, "api", "api/portal/logout", {})
        call(name, "api", "api/portal/me", expect=401)

    def pair(item):
        i, name, step = item
        kind = ("portal", "chat", "wiki", "dav")[(i+step) % 4]
        marker = f"{name}-round-{step}"
        if kind == "portal":
            me, a = call(name, "api", "api/portal/me")
            assert me["username"] == name and me["groups"] == ["sales"]
            modules, b = call(name, "api", "api/portal/modules")
            assert all(modules["modules"][key] for key in ("chat", "wiki"))
        elif kind == "chat":
            path = "api/portal/chat/messages"
            sent, a = call(name, kind, path, dict(group_name="sales", content=marker))
            data, b = call(name, kind, path+"?group=sales")
            assert any(m["id"] == sent["id"] and m["sender_username"] == name and
                       m["content"] == marker for m in data["messages"])
        elif kind == "wiki":
            path = "api/portal/wiki/page"
            saved, a = call(name, kind, path, dict(path=name, title=name, content=marker))
            page, b = call(name, kind, path+"?path="+name)
            assert page["content"] == marker and page["revision_id"] == saved["revision_id"]
        else:
            path = f"{name}/round-{step}.bin"
            payload = secrets.token_bytes(256 * 1024)
            _, a = call(name, kind, path, payload, 201)
            data, b = call(name, kind, path)
            assert hashlib.sha256(data).digest() == hashlib.sha256(payload).digest()
        return kind, a, b

    def sample():
        stats = docker("stats", "--no-stream", "--format", "{{.Name}} {{.MemUsage}}", *services)
        db = sql("SELECT pg_database_size(current_database())")
        files = docker("run", "--rm", "--network", "none", "--volumes-from", services[-1]+":ro", "busybox", "du", "-sk", "/data").split()[0]
        print(f"Database {db} bytes, WebDAV {files} KiB\n{stats}", flush=True)

    with ThreadPoolExecutor(max_workers=30) as pool, ThreadPoolExecutor(max_workers=1) as monitor:
        list(pool.map(login, users))
        assert len(set(sessions.values())) == 30
        if faults:
            from load_faults import drill
            drill(pool, users, hosts, prefix, call, docker, sql)
            list(pool.map(logout, users))
            print("All sessions revoked", flush=True)
            return
        sample()
        start = time.monotonic()
        for step in range(ROUNDS):
            if step % 10 == 0:
                snapshot = monitor.submit(sample)
            jobs = [(i, name, step) for i, name in enumerate(users)]
            for kind, a, b in pool.map(pair, jobs):
                timings[kind].extend([a, b])
            if (step+1) % 10 == 0:
                snapshot.result()
                print("Verified rounds", step+1, flush=True)
            if step+1 < ROUNDS:
                time.sleep(1)
        print(f"Duration {time.monotonic()-start:.1f}s", flush=True)
        sample()
        list(pool.map(logout, users))
    for kind, values in sorted(timings.items()):
        values.sort()
        assert len(values) == ROUNDS*15
        print(kind, len(values), "requests, p50/p95/max ms",
              *(round(values[math.ceil(len(values)*p)-1], 1) for p in (.5, .95, 1)))
    assert sql("SELECT count(*) FROM chat_messages") == str(ROUNDS*30//4)
    assert sql("SELECT count(*) FROM wiki_revisions") == str(ROUNDS*30//4)
    print("Verified persisted counts and logout for all 30 users")
