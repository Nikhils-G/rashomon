#!/usr/bin/python3 -I
# Full-program harnesses (docs/PROTOCOL.md "Harness wire format"): the same CLI
# and output as oracle/harness/<reader>, but each case is read by the whole
# program, not by its parser called in-process. The reader is the name this
# file is called by (compose, docker-run, node-env-file and systemd are
# symlinks to it):
#
#   compose        docker compose config on a one-service project whose only
#                  env_file is the case; the service's environment: from the
#                  YAML output (lossless: !!binary for non-UTF-8, every "$" of
#                  a text scalar doubled by compose, undone here).
#   docker-run     docker run --env-file <case> on the pinned bash image, the
#                  container's busybox env -0 as entrypoint, minus a baseline
#                  container started with an empty env file.
#   node-env-file  one container of the pinned node image runs node-full.js:
#                  one `node --env-file=<case> -e` child per case.
#   systemd        systemd-run --user --pipe --wait -p EnvironmentFile=<case>
#                  /usr/bin/busybox env -0 (static, so no LD_* name from a case
#                  can load code), minus a baseline unit.
#
# Environments: env0 is empty, env1 is the shard's env1 file. It is the
# docker/compose CLI's own environment (their lookups read it), the node
# child's environment, and the unit's Environment= for systemd (-E).
# A name whose baseline value differs between two baseline runs (systemd's
# INVOCATION_ID, SYSTEMD_EXEC_PID, ...) is volatile and never part of an effect.
# Blind spot: a case that sets a name to exactly its baseline value is not seen.
#
# A program that exits non-zero refused the file: ok false, its stderr in err.
# Nothing here executes the case: the programs only parse it, and the only
# process started with its variables is env, in a container or under systemd.
#
# Usage: oracle/fullprog/<reader> <shard-dir> env0|env1 | --version
import base64
import json
import os
import subprocess
import sys
import tempfile

HERE = os.path.dirname(os.path.realpath(__file__))
LOCK = os.path.join(HERE, "..", "images.lock")
CASE_TIMEOUT = 60  # seconds per program run; a hang is a harness failure
SANDBOX = ["--rm", "--network", "none", "--read-only", "--cap-drop", "ALL",
           "--security-opt", "no-new-privileges", "--user", "65534:65534",
           "--pids-limit", "64", "--memory", "512m", "--cpus", os.environ.get("RASHOMON_CPUS", "0.5")]
SD_BUS = {k: os.environ[k] for k in ("XDG_RUNTIME_DIR", "DBUS_SESSION_BUS_ADDRESS") if k in os.environ}


def image(name):
    """The pinned image id of name from images.lock (an id is its own pin)."""
    with open(LOCK) as f:
        for line in f:
            p = line.split()
            if len(p) == 3 and p[0] == "image" and p[1] == name:
                return p[2]
    sys.exit("fullprog: %s is not pinned in images.lock" % name)


def b64(b):
    return base64.b64encode(b).decode()


def run(argv, env, cwd=None):
    """(exit code, stdout bytes, stderr text) of one program run."""
    p = subprocess.run(argv, env=env, cwd=cwd, stdin=subprocess.DEVNULL, capture_output=True, timeout=CASE_TIMEOUT)
    return p.returncode, p.stdout, p.stderr.decode("utf-8", "backslashreplace").strip()


def env_list(out):
    """NUL-separated NAME=VALUE entries as a dict of bytes."""
    env = {}
    for e in out.split(b"\0"):
        if e:
            k, _, v = e.partition(b"=")
            env[k] = v
    return env


def effect(env, base, base2):
    return {k: v for k, v in env.items() if base.get(k) == base2.get(k) and base.get(k) != v}


def undollar(s):
    """compose config doubles every "$" of a text scalar; undo it exactly."""
    out, i = [], 0
    while i < len(s):
        if s[i] == "$":
            if s[i + 1:i + 2] != "$":
                raise ValueError("lone $ in compose output")
            i += 1
        out.append(s[i])
        i += 1
    return "".join(out)


def text_loader():
    import yaml

    class L(yaml.SafeLoader):
        pass
    # Plain scalars stay strings (compose's YAML is 1.2, PyYAML's resolvers are 1.1);
    # explicit tags such as !!binary still construct.
    L.yaml_implicit_resolvers = {}
    return L


def as_bytes(x, dollars):
    if isinstance(x, bytes):  # !!binary: raw, compose does not double its "$"
        return x
    return (undollar(x) if dollars else x).encode("utf-8", "surrogateescape")


def compose(case, cenv, tmp):
    import yaml
    proj = os.path.join(tmp, "proj")
    os.makedirs(proj, exist_ok=True)
    with open(os.path.join(proj, "compose.json"), "w") as f:  # JSON is YAML
        json.dump({"services": {"s": {"image": "x", "env_file": [{"path": case, "required": True}]}}}, f)
    code, out, err = run(["/usr/bin/docker", "compose", "-f", "compose.json", "-p", "rashomon",
                          "--project-directory", ".", "config"], cenv, cwd=proj)
    if code:
        return False, {}, err
    doc = yaml.load(out, Loader=text_loader())
    envs = doc["services"]["s"].get("environment") or {}
    vars_ = {}
    for k, v in envs.items():
        vars_[as_bytes(k, True)] = None if v is None else as_bytes(v, True)
    return True, vars_, ""


def docker_env(envfile, cenv):
    return run(["/usr/bin/docker", "run"] + SANDBOX + ["--hostname", "rashomon", "--entrypoint", "/usr/bin/env",
                "--env-file", envfile, image("bash:5.2.21"), "-0"], cenv)


def systemd_env(envfile, uenv):
    argv = ["/usr/bin/systemd-run", "--user", "--pipe", "--wait", "--quiet", "--collect",
            "-p", "EnvironmentFile=" + envfile]
    for k, v in sorted(uenv.items()):
        argv += ["-E", "%s=%s" % (k, v)]
    return run(argv + ["/usr/bin/busybox", "env", "-0"], SD_BUS)


def by_diff(reader, ns, shard, envs, tmp):
    """docker-run and systemd: one program run per case, diffed against baselines."""
    start = docker_env if reader == "docker-run" else systemd_env
    empty = os.path.join(tmp, "empty.env")
    open(empty, "w").close()
    bases = {}
    for n in ns:
        e = envs(n)
        key = tuple(sorted(e.items()))
        if key not in bases:
            got = []
            for _ in range(2):
                code, out, err = start(empty, e)
                if code:
                    sys.exit("fullprog %s: baseline run failed: %s" % (reader, err))
                got.append(env_list(out))
            bases[key] = got
        code, out, err = start(os.path.join(shard, "cases", "%d.env" % n), e)
        if code:
            yield n, False, {}, err
        else:
            yield n, True, effect(env_list(out), *bases[key]), ""


def node(shard, mode):
    js = os.path.join(HERE, "node-full.js")
    code, out, err = run(["/usr/bin/docker", "run"] + SANDBOX + ["--tmpfs", "/tmp:rw,size=16m",
                          "-v", shard + ":/shard:ro", "-v", js + ":/h/node-full.js:ro",
                          image("node:24.19.0-bookworm-slim"), "node", "/h/node-full.js", "/shard", mode], {})
    if code:
        sys.exit("fullprog node-env-file: %s" % err)
    sys.stdout.buffer.write(out)


def version(reader):
    if reader == "compose":
        v = run(["/usr/bin/docker", "compose", "version", "--short"], {})
        if v[0]:
            sys.exit(v[2])
        print("docker compose " + v[1].decode().strip())
    elif reader == "docker-run":
        v = run(["/usr/bin/docker", "version", "--format", "{{.Client.Version}} {{.Server.Version}}"], {})
        if v[0]:
            sys.exit(v[2])
        print("docker client/server %s image %s" % (v[1].decode().strip(), image("bash:5.2.21")))
    elif reader == "node-env-file":
        img = image("node:24.19.0-bookworm-slim")
        v = run(["/usr/bin/docker", "run"] + SANDBOX + [img, "node", "--version"], {})
        if v[0]:
            sys.exit(v[2])
        print("node --env-file %s image %s" % (v[1].decode().strip(), img))
    else:
        v = run(["/usr/bin/systemd-run", "--version"], {})
        u = run(["/usr/bin/systemctl", "--user", "show", "-p", "Version", "--value"], SD_BUS)
        if v[0] or u[0]:
            sys.exit("systemd-run or the user manager is not available: " + (v[2] or u[2]))
        print("systemd-run %s user manager %s" % (v[1].decode().split("\n")[0], u[1].decode().strip()))


def main():
    reader = os.path.basename(sys.argv[0])
    if reader not in ("compose", "docker-run", "node-env-file", "systemd"):
        sys.exit("fullprog: call me as compose, docker-run, node-env-file or systemd")
    if sys.argv[1:] == ["--version"]:
        return version(reader)
    if len(sys.argv) != 3 or sys.argv[2] not in ("env0", "env1") or not os.path.isfile(os.path.join(sys.argv[1], "manifest.tsv")):
        sys.exit("usage: %s <shard-dir> env0|env1" % reader)
    shard, mode = os.path.realpath(sys.argv[1]), sys.argv[2]
    if reader == "node-env-file":
        return node(shard, mode)
    with open(os.path.join(shard, "manifest.tsv"), "rb") as f:
        ns = [int(line.split(b"\t", 1)[0]) for line in f if line.strip()]

    def envs(n):
        if mode == "env0":
            return {}
        with open(os.path.join(shard, "env1", "%d.env1" % n), "rb") as f:
            return {k.decode(): v.decode() for k, v in env_list(f.read()).items()}

    with tempfile.TemporaryDirectory(prefix="rashomon-full-") as tmp:
        if reader == "compose":
            rows = ((n,) + compose(os.path.join(shard, "cases", "%d.env" % n), envs(n), tmp) for n in ns)
        else:
            rows = by_diff(reader, ns, shard, envs, tmp)
        for n, ok, vars_, err in rows:
            rec = {"n": n, "ok": ok, "x": False,
                   "vars": {b64(k): (None if v is None else b64(v)) for k, v in vars_.items()}}
            if err:
                rec["err"] = err
            sys.stdout.write(json.dumps(rec, separators=(",", ":")) + "\n")
            sys.stdout.flush()


if __name__ == "__main__":
    main()
