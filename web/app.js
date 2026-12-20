// Rashomon browser playground (the live page). The Go side (oracle/web, compiled
// to wasm) answers check / prove / fix / split and runs the REAL compose-go and
// docker/cli kvfile parsers; dotenvParse (web/vendor/dotenv-parse.js) is the
// REAL npm dotenv 18.0.10 parse() (a global, set by that script). This file
// only renders.
//
// Masking rule: built-in examples are fake data and their values are shown;
// once the user types, no value byte reaches the DOM until "show values" is
// on. Every render function returns an HTML string, so the rule is testable
// without a browser (web/test.cjs). Downloads are the only way out for values.
"use strict";

const READERS = ["python-dotenv", "npm-dotenv", "node-env-file", "compose", "docker-run", "bash", "systemd"];
const LABEL = { "python-dotenv": "python-dotenv", "npm-dotenv": "npm dotenv", "node-env-file": "node --env-file", compose: "compose", "docker-run": "docker run", bash: "bash", systemd: "systemd" };
const REAL = ["npm-dotenv", "compose", "docker-run"];
const WORDS = { value: "value", "no-value": "no value", env: "depends on the environment", exec: "runs a command", refused: "refused", "env-refused": "refused in some environments", unknown: "unknown", "not-set": "not set", read: "read" };
const KIND = { v: "value", n: "no-value", e: "env", u: "unknown" };

function esc(s) {
  return String(s).replace(/[&<>"']/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" })[c]);
}

function b64(bytes) {
  let s = "";
  for (let i = 0; i < bytes.length; i += 0x8000) s += String.fromCharCode.apply(null, bytes.subarray(i, i + 0x8000));
  return btoa(s);
}

function unb64(s) {
  const bin = atob(s);
  const out = new Uint8Array(bin.length);
  for (let i = 0; i < bin.length; i++) out[i] = bin.charCodeAt(i);
  return out;
}

const utf8 = (s) => new TextEncoder().encode(s);

// npmReal runs the vendored npm dotenv parse() as the harness does with a
// Buffer: UTF-8 decoding with U+FFFD, the BOM kept (Buffer.toString keeps it).
function npmReal(bytes) {
  const text = new TextDecoder("utf-8", { ignoreBOM: true }).decode(bytes);
  const vars = Object.entries(globalThis.dotenvParse(text)).map(([k, v]) => ({ key_b64: b64(utf8(k)), kind: "v", value_b64: b64(utf8(v)) }));
  return { ok: true, x: false, vars };
}

function call(fn, bytes, arg) {
  const out = JSON.parse(fn(bytes, arg === undefined ? "" : arg));
  if (out.error) throw new Error(out.error);
  return out;
}

// analyze: the model report plus, for the three REAL CODE readers, the real
// reading and its comparison with the model.
function analyze(api, bytes, name) {
  const report = call(api.check, bytes, name);
  const reals = { "npm-dotenv": npmReal(bytes), compose: call(api.realCompose, bytes), "docker-run": call(api.realDockerRun, bytes) };
  const real = {};
  for (const r of REAL) real[r] = call(api.compare, bytes, JSON.stringify({ reader: r, real: reals[r] }));
  return { report, real };
}

// cells: key_b64 -> reader -> {status, value, value_b64} from the model report.
function modelCells(report) {
  const out = {};
  for (const k of report.keys) {
    out[k.key_b64] = {};
    for (const g of k.readings) for (const r of g.readers) out[k.key_b64][r] = { status: g.status, value: g.value, value_b64: g.value_b64 };
  }
  return out;
}

// realCell is the same rule as report.Build: refused > not set > the kind.
function realCell(doc, keyB64) {
  if (!doc.ok) return { status: "refused" };
  if (doc.x) return { status: "exec" };
  const v = doc.vars.find((x) => x.key_b64 === keyB64);
  if (!v) return { status: "not-set" };
  return { status: KIND[v.kind], value: v.value, value_b64: v.value_b64 };
}

const same = (a, b) => a.status === b.status && (a.value_b64 || "") === (b.value_b64 || "");

// cellText: plain words; a value is shown escaped, or as "value #n, len" when masked.
function cellText(c, tags, show) {
  if (c.status !== "value") return esc(WORDS[c.status] || c.status);
  const n = unb64(c.value_b64 || "").length;
  if (show) return '<span class="vw">value </span><code class="val">"' + esc(c.value) + '"</code>';
  return "value #" + tags.indexOf(c.value_b64) + ", " + n + (n === 1 ? " byte" : " bytes");
}

// Inline SVG icons: the CSP allows no images.
const ICON = {
  warn: '<svg class="icon" viewBox="0 0 16 16" aria-hidden="true" focusable="false"><path d="M8 1.9 14.8 14H1.2Z" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linejoin="round"/><path d="M8 6.3v3.4" stroke="currentColor" stroke-width="1.6" stroke-linecap="round"/><circle cx="8" cy="11.9" r=".9" fill="currentColor"/></svg>',
  ok: '<svg class="icon" viewBox="0 0 16 16" aria-hidden="true" focusable="false"><circle cx="8" cy="8" r="6.6" fill="none" stroke="currentColor" stroke-width="1.5"/><path d="m5.2 8.3 1.9 1.9 3.8-4.2" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round"/></svg>',
  bad: '<svg class="icon" viewBox="0 0 16 16" aria-hidden="true" focusable="false"><circle cx="8" cy="8" r="6.6" fill="none" stroke="currentColor" stroke-width="1.5"/><path d="M8 4.6v4" stroke="currentColor" stroke-width="1.6" stroke-linecap="round"/><circle cx="8" cy="11.1" r=".9" fill="currentColor"/></svg>',
};

// chip: a reading as a tinted chip. Values share the tint of their "value #n"
// group (equal bytes look equal); a command or a refusal gets the warning tint.
function chip(c, tags, show) {
  const warn = ["exec", "refused", "env-refused"].includes(c.status);
  const cls = c.status === "value" ? "g" + tags.indexOf(c.value_b64) : warn ? "warn" : "plain";
  return '<span class="chip ' + cls + '">' + (warn ? ICON.warn : "") + cellText(c, tags, show) + "</span>";
}

// renderAgreement: the green badge when no REAL CODE reader disagrees with
// its model on this file (renderBanner covers the other case), plus the
// recorded totals from the ledger.
function renderAgreement(a, l) {
  if (REAL.some((r) => !a.real[r].abstain && !a.real[r].agree)) return "";
  const agree = REAL.filter((r) => a.real[r].agree && !a.real[r].abstain);
  const abstain = REAL.filter((r) => a.real[r].abstain);
  const n = (x) => Number(x).toLocaleString("en-US");
  let h = '<p class="agree">' + ICON.ok + "<span><strong>real code and model agree</strong> on this file for " + agree.length + " of " + REAL.length + " real-code readers";
  if (agree.length) h += " (" + agree.map((r) => esc(LABEL[r])).join(", ") + ")";
  if (abstain.length) h += "; the model abstains for " + abstain.map((r) => esc(LABEL[r])).join(", ") + " (it says unknown, never a guess)";
  return h + ". " + n(l.mismatches) + " model mismatches on " + n(l.realCases) + " committed records.</span></p>";
}

// renderBanner: a red banner when real code and model disagree (not when the model abstains).
function renderBanner(a) {
  const bad = REAL.filter((r) => !a.real[r].abstain && !a.real[r].agree);
  if (!bad.length) return "";
  const items = bad.map((r) => "<li>" + esc(LABEL[r]) + ": " + a.real[r].differ.map((k) => "<code>" + esc(k) + "</code>").join(", ") + "</li>").join("");
  return '<div class="banner" role="alert">' + ICON.bad + "<div><strong>model and real code disagree: this is a bug in Rashomon</strong><ul>" + items + "</ul></div></div>";
}

// keyText: a key name as the page prints it. A name the report marks
// key_in_value may be bytes of a secret (a continuation line of a multi-line
// value that docker run reads as a key): it is masked like a value.
function keyText(k, show) {
  if (!k.key_in_value || show) return k.key;
  return "key, " + (k.key_b64 !== undefined ? unb64(k.key_b64).length : k.key_len) + " bytes";
}

// who: the reader's name inside each cell, shown only on a phone, where each key becomes a card with the readers as rows.
const who = (r) => '<span class="who">' + esc(LABEL[r]) + "</span>";

function renderTable(a, show, ledger) {
  const cells = modelCells(a.report);
  let h = '<table><caption>How each reader reads each key</caption><thead><tr><th scope="col">key</th>';
  for (const r of READERS) {
    const tag = REAL.includes(r)
      ? '<span class="tag real">real code</span>'
      : '<span class="tag model">model</span><span class="note">' + esc(ledger.modelNote(r)) + "</span>";
    h += '<th scope="col">' + esc(LABEL[r]) + tag + "</th>";
  }
  h += "</tr></thead><tbody>";
  for (const k of a.report.keys) {
    const row = READERS.map((r) => (REAL.includes(r) ? realCell(a.real[r].real, k.key_b64) : cells[k.key_b64][r]));
    const tags = [""];
    for (const c of row) if (c.status === "value" && !tags.includes(c.value_b64)) tags.push(c.value_b64);
    const differ = k.verdict === "differs" || row.some((c, i) => REAL.includes(READERS[i]) && !same(c, cells[k.key_b64][READERS[i]]));
    h += '<tr><th scope="row"><code>' + esc(keyText(k, show)) + "</code>" + (differ ? ' <span class="differs">readers differ</span>' : "") + "</th>";
    row.forEach((c, i) => {
      const r = READERS[i];
      let t = who(r) + chip(c, tags, show);
      if (REAL.includes(r) && !a.real[r].abstain && !same(c, cells[k.key_b64][r])) {
        t += '<div class="bug">model: ' + chip(cells[k.key_b64][r], tags, show) + "</div>";
      } else if (REAL.includes(r)) {
        t += '<div class="note">' + (a.real[r].abstain ? "model abstains" : "model agrees") + "</div>";
      }
      h += "<td>" + t + "</td>";
    });
    h += "</tr>";
  }
  h += '</tbody><tfoot><tr><th scope="row">whole file</th>';
  for (const r of READERS) {
    let st;
    if (REAL.includes(r)) {
      const d = a.real[r].real;
      st = !d.ok ? "refused" : d.x ? "exec" : "read";
    } else {
      st = a.report.file.readings.find((g) => g.readers.includes(r)).status;
    }
    h += "<td>" + who(r) + chip({ status: st }, [], false) + "</td>";
  }
  // The table stays a plain grid (no colspan), so the empty case is a note under it.
  return h + "</tr></tfoot></table>" + (a.report.keys.length ? "" : '<p class="note empty">no reader sets any key</p>');
}

// commands: how to reproduce one reader's reading on your machine. They read
// ./case.env; a built-in example is rebuilt from base64 first. Typed values
// never go on a command line: the user downloads case.env instead. Images are
// pinned by digest (oracle/images.lock); containers run unprivileged, offline.
const BASH_IMAGE = "bash:5.2.21@sha256:a422913be6a4b0ea5403d2af72eb73779b6d9ed84d0dcf85d6b4309e891a379e";
const RUN = "docker run --rm --user 65534 --security-opt no-new-privileges --cap-drop ALL --network none";
const COMMANDS = {
  "python-dotenv": `python3 -c 'import json, dotenv; print(json.dumps(dotenv.dotenv_values("case.env")))'   # pip install python-dotenv==1.2.4`,
  "npm-dotenv": `node -e 'console.log(require("dotenv").parse(require("fs").readFileSync("case.env")))'   # npm install dotenv@18.0.10`,
  "node-env-file": `env -i "$(command -v node)" --env-file=case.env -p 'JSON.stringify(process.env)'   # Node 24.19.0`,
  compose: `printf 'services:\\n  s:\\n    image: ${BASH_IMAGE}\\n    env_file: ./case.env\\n' | docker compose --project-directory . -f - config   # Compose 2.40.3`,
  "docker-run": `${RUN} --env-file case.env ${BASH_IMAGE} env   # Docker 29.1.3`,
  bash: `${RUN} --read-only -v "$PWD/case.env:/case.env:ro" ${BASH_IMAGE} bash --norc --noprofile -c 'set -a; . /case.env; env'`,
  systemd: `systemd-run --user --pipe --wait -p EnvironmentFile="$PWD/case.env" /usr/bin/env   # systemd 255`,
};

function renderReproduce(example) {
  let h = example
    ? "<p>In an empty directory, rebuild the example exactly (base64 keeps every byte), then run any line:</p><pre><code>" + esc("printf %s '" + example.b64 + "' | base64 -d > case.env") + "</code></pre>"
    : "<p>Download your input as <code>case.env</code> (button above), then run any line in that directory. Your values never appear on a command line.</p>";
  h += '<table class="cmds"><tbody>';
  for (const r of READERS) h += '<tr><th scope="row">' + esc(LABEL[r]) + "</th><td><code>" + esc(COMMANDS[r]) + "</code></td></tr>";
  return h + "</tbody></table>";
}

function renderProve(p, show) {
  if (p.status === "sat") {
    const line = show ? '<code class="val">"' + esc(p.line) + '"</code>' : "(hidden, " + unb64(p.line_b64).length + "-byte line: turn on show values)";
    return "<p><strong>SAT</strong>: every selected reader reads this line as that value: " + line + "</p><p class=note>" +
      (p.shortest ? "shortest within the fragment, over all 256 bytes" : "found over a restricted alphabet, maybe not the shortest within the fragment") + "; " + p.states + " states searched; read back by every model.</p>";
  }
  if (p.status === "impossible") {
    let h = "<p><strong>IMPOSSIBLE</strong>: no single line works for all these readers. Minimal conflicting reader sets:</p><ul>";
    for (const s of p.minimal) h += "<li>" + s.map((r) => esc(LABEL[r])).join(", ") + "</li>";
    h += "</ul>";
    if (p.undecided_sets) h += "<p>Undecided sets (the list above is exact only up to these): " + p.undecided_sets.map((s) => "{" + s.map(esc).join(" ") + "}").join(" ") + "</p>";
    return h + "<p class=note>One certificate per minimal set, each re-verified by certcheck in this page. <strong>The certificate reveals the value: keep it private.</strong> (It holds spellings of the value; <code>rashomon verify-cert FILE --key K --cert PATH</code> checks it again.)</p>";
  }
  return "<p><strong>UNDECIDED</strong>: " + esc(p.reason) + "</p>";
}

// The first column of a cause, as explain.Cause.what in the CLI.
const WHAT = { begin: "starts", commit: "ends", drop: "skips line", exec: "runs a command", reject: "refuses file", unknown: "abstains", "env-refuse": "may refuse file", stop: "stops reading" };

// sourceLink: a rule's source is a permalink, sometimes followed by a note in brackets.
function sourceLink(s) {
  const m = /^(https:\/\/\S+)(.*)$/.exec(s);
  return m ? '<a href="' + esc(m[1]) + '" target="_blank" rel="noopener noreferrer">' + esc(m[1]) + "</a>" + esc(m[2]) : esc(s);
}

// renderExplain: the document of `rashomon explain --json --show-values`
// (wasm explain), masked unless show. A rule's text and link come once per reader.
function renderExplain(d, show, masked) {
  const name = masked && !show ? "the selected key" : d.key;
  const tags = [""];
  for (const r of d.readings) if (r.status === "value" && !tags.includes(r.value_b64)) tags.push(r.value_b64);
  let h = "<table><caption>Why each reader reads <code>" + esc(name) + "</code> as it does</caption><tbody>";
  for (const r of d.readings) {
    const tag = REAL.includes(r.reader) ? '<span class="tag real">real code (rules: our model)</span>' : '<span class="tag model">model</span>';
    h += '<tr><th scope="row">' + esc(LABEL[r.reader] || r.reader) + tag + "</th><td>" + chip(r, tags, show) + '<ul class="causes">';
    if (!r.causes.length) h += "<li>no line of the file assigns <code>" + esc(name) + "</code></li>";
    const told = {};
    for (const c of r.causes) {
      let what = WHAT[c.event] || c.event;
      if (c.event === "bytes") what = c.to - c.from === 1 ? "byte " + c.from : "bytes " + c.from + "-" + (c.to - 1);
      h += '<li><span class="what">' + what + "</span>";
      if (c.event === "bytes" && show) h += ' <code class="val">"' + esc(c.bytes) + '"</code>';
      h += " <code>" + esc(c.rule) + "</code> (line " + c.line + ")";
      if (!told[c.rule]) h += '<div class="note">' + (c.text ? esc(c.text) + " " + sourceLink(c.source) : "(no documentation is registered for this rule)") + "</div>";
      told[c.rule] = true;
      h += "</li>";
    }
    if (r.more_skipped) h += "<li>and " + r.more_skipped + " more skipped lines</li>";
    h += "</ul></td></tr>";
  }
  return h + "</tbody></table><p><strong><code>" + esc(name) + "</code>: " + esc(d.verdict) + "</strong></p>";
}

function renderFix(f, show, base) {
  let h = f.files.length > 1 ? "<p>" + f.files.length + " files" + (f.minimal ? ", the minimum." : ", maybe not the minimum: some searches were undecided.") + "</p>" : "";
  if (f.why && f.why.length) h += "<p>Why not fewer files: every layout with fewer puts one of these in one file:</p><ul>" + f.why.map((w) => "<li>" + esc(w) + "</li>").join("") + "</ul>";
  f.files.forEach((file, i) => {
    const name = base + file.suffix;
    h += "<section class=file><h4><code>" + esc(name) + "</code> for " + file.readers.map((r) => esc(LABEL[r])).join(", ") + "</h4>";
    h += '<button type="button" data-download="' + i + '">download ' + esc(name) + "</button>";
    h += "<ul>" + file.keys.map((k) => "<li><code>" + esc(keyText(k, show)) + "</code> " + esc(k.status) + (k.reason ? ": " + esc(k.reason) : "") +
      (k.conflicts ? " (conflicts: " + k.conflicts.map((s) => "{" + s.map(esc).join(" ") + "}").join(" ") + ")" : "") + "</li>").join("") + "</ul>";
    h += file.problems.length ? "<p class=bug>model read-back FAILED: " + file.problems.map(esc).join("; ") + "</p>" : "<p class=note>model read-back: every reader reads every key as intended.</p>";
    h += show ? "<pre><code>" + file.lines.map((l) => esc(l)).join("\n") + "</code></pre>" : "<p class=note>File contents hidden (" + unb64(file.b64).length + " bytes): turn on show values, or download.</p>";
    h += "</section>";
  });
  return h;
}

// ledgerNotes turns the build-time ledger numbers into the MODEL column notes.
// renderEvidence: what the models and the prover were checked against, from
// the ledger (README first screen); empty when the build carries no such numbers.
function renderEvidence(l) {
  if (l.familyA === undefined) return "";
  const n = (x) => Number(x).toLocaleString("en-US");
  return "<li>All <strong>" + n(l.familyA) + "</strong> values of up to five hostile characters, each read by all seven real programs: the models disagree with <strong>" + n(l.allMismatches) + "</strong> readings.</li>" +
    "<li>On a sample, <strong>" + n(l.proverRead) + "</strong> lines the prover found were read back by the real programs: <strong>" + n(l.proverDiffer) + "</strong> differ.</li>" +
    "<li>An <em>impossible</em> answer, which holds under our models of the readers, comes with a certificate that a checker independent of the search re-verifies.</li>";
}

// A column shows its reader's own mismatches (l.mismatched, web/assemble.cjs), else the total for all readers.
function ledgerNotes(l) {
  const n = (x) => Number(x).toLocaleString("en-US");
  return {
    modelNote: (r) => {
      if ((l.matched || {})[r] !== undefined) return "matched " + n(l.matched[r]) + " real readings";
      const own = (l.mismatched || {})[r], unknown = (l.unknown || {})[r];
      return (own !== undefined ? n(own) + " mismatches" : n(l.mismatches) + " mismatches (all readers)") + " on " + n(l.realCases) + " committed records" +
        (unknown !== undefined ? ", " + n(unknown) + " unknown" : "");
    },
  };
}

if (typeof module !== "undefined") {
  module.exports = { READERS, REAL, analyze, npmReal, renderEvidence, renderTable, renderBanner, renderAgreement, renderExplain, renderProve, renderFix, renderReproduce, ledgerNotes, b64, unb64, utf8 };
}

// ---- browser wiring below: runs only in the page ----
if (typeof document !== "undefined") boot().catch((e) => (document.getElementById("status").textContent = "not started: " + e.message));

async function boot() {
  const $ = (id) => document.getElementById(id);
  // Tool tabs: one panel shown; arrow keys move between tabs (they work while the module loads).
  const tabs = [...document.querySelectorAll('[role="tab"]')];
  const pickTab = (tab) => tabs.forEach((t) => {
    t.setAttribute("aria-selected", String(t === tab));
    t.tabIndex = t === tab ? 0 : -1;
    $(t.getAttribute("aria-controls")).hidden = t !== tab;
  });
  tabs.forEach((tab, i) => {
    tab.addEventListener("click", () => pickTab(tab));
    tab.addEventListener("keydown", (ev) => {
      const step = { ArrowRight: 1, ArrowLeft: -1 }[ev.key];
      if (!step) return;
      const next = tabs[(i + step + tabs.length) % tabs.length];
      pickTab(next);
      next.focus();
    });
  });
  if (typeof DecompressionStream !== "function") throw new Error("this browser has no DecompressionStream to unpack the module");
  const gz = unb64(DATA.wasm);
  const wasm = await new Response(new Blob([gz]).stream().pipeThrough(new DecompressionStream("gzip"))).arrayBuffer();
  const go = new Go();
  const { instance } = await WebAssembly.instantiate(wasm, go.importObject);
  go.run(instance); // resolves only when Go exits; main blocks so the API stays live
  const api = globalThis.rashomon;
  const ledger = ledgerNotes(DATA.ledger);
  const st = { bytes: null, name: "", example: null, a: null, explain: null, prove: null, fix: null };
  const show = () => !!st.example || $("show").checked;

  const sel = $("example");
  DATA.examples.forEach((e, i) => sel.add(new Option(e.name + " (" + e.why + ")", String(i))));
  sel.add(new Option("your own input", "typed"));
  for (const id of ["prove-as", "fix-as"]) READERS.forEach((r) => $(id).add(new Option(LABEL[r], r)));
  for (const id of ["prove-for", "fix-for"]) {
    $(id).insertAdjacentHTML("beforeend", READERS.map((r) => '<label><input type="checkbox" value="' + r + '" checked> ' + esc(LABEL[r]) + "</label>").join(" ")); // keeps the legend
  }

  // render shows an error in place of the table rather than leaving the last
  // file's readings on screen.
  function render() {
    try {
      renderAll();
    } catch (e) {
      $("table").textContent = "error while showing this file: " + e.message;
      $("banner").innerHTML = "";
      $("agree").innerHTML = "";
    }
  }

  function renderAll() {
    $("show-wrap").hidden = !!st.example;
    $("banner").innerHTML = renderBanner(st.a);
    $("agree").innerHTML = renderAgreement(st.a, DATA.ledger);
    $("evidence").innerHTML = renderEvidence(DATA.ledger);
    $("table").innerHTML = renderTable(st.a, show(), ledger);
    $("reproduce").innerHTML = renderReproduce(st.example);
    $("download-case").hidden = !!st.example;
    $("explain-out").innerHTML = st.explain ? renderExplain(st.explain, show(), st.a.report.keys.some((k) => k.key_in_value && k.key_b64 === $("explain-key").value)) : "";
    $("prove-out").innerHTML = st.prove ? renderProve(st.prove, show()) : "";
    $("prove-cert").hidden = !(st.prove && st.prove.status === "impossible");
    $("fix-out").innerHTML = st.fix ? renderFix(st.fix, show(), st.name) : "";
  }

  function load(bytes, name, example) {
    Object.assign(st, { bytes, name, example, prove: null, fix: null });
    try {
      st.a = analyze(api, bytes, name);
      // Both key menus list the file's keys; explain starts on the key with the most different readings.
      const most = st.a.report.keys.reduce((best, k) => (!best || k.readings.length > best.readings.length ? k : best), null);
      const opts = st.a.report.keys.map((k) => '<option value="' + esc(k.key_b64) + '">' + esc(keyText(k, !!st.example)) + "</option>").join("");
      for (const id of ["prove-key", "explain-key"]) {
        const keySel = $(id);
        const prev = keySel.value;
        keySel.innerHTML = opts;
        if ([...keySel.options].some((o) => o.value === prev)) keySel.value = prev;
        else if (id === "explain-key" && most) keySel.value = most.key_b64;
      }
      runExplain();
    } catch (e) {
      $("table").textContent = "error: " + e.message;
      return;
    }
    render();
  }

  function runExplain() {
    const k = $("explain-key").value;
    st.explain = k ? call(api.explain, st.bytes, JSON.stringify({ key_b64: k, path: st.name })) : null;
  }

  function pickExample() {
    if (sel.value === "typed") return load(utf8($("src").value), "case.env", null);
    const e = DATA.examples[Number(sel.value)];
    // The text area shows the example; st.bytes keeps its exact bytes (a text area turns CRLF into LF).
    $("src").value = new TextDecoder("utf-8", { ignoreBOM: true }).decode(unb64(e.b64));
    load(unb64(e.b64), "case.env", e);
  }

  let timer = 0;
  $("src").addEventListener("input", () => {
    sel.value = "typed";
    clearTimeout(timer);
    timer = setTimeout(() => load(utf8($("src").value), "case.env", null), 150);
  });
  sel.addEventListener("change", pickExample);
  // Read: what typing does, without waiting for the pause.
  $("read").addEventListener("click", () => {
    clearTimeout(timer);
    if (sel.value === "typed") load(utf8($("src").value), "case.env", null);
    else pickExample();
  });
  $("show").addEventListener("change", render);
  $("explain-key").addEventListener("change", () => {
    runExplain();
    render();
  });

  const download = (name, bytes) => {
    const a = document.createElement("a");
    a.href = URL.createObjectURL(new Blob([bytes], { type: "application/octet-stream" }));
    a.download = name;
    a.click();
    setTimeout(() => URL.revokeObjectURL(a.href), 1000);
  };
  $("download-case").addEventListener("click", () => download("case.env", st.bytes));
  const checked = (id) => [...$(id).querySelectorAll("input:checked")].map((i) => i.value);
  const busy = (out, fn) => {
    $(out).textContent = "working...";
    setTimeout(() => {
      try {
        fn();
      } catch (e) {
        $(out).textContent = "error: " + e.message;
        return;
      }
      render();
    }, 0);
  };
  $("prove-run").addEventListener("click", () =>
    busy("prove-out", () => {
      st.prove = call(api.prove, st.bytes, JSON.stringify({ key_b64: $("prove-key").value, as: $("prove-as").value, readers: checked("prove-for"), max_states: Number($("prove-limit").value) }));
    }),
  );
  $("prove-cert").addEventListener("click", () => download("rashomon.cert.json", utf8(st.prove.certificate)));
  for (const [id, fn] of [["fix-run", api.fix], ["split-run", api.split]]) {
    $(id).addEventListener("click", () => busy("fix-out", () => (st.fix = call(fn, st.bytes, JSON.stringify({ as: $("fix-as").value, readers: checked("fix-for") })))));
  }
  $("fix-out").addEventListener("click", (ev) => {
    const i = ev.target.getAttribute("data-download");
    if (i !== null) download(st.name + st.fix.files[i].suffix, unb64(st.fix.files[i].b64));
  });

  sel.value = "0";
  pickExample();
  // performance.now() counts from navigation start, so the download is in it.
  $("status").textContent = "ready " + (performance.now() / 1000).toFixed(1) + " s after you opened it";
}
