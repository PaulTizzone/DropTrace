/* DropTrace Configurator: the desktop app's Settings page (settings.js) on a
   page of its own. It makes config files and a Docker Compose file to copy
   onto a machine. backend.js, loaded after this, answers it: on the website
   and in a saved copy that's DropTrace itself built for WebAssembly
   (backend-wasm.js), so everything stays in this browser tab; from
   `droptrace configurator` it's the program on this computer
   (backend-local.js). Nothing is stored, or fetched from anywhere but the
   page's own address. It never handles secrets (passwords, alert addresses). */
"use strict";

/* ---------- what settings.js expects from the dashboard ---------- */

function el(tag, attrs, ...kids) {
  const n = tag === "svg" || tag === "path" ? document.createElementNS("http://www.w3.org/2000/svg", tag) : document.createElement(tag);
  for (const [k, v] of Object.entries(attrs || {})) {
    if (v === null || v === undefined || v === false) continue;
    if (k === "text") n.textContent = v;
    else if (k === "html") n.innerHTML = v; // only the page's own fixed SVG icons
    else if (k.startsWith("on")) n.addEventListener(k.slice(2), v);
    else n.setAttribute(k, v === true ? "" : v);
  }
  for (const k of kids.flat()) {
    if (k === null || k === undefined || k === false) continue;
    n.append(k instanceof Node ? k : document.createTextNode(String(k)));
  }
  return n;
}

function toast(text, kind) {
  let box = document.getElementById("toasts");
  if (!box) { box = el("div", { id: "toasts", role: "status" }); document.body.append(box); }
  const t = el("div", { class: "toast " + (kind || ""), text });
  box.append(t);
  setTimeout(() => t.classList.add("gone"), 4200);
  setTimeout(() => t.remove(), 4800);
}

const currentTab = () => "settings";
const refreshStatus = () => {};
const humanBytes = n => n + " bytes";

(function () {
  let payload = null; // what was last loaded
  // The downloads' line endings (#95): "crlf" for Windows, as the program
  // writes its own files there. Opening a file with CRLF picks it.
  let eol = "lf";
  let back = null; // what backend.js gave dtConfStart
  let files = {}; // the loaded files' text, less any secrets: sent with each call
  let profile = "default"; // whose folder the instructions and commands name
  const ask = async (op, body) => { const r = await back.call(op, body); if (r && r.error) throw new Error(r.error); return r; };

  // The calls settings.js makes.
  window.NT = {
    inApp: false,
    get: async path => { if (path === "/app/settings") return payload; throw new Error("not here"); },
    post: async (path, body) => {
      if (path === "/app/settings/check") return ask("check", { files, values: body.values || {} });
      if (path === "/app/settings/rule") return back.call("rule", { key: body.key, value: body.value }); // a bad rule comes back with its error
      throw new Error("not here");
    },
    native: async () => ({ error: "That needs the program on the machine." }),
  };

  /* ---------- loading files ---------- */

  // Which file some text is: by its name when that's one of DropTrace's
  // (browsers add " (1)" to repeated downloads), else by what's in it.
  function whichFile(name, text) {
    const base = (name || "").toLowerCase().replace(/\s*\(\d+\)(?=\.conf$)/, "");
    if (["droptrace.conf", "events.conf", "report.conf", "secrets.conf"].includes(base)) return base;
    if (/^\s*(WEBHOOK_URL|WEB_PASSWORD_HASH)\s*=/m.test(text) && !/^\s*TARGETS\s*=/m.test(text)) return "secrets.conf";
    if (/^\s*(CUSTOMER_NAME|ISP_NAME|SERVICE_ID|CONNECTION_TYPE|PLAN_DOWN|PLAN_UP)\s*=/m.test(text) && !/^\s*TARGETS\s*=/m.test(text)) return "report.conf";
    if (/^\s*EVENT_\w+\s*=/m.test(text) && !/^\s*TARGETS\s*=/m.test(text)) return "events.conf";
    return "droptrace.conf";
  }

  function show(loaded) {
    payload = loaded;
    files = loaded.text || {};
    document.getElementById("conf-out").replaceChildren();
    window.resetSettings();
  }

  const load = async texts => show(await ask("load", { files: texts || {} }));

  // One of this computer's profiles (droptrace configurator only).
  async function openProfile(name) {
    try {
      const r = await ask("open", { name });
      eol = r.crlf ? "crlf" : "lf";
      profile = name;
      show(r.loaded);
      toast("Loaded this computer's profile " + name + ".", "good");
    } catch (e) { toast(e.message, "bad"); }
  }

  async function openFiles(list) {
    const texts = {};
    for (const f of list) {
      if (f.size > 1 << 20) { toast(f.name + " is too big to be a DropTrace config file.", "bad"); return; }
      const text = await f.text();
      texts[whichFile(f.name, text)] = text;
      if (text.includes("\r\n")) eol = "crlf";
    }
    useFiles(texts);
  }

  async function useFiles(texts) {
    try {
      await load(texts);
      toast("Loaded " + (Object.keys(texts).join(", ") || "nothing") + ".", "good");
    } catch (e) { toast(e.message, "bad"); }
  }

  /* ---------- the intro card (settings.js puts it at the top) ---------- */

  function intro(d) {
    const picker = el("input", { type: "file", multiple: true, accept: ".conf,.txt,text/plain", hidden: true });
    picker.addEventListener("change", () => { if (picker.files.length) openFiles(Array.from(picker.files)); picker.value = ""; });
    const paste = el("textarea", { class: "conf-paste mono", rows: "6", spellcheck: "false", placeholder: "Paste a config file here: droptrace.conf, events.conf or report.conf" });
    const card = el("div", { class: "card set-intro conf-intro" },
      el("div", { class: "set-intro-row" },
        el("div", null,
          el("h2", { text: "Make DropTrace's config files" }),
          el("div", { class: "muted small", text: "The same settings as the desktop app, checked with the program's own rules. Open your current files to update them, or start from the defaults. " + back.where }))),
      el("div", { class: "note" }, "droptrace.conf, events.conf and report.conf, for the CLI, desktop app, server and Docker, plus a Docker Compose file.", back.note ? el("div", null, back.note()) : null),
      profilePicker(),
      el("div", { class: "row conf-load" },
        el("button", { class: "btn", onclick: () => picker.click() }, "Open config files…"),
        el("button", { class: "btn", onclick: () => { if (!d.loaded.length || confirm("Start again from the defaults?")) load({}).catch(e => toast(e.message, "bad")); } }, "Start from the defaults"),
        picker,
        el("span", { class: "muted small", text: d.loaded.length ? "Loaded: " + d.loaded.join(", ") : "Nothing loaded: the defaults" })),
      el("details", { class: "conf-paste-box" }, el("summary", { text: "Paste a config instead" }), paste,
        el("div", { class: "row" }, el("button", { class: "btn", onclick: () => { const t = paste.value; if (t.trim()) useFiles({ [whichFile("", t)]: t }); } }, "Use it"))),
      (d.warnings || []).length ? el("div", { class: "note warn" }, d.warnings.map(w => el("div", { text: w }))) : null);
    card.addEventListener("dragover", e => { e.preventDefault(); card.classList.add("drop"); });
    card.addEventListener("dragleave", () => card.classList.remove("drop"));
    card.addEventListener("drop", e => { e.preventDefault(); card.classList.remove("drop"); if (e.dataTransfer.files.length) openFiles(Array.from(e.dataTransfer.files)); });
    return card;
  }

  // This computer's profiles, to start from: only where the program is.
  function profilePicker() {
    if (!back.profiles) return null;
    const pick = el("select", { id: "conf-profile-pick" }, back.profiles.map(p => el("option", { value: p, selected: p === (back.profiles.includes(profile) ? profile : back.active) }, p + (p === back.active ? " (active)" : ""))));
    return el("div", { class: "row conf-load" }, el("label", { class: "small", for: "conf-profile-pick", text: "This computer's profiles:" }), pick,
      el("button", { class: "btn", onclick: () => openProfile(pick.value) }, "Open this profile"),
      el("span", { class: "muted small", text: "To start from its settings. Nothing on this computer is changed, and its secrets aren't read." }));
  }

  /* ---------- the files ---------- */

  // withEol gives a file the chosen line endings; docker-compose.yml always
  // has Linux ones (Compose runs it on Linux or in WSL).
  function withEol(name, text) {
    const lf = text.replace(/\r\n/g, "\n");
    return eol === "crlf" && name !== "docker-compose.yml" ? lf.replace(/\n/g, "\r\n") : lf;
  }

  function download(name, text) {
    const url = URL.createObjectURL(new Blob([withEol(name, text)], { type: "text/plain" }));
    const a = el("a", { href: url, download: name });
    document.body.append(a);
    a.click();
    a.remove();
    setTimeout(() => URL.revokeObjectURL(url), 1000);
  }

  async function copy(text) {
    try { await navigator.clipboard.writeText(text); toast("Copied.", "good"); }
    catch (e) { toast("Couldn't copy: select the text and copy it instead.", "bad"); }
  }

  // Shell lines that write a file in an SSH session, for pasting: a config
  // file in its profile's folder, docker-compose.yml in the current one.
  function heredoc(name, text, folder) {
    let tag = "DROPTRACE_EOF";
    while (text.includes(tag)) tag += "_";
    return "cat > " + (name === "docker-compose.yml" ? "" : folder + "/") + name + " <<'" + tag + "'\n" + text.replace(/\n?$/, "\n") + tag + "\n";
  }

  function howto(r) {
    const own = profile !== "default", dt = "droptrace " + (own ? "--profile " + profile + " " : "");
    return [
      (own ? "On the machine, make the profile first if it isn't there: sudo droptrace profile new " + profile + ". " : "") +
        "Put droptrace.conf, events.conf and report.conf in the profile's folder: " + r.linux + "/ on Linux, " + r.windows + "\\ on Windows (as root or an administrator). " +
        "Then run " + dt + "check, and " + (own ? "droptrace profile use " + profile + " to monitor with it (or droptrace restart if it already is)." : "droptrace restart."),
      "Secrets aren't set here. Set them on the machine: " + dt + "web-password for the web page, and echo 'ALERT_1_URL=https://…' | sudo " + dt + "set --stdin for an alert channel.",
      "Docker: put docker-compose.yml in a folder of its own and follow the steps at its top (the web page's password goes in .env, never in the file)." +
        (own ? " For this profile, set DT_PROFILE to \"" + profile + "\" in it." : ""),
    ];
  }

  async function make(values, again) {
    let r;
    try { r = await ask("output", { files, values, profile }); } catch (e) { toast(e.message, "bad"); return; }
    const out = document.getElementById("conf-out");
    const box = el("section", { class: "card conf-files" },
      el("div", { class: "card-head" }, el("h2", { text: "Your files" }),
        r.files.length > 1 ? el("button", { class: "btn", onclick: () => r.files.forEach((f, i) => setTimeout(() => download(f.name, f.text), i * 300)) }, "Download all") : null),
      profileName(values),
      howto(r).map(t => el("p", { class: "small muted", text: t })),
      eolChoice(),
      (r.notes || []).length ? el("div", { class: "note warn" }, r.notes.map(n => el("div", { text: n }))) : null,
      r.files.map(f => {
        const ta = el("textarea", { class: "conf-text mono", readonly: true, spellcheck: "false", rows: String(Math.min(24, f.text.split("\n").length)) });
        ta.value = f.text;
        return el("div", { class: "conf-file" },
          el("div", { class: "row conf-file-head" }, el("b", { class: "mono", text: f.name }),
            el("button", { class: "btn small-btn", onclick: () => download(f.name, f.text) }, "Download"),
            el("button", { class: "btn small-btn", onclick: () => copy(f.text) }, "Copy"),
            el("button", { class: "btn small-btn", title: "Shell lines that write this file, for pasting into an SSH session (" + (f.name === "docker-compose.yml" ? "run them in the folder it goes in" : "as root: they write it in the profile's folder") + ")", onclick: () => copy(heredoc(f.name, f.text, r.linux)) }, "Copy as shell command")),
          ta);
      }));
    out.replaceChildren(box);
    if (again) document.getElementById("conf-profile").focus();
    else box.scrollIntoView({ behavior: "smooth", block: "start" });
  }

  // The profile the files are for: its name goes in the instructions and
  // the copied commands. The files themselves don't have it.
  function profileName(values) {
    const input = el("input", { id: "conf-profile", type: "text", value: profile, maxlength: "40", spellcheck: "false", autocapitalize: "off", autocomplete: "off" });
    input.addEventListener("change", async () => {
      const was = profile;
      profile = input.value.trim() || "default";
      if (/^default$/i.test(profile)) profile = "default";
      try { await ask("output", { files, values, profile }); } catch (e) { profile = was; toast(e.message, "bad"); }
      make(values, true);
    });
    return el("div", { class: "row conf-eol" }, el("label", { class: "small", for: "conf-profile", text: "For the profile:" }), input,
      el("span", { class: "muted small", text: "The steps below and the shell commands use its folder." }));
  }

  // The line endings for the downloads, Linux or Windows (#95).
  function eolChoice() {
    const opts = [["lf", "Linux, macOS (LF)"], ["crlf", "Windows (CRLF)"]];
    const seg = el("div", { class: "seg", role: "group", "aria-label": "Line endings" });
    const draw = () => seg.replaceChildren(...opts.map(([v, label]) =>
      el("button", { class: v === eol ? "active" : null, "aria-pressed": v === eol ? "true" : "false", onclick: () => { eol = v; draw(); } }, label)));
    draw();
    return el("div", { class: "row conf-eol" }, el("span", { class: "small", text: "Line endings for the downloads:" }), seg,
      el("span", { class: "muted small", text: "docker-compose.yml always has Linux ones. Copy and the shell command use the text as shown." }));
  }

  window.DT_CONFIGURATOR = { intro, make };

  /* ---------- start ---------- */

  // backend.js calls this once it can answer:
  //   version           the DropTrace that's answering
  //   call(op, body)    asks config.ConfCall; gives its answer
  //   where             what happens to what's opened and typed, in words
  //   note()            something to add under the intro, or none
  //   profiles, active, start   this computer's profiles (local only)
  window.dtConfStart = async b => {
    back = b;
    document.getElementById("conf-version").textContent = "For DropTrace " + b.version;
    const first = await ask("load", { files: {} });
    payload = first;
    const s = document.createElement("script");
    s.src = "settings.js";
    if (b.start) s.onload = () => openProfile(b.start);
    document.body.append(s);
  };
  window.dtConfFailed = why => { (document.getElementById("conf-loading") || document.getElementById("settings-root")).textContent = "The Configurator couldn't start: " + why; };
})();
