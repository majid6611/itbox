"""Faults for test-recovery.py --faults. Use only the disposable test network."""
import hashlib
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
        verify_file(name)
        try:
            call(name, "dav", name+"/pending.bin", uploads[name], 201)
        except RuntimeError as exc:
            code = int(str(exc).split()[-1])
            if 400 <= code < 600:
                return code
            raise
        raise AssertionError("WebDAV acknowledged a write on a full disk")

    try:
        disk_command("sh", "-ec", "dd if=/dev/zero of=/data/filler bs=64k count=513 2>/dev/null || test \"$(df -k /data | tail -1 | awk '{print $4}')\" = 0")
        assert int(disk_command("df", "-k", "/data").splitlines()[-1].split()[3]) == 0
        codes = batch(blocked)
        leftovers = disk_command("find", "/data", "-name", "pending.bin").splitlines()
        print("Full disk responses", {c: codes.count(c) for c in set(codes)},
              "failed upload paths retained", len(leftovers), flush=True)
        # The pinned server leaves an empty path when a PUT runs out of
        # space. Inspect it before retrying. Never delete a user's files.
        def inspect_failed(name):
            path = name+"/pending.bin"
            if "/data/"+path in leftovers:
                assert call(name, "dav", path)[0] == b""
        batch(inspect_failed)
        batch(lambda name: save(name, "full"))
    finally:
        disk_command("rm", "-f", "/data/filler")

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
