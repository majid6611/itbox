#!/usr/bin/env python3
"""Cold recovery drill on a local Linux Docker bridge. Uses disposable resources only."""
import argparse
import base64
import hashlib
import json
from pathlib import Path
import secrets
import shutil
import subprocess
import tempfile
import time
import urllib.error
import urllib.request

root = Path(__file__).resolve().parents[1]
prefix = "drill-" + secrets.token_hex(6)
modules = ["s3-storage", "ldap-openldap", "fileshare-webdav", "wiki"]
password = secrets.token_hex(16)
dburl = f"postgres://postgres:{password}@db:5432/postgres?sslmode=disable"
settings = dict(access_key="GK" + secrets.token_hex(12), secret_key=secrets.token_hex(32),
                default_bucket="fixture", rpc_secret=secrets.token_hex(32), admin_token=password,
                base_dn="dc=fixture,dc=test", org_name="Fixture", admin_password=password,
                admin_username="admin")
http = urllib.request.build_opener(urllib.request.ProxyHandler({}))
cookies = {}
hosts = {}
containers = []
projects = []


def docker(*args):
    return subprocess.check_output(["docker", *args], cwd=work, text=True).strip()


def compose(module, *args):
    return docker("compose", "--progress", "quiet", "--env-file", str(work / "fixture.env"), "-p", prefix+"-"+module,
                  "-f", str(work / "modules" / module / "docker-compose.yaml"), *args)


def ip(name):
    return docker("inspect", "-f", '{{(index .NetworkSettings.Networks "'+prefix+'").IPAddress}}', name)


def start(name, *args):
    ident = docker("run", "-d", "--network", prefix, "--network-alias", name,
                   "--name", prefix+"-"+name, *args)
    containers.append(ident)
    hosts[name] = ip(ident)
    return ident


def sql(statement):
    return docker("exec", prefix+"-db", "psql", "-U", "postgres", "-XAtq", "-v",
                  "ON_ERROR_STOP=1", "-c", statement)


def wait(check):
    last_error = None
    for _ in range(60):
        try:
            if check():
                return
        except (RuntimeError, OSError, subprocess.CalledProcessError) as exc:
            last_error = exc
        time.sleep(.5)
    raise RuntimeError(f"Timeout waiting for {check}") from last_error


def api(path, body=None, service="api", expected=200):
    headers = {"Content-Type": "application/json", "Cookie": "; ".join(cookies.values())}
    req = urllib.request.Request(f"http://{hosts[service]}:8080/api/{path}",
                                 None if body is None else json.dumps(body).encode(), headers)
    try:
        response = http.open(req, timeout=10)
    except urllib.error.HTTPError as exc:
        response = exc
    with response:
        data = response.read()
        if response.status != expected:
            raise RuntimeError(f"{path}: {response.status} {data[:300]}")
        for value in response.headers.get_all("Set-Cookie", []):
            cookies[value.split("=")[0]] = value.split(";")[0]
        return json.loads(data) if data else {}


def file_bytes(upload=None):
    auth = base64.b64encode(f"admin:{password}".encode()).decode()
    req = urllib.request.Request(f"http://{hosts['dav']}:6065/report.bin", upload,
                                 {"Authorization": "Basic "+auth}, method="PUT" if upload else "GET")
    with http.open(req, timeout=15) as response:
        return response.read()


def database(email):
    start("db", "-e", "POSTGRES_PASSWORD="+password, "postgres:16")
    wait(lambda: docker("exec", prefix+"-db", "pg_isready", "-h", "localhost", "-U", "postgres"))
    start("api", "-v", "/var/run/docker.sock:/var/run/docker.sock",
          "-v", str(work / "modules")+":/modules:ro", "-e", "DATABASE_URL="+dburl,
          "-e", "ADMIN_EMAIL="+email, "-e", "ADMIN_PASSWORD="+password,
          "-e", "DRILL_ID="+prefix, "-e", "MONITOR_URL=off", "-e", "RECONCILE_MODULES=off",
          "-e", "NGINX_CONTAINER_NAME="+prefix+"-none",
          "-e", "GATEWAY_CONTAINER_NAME="+prefix+"-none", server)
    wait(lambda: api("auth/me", expected=401))
    # The same key on both servers, as an admin entering it again would.
    sql("INSERT INTO backup_config(schedule, encryption_key, key_saved) VALUES ('off', '"+"A"*26+"', true)")
    install("s3-storage", {k: settings[k] for k in (
        "access_key", "secret_key", "default_bucket", "rpc_secret", "admin_token")})
    api("auth/login", dict(email=email, password=password))


def install(module, config):
    sql(f"INSERT INTO installed_modules(module_id,status,config) VALUES ('{module}','running','{json.dumps(config)}')")


def job(action):
    before = sql("SELECT coalesce(max(id),0) FROM backup_runs")
    api("backup/"+action, {})
    for _ in range(240):
        status = sql(f"SELECT status FROM backup_runs WHERE id>{before} ORDER BY id DESC LIMIT 1")
        if status == "success":
            print(action, status, flush=True)
            return
        if status == "error":
            raise RuntimeError(sql("SELECT error_message FROM backup_runs ORDER BY id DESC LIMIT 1"))
        time.sleep(.5)
    raise RuntimeError(action+" timed out")


def services(faults=False):
    for module in modules[1:3]:
        compose(module, "up", "-d")
    hosts["dav"] = ip(prefix+"-fileshare-webdav-webdav-1")
    start("wiki", "--label", "com.docker.compose.project="+prefix+"-wiki", "--add-host", "itp-ldap-openldap-openldap-1:"+ip(prefix+"-ldap-openldap-openldap-1"), "-e", "DATABASE_URL="+dburl+("&pool_max_conns=1" if faults else ""), wiki)
    wait(lambda: api("portal/wiki/health", service="wiki"))
    wait(lambda: api("users").get("available"))


def interrupt_download(digest):
    """Drop only the disposable transfer client's network during an S3 download."""
    dest = work / "download"
    dest.mkdir()
    obscured = docker("run", "--rm", "rclone/rclone:latest", "obscure", "A"*26)
    args = ["--network", prefix, "-v", str(dest)+":/data",
            "-e", "RCLONE_CONFIG_VAULT_TYPE=crypt",
            "-e", "RCLONE_CONFIG_VAULT_REMOTE=backup:fixture/encrypted",
            "-e", "RCLONE_CONFIG_VAULT_PASSWORD="+obscured,
            "-e", "RCLONE_CONFIG_VAULT_FILENAME_ENCODING=base64",
            "-e", "RCLONE_CONFIG_BACKUP_TYPE=s3", "-e", "RCLONE_CONFIG_BACKUP_PROVIDER=Other",
            "-e", "RCLONE_CONFIG_BACKUP_REGION=garage",
            "-e", "RCLONE_CONFIG_BACKUP_ENDPOINT=http://garage:3900",
            "-e", "RCLONE_CONFIG_BACKUP_ACCESS_KEY_ID="+settings["access_key"],
            "-e", "RCLONE_CONFIG_BACKUP_SECRET_ACCESS_KEY="+settings["secret_key"],
            "rclone/rclone:latest", "copyto", "vault:webdav/report.bin", "/data/report.bin",
            "--timeout", "4s", "--contimeout", "3s", "--retries", "1", "--low-level-retries", "1"]
    ident = docker("run", "-d", *args, "--bwlimit", "512k")
    try:
        wait(lambda: any(0 < f.stat().st_size < 8*1024*1024 for f in dest.iterdir()))
        docker("network", "disconnect", prefix, ident)
        wait(lambda: docker("inspect", "-f", "{{.State.Status}}", ident) == "exited")
        assert docker("wait", ident) != "0"
        assert not (dest / "report.bin").exists()
    finally:
        docker("rm", "-fv", ident)
    docker("run", "--rm", *args)
    assert hashlib.sha256((dest / "report.bin").read_bytes()).digest() == digest
    print("Interrupted S3 download and verified retry", flush=True)


def run(mixed_load, faults):
    projects.extend(modules[:3])
    compose("s3-storage", "up", "-d")
    database("boss@example.test")
    install("ldap-openldap", {k: settings[k] for k in ("org_name", "base_dn", "admin_password")})
    install("fileshare-webdav", {k: settings[k] for k in ("admin_username", "admin_password")})
    install("wiki", {})
    services(faults)
    if faults:
        # Keep the size-limited volume mounted while provisioning restarts WebDAV.
        start("disk", "--volumes-from", prefix+"-fileshare-webdav-webdav-1",
              "busybox", "sleep", "1800")
    api("groups", {"name": "sales"})
    if mixed_load:
        from mixed_load import exercise
        install("chat", {})
        chat = docker("build", "-q", str(root / "modules/chat/service"))
        start("chat", "--restart", "unless-stopped", "--label", "com.docker.compose.project="+prefix+"-chat", "--add-host", "itp-ldap-openldap-openldap-1:"+ip(prefix+"-ldap-openldap-openldap-1"),
              "-e", "DATABASE_URL="+dburl, chat)
        wait(lambda: api("portal/chat/health", service="chat"))
        users = {}
        for i in range(30):
            name = f"staff{i+1}"
            users[name] = secrets.token_hex(12)
            api("users", dict(username=name, password=users[name], groups=["sales"],
                              name="Employee "+name, email=name+"@example.test"))
            if len(users) % 10 == 0:
                print("Provisioned", len(users), flush=True)
        hosts["dav"] = ip(prefix+"-fileshare-webdav-webdav-1")
        print("Testing", prefix, flush=True)
        exercise(hosts, users, prefix, docker, sql, faults)
        return
    alice = dict(username="alice", password=password)
    api("users", dict(**alice, name="Alice Example", email="alice@example.test", groups=["sales"]))
    api("portal/login", alice)
    page = dict(path="guide", title="Guide", content="<p>Recovery fixture</p>")
    api("portal/wiki/page", page, "wiki")
    rules = [dict(group="sales", access="read")]
    api("wiki/permissions", dict(path="guide", rules=rules), "wiki")
    payload = secrets.token_bytes(8*1024*1024)
    file_bytes(payload)
    digest = hashlib.sha256(payload).digest()
    assert hashlib.sha256(file_bytes()).digest() == digest
    # Stop writers before archiving LDAP and WebDAV. Keep Garage online.
    for module in modules[1:3]:
        compose(module, "stop")
    sql("UPDATE installed_modules SET status='stopped' WHERE module_id <> 's3-storage'")
    job("run")
    interrupt_download(digest)
    old = cookies.copy()
    for ident in reversed(containers):
        docker("rm", "-fv", ident)
    containers.clear()
    for module in modules[1:3]:
        compose(module, "down", "-v")
    cookies.clear()
    started = time.monotonic()
    database("bootstrap@example.test")
    job("restore-platform")
    api("auth/me", expected=401)
    assert sql("SELECT email FROM admin_users") == "boss@example.test"
    cookies.update(old)
    api("auth/me", expected=401)
    api("portal/me", expected=401)
    cookies.clear()
    api("auth/login", dict(email="boss@example.test", password=password))
    assert sql("SELECT count(*) FROM installed_modules WHERE status='stopped'") == "3"
    sql("UPDATE installed_modules SET status='running' WHERE status='stopped'")
    services()
    api("portal/login", alice)
    assert api("portal/me")["groups"] == ["sales"]
    api("portal/wiki/page", dict(page, content="denied"), "wiki", expected=403)
    restored = api("portal/wiki/page?path=guide", service="wiki")
    assert restored["content"] == page["content"] and not restored["can_write"]
    assert api("wiki/permissions?path=guide", service="wiki")["rules"] == rules
    assert hashlib.sha256(file_bytes()).digest() == digest
    print(f"Verified restored logins, wiki permissions and WebDAV SHA-256 in {time.monotonic()-started:.1f}s")


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("--mixed-load", action="store_true", help="Run 30 concurrent employees instead of recovery")
    parser.add_argument("--faults", action="store_true", help="Inject faults during the 30-user workload")
    args = parser.parse_args()
    if args.faults:
        args.mixed_load = True
    if not __debug__:
        raise SystemExit("Run without Python optimization to enable assertions")
    with tempfile.TemporaryDirectory() as tmp:
        work = Path(tmp)
        # Namespace the two hard-coded Docker identifiers in a private build.
        shutil.copytree(root / "backend", work / "backend")
        for file, old, new in [("modules/lifecycle.go", 'return "itp-"', 'return os.Getenv("DRILL_ID") + "-"'),
                               ("api/backup.go", 'const webdavBackupNetwork = "it-platform-edge"', 'var webdavBackupNetwork = drillNetwork')]:
            path = work / "backend/internal" / file
            source = path.read_text()
            assert source.count(old) == 1
            path.write_text(source.replace(old, new))
        for module in modules + (["chat"] if args.mixed_load else []):
            dest = work / "modules" / module
            dest.mkdir(parents=True)
            migrations = Path("service/internal/dbx/migrations")
            if (root / "modules" / module / migrations).is_dir():
                shutil.copytree(root / "modules" / module / migrations, dest / migrations)
            for name in ["manifest.yaml", "docker-compose.yaml"]:
                source = (root / "modules" / module / name).read_text()
                if module == "fileshare-webdav" and name == "docker-compose.yaml":
                    dav = docker("build", "-q", str(root / "modules" / module / "service"))
                    source = source.replace("    build: ${MODULE_DIR}/service\n", "")
                    source = source.replace("majidphp/itbox-fileshare-webdav:${MODULE_VERSION}", dav)
                if args.faults and module == "fileshare-webdav" and name == "docker-compose.yaml":
                    assert source.endswith("  webdav_data:\n")
                    source += '    driver_opts: {type: tmpfs, device: tmpfs, o: "size=32m"}\n'
                (dest / name).write_text(source.replace("it-platform-edge", prefix).replace("  default: {}", "  default: {external: true, name: "+prefix+"}").replace("      - default\n", ""))
        (work / "fixture.env").write_text("".join(f"{k}={v}\n" for k,v in settings.items()))
        (work / "backend/internal/api/drill.go").write_text(
            'package api\nimport "os"\nvar drillNetwork = os.Getenv("DRILL_ID")\n')
        server = docker("build", "-q", "backend")
        wiki = docker("build", "-q", str(root / "modules/wiki/service"))
        docker("network", "create", "--internal", "--subnet", f"10.{secrets.randbelow(50)+200}.{secrets.randbelow(256)}.0/26", prefix)
        try:
            run(args.mixed_load, args.faults)
        finally:
            for ident in reversed(containers):
                subprocess.run(["docker", "rm", "-fv", ident], stdout=subprocess.DEVNULL)
            for module in projects:
                compose(module, "down", "-v")
            docker("network", "rm", prefix)
