# Known-answer check for the python-dotenv harness: turns oracle/kat/python-dotenv.jsonl
# into a scratch shard (docs/PROTOCOL.md wire format), runs oracle/harness/python-dotenv
# for env0 and env1, and compares each case's ok/x/vars with "want" (err is ignored).
# Host side only writes files and reads JSON; parsing happens in the container.
# Usage: python3 -I oracle/py/kat_check.py [kat.jsonl] [repeat]
import base64
import json
import os
import subprocess
import sys
import tempfile
import time

here = os.path.dirname(os.path.abspath(__file__))
kat_path = sys.argv[1] if len(sys.argv) > 1 else os.path.join(here, "..", "kat", "python-dotenv.jsonl")
repeat = int(sys.argv[2]) if len(sys.argv) > 2 else 1
harness = os.path.join(here, "..", "harness", "python-dotenv")

with open(kat_path) as f:
    kats = [json.loads(line) for line in f if line.strip()]
# repeat the cases to measure throughput on a bigger shard
cases = [k for _ in range(repeat) for k in kats]

with tempfile.TemporaryDirectory() as shard:
    os.mkdir(os.path.join(shard, "cases"))
    os.mkdir(os.path.join(shard, "env1"))
    with open(os.path.join(shard, "manifest.tsv"), "w") as man:
        for n, k in enumerate(cases):
            man.write("%d\tKAT/%07d\n" % (n, n))
            with open(os.path.join(shard, "cases", "%d.env" % n), "wb") as f:
                f.write(base64.b64decode(k["file"]))
            with open(os.path.join(shard, "env1", "%d.env1" % n), "wb") as f:
                f.write(b"".join(("%s=%s" % kv).encode() + b"\0" for kv in k.get("env1", {}).items()))
    got = {}
    for env in ("env0", "env1"):
        t = time.time()
        out = subprocess.run([harness, shard, env], check=True, capture_output=True).stdout
        dt = time.time() - t
        lines = out.decode().splitlines()
        assert len(lines) == len(cases), (env, len(lines))
        recs = [json.loads(line) for line in lines]
        assert [r["n"] for r in recs] == list(range(len(cases))), "not in manifest order"
        got[env] = recs
        print("%s: %d cases in %.2fs = %.0f cases/s (incl. container start)" % (env, len(cases), dt, len(cases) / dt))

bad = 0
for n, k in enumerate(kats):
    r = got[k["env"]][n]
    have = {"ok": r["ok"], "x": r["x"], "vars": r["vars"]}
    if have != k["want"]:
        bad += 1
        dec = lambda vs: {base64.b64decode(a).decode("utf-8", "replace"): None if b is None else base64.b64decode(b).decode("utf-8", "replace") for a, b in vs.items()}
        print("MISMATCH %s: want ok=%s %r got ok=%s %r err=%r" % (k["name"], k["want"]["ok"], dec(k["want"]["vars"]), r["ok"], dec(r["vars"]), r.get("err")))
print("%d/%d KAT cases match" % (len(kats) - bad, len(kats)))
sys.exit(1 if bad else 0)
