// Node test of the browser playground, without a browser:
//  1. check(demo.env) from the wasm equals `rashomon check demo.env --json --show-values`;
//  2. on every hostile fixture, the REAL CODE readers (compose-go and kvfile in
//     wasm, the vendored npm dotenv parse) agree with our models, or the model abstains;
//  3. with typed input, no value byte reaches the rendered HTML before "show values";
//  4. prove, fix and split answer through the wasm API; the demo loads fast;
//  5. explain(demo.env, PASSWORD) equals `rashomon explain --json --show-values`,
//     and the explain, agreement and certificate panels say what they must;
//  6. the first screen pre-rendered into dist/rashomon.html equals the live render of demo.env.
// Usage: node web/test.cjs <wasm_exec.js> <rashomon.wasm.gz> <rashomon CLI binary> [<real dotenv package dir>]
// The optional dotenv dir (node_modules/dotenv of rashomon/js:1) also checks
// that the vendored parse() returns what the package's own parse(Buffer) does.
"use strict";
const fs = require("fs");
const path = require("path");
const vm = require("vm");
const zlib = require("zlib");
const { spawnSync } = require("child_process");

const [execJS, wasmGz, cli, dotenvPkg] = process.argv.slice(2);
const root = path.resolve(__dirname, "..");
require(path.resolve(execJS)); // globalThis.Go
vm.runInThisContext(fs.readFileSync(path.join(__dirname, "vendor", "dotenv-parse.js"), "utf8")); // globalThis.dotenvParse
const app = require("./app.js");

let failures = 0;
const fail = (msg) => {
  failures++;
  console.log("FAIL " + msg);
};

function hostileFixtures(dir, rel = "") {
  let out = [];
  for (const e of fs.readdirSync(path.join(dir, rel), { withFileTypes: true }).sort((a, b) => (a.name < b.name ? -1 : 1))) {
    const p = path.join(rel, e.name);
    if (e.isDirectory()) out = out.concat(hostileFixtures(dir, p));
    else if (e.name.endsWith(".env")) out.push(p);
  }
  return out;
}

(async () => {
  const t0 = performance.now();
  const go = new Go();
  const { instance } = await WebAssembly.instantiate(zlib.gunzipSync(fs.readFileSync(wasmGz)), go.importObject);
  go.run(instance);
  const api = globalThis.rashomon;
  const demo = new Uint8Array(fs.readFileSync(path.join(root, "demo.env")));
  const a = app.analyze(api, demo, "demo.env");
  app.renderTable(a, true, app.ledgerNotes({ realCases: 1, mismatches: 0 }));
  const loadMs = performance.now() - t0;
  console.log(`load + first analysis of demo.env: ${loadMs.toFixed(0)} ms`);

  // 1. check == CLI
  const r = spawnSync(cli, ["check", "demo.env", "--json", "--show-values"], { cwd: root, encoding: "utf8" });
  if (r.status !== 0 && r.status !== 1) fail("CLI check exit " + r.status + ": " + r.stderr);
  if (api.check(demo, "demo.env") !== r.stdout) fail("check(demo.env) differs from rashomon check --json --show-values");
  else console.log("check(demo.env) equals the CLI output byte for byte");
  const ex = (bytes, key, p) => api.explain(bytes, JSON.stringify({ key_b64: app.b64(app.utf8(key)), path: p }));
  for (const key of ["PASSWORD", "CMD", "NOTE", "NOBODY"]) {
    const e = spawnSync(cli, ["explain", "demo.env", "--key", key, "--json", "--show-values"], { cwd: root, encoding: "utf8" });
    if (e.status !== 0 && e.status !== 1) fail("CLI explain exit " + e.status + ": " + e.stderr);
    if (ex(demo, key, "demo.env") !== e.stdout) fail("explain(demo.env, " + key + ") differs from rashomon explain --json --show-values");
  }
  console.log("explain(demo.env) of 4 keys equals the CLI output byte for byte");
  const pwHTML = app.renderExplain(JSON.parse(ex(demo, "PASSWORD", "demo.env")), true);
  for (const want of ["npm-dotenv/hash", '<a href="https://github.com/motdotla/dotenv/blob/v18.0.10/lib/main.js#L8" target="_blank" rel="noopener noreferrer">', "bytes 0-3", '"p@ss"', "PASSWORD</code>: differs"]) {
    if (!pwHTML.includes(want)) fail("renderExplain(PASSWORD) lacks " + JSON.stringify(want));
  }
  if (pwHTML.split("npm-dotenv/unquoted").length - 1 !== 1 || (pwHTML.match(/lib\/main\.js#L8"/g) || []).length !== 3) fail("renderExplain: a rule's text should come once per reader");
  const agreeHTML = app.renderAgreement(a, { realCases: 8631, mismatches: 0 });
  console.log("agreement badge on demo.env: " + agreeHTML.replace(/<[^>]+>/g, ""));
  if (!agreeHTML.includes("real code and model agree") || !agreeHTML.includes("0 model mismatches on 8,631 committed records")) fail("agreement badge: " + agreeHTML);
  // The first screen built into dist/rashomon.html (web/assemble.cjs) is what the page renders live for demo.env.
  const page = fs.readFileSync(path.join(root, "dist", "rashomon.html"), "utf8");
  const DATA = JSON.parse(/<script>const DATA = (\{.*?\});<\/script>/s.exec(page)[1]);
  const live = app.analyze(api, app.unb64(DATA.examples[0].b64), "case.env");
  const holds = (id, html) => page.startsWith(html + "</", page.indexOf(">", page.indexOf(' id="' + id + '"')) + 1);
  const pre = { evidence: app.renderEvidence(DATA.ledger), banner: app.renderBanner(live), agree: app.renderAgreement(live, DATA.ledger), table: app.renderTable(live, true, app.ledgerNotes(DATA.ledger)) };
  for (const [id, html] of Object.entries(pre)) if (!holds(id, html)) fail("dist/rashomon.html: #" + id + " is not the live render of demo.env (run web/build.sh)");
  if (!pre.evidence || !pre.agree || (pre.table.match(/<tr>/g) || []).length !== 7) fail("pre-render of demo.env: want evidence, the agreement badge and 5 rows");
  console.log(`dist/rashomon.html holds the live render of demo.env before its first script (${page.indexOf("<script>")} bytes in)`);

  // 2. real code vs model on every hostile fixture
  const dir = path.join(root, "testdata", "hostile");
  const files = hostileFixtures(dir);
  const counts = {};
  for (const r of app.REAL) counts[r] = { agree: 0, abstain: 0, differ: 0 };
  let realPkg = null;
  if (dotenvPkg) realPkg = require(path.resolve(dotenvPkg));
  let pkgSame = 0;
  for (const f of files) {
    const bytes = new Uint8Array(fs.readFileSync(path.join(dir, f)));
    const res = app.analyze(api, bytes, f);
    for (const rd of app.REAL) {
      const c = res.real[rd];
      if (c.abstain) counts[rd].abstain++;
      else if (c.agree) counts[rd].agree++;
      else {
        counts[rd].differ++;
        fail(`${rd} model and real code disagree on ${f}: keys ${c.differ.join(", ")}`);
      }
    }
    if (realPkg) {
      const want = JSON.stringify(realPkg.parse(Buffer.from(bytes)));
      if (JSON.stringify(globalThis.dotenvParse(new TextDecoder("utf-8", { ignoreBOM: true }).decode(bytes))) === want) pkgSame++;
      else fail("vendored dotenv parse differs from the package on " + f);
    }
  }
  if (files.length !== 204) fail(`want 204 hostile fixtures, found ${files.length}`);
  for (const rd of app.REAL) console.log(`${rd}: ${files.length} fixtures, ${counts[rd].agree} agree, ${counts[rd].abstain} model abstains, ${counts[rd].differ} disagree`);
  if (realPkg) console.log(`vendored parse() equals the dotenv package's parse(Buffer) on ${pkgSame}/${files.length} fixtures`);

  // 3. typed input: no value in the rendered HTML until show values
  // S7: docker run reads the continuation line of a multi-line value as a key
  // of its own, so that key's name is bytes of the secret.
  const secrets = ["hunter2-zz9-ab", "q7 w8#x9", "multi\nline-s3cr3t", "<b>tag-v4l</b>", "zq9x", "v7-ghp\nghpSecretPartZ7"];
  const typed = "S1=" + secrets[0] + "\nS2=\"" + secrets[1] + "\"\nS3=\"" + secrets[2] + "\"\nexport S4='" + secrets[3] + "'\nS5=$(echo hidden-cmd-v5l)\nS6=" + secrets[4] + "\nS7=\"" + secrets[5] + "\n\"\n";
  const tb = app.utf8(typed);
  const ta = app.analyze(api, tb, "case.env");
  const ledger = app.ledgerNotes({ realCases: 8631, mismatches: 0 });
  const prove = JSON.parse(api.prove(tb, JSON.stringify({ key_b64: app.b64(app.utf8("S6")), as: "python-dotenv", readers: ["python-dotenv", "npm-dotenv", "compose"] })));
  const fixed = JSON.parse(api.fix(tb, JSON.stringify({ as: "python-dotenv", readers: [] })));
  if (prove.status !== "sat") fail("prove S6 on three readers: want sat, got " + JSON.stringify(prove));
  if (fixed.error) fail("fix: " + fixed.error);
  const explains = ["S1", "S2", "S3", "S4", "S5", "S6"].map((k) => JSON.parse(ex(tb, k, "case.env")));
  const masked = [app.renderTable(ta, false, ledger), app.renderBanner(ta), app.renderAgreement(ta, ledger), app.renderProve(prove, false), app.renderFix(fixed, false, "case.env"), app.renderReproduce(null)]
    .concat(explains.map((d) => app.renderExplain(d, false))).join("\n");
  const shown = [app.renderTable(ta, true, ledger), app.renderProve(prove, true), app.renderFix(fixed, true, "case.env")].join("\n");
  if (!app.renderExplain(explains[0], true).includes("hunter2-zz9")) fail("explain with show values does not show the value");
  const forms = (s) => {
    const parts = [s, ...s.split(/[\n# ]/).filter((p) => p.length >= 4)];
    const out = [];
    for (const p of parts) out.push(p, JSON.stringify(p).slice(1, -1), p.replace(/[&<>"']/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" })[c]), app.b64(app.utf8(p)));
    return out;
  };
  let leaks = 0;
  for (const s of secrets.concat(["hidden-cmd-v5l"])) {
    for (const form of forms(s)) {
      if (masked.includes(form)) {
        leaks++;
        fail(`masked render leaks ${JSON.stringify(form)}`);
      }
    }
  }
  if (!shown.includes("hunter2-zz9")) fail("show values does not show the value (the leak test would be vacuous)");
  if (!shown.includes("ghpSecretPartZ7")) fail("show values does not show the key docker run reads from S7's second line (the S7 check would be vacuous)");
  console.log(`typed input: ${leaks} value leaks in the masked render`);
  // The evidence strip carries the ledger's numbers, formatted.
  const ev = app.renderEvidence({ familyA: 3368421, allMismatches: 0, proverRead: 24543, proverDiffer: 0 });
  if (!ev.includes("3,368,421") || !ev.includes("24,543") || app.renderEvidence({}) !== "") fail("evidence strip: " + ev);
  // A model column carries its own reader's mismatches; without them, the total says it is for all readers.
  const notes = app.ledgerNotes({ realCases: 10, mismatches: 3, mismatched: { bash: 2 }, unknown: { bash: 1 } });
  if (notes.modelNote("bash") !== "2 mismatches on 10 committed records, 1 unknown" || notes.modelNote("systemd") !== "3 mismatches (all readers) on 10 committed records") fail("model notes: " + notes.modelNote("bash") + " / " + notes.modelNote("systemd"));
  // Empty values: real code reports them like any value, masked or shown.
  const ea = app.analyze(api, app.utf8('A=\nB=""\nC=x\n'), "empty.env");
  const emptyMasked = app.renderTable(ea, false, ledger), emptyShown = app.renderTable(ea, true, ledger);
  if (!emptyMasked.includes("0 bytes") || !emptyShown.includes('<code class="val">""</code>')) fail("empty values do not render");
  console.log("empty values render (masked and shown)");
  const fake = { real: { "npm-dotenv": { agree: true }, compose: { agree: false, abstain: false, differ: ["K<x>"] }, "docker-run": { agree: false, abstain: true } } };
  const banner = app.renderBanner(fake);
  if (!banner.includes("model and real code disagree: this is a bug in Rashomon") || !banner.includes("K&lt;x&gt;") || banner.includes("docker run")) fail("banner: " + banner);
  if (app.renderAgreement(fake, ledger) !== "") fail("the agreement badge shows next to a disagreement");

  // 4. the headline demo answers
  const pw = app.b64(app.utf8("PASSWORD"));
  const six = app.READERS.filter((x) => x !== "docker-run");
  let t = performance.now();
  const sat = JSON.parse(api.prove(demo, JSON.stringify({ key_b64: pw, as: "python-dotenv", readers: six })));
  console.log(`prove PASSWORD over 6 readers: ${sat.status} ${sat.line || sat.reason || ""} (${sat.states} states, ${(performance.now() - t).toFixed(0)} ms)`);
  if (sat.status !== "sat") fail("PASSWORD over the 6 readers other than docker-run: want sat");
  t = performance.now();
  const imp = JSON.parse(api.prove(demo, JSON.stringify({ key_b64: pw, as: "python-dotenv", readers: ["npm-dotenv", "docker-run"] })));
  console.log(`prove PASSWORD over npm-dotenv, docker-run: ${imp.status} minimal ${JSON.stringify(imp.minimal)} (${(performance.now() - t).toFixed(0)} ms)`);
  if (imp.status !== "impossible" || !imp.certificate) fail("PASSWORD over {npm-dotenv, docker-run}: want impossible with a certificate");
  if (!app.renderProve(imp, false).includes("The certificate reveals the value: keep it private.")) fail("IMPOSSIBLE: no certificate warning");
  t = performance.now();
  const sp = JSON.parse(api.split(demo, JSON.stringify({ as: "python-dotenv", readers: [] })));
  console.log(`split demo.env: ${sp.files.length} files, minimal ${sp.minimal} (${(performance.now() - t).toFixed(0)} ms)`);
  if (sp.error || !sp.files.every((f) => f.problems.length === 0)) fail("split demo.env: " + JSON.stringify(sp.error || sp.files.map((f) => f.problems)));

  console.log(failures ? `${failures} failure(s)` : "PASS");
  process.exit(failures ? 1 : 0);
})();
