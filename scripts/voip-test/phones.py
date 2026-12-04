import os, socket, subprocess, json, time, sys, re
PBX = os.environ["PBX"]
class Phone:
    def __init__(self, ext, pw, sip_port, ctl_port, rtp_lo, answer=True):
        self.ext, self.ctl_port = ext, ctl_port
        d = f"/tmp/ph{ext}"; os.makedirs(d, exist_ok=True)
        open(f"{d}/config","w").write(f"""module_path /usr/lib/baresip/modules
module g711.so
module ausine.so
module aufile.so
module account.so
module menu.so
module ctrl_tcp.so
module sndfile.so
ctrl_tcp_listen 127.0.0.1:{ctl_port}
audio_source aufile,/tmp/tone.wav
sip_listen 0.0.0.0:{sip_port}
rtp_ports {rtp_lo}-{rtp_lo+100}
call_local_timeout 20
""")
        open(f"{d}/accounts","w").write(f"<sip:{ext}@{PBX}>;auth_pass={pw};regint=60;answermode={'auto' if answer else 'manual'}\n")
        open(f"{d}/contacts","w").write("")
        self.p = subprocess.Popen(["baresip","-f",d], cwd=d, stdout=open(f"/tmp/ph{ext}.log","w"), stderr=subprocess.STDOUT, stdin=subprocess.DEVNULL)
        for _ in range(40):
            try: self.s = socket.create_connection(("127.0.0.1", ctl_port)); break
            except OSError: time.sleep(0.25)
        self.buf = b""
        self.events = []
    def cmd(self, c, params=""):
        j = json.dumps({"command": c, "params": params, "token": "t"}).encode()
        self.s.sendall(str(len(j)).encode()+b":"+j+b",")
    def pump(self, secs):
        end = time.time()+secs; self.s.settimeout(0.2)
        while time.time() < end:
            try: data = self.s.recv(65536)
            except socket.timeout: continue
            self.buf += data
            while True:
                m = re.match(rb"(\d+):", self.buf)
                if not m: break
                n = int(m.group(1)); st = m.end()
                if len(self.buf) < st+n+1: break
                try: self.events.append(json.loads(self.buf[st:st+n]))
                except Exception: pass
                self.buf = self.buf[st+n+1:]
    def wait(self, typ, secs=10):
        end = time.time()+secs
        while time.time() < end:
            self.pump(0.3)
            for e in self.events:
                if e.get("type") == typ: self.events.remove(e); return e
        return None
    def stop(self):
        self.p.terminate()
def tone_ok(path):
    out = subprocess.run(["sox", path, "-n", "stat"], capture_output=True, text=True).stderr
    m = re.search(r"RMS\s+amplitude:\s+([\d.]+)", out); return float(m.group(1)) if m else 0.0

def mark(ext):
    """Position in a phone's log now; pass it to waitlog(since=...) to ignore older lines."""
    try: return len(open(f"/tmp/ph{ext}.log", errors="ignore").read())
    except OSError: return 0

def waitlog(ext, pattern, secs=10, since=0):
    end = time.time()+secs
    while time.time() < end:
        t = open(f"/tmp/ph{ext}.log", errors="ignore").read()[since:]
        if re.search(pattern, t): return True
        time.sleep(0.3)
    return False

import glob
def rx_level(ext):
    fs = sorted(glob.glob(f"/tmp/ph{ext}/dump-*-dec.wav"))
    return tone_ok(fs[-1]) if fs else None
