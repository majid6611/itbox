"""What the full restore test puts into each module, and how it reads it back.

seed() adds data on the first server; facts() returns what a person could see,
and must be the same on the restored one. A module whose data isn't read back
here isn't proven by the test.
"""
import re
import time
from dataclasses import dataclass, field
from typing import Callable, Optional

ANN, BEN = ('ann', 'ann-pass-1234'), ('ben', 'ben-pass-1234')


@dataclass
class Module:
    id: str
    seed: Optional[Callable] = None
    facts: Optional[Callable] = None
    needs: list = field(default_factory=list)
    config: dict = field(default_factory=dict)
    # Things that live with staff, not on the server, and survive losing it.
    before_backup: Optional[Callable] = None
    take: Optional[Callable] = None
    bring: Optional[Callable] = None


def ann(s):
    return s.employee(*ANN)


def files_in(s, volume):
    return s.run(f'docker run --rm -v {volume}:/d:ro postgres:16-alpine sh -c '
                 '"cd /d && find . -type f -name \'restore-test*\' -exec sha256sum {} + | sort -k2"').strip()


def put_file(s, volume, path, text):
    s.run(f'docker run --rm -i -v {volume}:/d postgres:16-alpine sh -c '
          f'"mkdir -p /d/$(dirname {path}) && cat > /d/{path}"', stdin=text.encode())


def seed_users(s):
    s.admin.call('POST', '/api/groups', {'name': 'sales'})
    for username, password in (ANN, BEN):
        s.admin.call('POST', '/api/users', {'username': username, 'password': password, 'name': username.title(),
                                            'email': f'{username}@example.com', 'groups': ['sales']})


def users_facts(s):
    users = s.admin.call('GET', '/api/users')['users']
    ann(s)  # the old password must still work
    return {'accounts': sorted((u['username'], u['name'], u['email'], sorted(u['groups'])) for u in users)}


# There is no mail server here: this covers the provider settings. Copied mail
# is deliberately not in a backup.
def seed_email(s):
    server = {'host': 'mail.example.com', 'port': 993, 'security': 'tls'}
    s.admin.call('PUT', '/api/email/settings', {'provider': 'other', 'imap': server, 'smtp': {**server, 'port': 465},
                                                'api_url': '', 'api_user': '', 'api_key': ''})


def email_facts(s):
    # This provider type leaves the provider API fields blank.
    return {k: v for k, v in s.admin.call('GET', '/api/email/settings')['settings'].items() if v != ''}


def seed_files(s):
    put_file(s, s.volume('fileshare-webdav', 'webdav_data'), 'company/restore-test.txt', 'the quarterly figures\n')


def files_facts(s):
    listing = ann(s).call('GET', '/api/portal/files?path=')
    return {'files': files_in(s, s.volume('fileshare-webdav', 'webdav_data')),
            'folders': sorted(i['name'] for i in listing.get('items') or [])}


def seed_wiki(s):
    c = ann(s)
    c.call('POST', '/api/portal/wiki/page', {'path': 'handbook', 'title': 'Handbook', 'content': '<p>Leave is 20 days.</p>'})
    c.upload('/api/portal/wiki/page/attachments', {'path': 'handbook'}, 'policy.txt', b'attached to the wiki')


def wiki_facts(s):
    c = ann(s)
    page = c.call('GET', '/api/portal/wiki/page?path=handbook')
    atts = c.call('GET', '/api/portal/wiki/page/attachments?path=handbook')['attachments']
    return {'page': (page.get('title'), page.get('content')),
            'attachments': [(a['filename'], c.call('GET', f"/api/portal/wiki/attachments/{a['id']}", raw=True).decode()) for a in atts]}


def seed_chat(s):
    c = ann(s)
    c.call('POST', '/api/portal/chat/messages', {'recipient_username': 'ben', 'content': 'the invoice is ready'})
    c.upload('/api/portal/chat/attachments', {'recipient_username': 'ben', 'caption': 'see file'}, 'invoice.txt', b'attached to chat')


def chat_facts(s):
    c = s.employee(*BEN)
    msgs = c.call('GET', '/api/portal/chat/messages?with=ann')['messages']
    out = []
    for m in msgs:
        a = m.get('attachment')
        data = c.call('GET', f"/api/portal/chat/attachments/{a['id']}", raw=True).decode() if a else None
        out.append((m['sender_username'], m['content'], data))
    return {'messages': out}


def seed_tasks(s):
    c = ann(s)
    board = c.call('POST', '/api/portal/tasks/boards', {'name': 'Year end'})['id']
    column = c.call('GET', f'/api/portal/tasks/boards/{board}')['columns'][0]['id']
    c.call('POST', f'/api/portal/tasks/boards/{board}/cards', {'column_id': column, 'title': 'Order toner'})


def tasks_facts(s):
    c = ann(s)
    boards = c.call('GET', '/api/portal/tasks/boards')
    boards = boards['boards'] if isinstance(boards, dict) else boards
    out = []
    for b in boards:
        full = c.call('GET', f"/api/portal/tasks/boards/{b['id']}")
        out.append((b['name'], [(col['name'], [card['title'] for card in col.get('cards') or []]) for col in full['columns']],
                    [card['title'] for card in full.get('cards') or []]))
    return {'boards': out}


def seed_calendar(s):
    ann(s).call('POST', '/api/portal/calendar/events', {
        'calendar': 'company', 'title': 'Stocktake', 'description': '', 'all_day': False,
        'start': '2027-03-01T09:00:00Z', 'end': '2027-03-01T10:00:00Z'})


def calendar_facts(s):
    events = ann(s).call('GET', '/api/portal/calendar/events?start=2027-02-01T00:00:00Z&end=2027-04-01T00:00:00Z')['events']
    return {'events': sorted((e['title'], e['start'], e['calendar']) for e in events)}


def seed_contacts(s):
    ann(s).call('POST', '/api/portal/contacts', {'book': 'company', 'name': 'Raj Patel',
                                                 'phones': [{'label': 'work', 'value': '403 555 0142'}]})


def contacts_facts(s):
    contacts = ann(s).call('GET', '/api/portal/contacts')['contacts']
    return {'contacts': sorted((c['name'], str(c.get('phones'))) for c in contacts)}


def seed_assets(s):
    s.admin.call('POST', '/api/assets/items', {'name': 'Office printer', 'kind': 'printer', 'assigned_to': 'ann',
                                               'serial': 'BR-1', 'purchased': '', 'warranty_ends': '', 'notes': ''})


def assets_facts(s):
    return {'items': s.admin.call('GET', '/api/assets/items')['assets']}


def seed_voip(s):
    s.admin.call('POST', '/api/voip/extensions', {'number': '101', 'name': 'Ann', 'username': 'ann'})
    put_file(s, s.volume('voip', 'asterisk_spool'), 'voicemail/restore-test.txt', 'a voicemail\n')
    put_file(s, s.volume('voip', 'asterisk_sounds'), 'restore-test-greeting.txt', 'a greeting\n')


def voip_facts(s):
    exts = s.admin.call('GET', '/api/voip/extensions')['extensions']
    phone = s.run('docker ps --format "{{.Names}}" | grep "^itp-voip.*asterisk" | head -1').strip()
    return {'the phone system knows extension 101': '101' in wait(
                lambda: s.run(f'docker exec {phone} asterisk -rx "pjsip show endpoints" | grep -E "Endpoint: +101"'), 60),
            'extensions': sorted((e['number'], e['name'], e.get('username')) for e in exts),
            'voicemail': files_in(s, s.volume('voip', 'asterisk_spool')),
            'greetings': files_in(s, s.volume('voip', 'asterisk_sounds'))}


def seed_platform(s):
    s.admin.call('POST', '/api/settings', {'base_domain': 'old.test', 'theme': 'slate', 'brand_name': 'Northwind'})


def platform_facts(s):
    st = s.admin.call('GET', '/api/settings')
    return {'name and domain': (st['brand_name'], st['base_domain']),
            'certificate authority': s.admin.call('GET', '/api/ca.crt', raw=True).decode()}


def seed_vpn(s):
    # The VPN server finishes setting itself up after the module is running.
    wait(lambda: s.admin.call('POST', '/api/vpn/users/ann/enable'))


def laptop(s, key=''):
    """Starts the laptop's VPN app, which connects by itself: a second
    "netbird up" beside it can cancel the first."""
    key = f'-e NB_SETUP_KEY={key} ' if key else ''
    s.run('docker run -d --name laptop --cap-add NET_ADMIN --cap-add SYS_ADMIN --device /dev/net/tun '
          f'--add-host vpn-netbird.old.test:host-gateway -e NB_MANAGEMENT_URL=http://vpn-netbird.old.test:8090 {key}'
          '-v laptop:/var/lib/netbird netbirdio/netbird:latest')


def connected(s, container):
    status = s.run(f'docker exec {container} netbird status')
    return 'Management: Connected' in status


def join_laptop(s):
    """Ann's laptop joins the VPN with her setup file, before the disaster."""
    setup = s.admin.call('GET', '/api/vpn/users/ann/download', raw=True).decode()
    key = re.search(r'[0-9A-F]{8}-[0-9A-F]{4}-[0-9A-F]{4}-[0-9A-F]{4}-[0-9A-F]{12}', setup).group(0)
    laptop(s, key)
    wait(lambda: connected(s, 'laptop') or fail())


def take_laptop(s):
    s.run('docker stop laptop >/dev/null')
    return s.run('docker run --rm -v laptop:/d postgres:16-alpine sh -c "tar -C /d -cf - . | base64"')


def bring_laptop(s, state):
    s.run('docker run --rm -i -v laptop:/d postgres:16-alpine sh -c "base64 -d | tar -C /d -xf -"', stdin=state.encode())
    laptop(s)


def vpn_facts(s):
    users = s.admin.call('GET', '/api/vpn/users')['users']
    mine = next(u for u in users if u['username'] == 'ann')
    wait(lambda: connected(s, 'laptop') or fail())
    wait(lambda: connected(s, 'itplatform-internal-gateway') or fail(), 90)
    return {'ann\'s laptop, set up before the loss, connects': connected(s, 'laptop'),
            'the gateway to private tools is connected': connected(s, 'itplatform-internal-gateway'),
            'access': {k: v for k, v in mine.items() if k in ('username', 'enabled', 'status', 'has_access')},
            'setup file': s.admin.call('GET', '/api/vpn/users/ann/download', raw=True).decode(errors='replace')}


def seed_mesh(s):
    s.admin.call('POST', '/api/compute-mesh/devices',
                 {'name': 'Reception PC', 'host': '192.0.2.10', 'amt_username': 'admin', 'amt_password': 'amt-Pass-1234'})


def mesh_facts(s):
    names = sorted(d['name'] for d in s.admin.call('GET', '/api/compute-mesh/devices')['devices'])
    # The name is in the database; powering it on needs the power component to know it too.
    nodes = s.sql('select node_id from compute_mesh_devices').split()

    def known():
        # Read it here and compare in Python: the ids hold "$", which a shell would eat.
        stored = s.run('docker run --rm -v itp-compute-mesh_meshcentral-data:/d:ro postgres:16-alpine cat /d/meshcentral.db')
        found = [n for n in nodes if n in stored]
        return bool(nodes) and len(found) == len(nodes) or fail()

    try:  # it is written to disk a little after it is added
        ok = wait(known, 90)
    except RuntimeError:
        ok = False
    return {'computers': names, 'known to the power component': ok}


def seed_devices(s):
    s.sql("insert into network_devices (mac, ip, name, approved) values ('02:00:00:00:00:01', '192.0.2.20', 'Front desk printer', true)")


def devices_facts(s):
    items = s.admin.call('GET', '/api/devices/items')
    items = items.get('devices') or items.get('items') or []
    return {'approved': sorted(d['name'] for d in items if d.get('approved') and d['name'])}


def seed_transcripts(s):
    s.sql("with t as (insert into transcripts (meeting_id, status) values ('restore-test', 'done') returning id) "
          "insert into transcript_lines (transcript_id, start_ms, speaker, content) select id, 0, 'ann', 'close the books' from t")


def transcripts_facts(s):
    return {'lines': s.sql('select speaker, content from transcript_lines'),
            'listed': len(s.admin.call('GET', '/api/transcripts/list').get('transcripts') or [])}


def fail():
    raise RuntimeError('not yet')


def wait(probe, seconds=240):
    end = time.time() + seconds
    while True:
        try:
            return probe()
        except Exception:
            if time.time() > end:
                raise
            time.sleep(5)


USERS = ['ldap-openldap']
ALL = [
    Module('platform', seed_platform, platform_facts),
    Module('ldap-openldap', seed_users, users_facts),
    Module('s3-storage'),
    Module('fileshare-webdav', seed_files, files_facts, USERS),
    Module('wiki', seed_wiki, wiki_facts, USERS + ['s3-storage']),
    Module('chat', seed_chat, chat_facts, USERS + ['s3-storage']),
    Module('tasks', seed_tasks, tasks_facts, USERS),
    Module('calendar-radicale', seed_calendar, calendar_facts, USERS),
    Module('contacts-radicale', seed_contacts, contacts_facts, USERS),
    Module('assets', seed_assets, assets_facts),
    Module('email', seed_email, email_facts, USERS),
    Module('voip', seed_voip, voip_facts, USERS),
    Module('vpn-netbird', seed_vpn, vpn_facts, needs=USERS, before_backup=join_laptop, take=take_laptop, bring=bring_laptop),
    Module('compute-mesh', seed_mesh, mesh_facts),
    Module('network-devices', seed_devices, devices_facts),
    Module('video-jitsi'),
    Module('meeting-transcripts', seed_transcripts, transcripts_facts, ['video-jitsi']),
    Module('office', needs=['fileshare-webdav']),
    Module('ai-assistant'),
]


def pick(names):
    by_id = {m.id: m for m in ALL}
    wanted = set(names or by_id) | {'platform'}
    for n in list(wanted):
        wanted.update(by_id[n].needs)
    return [m for m in ALL if m.id in wanted]
