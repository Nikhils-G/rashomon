// Node smoke test: loads a wasmspike .wasm with the Go distribution's
// wasm_exec.js and replays oracle/kat/{compose,docker-run}.jsonl (the known
// answers the native goreal harness passes), comparing ok and every var.
// Usage: node smoke.cjs <wasm_exec.js> <file.wasm>
const fs = require("fs");
const path = require("path");
const [execJS, wasmPath] = process.argv.slice(2);
require(path.resolve(execJS)); // defines globalThis.Go
(async () => {
  const go = new Go();
  const { instance } = await WebAssembly.instantiate(fs.readFileSync(wasmPath), go.importObject);
  go.run(instance); // returns when main blocks in select{}; the exports stay live
  const fns = { compose: globalThis.rashomonCompose, "docker-run": globalThis.rashomonDockerRun };
  let pass = 0, fail = 0;
  for (const reader of Object.keys(fns)) {
    const lines = fs.readFileSync(path.join(__dirname, "..", "kat", reader + ".jsonl"), "utf8").trim().split("\n");
    for (const l of lines) {
      const k = JSON.parse(l);
      const env = k.env === "env1" ? k.env1 || {} : {};
      const got = JSON.parse(fns[reader](Buffer.from(k.file, "base64"), JSON.stringify(env)));
      const sort = (o) => JSON.stringify(Object.keys(o).sort().map((x) => [x, o[x]]));
      if (got.ok === k.want.ok && sort(got.vars) === sort(k.want.vars)) pass++;
      else { fail++; console.log(`FAIL ${reader} ${k.name}: got ${JSON.stringify(got)} want ${JSON.stringify(k.want)}`); }
    }
  }
  console.log(`${path.basename(wasmPath)}: ${pass} pass, ${fail} fail`);
  process.exit(fail ? 1 : 0);
})();
