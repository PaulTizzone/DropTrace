/* Answers the Configurator's page with DropTrace itself built for WebAssembly
   (droptrace.wasm, from cmd/droptrace/configurator_js.go): the website's, and
   a copy saved by `droptrace configurator --out`. Served as backend.js. */
"use strict";
(function () {
  document.getElementById("conf-loading").textContent = "Loading the Configurator (about 2.6 MB, once)…";
  window.dtConfReady = () => window.dtConfStart({
    version: dtConf.version,
    call: async (op, body) => JSON.parse(dtConf.call(op, JSON.stringify(body))),
    where: "Everything happens in this browser: nothing you open or type here leaves it.",
    note: () => "These files are for DropTrace " + dtConf.version + ". For another version, run droptrace configurator on a computer that has it: each version brings its own.",
  }).catch(e => window.dtConfFailed(e.message));
  const s = document.createElement("script");
  s.src = "wasm_exec.js"; // Go's own loader
  s.onerror = () => window.dtConfFailed("wasm_exec.js is missing.");
  s.onload = () => {
    const go = new Go();
    WebAssembly.instantiateStreaming(fetch("droptrace.wasm"), go.importObject)
      .then(r => go.run(r.instance))
      .catch(e => window.dtConfFailed(e.message));
  };
  document.body.append(s);
})();
