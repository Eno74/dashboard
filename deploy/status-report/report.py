#!/usr/bin/env python3
"""Status reporter: tells the dashboard's server status how this account's services are doing.

The dashboard runs as another account and cannot read this account's user manager or Podman.
This program, a user service of this account, listens on the abstract unix socket
"@dashboard-status/<this account>" and answers each connection from a reader account (the
arguments) with one JSON report, read fresh:

  {"version": 1,
   "units": [{"Id": ..., "LoadState": ..., "ActiveState": ..., "SubState": ...,
              "StateChangeTimestamp": "@<unix s>", "Triggers": ...}, ...] | null,
   "containers": [{"name": ..., "state": ..., "health": "" | "starting" | "healthy" | "unhealthy",
                   "startedAt": <unix ms>, "exitedAt": <unix ms>}, ...] | null}

units are the loaded services, sockets, timers and paths (`systemctl --user show`), containers
every container of `podman ps --all`; either is null when its command failed. Nothing else is
read: no environment, command lines, images, labels or mounts. Any other account's connection is
closed unanswered.

  report.py READER...   serve the readers (the user service)
  report.py --print     print one report and exit (install check)

Python 3 standard library only. docs/architecture.md '서버 상태' describes the dashboard side.
"""

import json
import os
import pwd
import re
import socket
import struct
import subprocess
import sys

VERSION = 1
SOCKET_PREFIX = "\0dashboard-status/"
PROPS = "Id,LoadState,ActiveState,SubState,StateChangeTimestamp,Triggers"
PATTERNS = ["*.service", "*.socket", "*.timer", "*.path"]
HEALTH = re.compile(r"\((healthy|unhealthy|starting)\)")
COMMAND_TIMEOUT = 2  # seconds each; the dashboard waits 5 for the whole answer


def run(args):
    env = {"LC_ALL": "C", "SYSTEMD_COLORS": "0", "PATH": "/usr/local/bin:/usr/bin:/bin"}
    for key in ("HOME", "XDG_RUNTIME_DIR", "DBUS_SESSION_BUS_ADDRESS"):
        if key in os.environ:
            env[key] = os.environ[key]
    return subprocess.run(args, env=env, stdin=subprocess.DEVNULL, stdout=subprocess.PIPE,
                          stderr=subprocess.DEVNULL, timeout=COMMAND_TIMEOUT, check=True, text=True).stdout


def units():
    try:
        out = run(["systemctl", "--user", "show", "--timestamp=unix", "--no-pager", "-p", PROPS, "--", *PATTERNS])
    except (OSError, subprocess.SubprocessError):
        return None
    blocks, current = [], None
    for line in out.splitlines():
        if not line:
            current = None
            continue
        key, sep, value = line.partition("=")
        if not sep:
            continue
        if current is None:
            current = {}
            blocks.append(current)
        current[key] = value
    return blocks


def millis(seconds):
    try:
        return max(int(seconds), 0) * 1000
    except (TypeError, ValueError):
        return 0


def containers():
    try:
        listed = json.loads(run(["podman", "ps", "--all", "--format", "json"]) or "[]")
    except (OSError, subprocess.SubprocessError, ValueError):
        return None
    result = []
    for c in listed if isinstance(listed, list) else []:
        names = c.get("Names") or []
        if not names or c.get("IsInfra"):
            continue
        health = HEALTH.search(str(c.get("Status") or ""))
        result.append({
            "name": str(names[0]),
            "state": str(c.get("State") or ""),
            "health": health.group(1) if health else "",
            "startedAt": millis(c.get("StartedAt")),
            "exitedAt": millis(c.get("ExitedAt")),
        })
    return result


def report():
    return {"version": VERSION, "units": units(), "containers": containers()}


def serve(readers):
    allowed = {pwd.getpwnam(name).pw_uid for name in readers}
    account = pwd.getpwuid(os.getuid()).pw_name
    cred = struct.Struct("3i")  # pid, uid, gid
    with socket.socket(socket.AF_UNIX, socket.SOCK_STREAM) as server:
        server.bind(SOCKET_PREFIX + account)
        server.listen(4)
        while True:
            conn, _ = server.accept()
            with conn:
                _, uid, _ = cred.unpack(conn.getsockopt(socket.SOL_SOCKET, socket.SO_PEERCRED, cred.size))
                if uid not in allowed:
                    continue
                conn.settimeout(5)
                try:
                    conn.sendall(json.dumps(report(), separators=(",", ":")).encode())
                except OSError:
                    pass


def main(args):
    if args == ["--print"]:
        print(json.dumps(report(), indent=1))
        return 0
    if not args or any(a.startswith("-") for a in args):
        print("usage: report.py READER... | report.py --print", file=sys.stderr)
        return 2
    serve(args)
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
