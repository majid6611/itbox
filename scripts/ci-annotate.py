#!/usr/bin/env python3
"""Turn a failed CI step's log into one GitHub annotation.

Annotations show on the run's summary page and are readable without logging in
to GitHub, so a failure can be understood without digging through a long log.

    ci-annotate.py TITLE LOGFILE [go]

With "go", only the failing tests, packages and panics are kept (plus a few
lines of context). Otherwise the last lines of the log are used.
"""
import re
import sys

title, path = sys.argv[1], sys.argv[2]
mode = sys.argv[3] if len(sys.argv) > 3 else "tail"
try:
    lines = open(path, errors="replace").read().splitlines()
except OSError as e:
    lines = [f"(no log: {e})"]

if mode == "go":
    keep = set()
    for i, line in enumerate(lines):
        if re.match(r"^(\s*)--- FAIL", line) or re.match(r"^(FAIL|panic:)", line) or "DATA RACE" in line or "[build failed]" in line:
            keep.update(range(max(0, i - 2), min(len(lines), i + 12)))
    picked = [lines[i] for i in sorted(keep)] or lines[-40:]
else:
    picked = lines[-40:]

msg = "\n".join(picked)[-8000:]
# GitHub workflow commands escape these three characters in a message
msg = msg.replace("%", "%25").replace("\r", "%0D").replace("\n", "%0A")
print(f"::error title={title}::{msg}")
