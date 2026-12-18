# systemd 255 EnvironmentFile= harness (docs/PROTOCOL.md "Harness wire format").
#
# Calls the host's real parser in libsystemd-shared-255.so through ctypes, in the
# same order PID 1 does for one EnvironmentFile= path (systemd v255
# src/core/execute.c exec_context_load_environment, L736-805):
#   r = load_env_file(NULL, path, &p); if r < 0 -> the unit does not start
#   p = strv_env_clean_with_callback(p, invalid_env, ...)  (drops invalid names/values
#       and duplicates, keeping the last; logs "Ignoring invalid environment assignment")
# exec-invoke.c L4505-4515 later merges files_env last and runs strv_env_clean
# again, which is idempotent on an already clean list, so nothing else filters.
# Parse only: nothing in the file is ever executed.
#
# Usage: python3 -I harness.py <shard-dir> env0|env1
import base64
import ctypes
import errno
import json
import os
import sys

LIB = "/usr/lib/x86_64-linux-gnu/systemd/libsystemd-shared-255.so"

lib = ctypes.CDLL(LIB)
Strv = ctypes.POINTER(ctypes.c_char_p)
InvalidCB = ctypes.CFUNCTYPE(None, ctypes.c_char_p, ctypes.c_void_p)

lib.load_env_file.argtypes = [ctypes.c_void_p, ctypes.c_char_p, ctypes.POINTER(Strv)]
lib.load_env_file.restype = ctypes.c_int
lib.strv_env_clean_with_callback.argtypes = [Strv, InvalidCB, ctypes.c_void_p]
lib.strv_env_clean_with_callback.restype = Strv
lib.strv_free.argtypes = [Strv]
lib.strv_free.restype = ctypes.c_void_p
lib.log_set_max_level.argtypes = [ctypes.c_int]
lib.log_set_max_level.restype = ctypes.c_int
# The parser's own log lines (UTF-8 warnings) would go to stderr for every case;
# log_*_errno still returns the error at any level, so silencing changes no result.
lib.log_set_max_level(0)

dropped = []


@InvalidCB
def on_invalid(entry, _userdata):
    dropped.append(entry)


def b64(b):
    return base64.b64encode(b).decode()


def show(b):
    return b.decode("utf-8", "backslashreplace")


def read_file(path):
    """Returns (ok, [(key, value)], err) exactly as PID 1 would load it."""
    p = Strv()
    r = lib.load_env_file(None, os.fsencode(path), ctypes.byref(p))
    if r < 0:
        return False, [], "load_env_file: %s: %s" % (errno.errorcode.get(-r, str(-r)), os.strerror(-r))
    if not p:  # empty file: load_env_file leaves the list NULL
        return True, [], ""
    del dropped[:]
    p = lib.strv_env_clean_with_callback(p, on_invalid, None)
    pairs = []
    i = 0
    while p[i] is not None:
        key, _, val = p[i].partition(b"=")
        pairs.append((key, val))
        i += 1
    lib.strv_free(p)
    err = "; ".join("dropped invalid assignment %r" % show(d) for d in dropped)
    return True, pairs, err


def main():
    if len(sys.argv) != 3 or sys.argv[2] not in ("env0", "env1"):
        sys.exit("usage: harness.py <shard-dir> env0|env1")
    shard, mode = sys.argv[1], sys.argv[2]
    out = sys.stdout
    with open(os.path.join(shard, "manifest.tsv"), "rb") as manifest:
        for line in manifest:
            if not line.strip():
                continue
            n = int(line.split(b"\t", 1)[0])
            if mode == "env1":
                # PID 1 parses the file in its own process before the unit's environment
                # exists, so env1 cannot reach load_env_file. Applying it to this process
                # would only let input words like SYSTEMD_* steer the library. Require the
                # file so a broken shard still fails loudly.
                if not os.path.exists(os.path.join(shard, "env1", "%d.env1" % n)):
                    sys.exit("missing env1/%d.env1" % n)
            ok, pairs, err = read_file(os.path.abspath(os.path.join(shard, "cases", "%d.env" % n)))
            rec = {"n": n, "ok": ok, "x": False, "vars": {b64(k): b64(v) for k, v in pairs}}
            if err:
                rec["err"] = err
            out.write(json.dumps(rec, separators=(",", ":")) + "\n")


if __name__ == "__main__":
    main()
