// Loads dist/rashomon.html in a headless Chromium-family browser over the
// DevTools protocol and checks: it renders the demo table, the CSP meta tag is
// there and enforced (a fetch is refused), and the page made exactly one
// request (itself); the agreement badge and the explain panel show for demo.env;
// at 390x844 the page does not scroll sideways and every reader's reading
// of the first key is on screen; typed values stay out of the DOM; an IMPOSSIBLE answer offers its
// certificate with the warning, and the download holds it; with the module start held back, the
// pre-rendered evidence and demo rows are already there and equal the live render; without
// DecompressionStream the status pill says why the page did not start, and the first screen stays.
// Optional: run it only where such a browser is installed.
// Usage: node web/headless.cjs <browser binary> <page.html or http URL> <scratch dir> [screenshot.png]
"use strict";
const fs = require("fs");
const path = require("path");
const { spawn } = require("child_process");

const [browser, page, scratch, shot] = process.argv.slice(2);
// A page over the network gets 60 s per load (it is about 2 MB); a local file 10 s.
const waits = page.startsWith("http") ? 600 : 100;
const profile = fs.mkdtempSync(path.join(scratch, "profile-"));
const proc = spawn(browser, ["--headless=new", "--disable-gpu", "--no-first-run", "--no-default-browser-check", "--remote-debugging-port=0", "--user-data-dir=" + profile, "about:blank"], { stdio: "ignore" });
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
const done = (code, msg) => {
  console.log(msg);
  proc.kill();
  process.exit(code);
};
setTimeout(() => done(1, "FAIL timeout"), page.startsWith("http") ? 240000 : 60000); // the page loads twice more below

(async () => {
  let port;
  for (let i = 0; i < 100 && !port; i++) {
    await sleep(200);
    try {
      port = fs.readFileSync(path.join(profile, "DevToolsActivePort"), "utf8").split("\n")[0];
    } catch {}
  }
  const targets = await (await fetch(`http://127.0.0.1:${port}/json/list`)).json();
  const ws = new WebSocket(targets.find((t) => t.type === "page").webSocketDebuggerUrl);
  await new Promise((r) => (ws.onopen = r));
  let id = 0;
  const waiting = {};
  const requests = [];
  ws.onmessage = (m) => {
    const msg = JSON.parse(m.data);
    if (msg.id && waiting[msg.id]) waiting[msg.id](msg);
    if (msg.method === "Network.requestWillBeSent") requests.push(msg.params.request.url.slice(0, 80));
  };
  const send = (method, params = {}) => new Promise((r) => {
    waiting[++id] = r;
    ws.send(JSON.stringify({ id, method, params }));
  });
  const evaluate = async (expr) => (await send("Runtime.evaluate", { expression: expr, awaitPromise: true, returnByValue: true })).result.result.value;
  await send("Network.enable");
  await send("Page.enable");
  await send("Browser.setDownloadBehavior", { behavior: "deny" }); // the certificate download is read from its Blob below
  const t0 = Date.now();
  const url = page.startsWith("http") ? page : "file://" + path.resolve(page);
  await send("Page.navigate", { url });
  let status = "";
  for (let i = 0; i < waits && !/^ready/.test(status); i++) {
    await sleep(100);
    status = (await evaluate("document.getElementById('status') && document.getElementById('status').textContent")) || "";
  }
  const wall = Date.now() - t0;
  const rows = await evaluate("document.querySelectorAll('#table tbody tr').length");
  const csp = await evaluate("(document.querySelector('meta[http-equiv=\"Content-Security-Policy\"]') || {}).content || ''");
  const loaded = requests.slice(); // before the fetch probe below
  const blocked = await evaluate("fetch('https://example.com/').then(() => 'fetch allowed', (e) => 'fetch refused')");
  const banner = await evaluate("document.getElementById('banner').textContent");
  const agree = await evaluate("document.getElementById('agree').textContent");
  const explainText = await evaluate("document.getElementById('explain-out').textContent");
  const explainLinks = await evaluate("document.querySelectorAll('#explain-out a[href^=\"https://\"]').length");
  const explainOK = /PASSWORD: differs/.test(explainText) && explainText.includes("npm-dotenv/hash") && explainLinks >= 7;
  console.log(`agreement: ${agree}\nexplain: ${explainText.length} chars, ${explainLinks} source links, ok ${explainOK}`);
  // A 390x844 phone: no sideways scroll of the page or the table card, and after scrolling down only,
  // all seven readers of the first key are visible inside the screen width.
  await send("Emulation.setDeviceMetricsOverride", { width: 390, height: 844, deviceScaleFactor: 1, mobile: true });
  await sleep(300);
  const phone = await evaluate(`(() => {
    const t = document.getElementById('table');
    scrollTo(0, t.getBoundingClientRect().top + scrollY);
    const names = [...t.querySelectorAll('tbody tr:first-child .who')].filter((e) => {
      const r = e.getBoundingClientRect();
      return e.checkVisibility({ visibilityProperty: true, opacityProperty: true }) && r.width > 0 && r.left >= 0 && r.right <= 390 && r.bottom > 0 && r.top < 844;
    }).map((e) => e.textContent);
    const out = { page: document.scrollingElement.scrollWidth, card: t.scrollWidth - t.clientWidth, scrollX, names: names.join(', ') };
    scrollTo(0, 0);
    return out;
  })()`);
  await send("Emulation.clearDeviceMetricsOverride");
  const phoneOK = phone.page <= 390 && phone.card <= 0 && phone.scrollX === 0 && phone.names === "python-dotenv, npm dotenv, node --env-file, compose, docker run, bash, systemd";
  console.log(`390x844: page ${phone.page} px wide, card overflow ${phone.card} px, readers of the first key on screen: ${phone.names}: ${phoneOK}`);
  // An IMPOSSIBLE answer on demo.env: PASSWORD for npm dotenv and docker run.
  const certOK = await evaluate(`(async () => {
    const $ = (id) => document.getElementById(id);
    for (const box of $('prove-for').querySelectorAll('input')) box.checked = box.value === 'npm-dotenv' || box.value === 'docker-run';
    $('prove-key').value = btoa('PASSWORD');
    let blob = null;
    const orig = URL.createObjectURL;
    URL.createObjectURL = (b) => { blob = b; return orig(b); };
    $('prove-run').click();
    for (let i = 0; i < 100 && !/IMPOSSIBLE/.test($('prove-out').textContent); i++) await new Promise((r) => setTimeout(r, 50));
    const shown = !$('prove-cert').hidden && $('prove-out').textContent.includes('The certificate reveals the value: keep it private.');
    $('prove-cert').click();
    URL.createObjectURL = orig;
    const cert = blob ? JSON.parse(await blob.text()) : null;
    for (const box of $('prove-for').querySelectorAll('input')) box.checked = true;
    return shown && Array.isArray(cert) && cert.length === 1;
  })()`);
  console.log(`IMPOSSIBLE certificate: button and warning shown, download holds one certificate: ${certOK}`);
  // Typed input: no value in the DOM until "show values"; then prove and split run.
  const secret = "zq9x-s3cr3t";
  await evaluate(`(() => { const t = document.getElementById('src'); t.value = 'TOKEN=${secret}\\nB=x # y\\n'; t.dispatchEvent(new Event('input')); })()`);
  await sleep(600);
  await evaluate("(() => { const k = document.getElementById('explain-key'); k.value = btoa('TOKEN'); k.dispatchEvent(new Event('change')); })()");
  const certHidden = await evaluate("document.getElementById('prove-cert').hidden");
  const explainTyped = await evaluate("document.getElementById('explain-out').textContent");
  const leakBefore = await evaluate(`document.body.innerHTML.includes('${secret}')`);
  await evaluate("document.getElementById('prove-run').click()");
  await evaluate("document.getElementById('split-run').click()");
  await sleep(4000);
  const proveText = await evaluate("document.getElementById('prove-out').textContent");
  const splitText = await evaluate("document.getElementById('fix-out').textContent");
  const leakAfterRuns = await evaluate(`document.body.innerHTML.includes('${secret}')`);
  await evaluate("document.getElementById('show').click()");
  const shownAfter = await evaluate(`document.body.innerHTML.includes('${secret}')`);
  console.log(`typed: value in DOM before show values: ${leakBefore}, after prove+split: ${leakAfterRuns}, after show values: ${shownAfter}`);
  console.log(`prove: ${proveText.slice(0, 120)}\nsplit: ${splitText.slice(0, 160)}`);
  console.log(`typed: certificate button hidden after new input: ${certHidden}; explain: ${explainTyped.slice(0, 80)}`);
  // Empty values (A= and B="") must replace the previous file's rows, not stall the table.
  await evaluate(`(() => { const t = document.getElementById('src'); t.value = 'FIRST=1\\n'; t.dispatchEvent(new Event('input')); })()`);
  await sleep(600);
  await evaluate(`(() => { const t = document.getElementById('src'); t.value = 'DEBUG=\\nEMPTY=""\\nPORT=8080\\n'; t.dispatchEvent(new Event('input')); })()`);
  await sleep(600);
  const emptyRows = await evaluate("[...document.querySelectorAll('#table tbody th')].map((t) => t.textContent).join(' ')");
  const emptyOK = /DEBUG/.test(emptyRows) && /EMPTY/.test(emptyRows) && !/FIRST/.test(emptyRows);
  console.log(`empty values: rows ${JSON.stringify(emptyRows)}: ${emptyOK}`);
  const typedOK = emptyOK && certHidden && /reads TOKEN as/.test(explainTyped) && !leakBefore && !leakAfterRuns && shownAfter && /SAT|IMPOSSIBLE|UNDECIDED/.test(proveText) && /download/.test(splitText);
  if (shot) fs.writeFileSync(shot, Buffer.from((await send("Page.captureScreenshot", { captureBeyondViewport: true })).result.data, "base64"));
  // The first screen is in the HTML: with the module start held back 2 s, the evidence list and the
  // five demo rows are there while the pill says loading, and the live render then equals them.
  const firstScreen = `(() => { const $ = (id) => document.getElementById(id);
    return { status: $('status').textContent, evidence: $('evidence').children.length, rows: $('table').querySelectorAll('tbody tr').length,
      html: ['evidence', 'banner', 'agree', 'table'].map((id) => $(id).innerHTML).join('\\n') }; })()`;
  const hold = await send("Page.addScriptToEvaluateOnNewDocument", {
    source: "(() => { const run = WebAssembly.instantiate.bind(WebAssembly); WebAssembly.instantiate = (...a) => new Promise((r) => setTimeout(r, 2000)).then(() => run(...a)); })()",
  });
  await send("Page.navigate", { url });
  for (let i = 0; i < waits && (await evaluate("document.readyState")) !== "complete"; i++) await sleep(50);
  const held = await evaluate(firstScreen);
  let heldLive = held;
  for (let i = 0; i < waits && !/^ready/.test(heldLive.status); i++) {
    await sleep(100);
    heldLive = await evaluate(firstScreen);
  }
  await send("Page.removeScriptToEvaluateOnNewDocument", { identifier: hold.result.identifier });
  const heldOK = /^loading/.test(held.status) && held.evidence === 3 && held.rows === 5 && /^ready/.test(heldLive.status) && heldLive.html === held.html;
  console.log(`module held 2 s: ${held.evidence} evidence items and ${held.rows} rows while "${held.status}"; live render equals the pre-render: ${heldLive.html === held.html}: ${heldOK}`);
  // A browser without DecompressionStream: the status pill says why, instead of staying on "loading",
  // and the pre-rendered first screen stays.
  await send("Page.addScriptToEvaluateOnNewDocument", { source: "delete globalThis.DecompressionStream" });
  await send("Page.navigate", { url });
  let noInflate = "";
  for (let i = 0; i < waits && !/^not started/.test(noInflate); i++) {
    await sleep(100);
    noInflate = (await evaluate("document.getElementById('status') && document.getElementById('status').textContent")) || "";
  }
  const blockedScreen = await evaluate(firstScreen);
  const noInflateOK = noInflate === "not started: this browser has no DecompressionStream to unpack the module" && blockedScreen.html === held.html && blockedScreen.rows === 5;
  console.log(`without DecompressionStream: ${noInflate}; first screen still shown: ${blockedScreen.html === held.html}: ${noInflateOK}`);
  console.log(`status: ${status} (${wall} ms wall from navigate); table rows: ${rows}; banner: ${JSON.stringify(banner)}`);
  console.log(`csp: ${csp}`);
  console.log(`${blocked}; requests while loading: ${loaded.length} ${JSON.stringify(loaded)}`);
  const ok = /^ready/.test(status) && rows === 5 && csp.includes("connect-src 'none'") && blocked === "fetch refused" && loaded.length === 1 && banner === "" && /real code and model agree/.test(agree) && explainOK && phoneOK && certOK && typedOK && heldOK && noInflateOK;
  done(ok ? 0 : 1, ok ? "PASS" : "FAIL");
})().catch((e) => done(1, "FAIL " + e.message));
