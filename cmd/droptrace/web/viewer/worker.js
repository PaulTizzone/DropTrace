/* The Viewer in the browser: DropTrace itself, built for WebAssembly
   (droptrace.wasm, from cmd/droptrace/viewer_js.go), in a worker of its own
   so the page stays usable while it works. Messages in: {op: "open", file} and
   {op: "req", id, method, path, body}. Out: ready, opened, answer, progress
   and dead. */
"use strict";
importScripts("memfs.js", "wasm_exec.js");
const dead = why => postMessage({ event: "dead", error: String(why) });

self.dtViewReady = () => {
  // Everything it needs is loaded: from here on nothing in this worker can
  // reach the network, whatever is in the file opened.
  for (const n of ["fetch", "XMLHttpRequest", "WebSocket", "WebTransport", "EventSource", "Worker", "importScripts"]) {
    Object.defineProperty(self, n, { value: undefined, writable: false, configurable: false });
  }
  postMessage({ event: "ready", version: dtView.version });
};
self.onmessage = async e => {
  const m = e.data;
  if (m.op === "req") { dtView.request(m.id, m.method, m.path, m.body || ""); return; }
  if (m.op !== "open") return;
  try {
    // Only the name's last part, and nothing that means something in a path.
    const name = m.file.name.split(/[\\/]/).pop().replace(/[\u0000-\u001f]/g, "_");
    dtView.open(dtPutFile(name === "" || name === "." || name === ".." ? "file.zip" : name, new Uint8Array(await m.file.arrayBuffer())));
  } catch (err) { postMessage({ event: "opened", error: "it couldn't be read (" + err.message + ")" }); }
};

const go = new Go();
go.env = { GOGC: "400" }; // clears memory less often: about a tenth faster
go.exit = code => dead("the Viewer stopped (exit code " + code + ")");
WebAssembly.instantiateStreaming(fetch("droptrace.wasm"), go.importObject).then(r => go.run(r.instance)).catch(e => dead(e.message));
