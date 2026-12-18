# python-dotenv 1.2.4 harness: reads every case of a shard with dotenv_values(path)
# (interpolation on, the default) and prints one JSON line per case, per the wire
# format in docs/PROTOCOL.md. Mirrors how apps call it: main.py#L438-472 opens the
# path in text mode (universal newlines, utf-8 strict) and consults os.environ for
# ${VAR} interpolation (main.py#L294-316), so os.environ is set to env0/env1 per case.
# Usage: python -I harness.py <shard-dir> env0|env1
import base64
import json
import logging
import os
import sys

import dotenv


class Collect(logging.Handler):
    def __init__(self):
        super().__init__()
        self.msgs = []

    def emit(self, record):
        self.msgs.append(record.getMessage())


def b64(s):
    # surrogateescape: env values come in as bytes and must go out as the same bytes
    return base64.b64encode(s.encode("utf-8", "surrogateescape")).decode("ascii")


def env1_of(path):
    with open(path, "rb") as f:
        raw = f.read()
    env = {}
    for entry in raw.split(b"\0"):
        if not entry:
            continue
        name, sep, value = entry.partition(b"=")
        if not sep:
            raise ValueError("env1 entry without '=': %r" % entry)
        env[name.decode("utf-8", "surrogateescape")] = value.decode("utf-8", "surrogateescape")
    return env


def set_environ(env, cur):
    # Update os.environ in place to exactly env; cur mirrors what it holds, because
    # iterating os.environ decodes every entry. Clearing and refilling it per case
    # made env1 (~370 names) quadratic in libc putenv/unsetenv: 119 s for 8,421 cases.
    for k in [k for k in cur if k not in env]:
        del os.environ[k]
        del cur[k]
    for k, v in env.items():
        if cur.get(k) != v:
            os.environ[k] = v
            cur[k] = v


def main():
    if len(sys.argv) != 3 or sys.argv[2] not in ("env0", "env1"):
        sys.exit("usage: harness.py <shard-dir> env0|env1")
    shard, which = sys.argv[1], sys.argv[2]

    # parse warnings (main.py#L32-39) go to our collector, never to stderr
    collect = Collect()
    log = logging.getLogger("dotenv")
    log.addHandler(collect)
    log.setLevel(logging.WARNING)
    log.propagate = False

    saved = dict(os.environ)
    cur = dict(saved)
    out = sys.stdout
    with open(os.path.join(shard, "manifest.tsv"), "rb") as f:
        manifest = [line.split(b"\t", 1)[0].decode("ascii") for line in f.read().splitlines() if line]
    for n in manifest:
        if which == "env0":
            env = {"LC_ALL": "C"}
        else:
            env = env1_of(os.path.join(shard, "env1", n + ".env1"))
        set_environ(env, cur)
        collect.msgs.clear()
        rec = {"n": int(n), "ok": True, "x": False, "vars": {}}
        try:
            values = dotenv.dotenv_values(os.path.join(shard, "cases", n + ".env"))
            rec["vars"] = {b64(k): None if v is None else b64(v) for k, v in values.items()}
        except UnicodeDecodeError as e:
            rec["ok"] = False
            collect.msgs.append("decode: %s" % e)
        except Exception as e:  # any other raise also means an app gets nothing from this file
            rec["ok"] = False
            collect.msgs.append("unexpected %s: %s" % (type(e).__name__, e))
        if collect.msgs:
            rec["err"] = "; ".join(collect.msgs)
        out.write(json.dumps(rec, separators=(",", ":")) + "\n")
    out.flush()
    set_environ(saved, cur)


if __name__ == "__main__":
    main()
