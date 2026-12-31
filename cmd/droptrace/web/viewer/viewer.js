/* The Viewer in the browser. This page picks a file and hands it to
   DropTrace in a worker (worker.js); then it becomes the dashboard, the same
   page as everywhere else (dashboard.html and static/), whose requests the
   worker answers instead of a server (bridge.js, window.DT_VIEWER). */
"use strict";
(function () {
  const MAX_FILE = 100 << 20;
  const $ = id => document.getElementById(id);
  try { const t = localStorage.getItem("nt-theme"); if (t === "light" || t === "dark") document.documentElement.dataset.theme = t; } catch (e) { /* private window */ }

  const worker = new Worker("worker.js");
  let opening = false, ready = false, waiting = null;

  function say(text, bad) {
    const m = $("v-msg");
    m.hidden = !text;
    m.className = "v-msg" + (bad ? " bad" : "");
    m.textContent = text || "";
  }
  function busy(on) {
    opening = on;
    $("v-drop").classList.toggle("busy", on);
    $("v-file").disabled = on;
  }
  function pick(file) {
    if (!file || opening) return;
    if (file.size > MAX_FILE) {
      say(file.name + " is " + Math.ceil(file.size / (1 << 20)) + " MB. The Viewer in the browser opens files up to 100 MB: use the DropTrace Viewer for Windows or Linux (below), or export a shorter period.", true);
      return;
    }
    busy(true);
    say(ready ? "Opening " + file.name + "…" : "Loading the Viewer, then opening " + file.name + "…");
    if (ready) worker.postMessage({ op: "open", file }); else waiting = file;
  }
  $("v-file").addEventListener("change", e => { pick(e.target.files[0]); e.target.value = ""; });
  const drop = $("v-drop");
  addEventListener("dragover", e => { e.preventDefault(); if (drop.isConnected) drop.classList.add("over"); });
  addEventListener("dragleave", () => drop.classList.remove("over"));
  addEventListener("drop", e => { e.preventDefault(); drop.classList.remove("over"); if (drop.isConnected) pick(e.dataTransfer.files[0]); });

  /* ---------- the dashboard's requests ---------- */

  // One at a time: the worker does one thing at a time anyway, and the page
  // can then say what it's doing.
  let seq = 0, now = null; // now: the request being answered
  const queue = [], same = new Map();
  let status = null;       // the logs don't change, so neither does this
  function send(method, path, body) {
    const key = method + " " + path + " " + body;
    if (same.has(key)) return same.get(key); // already asked: the same answer does for both
    const p = new Promise(done => queue.push({ id: ++seq, method, path, body, done }));
    same.set(key, p);
    p.finally(() => same.delete(key));
    next();
    return p;
  }
  function next() {
    if (now || !queue.length) return;
    now = queue.shift();
    now.at = Date.now();
    worker.postMessage({ op: "req", id: now.id, method: now.method, path: now.path, body: now.body });
    setTimeout(working, 700);
  }
  function answered(m) {
    if (!now || m.id !== now.id) return;
    const r = now;
    now = null;
    r.done(m);
    next();
    working();
  }

  // The bar that says it's working, once something takes a moment.
  let step = null;
  function working() {
    let bar = $("v-working");
    if (!now || Date.now() - now.at < 600) {
      if (!now && bar) { bar.remove(); step = null; }
      return;
    }
    if (!bar) {
      bar = document.createElement("div");
      bar.id = "v-working";
      bar.setAttribute("role", "status");
      bar.append(document.createElement("span"), document.createElement("progress"));
      document.body.append(bar);
    }
    const what = now.path.startsWith("/export/") ? "Making the file" : now.path === "/api/status" ? "Reading the logs" : "Working it out";
    const line = step && step.of > 1 ? what + ": day " + step.n + " of " + step.of : what + "…";
    bar.firstChild.textContent = line + (step && step.of > 7 ? ". More than 7 days takes several minutes the first time." : "") + (queue.length ? " (" + queue.length + " more waiting)" : "");
    const p = bar.lastChild;
    if (step && step.of > 1) { p.max = step.of; p.value = step.n - 1; } else p.removeAttribute("value");
  }

  function download(name, type, bytes) {
    const a = document.createElement("a");
    a.href = URL.createObjectURL(new Blob([bytes], { type }));
    a.download = name;
    document.body.append(a);
    a.click();
    a.remove();
    setTimeout(() => URL.revokeObjectURL(a.href), 60000);
  }
  const text = b => new TextDecoder().decode(b);

  window.DT_VIEWER = {
    async request(method, path, body) {
      if (path === "/api/status" && status) return status;
      if (path === "/viewer/open") { // back to the first page, with nothing left in memory
        location.replace(location.pathname);
        return new Promise(() => {});
      }
      const m = await send(method, path, body);
      const r = { status: m.status, body: text(m.body) };
      if (path === "/api/status" && m.status === 200) status = r;
      return r;
    },
    async save(path) {
      const m = await send("GET", path, "");
      if (m.status !== 200) return { error: text(m.body).trim() || "error " + m.status };
      download(m.name, m.type, m.body);
      return { ok: true, file: m.name };
    },
  };

  /* ---------- becoming the dashboard ---------- */

  async function dashboard() {
    const r = await fetch("dashboard.html");
    if (!r.ok) throw new Error("dashboard.html is missing");
    const doc = new DOMParser().parseFromString(await r.text(), "text/html");
    const scripts = [...doc.querySelectorAll("script[src]")].map(s => s.getAttribute("src").replace(/^\//, ""));
    doc.querySelectorAll("script").forEach(s => s.remove());
    document.body.replaceChildren(...doc.body.childNodes);
    for (const src of scripts) { // in order: each one uses the one before
      await new Promise((ok, no) => {
        const s = document.createElement("script");
        s.src = src;
        s.onload = ok;
        s.onerror = () => no(new Error(src + " is missing"));
        document.body.append(s);
      });
    }
    dispatchEvent(new Event("load")); // some wait for it, and the page's own has been
  }

  worker.onmessage = e => {
    const m = e.data;
    switch (m.event) {
      case "ready":
        ready = true;
        if ($("v-version")) $("v-version").textContent = "DropTrace " + m.version;
        if (waiting) { say("Opening " + waiting.name + "…"); worker.postMessage({ op: "open", file: waiting }); waiting = null; }
        break;
      case "opened":
        if (m.error) { busy(false); say("Can't open it: " + m.error, true); break; }
        // The logs are read before the dashboard is shown: it has nothing to
        // show until then.
        say("Reading the logs. This can take up to a minute…");
        window.DT_VIEWER.request("GET", "/api/status", "").then(r => {
          if (r.status !== 200) throw new Error(r.body.trim() || "error " + r.status);
          return dashboard();
        }).catch(err => dead(err.message));
        break;
      case "progress": step = m; working(); break;
      case "answer": step = null; answered(m); break;
      case "dead": dead(m.error); break;
    }
  };
  worker.onerror = e => dead(e.message || "it couldn't be loaded");
  // It ran out of memory, or couldn't load: say so, and stop waiting for it.
  function dead(why) {
    worker.terminate();
    const msg = "The Viewer stopped: " + why + ". Reload the page to start again. If the file is a big one, use the DropTrace Viewer for Windows or Linux.";
    if ($("v-msg")) { busy(true); say(msg, true); return; }
    if ($("v-working")) $("v-working").remove();
    const queued = now ? [now, ...queue] : queue.slice();
    now = null;
    queue.length = 0;
    for (const r of queued) r.done({ status: 500, body: new TextEncoder().encode(msg) });
    window.DT_VIEWER.request = async () => ({ status: 500, body: msg });
    window.DT_VIEWER.save = async () => ({ error: msg });
    if (window.toast) window.toast(msg, "bad");
  }
})();
