/* DropTrace Configurator: the desktop app's Settings page (settings.js) on a
   page of its own, answered by DropTrace itself built for WebAssembly
   (droptrace.wasm, from cmd/droptrace/configurator*.go). It makes config
   files and a Docker Compose file to copy onto a machine. Everything stays in
   this browser tab: nothing is uploaded, stored or fetched from anywhere but
   this site. It never handles secrets (passwords, the webhook URL). */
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
  let mode = "programs";
  // The downloads' line endings (#95): "crlf" for Windows, as the program
  // writes its own files there. Opening a file with CRLF picks it.
  let eol = "lf";
  const parse = s => { const r = JSON.parse(s); if (r && r.error) throw new Error(r.error); return r; };

  // The calls settings.js makes, answered by the WebAssembly side.
  window.NT = {
    inApp: false,
    get: async path => { if (path === "/app/settings") return payload; throw new Error("not here"); },
    post: async (path, body) => {
      if (path === "/app/settings/check") return parse(dtConf.check(JSON.stringify(body.values || {})));
      if (path === "/app/settings/rule") return JSON.parse(dtConf.rule(body.key, body.value)); // a bad rule comes back with its error
      throw new Error("not here");
    },
    native: async () => ({ error: "That needs the program on the machine." }),
  };

  /* ---------- loading files ---------- */

  const FILES = { programs: ["droptrace.conf", "events.conf", "report.conf"], scripts: ["droptrace-scripts.conf"] };

  // Which file some text is: by its name when that's one of DropTrace's
  // (browsers add " (1)" to repeated downloads), else by what's in it.
  function whichFile(name, text) {
    const base = (name || "").toLowerCase().replace(/\s*\(\d+\)(?=\.conf$)/, "");
    if (["droptrace.conf", "events.conf", "report.conf", "secrets.conf", "droptrace-scripts.conf"].includes(base)) return base;
    if (/^#\s*DropTrace scripts/m.test(text) || /^\s*TRACE_PROTOCOL\s*=/m.test(text)) return "droptrace-scripts.conf";
    if (/^\s*(WEBHOOK_URL|WEB_PASSWORD_HASH)\s*=/m.test(text) && !/^\s*TARGETS\s*=/m.test(text)) return "secrets.conf";
    if (/^\s*(CUSTOMER_NAME|ISP_NAME|SERVICE_ID|CONNECTION_TYPE|STEP_\w+|STEPS_OTHER)\s*=/m.test(text) && !/^\s*TARGETS\s*=/m.test(text)) return "report.conf";
    if (/^\s*EVENT_\w+\s*=/m.test(text) && !/^\s*TARGETS\s*=/m.test(text)) return "events.conf";
    return "droptrace.conf";
  }

  function load(newMode, files) {
    const r = parse(dtConf.load(newMode, JSON.stringify(files || {})));
    mode = newMode;
    payload = r;
    document.getElementById("conf-out").replaceChildren();
    window.resetSettings();
  }

  async function openFiles(list) {
    const files = {};
    for (const f of list) {
      if (f.size > 1 << 20) { toast(f.name + " is too big to be a DropTrace config file.", "bad"); return; }
      const text = await f.text();
      files[whichFile(f.name, text)] = text;
      if (text.includes("\r\n")) eol = "crlf";
    }
    useFiles(files);
  }

  function useFiles(files) {
    const names = Object.keys(files).filter(n => n !== "secrets.conf");
    const scripts = names.includes("droptrace-scripts.conf");
    if (scripts && names.length > 1) { toast("Open the scripts' config on its own: it isn't used with the programs' files.", "bad"); return; }
    try {
      load(scripts ? "scripts" : names.length ? "programs" : mode, files);
      toast("Loaded " + (Object.keys(files).join(", ") || "nothing") + ".", "good");
    } catch (e) { toast(e.message, "bad"); }
  }

  /* ---------- the intro card (settings.js puts it at the top) ---------- */

  function intro(d) {
    const picker = el("input", { type: "file", multiple: true, accept: ".conf,.txt,text/plain", hidden: true });
    picker.addEventListener("change", () => { if (picker.files.length) openFiles(Array.from(picker.files)); picker.value = ""; });
    const paste = el("textarea", { class: "conf-paste mono", rows: "6", spellcheck: "false", placeholder: "Paste a config file here: droptrace.conf, events.conf, report.conf or droptrace-scripts.conf" });
    const switchMode = m => {
      if (m === mode) return;
      if (d.loaded.length && !confirm("Switching starts again from the defaults. Go ahead?")) return;
      load(m, {});
    };
    const card = el("div", { class: "card set-intro conf-intro" },
      el("div", { class: "set-intro-row" },
        el("div", null,
          el("h2", { text: "Make DropTrace's config files" }),
          el("div", { class: "muted small", text: "The same settings as the desktop app, checked with the program's own rules. Open your current files to update them, or start from the defaults. Everything happens in this browser: nothing you open or type here leaves it." })),
        el("div", { class: "set-intro-btns" },
          el("div", { class: "seg" }, [["programs", "Programs"], ["scripts", "Scripts"]].map(([m, label]) =>
            el("button", { class: m === mode ? "active" : null, onclick: () => switchMode(m) }, label))))),
      el("div", { class: "note" }, mode === "scripts"
        ? "Scripts: droptrace-scripts.conf, for the bash and PowerShell scripts."
        : "Programs: droptrace.conf, events.conf and report.conf, for the CLI, desktop app, server and Docker, plus a Docker Compose file."),
      el("div", { class: "row conf-load" },
        el("button", { class: "btn", onclick: () => picker.click() }, "Open config files…"),
        el("button", { class: "btn", onclick: () => { if (!d.loaded.length || confirm("Start again from the defaults?")) load(mode, {}); } }, "Start from the defaults"),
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

  // Shell lines that write a file in an SSH session, for pasting.
  function heredoc(name, text) {
    let tag = "DROPTRACE_EOF";
    while (text.includes(tag)) tag += "_";
    return "cat > " + name + " <<'" + tag + "'\n" + text.replace(/\n?$/, "\n") + tag + "\n";
  }

  const HOWTO = {
    programs: [
      "Put droptrace.conf, events.conf and report.conf in the profile's folder: /etc/droptrace/profiles/default/ on Linux, C:\\ProgramData\\DropTrace\\profiles\\default\\ on Windows (as root or an administrator). Then run droptrace check and droptrace restart.",
      "Passwords and the webhook URL aren't set here. Set them on the machine: droptrace web-password for the web page, and echo 'WEBHOOK_URL=https://…' | sudo droptrace set --stdin for alerts.",
      "Docker: put docker-compose.yml in a folder of its own and follow the steps at its top (the web page's password goes in .env, never in the file).",
    ],
    scripts: [
      "Put droptrace-scripts.conf in /etc/droptrace/ on Linux, C:\\ProgramData\\DropTrace\\ on Windows, or /Library/Application Support/DropTrace/ on macOS (as root or an administrator; a per-user install keeps it in ~/.config/droptrace/ or %LOCALAPPDATA%\\DropTrace\\). The scripts read it the next time they start.",
    ],
  };

  function make(values) {
    let r;
    try { r = parse(dtConf.output(JSON.stringify(values))); } catch (e) { toast(e.message, "bad"); return; }
    const out = document.getElementById("conf-out");
    const box = el("section", { class: "card conf-files" },
      el("div", { class: "card-head" }, el("h2", { text: "Your files" }),
        r.files.length > 1 ? el("button", { class: "btn", onclick: () => r.files.forEach((f, i) => setTimeout(() => download(f.name, f.text), i * 300)) }, "Download all") : null),
      HOWTO[mode].map(t => el("p", { class: "small muted", text: t })),
      eolChoice(),
      (r.notes || []).length ? el("div", { class: "note warn" }, r.notes.map(n => el("div", { text: n }))) : null,
      r.files.map(f => {
        const ta = el("textarea", { class: "conf-text mono", readonly: true, spellcheck: "false", rows: String(Math.min(24, f.text.split("\n").length)) });
        ta.value = f.text;
        return el("div", { class: "conf-file" },
          el("div", { class: "row conf-file-head" }, el("b", { class: "mono", text: f.name }),
            el("button", { class: "btn small-btn", onclick: () => download(f.name, f.text) }, "Download"),
            el("button", { class: "btn small-btn", onclick: () => copy(f.text) }, "Copy"),
            el("button", { class: "btn small-btn", title: "Shell lines that write this file, for pasting into an SSH session (run them in the folder it goes in)", onclick: () => copy(heredoc(f.name, f.text)) }, "Copy as shell command")),
          ta);
      }));
    out.replaceChildren(box);
    box.scrollIntoView({ behavior: "smooth", block: "start" });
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

  window.DT_CONFIGURATOR = { mode: () => mode, intro, make };

  /* ---------- start ---------- */

  window.dtConfReady = () => {
    document.getElementById("conf-version").textContent = "For DropTrace " + dtConf.version;
    payload = parse(dtConf.load("programs", "{}"));
    const s = document.createElement("script");
    s.src = "settings.js";
    document.body.append(s);
  };
  const go = new Go();
  WebAssembly.instantiateStreaming(fetch("droptrace.wasm"), go.importObject)
    .then(r => go.run(r.instance))
    .catch(e => { document.getElementById("conf-loading").textContent = "The Configurator couldn't start: " + e.message; });
})();
