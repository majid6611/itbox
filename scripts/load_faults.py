"""Faults for test-recovery.py --faults. Use only the disposable test network."""
import base64
import hashlib
import http.client
import socket
import secrets
import time
from concurrent.futures import wait
from threading import Barrier


def drill(pool, users, hosts, prefix, call, docker, sql):
    db, chat, disk = (prefix+"-"+name for name in ("db", "chat", "disk"))
    messages = "api/portal/chat/messages"
    pages = "api/portal/wiki/page"
    payloads = {name: secrets.token_bytes(128 * 1024) for name in users}

    def batch(fn):
        return list(pool.map(fn, users))

    def send(name, phase):
        marker = phase+"-"+name
        item, _ = call(name, "chat", messages, dict(group_name="sales", content=marker))
        assert item["content"] == marker and item["sender_username"] == name

    def save(name, phase):
        marker = phase+"-"+name
        saved, _ = call(name, "wiki", pages, dict(path=name, title=name, content=marker))
        assert saved["revision_id"] > 0

    def verify_file(name):
        data, _ = call(name, "dav", name+"/original.bin")
        assert hashlib.sha256(data).digest() == hashlib.sha256(payloads[name]).digest()

    def seed(name):
        send(name, "before")
        save(name, "before")
        call(name, "dav", name+"/original.bin", payloads[name], 201)
        verify_file(name)

    batch(seed)
    print("Verified initial writes for all employees", flush=True)

    # Hold PostgreSQL while 30 authenticated POSTs are pending. Do not retry
    # writes. A duplicate or missing commit must fail the final ledger check.
    gate = Barrier(len(users)+1, timeout=10)

    def during_pause(name):
        gate.wait()
        send(name, "paused")

    docker("pause", db)
    try:
        pending = [pool.submit(during_pause, name) for name in users]
        gate.wait()
        assert not wait(pending, timeout=2).done
    finally:
        begin = time.monotonic()
        docker("unpause", db)
    for task in pending:
        task.result()
    print(f"30 pending chat writes finished {time.monotonic()-begin:.2f}s after PostgreSQL resumed", flush=True)

    # Exit the process inside its own namespace, leaving Docker's restart
    # policy active. Never issue docker start or restart in this check.
    def restarts():
        return int(docker("inspect", "-f", "{{.RestartCount}}", chat))

    previous = restarts()
    begin = time.monotonic()
    docker("exec", chat, "sh", "-c", "kill -TERM 1")
    batch(lambda name: save(name, "restart"))
    while time.monotonic()-begin < 30:
        if restarts() > previous:
            address = docker("inspect", "-f", '{{(index .NetworkSettings.Networks "'+prefix+'").IPAddress}}', chat)
            if address:
                hosts["chat"] = address
                try:
                    call(next(iter(users)), "chat", "api/portal/chat/health")
                    break
                except (OSError, RuntimeError):
                    pass
        time.sleep(.2)
    else:
        raise RuntimeError("Chat failed to restart automatically")
    batch(lambda name: send(name, "restarted"))
    print(f"Automatic chat restart and 30 new messages verified in {time.monotonic()-begin:.2f}s", flush=True)

    def disk_command(*args):
        return docker("exec", disk, *args)

    # Require the dedicated 32 MiB tmpfs before attempting a bounded fill.
    info = disk_command("df", "-k", "/data").splitlines()[-1].split()
    assert info[0] == "tmpfs" and int(info[1]) == 32768, info

    uploads = {name: secrets.token_bytes(8192) for name in users}

    def blocked(name):
        call(name, "dav", name+"/pending.bin", uploads[name], 507)
        call(name, "dav", name+"/original.bin", uploads[name], 507)
        verify_file(name)

    try:
        disk_command("sh", "-ec", "dd if=/dev/zero of=/data/filler bs=64k count=513 2>/dev/null || test \"$(df -k /data | tail -1 | awk '{print $4}')\" = 0")
        assert int(disk_command("df", "-k", "/data").splitlines()[-1].split()[3]) == 0
        batch(blocked)
        assert not disk_command("find", "/data", "-name", "pending.bin")
        print("60 full-disk writes rejected with 507, originals intact, no new files", flush=True)
        batch(lambda name: save(name, "full"))
    finally:
        disk_command("rm", "-f", "/data/filler")

    # Send only the first half of a declared request, then close the
    # sending side. Check both what readers see mid-stream and after EOF.
    name = next(iter(users))
    auth = base64.b64encode(f"{name}:{users[name]}".encode()).decode()
    headers = {"Authorization": "Basic "+auth}
    patch = {"Content-Type": "application/x-sabredav-partialupdate",
             "X-Update-Range": "bytes=0-8191"}

    def transfer(method, file, extra, cut, status):
        conn = http.client.HTTPConnection(hosts["dav"], 6065, timeout=10)
        try:
            body = uploads[name]
            conn.request(method, f"/{name}/{file}", body[:4096] if cut else body,
                         {**headers, **extra, "Content-Length": str(len(body))})
            if cut:
                time.sleep(.2)
                verify_file(name)
                call(name, "dav", name+"/pending.bin", expect=404)
                conn.sock.shutdown(socket.SHUT_WR)
            response = conn.getresponse()
            assert response.status == status, (method, file, response.status)
            response.read()
        finally:
            conn.close()
        if cut:
            verify_file(name)
            call(name, "dav", name+"/pending.bin", expect=404)

    # Confirm staging has consumed space before killing the disposable
    # server. The disk helper keeps the tmpfs mounted across this restart.
    dav = prefix+"-fileshare-webdav-webdav-1"

    def available():
        return int(disk_command("df", "-k", "/data").splitlines()[-1].split()[3])

    free = available()
    conn = http.client.HTTPConnection(hosts["dav"], 6065, timeout=10)
    try:
        conn.request("PUT", f"/{name}/original.bin", uploads[name],
                     {**headers, "Content-Length": "16384"})
        for _ in range(25):
            if available() < free:
                break
            time.sleep(.1)
        else:
            raise AssertionError("No staged upload detected")
        verify_file(name)
        docker("restart", "-t", "0", dav)
    finally:
        conn.close()
    hosts["dav"] = docker("inspect", "-f", '{{(index .NetworkSettings.Networks "'+prefix+'").IPAddress}}', dav)
    for _ in range(30):
        try:
            verify_file(name)
            break
        except OSError:
            time.sleep(.1)
    else:
        raise AssertionError("WebDAV failed to recover")
    assert available() == free
    print("Forced restart preserved the original and released staging space", flush=True)

    transfer("PUT", "pending.bin", {}, True, 400)
    transfer("PUT", "original.bin", {}, True, 400)
    transfer("PATCH", "original.bin", patch, True, 400)
    transfer("PUT", "original.bin", {"If-None-Match": "*"}, False, 412)
    verify_file(name)
    call(name, "dav", name+"/edit.bin", payloads[name], 201)
    transfer("PATCH", "edit.bin", patch, False, 204)
    assert call(name, "dav", name+"/edit.bin")[0] == uploads[name] + payloads[name][8192:]
    transfer("PUT", "edit.bin", {}, False, 201)
    assert call(name, "dav", name+"/edit.bin")[0] == uploads[name]
    assert not disk_command("find", "/data", "-name", ".itbox-*")
    print("Interrupted create, overwrite and patch preserved prior state", flush=True)

    def recovered(name):
        verify_file(name)
        path = name+"/pending.bin"
        call(name, "dav", path, uploads[name], 201)
        data, _ = call(name, "dav", path)
        assert data == uploads[name]
        page, _ = call(name, "wiki", pages+"?path="+name)
        assert page["content"] == "full-"+name
        me, _ = call(name, "api", "api/portal/me")
        assert me["username"] == name
        send(name, "after")

    batch(recovered)
    for query, phases in [
        ("SELECT content FROM chat_messages", ["before", "paused", "restarted", "after"]),
        ("SELECT content FROM wiki_revisions", ["before", "restart", "full"]),
    ]:
        actual = sql(query).splitlines()
        assert sorted(actual) == sorted(f"{phase}-{name}" for name in users for phase in phases)
    # Exercise the same transaction's denial path with no spare connection.
    sql("INSERT INTO wiki_permissions(page_id,group_name,access) SELECT id,'sales','read' FROM wiki_pages")
    batch(lambda name: call(name, "wiki", pages, dict(path=name, title=name, content="denied"), 403))
    assert sql("SELECT count(*) FROM wiki_revisions") == "90"
    print("Verified read-only enforcement on all 30 pages", flush=True)
    print("Verified 120 messages, 90 wiki revisions, 60 files and 30 identities", flush=True)
