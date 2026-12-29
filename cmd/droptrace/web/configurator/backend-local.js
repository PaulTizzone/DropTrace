/* Answers the Configurator's page from `droptrace configurator`: the program
   itself, on this computer (web/configurator.go). Served as backend.js. */
"use strict";
(function () {
  const GONE = "The Configurator has stopped. Run droptrace configurator again: it opens a new page.";
  const call = async (op, body) => {
    let r;
    try {
      r = await fetch("/conf/" + op, { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(body || {}) });
    } catch (e) { throw new Error(GONE); }
    if (!r.ok) throw new Error(r.status === 403 ? GONE : (await r.text()).trim());
    return r.json();
  };
  // The program stops a while after the page last asked it anything.
  setInterval(() => call("alive").catch(() => {}), 60000);
  (async () => {
    const p = await call("profiles");
    const first = await call("load", { files: {} });
    await window.dtConfStart({
      version: first.version, call, profiles: p.profiles, active: p.active, start: p.start,
      where: "Everything stays on this computer: the page is answered by the DropTrace installed here, and none of its settings are changed.",
    });
  })().catch(e => window.dtConfFailed(e.message));
})();
