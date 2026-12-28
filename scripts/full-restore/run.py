#!/usr/bin/env python3
"""Full restore test: is a backup enough to rebuild a lost server?

Installs the platform from this checkout on one throwaway server
(Docker-in-Docker), puts real data into every module, backs it up to an SFTP
server, destroys that server, restores onto an empty one and compares.

    scripts/full-restore/run.py                 every module in modules.py
    scripts/full-restore/run.py wiki chat       only these (and what they need)
    scripts/full-restore/run.py --keep ...      leave the servers up afterwards
"""
import http.cookiejar, json, re, secrets, subprocess, sys, time, urllib.error, urllib.request, uuid
from pathlib import Path

import modules

REPO = Path(__file__).resolve().parents[2]
SFTP, OLD, NEW = 'restore-test-sftp', 'restore-test-old', 'restore-test-new'
PASSWORD = secrets.token_hex(8)
PORT = 18095


def sh(*args, stdin=None, check=True):
    p = subprocess.run(args, input=stdin, capture_output=True)
    if check and p.returncode:
        raise RuntimeError(f"{' '.join(args)[:200]}\n{p.stderr.decode(errors='replace')[-1500:]}")
    return p.stdout.decode(errors='replace')


class Client:
    """One signed-in browser."""

    def __init__(self):
        self.open = urllib.request.build_opener(urllib.request.HTTPCookieProcessor(http.cookiejar.CookieJar())).open

    def call(self, method, path, body=None, raw=False, headers=None, data=None):
        headers = dict(headers or {})
        if body is not None:
            data, headers['Content-Type'] = json.dumps(body).encode(), 'application/json'
        req = urllib.request.Request(f'http://127.0.0.1:{PORT}{path}', data=data, headers=headers, method=method)
        try:
            with self.open(req, timeout=300) as r:
                out = r.read()
        except urllib.error.HTTPError as e:
            raise RuntimeError(f'{method} {path}: {e.code} {e.read()[:300].decode(errors="replace")}') from None
        if raw:
            return out
        return json.loads(out) if out else None

    def upload(self, path, fields, filename, content):
        edge = uuid.uuid4().hex
        parts = [f'--{edge}\r\nContent-Disposition: form-data; name="{k}"\r\n\r\n{v}\r\n'.encode() for k, v in fields.items()]
        parts.append(f'--{edge}\r\nContent-Disposition: form-data; name="file"; filename="{filename}"\r\n'
                     f'Content-Type: text/plain\r\n\r\n'.encode() + content + f'\r\n--{edge}--\r\n'.encode())
        return self.call('POST', path, data=b''.join(parts),
                         headers={'Content-Type': f'multipart/form-data; boundary={edge}'})


class Server:
    def __init__(self, name, password):
        self.name, self.password, self.passwords = name, password, [password]
        self.admin = Client()

    def run(self, script, stdin=None, check=True):
        return sh('docker', 'exec', '-i', self.name, 'sh', '-c', script, stdin=stdin, check=check)

    def start(self, images, domain):
        sh('docker', 'run', '-d', '--privileged', '--name', self.name, '-e', 'DOCKER_TLS_CERTDIR=',
           '-p', f'127.0.0.1:{PORT}:80', 'docker:dind',
           '--registry-mirror=https://mirror.gcr.io')  # Docker Hub limits downloads
        wait('Docker in ' + self.name, lambda: self.run('docker info >/dev/null'))
        save = subprocess.Popen(['docker', 'save', *images], stdout=subprocess.PIPE)
        subprocess.run(['docker', 'exec', '-i', self.name, 'docker', 'load'], stdin=save.stdout,
                       stdout=subprocess.DEVNULL, check=True)
        if save.wait():
            raise RuntimeError('docker save failed')
        self.run('mkdir /itbox')
        # The files a server would get with git clone, plus uncommitted work.
        names = sh('git', '-C', str(REPO), 'ls-files', '-co', '--exclude-standard', 'docker-compose.yaml',
                   'nginx', 'modules', 'scripts')
        tar = subprocess.run(['tar', '-C', str(REPO), '-cf', '-', '-T', '-'], input=names.encode(),
                             capture_output=True, check=True).stdout
        self.run('tar -C /itbox -xf -', stdin=tar)
        self.run('cat > /itbox/.env', stdin=(f'POSTGRES_PASSWORD={secrets.token_hex(12)}\nBASE_DOMAIN={domain}\n'
                                             f'ADMIN_EMAIL=admin@example.com\nADMIN_PASSWORD={self.password}\n'
                                             'EDGE_IP_RANGE=10.201.28.128/25\nMONITOR_URL=off\n').encode())
        self.run('cd /itbox && docker compose up -d --no-build 2>&1')
        wait('the panel', lambda: self.admin.call('GET', '/api/health'))
        self.login()

    def login(self):
        # After a restore it is the old server's password that works.
        for password in self.passwords[::-1]:
            try:
                return self.admin.call('POST', '/api/auth/login', {'email': 'admin@example.com', 'password': password})
            except RuntimeError as e:
                last = e
        raise last

    def sql(self, statement):
        return self.run('cd /itbox && docker compose exec -T postgres psql -U itplatform -d itplatform -v ON_ERROR_STOP=1 -At',
                        stdin=statement.encode()).strip()

    def state(self, module):
        return self.sql(f"select status||' '||coalesce(error_message,'') from installed_modules where module_id='{module}'")

    def install(self, module, config):
        self.admin.call('POST', f'/api/modules/{module}/install', config)
        wait(f'{module} to install', lambda: self.settled(module), 900)
        if not self.state(module).startswith('running'):
            raise RuntimeError(f'{module} did not install: {self.state(module)}')

    def settled(self, module):
        if self.state(module).split(' ')[0] in ('', 'installing'):
            raise RuntimeError('not yet')

    def database_logins(self, chosen):
        """Every module with a database must use its own limited login, and never be refused."""
        found = []
        for m in chosen:
            manifest = REPO / 'modules' / m.id / 'manifest.yaml'
            if not manifest.exists() or '\nneeds_database: true' not in manifest.read_text():
                continue
            urls = self.run(f'docker inspect $(docker ps -q --filter label=com.docker.compose.project=itp-{m.id}) '
                            "--format '{{range .Config.Env}}{{println .}}{{end}}' | grep ^DATABASE_URL= || true")
            if not urls.strip() or any(f"//itm_{m.id.replace('-', '_')}:" not in u for u in urls.split()):
                found.append(f'{m.id} ({self.name}): not using its own database login')
        refused = self.run("cd /itbox && docker compose logs postgres 2>&1 | grep -A3 'permission denied' | head -20 || true")
        if refused.strip():
            found.append(f'the database refused something on {self.name}:\n{refused}')
        return found

    def volume(self, module, key):
        return f'itp-{module}_{key}'

    def employee(self, username, password):
        c = Client()
        c.call('POST', '/api/portal/login', {'username': username, 'password': password})
        return c


def wait(what, probe, seconds=180):
    end, last = time.time() + seconds, None
    while time.time() < end:
        try:
            return probe()
        except Exception as e:  # anything means "not ready yet"
            last = e
            time.sleep(3)
    raise RuntimeError(f'gave up waiting for {what}: {last}')


def log(text):
    print(f'[{time.strftime("%H:%M:%S")}] {text}', flush=True)


def backup_config(sftp_ip):
    return {'destination': 'sftp', 'schedule': 'off', 'sftp_host': sftp_ip, 'sftp_port': 22, 'sftp_user': 'bk',
            'sftp_password': 'backup-pass', 'sftp_path': 'backups/itbox', 'aws_access_key_id': '',
            'aws_secret_access_key': '', 'aws_bucket': '', 'aws_region': ''}


def finish_run(server, kind):
    def done():
        server.login()  # a restore brings back the old server's sessions
        runs = server.admin.call('GET', '/api/backup/history')
        runs = runs.get('runs', runs) if isinstance(runs, dict) else runs
        run = next(r for r in runs if r['kind'] == kind)
        if run['status'] == 'running':
            raise RuntimeError('still running')
        return run
    end = time.time() + 1800
    while time.time() < end:
        try:
            return done()
        except Exception:
            time.sleep(5)
    raise RuntimeError(f'{kind} never finished')


def refused(server, path):
    try:
        server.admin.call('POST', path)
    except RuntimeError:
        return True
    return False


def readable_on_storage():
    """What someone holding the backup storage can read without the key."""
    names = sh('docker', 'exec', SFTP, 'find', '/home/bk/backups/itbox', '-mindepth', '1').splitlines()
    found = [n for n in names if not (n + '/').startswith('/home/bk/backups/itbox/encrypted/')]
    found += [n for n in names if re.search(r'platform|webdav|versions|attachments|\.dump|\.tar\.gz', n)]
    # A database dump and a gzip archive both announce themselves.
    found += sh('docker', 'exec', SFTP, 'sh', '-c',
                "find /home/bk/backups -type f -exec sh -c 'head -c5 \"$1\" | grep -q RCLON || echo \"$1\"' _ {} \\;").splitlines()
    files = sh('docker', 'exec', SFTP, 'find', '/home/bk/backups', '-type', 'f').splitlines()
    return found if files else ['the backup storage is empty']


def facts(server, chosen):
    out = {}
    for m in chosen:
        if not m.facts:
            continue
        try:
            out[m.id] = wait(f'{m.id} to answer', lambda: m.facts(server), 90)
        except Exception as e:
            out[m.id] = {'error': str(e)[:400]}
    return out


def needed_images(chosen):
    """Image names the platform and the chosen modules start."""
    out = {'postgres:16-alpine', 'nginx:1.27-alpine', 'rclone/rclone:latest', 'netbirdio/netbird:latest'}
    files = [(REPO / 'docker-compose.yaml', '')]
    for m in chosen:
        folder = REPO / 'modules' / m.id
        if folder.is_dir():
            version = re.search(r'^version:\s*"?([^"\s]+)', (folder / 'manifest.yaml').read_text(), re.M).group(1)
            files.append((folder / 'docker-compose.yaml', version))
    for path, version in files:
        for image in re.findall(r'^\s+image:\s*([^\s#]+)', path.read_text(), re.M):
            out.add(image.replace('${MODULE_VERSION}', version))
    return out


def main():
    args = [a for a in sys.argv[1:] if a != '--keep']
    chosen = modules.pick(args)
    for name in (SFTP, OLD, NEW):
        sh('docker', 'rm', '-f', '-v', name, check=False)

    log('building the platform from this checkout')
    for part in ('backend', 'frontend'):
        sh('docker', 'build', '-q', '-t', f'majidphp/itbox-{part}:latest', str(REPO / part))
    images = ['majidphp/itbox-backend:latest', 'majidphp/itbox-frontend:latest']
    # Whatever else is already on this machine saves a download.
    local = {}
    for line in sh('docker', 'images', '--digests', '--format', '{{.Repository}} {{.Tag}} {{.Digest}}').splitlines():
        repo, tag, digest = line.split()
        if tag != '<none>':
            local[f'{repo}:{tag}'] = local[f'{repo}@{digest}'] = f'{repo}:{tag}'
    images += sorted({local[i] for i in needed_images(chosen) if i in local} - set(images))

    problems, failed = [], True
    try:
        sh('docker', 'run', '-d', '--name', SFTP, 'atmoz/sftp:alpine', 'bk:backup-pass:1001::backups')
        sftp_ip = sh('docker', 'inspect', '-f', '{{.NetworkSettings.Networks.bridge.IPAddress}}', SFTP).strip()

        log('setting up the first server')
        old = Server(OLD, PASSWORD)
        old.start(images, 'old.test')
        for m in chosen:
            if m.id == 'platform':
                continue
            log(f'installing {m.id}')
            old.install(m.id, m.config)
        for m in chosen:
            if m.seed:
                log(f'adding data to {m.id}')
                m.seed(old)
        for m in chosen:
            if m.before_backup:
                m.before_backup(old)
        before = facts(old, chosen)
        broken = {k: v['error'] for k, v in before.items() if 'error' in v}
        if broken:
            raise RuntimeError(f'the test could not read its own data: {broken}')

        # Comparing nothing with nothing would pass.
        empty = [f'{m}: {k}' for m, v in before.items() for k, x in v.items() if not x]
        if empty:
            raise RuntimeError(f'the test put nothing there: {empty}')
        for m, v in before.items():
            log(f'  {m}: {str(v)[:200]}')

        problems += old.database_logins(chosen)
        log('backing up')
        old.admin.call('POST', '/api/backup/config', backup_config(sftp_ip))
        if not refused(old, '/api/backup/run'):
            problems.append('a backup started before the key was saved')
        key = old.admin.call('GET', '/api/backup/key')['key']
        old.admin.call('POST', '/api/backup/key/confirm')
        if old.admin.call('GET', '/api/backup/key').get('key'):
            problems.append('the key is still shown after it was saved')
        old.admin.call('POST', '/api/backup/run')
        run = finish_run(old, 'backup')
        if run['status'] != 'success':
            raise RuntimeError(f"backup failed: {run.get('error_message')}")

        problems += [f'readable on the backup storage: {n}' for n in readable_on_storage()]

        log('destroying the first server; setting up an empty one')
        kept = {m.id: m.take(old) for m in chosen if m.take}
        sh('docker', 'rm', '-f', '-v', OLD)
        new = Server(NEW, 'another-' + PASSWORD)
        new.passwords.insert(0, PASSWORD)
        # The same address as before: staff devices and the VPN know the server by it.
        new.start(images, 'old.test')
        new.admin.call('POST', '/api/backup/config', backup_config(sftp_ip))
        log('trying a wrong key')
        new.admin.call('POST', '/api/backup/key', {'key': 'A' * 26})
        new.admin.call('POST', '/api/backup/restore-platform')
        run = finish_run(new, 'restore-platform')
        if "doesn't open" not in (run.get('error_message') or ''):
            problems.append(f"a wrong key was not refused: {run.get('status')} {run.get('error_message')}")
        log('restoring everything')
        new.admin.call('POST', '/api/backup/key', {'key': key.lower()})
        new.admin.call('POST', '/api/backup/restore-platform')
        run = finish_run(new, 'restore-platform')
        if run['status'] != 'success':
            problems.append(f"the restore reported: {run.get('error_message')}")

        for m in chosen:
            if m.bring:
                m.bring(new, kept[m.id])
            if m.id == 'platform':
                continue
            st = new.state(m.id)
            if not st.startswith('running'):
                problems.append(f'{m.id}: after the restore its state is "{st}"')
        after = facts(new, chosen)
        problems += new.database_logins(chosen)
        for module, was in before.items():
            for key, value in was.items():
                got = after[module].get(key, after[module].get('error'))
                if got != value:
                    problems.append(f'{module}: {key}\n      before: {str(value)[:300]}\n      after:  {str(got)[:300]}')
        failed = bool(problems)
    finally:
        if '--keep' not in sys.argv:
            for name in (SFTP, OLD, NEW):
                sh('docker', 'rm', '-f', '-v', name, check=False)
        else:
            log(f'servers kept; admin password {PASSWORD}, panel on http://127.0.0.1:{PORT}')

    print()
    if failed:
        print('NOT RESTORED:')
        for p in problems:
            print('  -', p)
        sys.exit(1)
    print('Restored. Checked:', ', '.join(m.id for m in chosen))


if __name__ == '__main__':
    main()
