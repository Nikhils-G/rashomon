// Known-answer check for oracle/harness/npm-dotenv and node-env-file: writes the KAT cases of
// oracle/kat/<reader>.jsonl into a scratch shard (docs/PROTOCOL.md layout), runs the real
// harness for env0 and env1, and compares each case with "want" in its declared env. It also
// requires env0 == env1 for every case, since neither reader expands variables.
// Runs on the host: it only writes bytes and compares JSON; it never parses .env content.
// Usage: node oracle/js/katcheck.js <reader> <scratch-dir>   (exit 0 = all pass)
"use strict";
const fs = require("fs");
const path = require("path");
const { execFileSync } = require("child_process");

const [reader, scratch] = process.argv.slice(2);
if (!reader || !scratch) {
  process.stderr.write("usage: katcheck.js <reader> <scratch-dir>\n");
  process.exit(2);
}
const root = path.resolve(__dirname, "..", "..");
const kat = fs.readFileSync(path.join(root, "oracle", "kat", reader + ".jsonl"), "utf8")
  .split("\n").filter((l) => l !== "").map((l) => JSON.parse(l));

const shard = path.join(scratch, reader + "-kat");
fs.rmSync(shard, { recursive: true, force: true });
fs.mkdirSync(path.join(shard, "cases"), { recursive: true });
fs.mkdirSync(path.join(shard, "env1"));
const manifest = kat.map((c, i) => {
  fs.writeFileSync(path.join(shard, "cases", i + ".env"), Buffer.from(c.file, "base64"));
  const env1 = Object.entries(c.env1 || {}).map(([k, v]) => k + "=" + v + "\0").join("");
  fs.writeFileSync(path.join(shard, "env1", i + ".env1"), env1);
  return i + "\tKAT/" + String(i).padStart(7, "0") + "\n";
});
fs.writeFileSync(path.join(shard, "manifest.tsv"), manifest.join(""));

// Compare as sorted [key, value] pairs so property order never matters.
const norm = (r) => JSON.stringify({ ok: r.ok, x: r.x, vars: Object.entries(r.vars).sort() });
const show = (vars) => JSON.stringify(Object.entries(vars).map(([k, v]) =>
  [Buffer.from(k, "base64").toString("latin1"), v === null ? null : Buffer.from(v, "base64").toString("latin1")]));

const got = {};
for (const env of ["env0", "env1"]) {
  const t0 = process.hrtime.bigint();
  const out = execFileSync(path.join(root, "oracle", "harness", reader), [shard, env], { encoding: "utf8" });
  const secs = Number(process.hrtime.bigint() - t0) / 1e9;
  got[env] = out.split("\n").filter((l) => l !== "").map((l) => JSON.parse(l));
  if (got[env].length !== kat.length) throw new Error(`${env}: ${got[env].length} lines for ${kat.length} cases`);
  console.log(`${reader} ${env}: ${kat.length} cases in ${secs.toFixed(2)} s`);
}

let fails = 0;
let failed = 0; // cases, not checks
kat.forEach((c, i) => {
  const r0 = got.env0[i];
  const r = got[c.env][i];
  if (r0.n !== i || got.env1[i].n !== i) throw new Error("output out of manifest order at " + i);
  const before = fails;
  if (norm(r0) !== norm(got.env1[i])) {
    fails++;
    console.log(`FAIL ${c.name}: env0 ${show(r0.vars)} != env1 ${show(got.env1[i].vars)}`);
  }
  if (norm(r) !== norm(c.want)) {
    fails++;
    console.log(`FAIL ${c.name} (${c.env}): want ok=${c.want.ok} ${show(c.want.vars)} got ok=${r.ok} ${show(r.vars)}${r.err ? " err=" + r.err : ""}`);
  }
  if (fails > before) failed++;
});
console.log(`${reader}: ${kat.length - failed}/${kat.length} pass`);
process.exit(fails ? 1 : 0);
