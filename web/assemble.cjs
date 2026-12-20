// Builds dist/rashomon.html: web/index.html with wasm_exec.js, the vendored
// npm dotenv parse(), the data (examples, ledger numbers, the gzipped wasm in
// base64) and web/app.js inlined, plus the first screen (evidence, verdict and
// the demo.env readings) rendered here by app.js on the same wasm, so it shows
// before the 2 MB page has loaded; the page renders it again once the module
// starts (web/test.cjs and web/headless.cjs check the two are equal).
// Called by web/build.sh.
// Usage: node assemble.cjs <repo root> <wasm_exec.js> <rashomon.wasm.gz> <out.html> <commit>
"use strict";
const fs = require("fs");
const path = require("path");
const vm = require("vm");
const zlib = require("zlib");
const [root, execJS, wasmGz, out] = process.argv.slice(2);
const commit = process.argv[6] || "unknown";
// It goes into the HTML as text, so only a short hash (or "unknown") is allowed.
if (!/^([0-9a-f]{4,40}(-dirty)?|unknown)$/.test(commit)) throw new Error("bad commit " + JSON.stringify(commit));
const web = path.join(root, "web");

// Built-in examples: fake data, values shown. demo.env plus small hostile fixtures.
const EXAMPLES = ["demo.env", "crlf/simple", "exec/second-word", "malformed/unterminated-single", "unicode/zero-width-key", "ambiguous/default-colon-dash"];
const examples = EXAMPLES.map((name) => {
  if (name === "demo.env") return { name, why: "the five headline lines", b64: fs.readFileSync(path.join(root, "demo.env")).toString("base64") };
  const base = path.join(root, "testdata", "hostile", name);
  return { name: name + ".env", why: fs.readFileSync(base + ".why", "utf8").trim(), b64: fs.readFileSync(base + ".env").toString("base64") };
});

// Ledger numbers (ledger.json is generated; README numbers come from it too).
const claims = JSON.parse(fs.readFileSync(path.join(root, "ledger.json"), "utf8")).claims;
const need = (k) => {
  if (typeof claims[k] !== "number") throw new Error("ledger.json has no claim " + k);
  return claims[k];
};
const ledger = { realCases: need("real-cases"), mismatches: need("models-real-mismatches"), abstentions: need("models-real-abstentions"),
  familyA: need("family-a-size"), allMismatches: need("models-all-mismatches"), proverRead: need("prover-real-witnesses"), proverDiffer: need("prover-real-mismatches") };
// Per-reader counts, when the ledger has them (claim "model-matched-<reader>").
const matched = {};
for (const [k, v] of Object.entries(claims)) if (k.startsWith("model-matched-")) matched[k.slice("model-matched-".length)] = v;
if (Object.keys(matched).length) ledger.matched = matched;
// Per-reader abstentions (claim "models-real-abstentions-<reader>").
const unknownBy = {};
for (const [k, v] of Object.entries(claims)) if (k.startsWith("models-real-abstentions-")) unknownBy[k.slice("models-real-abstentions-".length)] = v;
if (Object.keys(unknownBy).length) ledger.unknown = unknownBy;

// The page runs here as in web/test.cjs: wasm_exec.js sets Go, dotenv-parse.js dotenvParse.
require(path.resolve(execJS));
vm.runInThisContext(fs.readFileSync(path.join(web, "vendor", "dotenv-parse.js"), "utf8"));
const app = require(path.join(web, "app.js"));
// Per-reader mismatches on the records (claim "models-real-mismatches-<reader>"). Without it,
// a total of 0 is 0 for each reader: the total counts every reader's mismatches.
const mismatched = {};
for (const r of app.READERS) {
  const v = claims["models-real-mismatches-" + r];
  if (typeof v === "number") mismatched[r] = v;
  else if (ledger.mismatches === 0) mismatched[r] = 0;
}
if (Object.keys(mismatched).length) ledger.mismatched = mismatched;

// The page's first render (boot, pickExample on demo.env): same name, bytes and show values.
const go = new Go();
go.run(new WebAssembly.Instance(new WebAssembly.Module(zlib.gunzipSync(fs.readFileSync(wasmGz))), go.importObject)); // sets globalThis.rashomon before it returns
const demo = app.analyze(globalThis.rashomon, app.unb64(examples[0].b64), "case.env");

const data = { examples, ledger, wasm: fs.readFileSync(wasmGz).toString("base64") };
// \u003c keeps "</script" out of the inline JSON.
const dataJS = "const DATA = " + JSON.stringify(data).replace(/</g, "\\u003c") + ";";

// The pre-rendered HTML goes in first, before any inlined script could hold a mark.
const parts = {
  "/*EVIDENCE*/": app.renderEvidence(ledger),
  "/*BANNER*/": app.renderBanner(demo),
  "/*AGREE*/": app.renderAgreement(demo, ledger),
  "/*TABLE*/": app.renderTable(demo, true, app.ledgerNotes(ledger)),
  "/*COMMIT_PILL*/": commit,
  "/*WASM_EXEC*/": fs.readFileSync(execJS, "utf8"),
  "/*DOTENV*/": fs.readFileSync(path.join(web, "vendor", "dotenv-parse.js"), "utf8"),
  "/*DATA*/": dataJS,
  "/*APP*/": fs.readFileSync(path.join(web, "app.js"), "utf8"),
  "/*COMMIT*/": commit,
};
let html = fs.readFileSync(path.join(web, "index.html"), "utf8");
for (const [mark, body] of Object.entries(parts)) {
  if (/<\/script/i.test(body)) throw new Error(mark + " contains </script");
  if (html.split(mark).length !== 2) throw new Error("index.html must hold " + mark + " once");
  html = html.split(mark).join(body);
}
fs.writeFileSync(out, html);
console.log(out + ": " + html.length + " bytes, the first " + html.indexOf("<script>") + " before any script");
process.exit(0); // the Go program never exits: it keeps the API live
