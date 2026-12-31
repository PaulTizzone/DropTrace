/* DropTrace: how the page talks to the desktop app.
   In the app's window every request goes to the program through a message
   and is answered inside the same process: there's no web server and nothing
   on the network. Windows' window is WebView2 (window.chrome.webview); the
   Linux window is WebKitGTK (window.webkit.messageHandlers.dt, with replies
   arriving through window.__dtReceive). In the Viewer on the website, a worker
   in the page answers (window.DT_VIEWER, viewer/viewer.js). Opened any other
   way (the server's web page, or the preview used for testing), it uses
   ordinary fetch(). */
"use strict";

const NT = (() => {
  const wv = window.chrome && window.chrome.webview;
  const gtk = !wv && window.webkit && window.webkit.messageHandlers && window.webkit.messageHandlers.dt;
  const app = wv || gtk || null;
  const viewer = !app && window.DT_VIEWER || null;
  let seq = 0;
  const pending = new Map();
  function receive(data) {
    let m;
    try { m = typeof data === "string" ? JSON.parse(data) : data; } catch (err) { return; }
    if (m && m.id && pending.has(m.id)) {
      const done = pending.get(m.id);
      pending.delete(m.id);
      done(m);
    } else if (m && m.event) {
      document.dispatchEvent(new CustomEvent("nt-" + m.event, { detail: m.data }));
    }
  }
  if (wv) wv.addEventListener("message", e => receive(e.data));
  if (gtk) window.__dtReceive = receive;
  // The web page signs out after a time with nobody using it (#111): its own
  // refreshes while nobody has touched it for 10 seconds say so, and don't
  // count as using it (a longer wait would push the sign-out well past
  // WEB_SESSION_IDLE). Signed out, it goes back to the sign-in page.
  let touched = Date.now();
  // Why a refused request means signed out: idle, unless a save that
  // restarts the service (which ends every session) said otherwise.
  let signedOutWhy = "expired";
  if (!app) for (const ev of ["pointerdown", "keydown", "wheel", "touchstart"]) window.addEventListener(ev, () => { touched = Date.now(); }, { capture: true, passive: true });
  function call(msg) {
    return new Promise(resolve => {
      const id = ++seq;
      pending.set(id, resolve);
      app.postMessage(JSON.stringify(Object.assign({ id }, msg)));
    });
  }
  async function request(method, path, body) {
    const text = body === undefined ? "" : JSON.stringify(body);
    if (viewer) return viewer.request(method, path, text);
    if (!app) {
      const headers = { "Content-Type": "application/json", "X-DropTrace": "1" }; // the web page refuses a POST without both (#80)
      if (Date.now() - touched > 10000) headers["X-DropTrace-Idle"] = "1";
      const r = await fetch(path, { method, cache: "no-store", body: method === "GET" ? undefined : text, headers });
      if (r.status === 401 && r.headers.get("WWW-Authenticate") === null && !path.startsWith("/login")) {
        window.location.href = "/login?why=" + signedOutWhy;
        return new Promise(() => {}); // the page is going
      }
      return { status: r.status, body: await r.text() };
    }
    const m = await call({ op: "req", method, path, body: text });
    return { status: m.status, body: m.body };
  }
  async function json(method, path, body) {
    const r = await request(method, path, body);
    if (r.status < 200 || r.status > 299) throw new Error((r.body || "").trim() || path + ": " + r.status);
    return JSON.parse(r.body);
  }
  return {
    inApp: !!app,
    saves: !!(app || viewer), // an export is saved by save(), not by following its link
    get: path => json("GET", path),
    post: (path, body) => json("POST", path, body || {}),
    // Native things the app does for the page: dialogs, UAC, tests.
    native: (what, args) => json("POST", "/app/native/" + what, args || {}),
    // Save an export: the app asks where with the usual Save As box.
    signOut: () => json("POST", "/logout").then(() => { window.location.href = "/login?why=out"; }),
    // A save restarted the service: its sign-out says so ("restart" or "mfa").
    restarting: why => { signedOutWhy = why; },
    // Save a graph's picture (graphs.js), as {graph, from, to, png}: only in the app.
    saveImage: img => call({ op: "save-image", body: JSON.stringify(img) }),
    save: path => (viewer ? viewer.save(path) : app ? call({ op: "save", path }) : (window.location.href = path, Promise.resolve({ ok: true, file: "" }))),
  };
})();

/* Small notifications at the bottom of the window. */
function toast(text, kind) {
  let box = document.getElementById("toasts");
  if (!box) {
    box = document.createElement("div");
    box.id = "toasts";
    box.setAttribute("role", "status");
    document.body.append(box);
  }
  const t = document.createElement("div");
  t.className = "toast " + (kind || "");
  t.textContent = text;
  box.append(t);
  setTimeout(() => t.classList.add("gone"), 4200);
  setTimeout(() => t.remove(), 4800);
}

/* Downloads become Save As in the app. Links to websites open in the
   normal browser, not inside the window. */
document.addEventListener("click", async e => {
  const a = e.target.closest && e.target.closest("a[href]");
  if (!a) return;
  const href = a.getAttribute("href");
  if (href.startsWith("/export/")) {
    e.preventDefault();
    if (!NT.saves) { window.location.href = href; return; }
    a.classList.add("busy");
    try {
      const r = await NT.save(href);
      if (r.ok) toast("Saved " + (r.file || ""), "good");
      else if (r.error) toast("Couldn't save: " + r.error, "bad");
    } finally { a.classList.remove("busy"); }
  } else if (/^https?:\/\//.test(href) && NT.inApp) {
    e.preventDefault();
    NT.native("open-url", { url: href });
  }
});

/* Reload (F5) would lose the page in the app window; the data refreshes by itself. */
document.addEventListener("keydown", e => {
  if (NT.inApp && (e.key === "F5" || ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === "r"))) e.preventDefault();
});
