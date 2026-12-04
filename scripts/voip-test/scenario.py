"""Softphone scenarios against a live PBX. Env: PBX, PW_A, PW_B (extensions
EXT_A / EXT_B). Prints one "ok"/"FAIL" line per check; exit 1 if any failed.
The voicemail result is checked by the caller from the call log."""
import os, sys, time
sys.path.insert(0, "/test")
from phones import *

subprocess.run(["sox", "-n", "-r", "8000", "-c", "1", "-b", "16", "/tmp/tone.wav", "synth", "60", "sine", "440"], check=True)
EXT_A, EXT_B = os.environ["EXT_A"], os.environ["EXT_B"]
failed = 0
def check(name, cond):
    global failed
    print(("ok    " if cond else "FAIL  ") + name, flush=True)
    failed += 0 if cond else 1

REGISTERED = r"200 OK \(.*PBX\)"
a = Phone(EXT_A, os.environ["PW_A"], 5171, 4441, 30000)
b = Phone(EXT_B, os.environ["PW_B"], 5181, 4442, 31000)
check("both phones register", waitlog(EXT_A, REGISTERED, 15) and waitlog(EXT_B, REGISTERED, 15))

a.cmd("dial", EXT_B)
check("the other phone rings", waitlog(EXT_B, r"(?i)(incoming|from sip)", 10))
check("call is answered and connected", waitlog(EXT_A, r"(?i)call established", 10) and waitlog(EXT_B, r"(?i)call established", 10))
time.sleep(4)
a.cmd("hangup"); time.sleep(2)
check("caller hears the callee (audio flows)", (rx_level(EXT_A) or 0) > 0.05)
check("callee hears the caller (audio flows)", (rx_level(EXT_B) or 0) > 0.05)

# Wrong password: the PBX must refuse the registration.
bad = Phone(EXT_B, "wrong-password", 5201, 4444, 33000)
check("wrong password is refused", waitlog(EXT_B, r"401 Unauthorized", 10))
bad.stop(); b.stop()

# Nobody answers the callee now (it is offline) -> goes to voicemail.
b2 = Phone(EXT_B, os.environ["PW_B"], 5181, 4442, 31000, answer=False)
waitlog(EXT_B, REGISTERED, 15)
since = mark(EXT_A)
a.cmd("dial", EXT_B)
check("unanswered call reaches voicemail (connects after the ring time)", waitlog(EXT_A, r"(?i)call established", 45, since))
time.sleep(4)  # leave a few seconds of "message"
a.cmd("hangup"); time.sleep(2)
a.stop(); b2.stop()
sys.exit(1 if failed else 0)
