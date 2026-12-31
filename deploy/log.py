"""Summarises the server's journal of the last hours for debugging. Prints
requests, answers and warnings; tokens and addresses of people aren't in there."""
import collections, json, re, subprocess, sys

hours = float(sys.argv[1]) if len(sys.argv) > 1 else 1
out = subprocess.run(["journalctl", "--user", "-u", "noculus.service", "--since", f"-{int(hours * 60)}min", "-o", "cat", "--no-pager"], capture_output=True, text=True).stdout
count, last, notes = collections.Counter(), {}, []
for line in out.splitlines():
    try:
        e = json.loads(line)
    except ValueError:
        continue
    t = str(e.get("time", ""))[11:19]
    if e.get("msg") == "http_request":
        path = re.sub(r"/(images|site)/.*", r"/\1/...", e["path"])
        if path.startswith("/images") or path.startswith("/site") or path == "/readyz":
            continue
        k = (e["status"], e["method"], path[:90], e.get("op") or "", (e.get("agent") or "")[:40])
        count[k] += 1
        last[k] = t
    elif e.get("level") in ("WARN", "ERROR") or e.get("msg") == "ota_check":
        notes.append(t + " " + json.dumps({k: v for k, v in e.items() if k not in ("time", "serial", "user", "device_id")})[:400])
for k in sorted(count, key=lambda k: last[k]):
    print(last[k], f"{count[k]:4}x", *k)
print("---- warnings")
print("\n".join(notes[-60:]))
