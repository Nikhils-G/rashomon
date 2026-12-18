# Checks the systemd harness against oracle/kat/systemd.jsonl, measures its speed,
# and cross-checks it against the full program (systemd-run --user with
# EnvironmentFile=, which parses the file in the user manager and runs only
# /usr/bin/env -0; nothing in the file executes).
#
# Usage: python3 -I kat.py kat            run every KAT case through oracle/harness/systemd
#        python3 -I kat.py bench <count>  time one shard of <count> cases (KAT files repeated)
#        python3 -I kat.py cross [count]  compare the first <count> KAT cases with systemd-run
import base64
import json
import os
import subprocess
import sys
import tempfile
import time

HERE = os.path.dirname(os.path.abspath(__file__))
HARNESS = os.path.join(HERE, "..", "harness", "systemd")
KAT = os.path.join(HERE, "..", "kat", "systemd.jsonl")


def load_kat():
    with open(KAT) as f:
        return [json.loads(line) for line in f if line.strip()]


def write_shard(root, cases):
    os.makedirs(os.path.join(root, "cases"))
    os.makedirs(os.path.join(root, "env1"))
    with open(os.path.join(root, "manifest.tsv"), "w") as m:
        for n, c in enumerate(cases):
            m.write("%d\tK/%07d\n" % (n, n))
            with open(os.path.join(root, "cases", "%d.env" % n), "wb") as f:
                f.write(base64.b64decode(c["file"]))
            env1 = c.get("env1", {})
            with open(os.path.join(root, "env1", "%d.env1" % n), "wb") as f:
                f.write(b"".join(("%s=%s\0" % kv).encode() for kv in env1.items()))


def run_harness(root, mode):
    out = subprocess.run([HARNESS, root, mode], check=True, capture_output=True).stdout
    return [json.loads(line) for line in out.splitlines()]


def got_of(rec):
    return {"ok": rec["ok"], "x": rec["x"], "vars": rec["vars"]}


def decode(vars_):
    return {base64.b64decode(k): base64.b64decode(v) for k, v in vars_.items()}


def cmd_kat():
    cases = load_kat()
    bad = 0
    with tempfile.TemporaryDirectory() as root:
        shard = os.path.join(root, "s")
        write_shard(shard, cases)
        res = {m: run_harness(shard, m) for m in ("env0", "env1")}
    for i, c in enumerate(cases):
        g0, g1 = got_of(res["env0"][i]), got_of(res["env1"][i])
        if g0 != g1:
            bad += 1
            print("ENV DIFF %s: env0 %s env1 %s" % (c["name"], g0, g1))
        g = g1 if c["env"] == "env1" else g0
        if g != c["want"]:
            bad += 1
            print("MISMATCH %s: want %s got %s err=%r" % (
                c["name"], decode(c["want"]["vars"]), decode(g["vars"]) if g["ok"] else "ok:false",
                res[c["env"]][i].get("err")))
    print("kat: %d cases, %d problems" % (len(cases), bad))
    return bad == 0


def cmd_bench(count):
    kat = load_kat()
    cases = [kat[i % len(kat)] for i in range(count)]
    with tempfile.TemporaryDirectory() as root:
        shard = os.path.join(root, "s")
        write_shard(shard, cases)
        t = time.monotonic()
        recs = run_harness(shard, "env0")
        dt = time.monotonic() - t
    assert len(recs) == count
    print("bench: %d cases in %.2f s = %.0f cases/s (env0, includes interpreter start)" % (count, dt, count / dt))
    return True


def systemd_run(path):
    """Returns (ok, {key: value}) of the env the real manager gives /usr/bin/env -0."""
    argv = ["systemd-run", "--user", "--pipe", "--wait", "--quiet"]
    if path:
        argv += ["-p", "EnvironmentFile=" + path]
    p = subprocess.run(argv + ["/usr/bin/env", "-0"], capture_output=True, stdin=subprocess.DEVNULL)
    if p.returncode != 0:
        return False, {}
    env = {}
    for entry in p.stdout.split(b"\0"):
        if entry:
            k, _, v = entry.partition(b"=")
            env[k] = v
    return True, env


def cmd_cross(count):
    cases = load_kat()[:count]
    _, base = systemd_run(None)
    diffs = 0
    with tempfile.TemporaryDirectory() as root:
        shard = os.path.join(root, "s")
        write_shard(shard, cases)
        recs = run_harness(shard, "env0")
        for i, c in enumerate(cases):
            ok, env = systemd_run(os.path.join(shard, "cases", "%d.env" % i))
            mine = decode(recs[i]["vars"])
            # The file's effect is every key a run without the file lacks, plus the keys the
            # harness claims. shortcut: a file key that also exists in the manager env and that
            # the harness wrongly drops goes unseen; no KAT key collides with the manager env.
            real = {k: v for k, v in env.items() if k not in base or k in mine}
            if ok != recs[i]["ok"] or real != mine:
                diffs += 1
                print("DIFF %s: systemd-run ok=%s %s, harness ok=%s %s" % (c["name"], ok, real, recs[i]["ok"], mine))
    print("cross: %d cases vs systemd-run, %d differences" % (len(cases), diffs))
    return diffs == 0


if __name__ == "__main__":
    cmd = sys.argv[1] if len(sys.argv) > 1 else ""
    if cmd == "kat":
        good = cmd_kat()
    elif cmd == "bench":
        good = cmd_bench(int(sys.argv[2]))
    elif cmd == "cross":
        good = cmd_cross(int(sys.argv[2]) if len(sys.argv) > 2 else 20)
    else:
        sys.exit("usage: kat.py kat | bench <count> | cross [count]")
    sys.exit(0 if good else 1)
