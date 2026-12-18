// JS harness for two readers, run inside rashomon/js:1 (docs/PROTOCOL.md wire format):
//
//   npm-dotenv     require("dotenv").parse(fs.readFileSync(path)): a Buffer, exactly as
//                  apps call it (dotenv 18.0.10 lib/main.js parse, L245-250; Buffer.toString()
//                  is UTF-8 with U+FFFD for invalid bytes, which is what apps really get).
//   node-env-file  the Node 24.19.0 built-in parser (src/node_dotenv.cc Dotenv::ParseContent).
//                  Valid UTF-8 without NUL: util.parseEnv(text), which feeds ParseContent the
//                  same bytes as the file. Otherwise util.parseEnv would only see a re-decoded
//                  string (U+FFFD), so we run the real program instead: `node --env-file=<case>`
//                  with an EMPTY environment, print what it added to the environment (diffed
//                  against a baseline run on an empty file), NUL-separated. The child's
//                  process.env is exact: SetEnvironment stores Utf8Value strings with setenv
//                  (node_env_var.cc), so environ holds valid UTF-8, NUL-truncated.
//
// Neither reader expands variables, so env1 cannot change the result: env1 files are not
// read, and both envs run the same way (the driver still gets a line per case per env).
// Usage: node harness.js npm-dotenv|node-env-file <shard-dir> env0|env1
"use strict";
const fs = require("fs");
const path = require("path");
const util = require("util");
const { execFile } = require("child_process");
const dotenv = require("dotenv");

const [reader, shard, envName] = process.argv.slice(2);
if (!["npm-dotenv", "node-env-file"].includes(reader) || !shard || !["env0", "env1"].includes(envName)) {
  process.stderr.write("usage: harness.js npm-dotenv|node-env-file <shard-dir> env0|env1\n");
  process.exit(2);
}

const b64 = (s) => Buffer.from(s, "utf8").toString("base64");
const varsOf = (obj) => {
  const out = {};
  for (const [k, v] of Object.entries(obj)) out[b64(k)] = b64(v);
  return out;
};
const utf8 = new TextDecoder("utf-8", { fatal: true, ignoreBOM: true });
const isCleanUtf8 = (buf) => {
  if (buf.includes(0)) return false;
  try {
    utf8.decode(buf);
    return true;
  } catch {
    return false;
  }
};

// The child prints its whole environment as UTF-8 "K=V" entries separated by NUL.
const DUMP = 'process.stdout.write(Object.entries(process.env).map(([k,v])=>k+"="+v).join("\\0"))';
function realEnvFile(file) {
  return new Promise((resolve, reject) => {
    execFile(process.execPath, ["--env-file=" + file, "-e", DUMP], { env: {}, encoding: "buffer", timeout: 10000 },
      (err, stdout, stderr) => {
        if (err) return reject(new Error("node --env-file failed: " + (stderr.toString().trim() || err.message)));
        const env = {};
        for (const entry of stdout.toString("utf8").split("\0")) {
          if (entry === "") continue;
          const eq = entry.indexOf("="); // keys never hold "=": ParseContent splits at the first one
          env[entry.slice(0, eq)] = entry.slice(eq + 1);
        }
        resolve(env);
      });
  });
}

async function readCase(file, baseline) {
  const buf = fs.readFileSync(file);
  if (reader === "npm-dotenv") return { ok: true, vars: varsOf(dotenv.parse(buf)) };
  if (isCleanUtf8(buf)) {
    const parsed = util.parseEnv(buf.toString("utf8"));
    // ParseContent can yield the key "" (for a line "="), but node --env-file applies entries with
    // setenv(3), which rejects an empty name (EINVAL), so the real program never sets it; the
    // real-program path below already drops it, and both paths must be the same reader.
    delete parsed[""];
    return { ok: true, vars: varsOf(parsed) };
  }
  let env;
  try {
    env = await realEnvFile(file);
  } catch (e) {
    // shortcut: a node that will not start (e.g. a NODE_OPTIONS line from the file) counts as a refusal
    return { ok: false, vars: {}, err: e.message };
  }
  const added = {};
  for (const [k, v] of Object.entries(env)) if (baseline[k] !== v) added[k] = v;
  return { ok: true, vars: varsOf(added) };
}

async function main() {
  const manifest = fs.readFileSync(path.join(shard, "manifest.tsv"), "utf8").split("\n").filter((l) => l !== "");
  const ns = manifest.map((l) => {
    const n = l.split("\t")[0];
    if (!/^[0-9]+$/.test(n)) throw new Error("bad manifest line: " + JSON.stringify(l));
    return n;
  });
  let baseline = {};
  if (reader === "node-env-file") {
    const empty = "/tmp/rashomon-empty.env";
    fs.writeFileSync(empty, "");
    baseline = await realEnvFile(empty);
  }
  // Only the node --env-file path is slow (one process per case), so run cases in a small pool
  // and print in manifest order.
  const results = new Array(ns.length);
  let next = 0;
  const worker = async () => {
    while (next < ns.length) {
      const i = next++;
      results[i] = await readCase(path.join(shard, "cases", ns[i] + ".env"), baseline);
    }
  };
  await Promise.all(Array.from({ length: 8 }, worker));
  const lines = results.map((r, i) => {
    const line = { n: Number(ns[i]), ok: r.ok, x: false, vars: r.vars };
    if (r.err) line.err = r.err;
    return JSON.stringify(line) + "\n";
  });
  process.stdout.write(lines.join(""));
}

main().catch((e) => {
  process.stderr.write(String(e && e.stack ? e.stack : e) + "\n");
  process.exit(1);
});
