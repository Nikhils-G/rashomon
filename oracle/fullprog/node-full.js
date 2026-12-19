// Full-program node-env-file reader, run inside the pinned node image by
// oracle/fullprog/node-env-file (docs/PROTOCOL.md wire format). For each case
// one child `node --env-file=<case> -e DUMP` starts with the case's
// environment (env0: empty, env1: the shard's env1 file) and prints its
// process.env; the effect is every entry that differs from a baseline child
// started the same way on an empty file. A child that exits non-zero refused
// the file. Node only parses the file; nothing in it runs.
// Usage: node node-full.js <shard-dir> env0|env1
"use strict";
const fs = require("fs");
const path = require("path");
const { execFileSync } = require("child_process");

const [shard, mode] = process.argv.slice(2);
if (!shard || !["env0", "env1"].includes(mode)) {
  process.stderr.write("usage: node-full.js <shard-dir> env0|env1\n");
  process.exit(2);
}
const DUMP = 'process.stdout.write(Object.entries(process.env).map(([k,v])=>k+"="+v).join("\\0"))';
const b64 = (s) => Buffer.from(s, "utf8").toString("base64");

function envOf(n) {
  if (mode === "env0") return {};
  const env = {};
  for (const e of fs.readFileSync(path.join(shard, "env1", n + ".env1"), "utf8").split("\0")) {
    if (e === "") continue;
    const eq = e.indexOf("=");
    env[e.slice(0, eq)] = e.slice(eq + 1);
  }
  return env;
}

// Returns the child's environment, or throws with its stderr.
function child(file, env) {
  const out = execFileSync(process.execPath, ["--env-file=" + file, "-e", DUMP],
    { env, encoding: "buffer", timeout: 10000, stdio: ["ignore", "pipe", "pipe"] });
  const got = {};
  for (const e of out.toString("utf8").split("\0")) {
    if (e === "") continue;
    const eq = e.indexOf("=");
    got[e.slice(0, eq)] = e.slice(eq + 1);
  }
  return got;
}

const empty = "/tmp/empty.env";
fs.writeFileSync(empty, "");
const bases = new Map();
const ns = fs.readFileSync(path.join(shard, "manifest.tsv"), "utf8").split("\n").filter((l) => l !== "").map((l) => l.split("\t")[0]);
for (const n of ns) {
  if (!/^[0-9]+$/.test(n)) throw new Error("bad manifest line " + JSON.stringify(n));
  const env = envOf(n);
  const key = JSON.stringify(env);
  if (!bases.has(key)) bases.set(key, [child(empty, env), child(empty, env)]);
  const [b, b2] = bases.get(key);
  const line = { n: Number(n), ok: true, x: false, vars: {} };
  try {
    for (const [k, v] of Object.entries(child(path.join(shard, "cases", n + ".env"), env))) {
      if (b[k] === b2[k] && b[k] !== v) line.vars[b64(k)] = b64(v);
    }
  } catch (e) {
    line.ok = false;
    line.vars = {};
    line.err = "node --env-file failed: " + ((e.stderr && e.stderr.toString().trim()) || e.message);
  }
  process.stdout.write(JSON.stringify(line) + "\n");
}
