// Starts the built Viewer's WebAssembly in Node, on its own in-memory file
// system, and checks what it answers for an export (CI runs it after
// website/build.sh). Usage: node viewer-test.js DIR EXPORT.zip [BIG.zip]
// (BIG.zip: one with too many days, which must be refused).
"use strict";
const fs = require("fs");
const path = require("path");
const assert = require("assert");
const dir = path.resolve(process.argv[2]);
const wasm = fs.readFileSync(path.join(dir, "droptrace.wasm"));
const file = f => new Uint8Array(fs.readFileSync(f));
require(path.join(dir, "memfs.js"));
require(path.join(dir, "wasm_exec.js"));

const answers = new Map();
let opened, seq = 0, days = 0;
globalThis.postMessage = m => {
  if (m.event === "opened") opened(m);
  else if (m.event === "progress") days++;
  else if (m.event === "answer") { answers.get(m.id)(m); answers.delete(m.id); }
};
const open = f => new Promise(done => { opened = done; dtView.open(dtPutFile(path.basename(f), file(f))); });
const ask = p => new Promise(done => { answers.set(++seq, done); dtView.request(seq, "GET", p, ""); });
const text = m => new TextDecoder().decode(m.body);
const start = m => String.fromCharCode(...m.body.subarray(0, 4));

globalThis.dtViewReady = async () => {
  try {
    if (process.argv[4]) {
      const r = await open(process.argv[4]);
      assert(/this Viewer opens up to 31/.test(r.error || ""), "a file with too many days was opened: " + JSON.stringify(r));
    }
    globalThis.dtPutFile("junk.zip", new Uint8Array([1, 2, 3]));
    assert((await new Promise(done => { opened = done; dtView.open("/open/junk.zip"); })).error, "junk was opened");

    let t = Date.now();
    const took = what => { console.log("  " + what + ": " + ((Date.now() - t) / 1000).toFixed(1) + " s"); t = Date.now(); };
    const r = await open(process.argv[3]);
    assert(!r.error, r.error);
    took("opened");
    const st = JSON.parse(text(await ask("/api/status")));
    assert.strictEqual(st.service, "viewer");
    assert(st.viewer.checked > 0 && !st.viewer.problems, "the files weren't checked: " + JSON.stringify(st.viewer));
    assert(st.viewer.can_open);
    took("status");
    const rep = JSON.parse(text(await ask("/api/report?range=24h")));
    assert(rep.totals, "no report");
    assert(rep.totals.dropouts === (+process.env.DROPOUTS || rep.totals.dropouts), "dropouts: " + rep.totals.dropouts);
    assert(st.tz === "AEDT" || !process.env.DROPOUTS, "time zone: " + st.tz);
    assert(days > 0, "no progress");
    took("24 h report");
    const pdf = await ask("/export/report.pdf?range=24h");
    assert(pdf.status === 200 && start(pdf) === "%PDF" && /^droptrace-report-.*\.pdf$/.test(pdf.name), "no PDF: " + pdf.name);
    took("PDF");
    for (const f of ["logs.zip", "viewer.zip"]) {
      const z = await ask("/export/" + f + "?range=24h");
      assert(z.status === 200 && start(z).startsWith("PK"), "no " + f);
      took(f);
    }
    assert.strictEqual((await ask("/app/settings")).status, 404, "the Viewer answered for the settings");
    console.log("Viewer OK (DropTrace " + dtView.version + ")");
    process.exit(0);
  } catch (e) { console.error(e.message); process.exit(1); }
};
const go = new Go();
go.exit = code => { console.error("the Viewer stopped (exit code " + code + ")"); process.exit(code || 1); };
WebAssembly.instantiate(wasm, go.importObject).then(r => go.run(r.instance));
setTimeout(() => { console.error("the Viewer didn't finish"); process.exit(1); }, 600000).unref();
