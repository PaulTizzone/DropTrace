/* DropTrace: the Welcome Wizard, Re-measure and the speed test.
   Re-measure runs in the desktop app itself (as you); saving into the
   service's files asks for an administrator on a system install. The speed
   test is run and saved by the service, which the app asks (no administrator
   needed), or by the app's own monitor in user mode. The server's web page
   runs both in the service while it may save (WEB_SETTINGS, #80); read-only,
   it only shows saved speed tests. */
"use strict";

(function () {
  // inApp: this page runs the speed test and Re-measure (canChange, app.js).
  const inApp = () => canChange(state.status);
  const capFirst = s => (s || "").charAt(0).toUpperCase() + (s || "").slice(1);
  let userMode = false;
  const WZ_ICONS = {
    check: '<svg viewBox="0 0 24 24"><path d="M5 12.5l4.5 4.5L19 7.5" fill="none" stroke="currentColor" stroke-width="3" stroke-linecap="round" stroke-linejoin="round"/></svg>',
    gauge: '<svg viewBox="0 0 24 24"><path d="M4 16a8 8 0 1 1 16 0M12 16l4-5" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round"/></svg>',
    sliders: '<svg viewBox="0 0 24 24"><path d="M5 7h14M5 12h14M5 17h14" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round"/><circle cx="9" cy="7" r="2" fill="var(--surface)" stroke="currentColor" stroke-width="2"/><circle cx="15" cy="12" r="2" fill="var(--surface)" stroke="currentColor" stroke-width="2"/><circle cx="8" cy="17" r="2" fill="var(--surface)" stroke="currentColor" stroke-width="2"/></svg>',
  };
  // providers: what the card offers (Cloudflare, and LibreSpeed and Ookla
  // while Settings turns them on);
  // pick: the one the next test uses.
  const speed = { list: null, job: null, timer: 0, providers: null, pick: "" };
  const SPEED_SOON = 5 * 60; // seconds: another test this soon after the last asks first (engine.SpeedSoon)

  /* ---------- a modal dialog ---------- */

  function modal(cls, onClose) {
    const box = el("div", { class: "card dlg " + (cls || ""), role: "dialog", "aria-modal": "true" });
    const back = el("div", { class: "dlg-back" }, box);
    const onKey = e => { if (e.key === "Escape") close(); };
    function close() {
      document.removeEventListener("keydown", onKey);
      back.remove();
      if (onClose) onClose();
    }
    document.addEventListener("keydown", onKey);
    document.body.append(back);
    return { box, close };
  }

  const meter = frac => el("div", { class: "meter" }, el("div", { style: "width:" + Math.round(Math.min(1, frac || 0) * 100) + "%" }));

  /* ---------- the speed test ---------- */

  window.loadSpeedTests = () => loadSpeedTests();
  async function loadSpeedTests() {
    try { speed.list = await api("/api/speedtests"); } catch (e) { speed.list = speed.list || []; }
    if (inApp()) {
      try {
        const c = await NT.get("/app/speedtest/providers");
        speed.providers = c.providers || null;
        if (!speed.providers || !speed.providers.some(p => p.id === speed.pick)) speed.pick = c.provider || "";
      } catch (e) { /* the card offers what it did */ }
    }
    renderSpeed();
  }

  // The times of the scheduled tests (SPEEDTEST_SCHEDULE), or [].
  const speedTimes = () => ((state.status && state.status.settings && state.status.settings.speed_times) || "").split(", ").filter(Boolean);
  const andList = a => a.length > 1 ? a.slice(0, -1).join(", ") + " and " + a[a.length - 1] : a.join("");

  function speedStat(icon, label, mbps, capped) {
    return el("div", { class: "speed-stat" },
      el("div", { class: "muted small", html: icon + " " + esc(label) }),
      el("div", { class: "speed-num" }, el("b", { text: mbps === null ? "–" : fmtMbps(mbps) + (capped ? "+" : "") }), el("span", { class: "muted small", text: " Mbps" })));
  }

  // A latency of 0 wasn't measured (a test too quick to sample it, #75).
  const fmtLat = v => (v > 0 ? fmtMs(v) : "?");

  function fmtMbps(v) { return v >= 100 ? Math.round(v).toString() : v.toFixed(1); }
  const DOWN = '<svg viewBox="0 0 24 24" class="ic" aria-hidden="true"><path d="M12 4v15m-6-6 6 6 6-6" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"/></svg>';
  const UP = '<svg viewBox="0 0 24 24" class="ic" aria-hidden="true"><path d="M12 20V5m-6 6 6-6 6 6" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"/></svg>';

  function speedMeta(r) {
    const parts = ["latency " + fmtLat(r.idle_ms) + " ms idle", fmtLat(r.down_load_ms) + " down", fmtLat(r.up_load_ms) + " up"];
    if (r.jitter_ms) parts.push("jitter " + fmtMs(r.jitter_ms) + " ms");
    if (r.loss_pct !== undefined && r.loss_pct !== null) parts.push("loss " + r.loss_pct + "%");
    if (r.connection) parts.push(r.connection);
    parts.push(r.mode + " test" + (r.scheduled ? ", scheduled for " + r.scheduled : ""));
    return parts.join(" · ");
  }

  function renderSpeed() {
    const body = $("#speed-body");
    if (!body) return;
    const j = speed.job;
    const running = j && j.state === "running";
    const last = speed.list && speed.list[speed.list.length - 1];
    const times = speedTimes();
    const kids = [];
    if (running) {
      const phase = { latency: "Measuring latency", download: "Download", upload: "Upload" }[j.phase] || "Starting";
      kids.push(el("div", { class: "speed-grid" },
        speedStat(DOWN, "Download", j.phase === "download" ? j.mbps : j.phase === "upload" && j.down ? j.down : null),
        speedStat(UP, "Upload", j.phase === "upload" ? j.mbps : null)),
        el("div", { class: "speed-run" }, el("span", { class: "small", text: phase + "…" + (j.scheduled ? " (scheduled for " + j.scheduled + ")" : "") }), meter(j.frac)));
    } else if (last) {
      kids.push(el("div", { class: "speed-grid" }, speedStat(DOWN, "Download", last.down_mbps, last.down_capped), speedStat(UP, "Upload", last.up_mbps, last.up_capped)),
        el("div", { class: "muted small", text: speedMeta(last) }));
      if (last.result_url) kids.push(el("div", { class: "small" }, resultLink(last.result_url)));
      if (last.down_capped || last.up_capped) kids.push(el("div", { class: "note warn small", text: "Capped: it stopped before the speed settled (at the data limit, or the server refused more), so the real speed may be higher." }));
    } else {
      kids.push(el("div", { class: "empty-note", text: state.status && state.status.viewer ? "No speed tests in this file." : times.length ? "No speed tests yet." : inApp() ? "No speed tests yet. Run one here, or schedule them in Settings, Speed test. They're kept in the report." : "No speed tests yet. Run one from the desktop app or with: droptrace speedtest" }));
    }
    if (times.length && !running) kids.push(el("div", { class: "muted small", text: "Scheduled each day: " + andList(times) + " (" + state.status.settings.speed_test + ")" }));
    if (j && j.state === "failed") kids.push(el("div", { class: "note bad small", text: "The speed test didn't finish: " + j.error }));
    const btns = el("div", { class: "speed-btns" });
    const several = speed.providers && speed.providers.length > 1;
    const prov = speed.providers && speed.providers.find(p => p.id === speed.pick);
    const ookla = prov && prov.id === "ookla" ? prov.ookla || {} : null;
    if (inApp() && several && !running) {
      kids.push(el("div", { class: "seg speed-pick", role: "group", "aria-label": "Speed test provider" }, speed.providers.map(p =>
        el("button", { class: p.id === speed.pick ? "active" : null, "aria-pressed": p.id === speed.pick ? "true" : "false",
          title: p.id === "ookla" ? (p.server ? "Ookla server " + p.server : "Ookla's nearest server") : p.server ? p.name + " server " + p.server : p.name + "'s public servers",
          onclick: () => { speed.pick = p.id; renderSpeed(); } }, p.name))));
    }
    if (inApp() && ookla && !running) {
      // With the guide, its link stands for the install text (which names it).
      if (ookla.problem && ookla.guide) kids.push(el("div", { class: "note warn small" }, ookla.problem + ". ",
        el("a", { href: ookla.guide, target: "_blank", rel: "noopener noreferrer" }, "How to install it")));
      else if (ookla.problem) kids.push(el("div", { class: "note warn small", text: ookla.problem + (ookla.install ? ". " + ookla.install : ".") }));
      else kids.push(el("div", { class: "muted small", text: "Ookla's Speedtest CLI " + ookla.version + ". Its test has no data limit (a gigabyte or more on a fast line), and Ookla keeps each result: DropTrace saves the link to it." }));
    }
    if (inApp()) {
      if (running) btns.append(el("button", { class: "btn small-btn", onclick: stopSpeed }, "Stop"));
      else if (ookla) { if (!ookla.problem) btns.append(el("button", { class: "btn small-btn", title: "No data limit: a gigabyte or more on a fast line", onclick: () => startSpeed("full") }, "Run test")); }
      else btns.append(
        el("button", { class: "btn small-btn", title: "Uses up to 50 MB: for 4G/5G or a capped plan", onclick: () => startSpeed("quick") }, "Quick ", el("span", { class: "muted", text: "50 MB" })),
        el("button", { class: "btn small-btn", title: "Uses up to 250 MB: accurate up to gigabit", onclick: () => startSpeed("full") }, "Full ", el("span", { class: "muted", text: "250 MB" })));
    }
    if (speed.list && speed.list.length > 1) btns.append(el("span", { class: "grow" }), el("a", { href: "#details", class: "small", onclick: () => setTimeout(() => { const c = $("#speed-hist-card"); if (c) c.scrollIntoView({ behavior: "smooth" }); }, 400) }, "History →"));
    kids.push(btns);
    body.replaceChildren(...kids);
    const note = $("#speed-note");
    if (note) note.textContent = !running && last ? (via(last) ? via(last) + " · " : "") + fmtWhen(last.at) : running ? "running" : orList((speed.providers || [{ name: "Cloudflare" }]).map(p => p.name)) + (times.length ? "" : ", on demand");
  }

  // orList: "A", "A or B", "A, B or C".
  const orList = a => a.length > 1 ? a.slice(0, -1).join(", ") + " or " + a[a.length - 1] : a.join("");

  // resultLink is Ookla's page for a result: the windows open it in the browser.
  const resultLink = u => el("a", { href: u, target: "_blank", rel: "noopener noreferrer", title: u }, "Ookla's result page");

  // via is the provider and server, e.g. "Cloudflare SYD".
  const via = r => [r.provider, r.server].filter(Boolean).join(" ");

  // startSpeed asks for a test, first checking with the person when the last
  // one was only minutes ago: it isn't refused, but it uses data again and
  // two so close together say little more than one.
  function startSpeed(mode) {
    const last = speed.list && speed.list[speed.list.length - 1];
    const ago = last ? Date.now() / 1000 - last.at : Infinity;
    if (ago >= 0 && ago < SPEED_SOON) {
      const mins = Math.max(1, Math.round(ago / 60));
      const m = modal("dlg-narrow");
      m.box.append(el("div", { class: "card-head" }, el("h2", { text: "Run another speed test?" })),
        el("div", { class: "dlg-body" }, el("p", { text: "The last speed test was " + (mins === 1 ? "a minute" : mins + " minutes") + " ago. Another this soon uses " +
          (speed.pick === "ookla" ? "as much data again (Ookla's test has no limit: a gigabyte or more on a fast line)" : "up to " + (mode === "quick" ? "50" : "250") + " MB more") + ", and both go in the report." })),
        el("div", { class: "dlg-btns" },
          el("button", { class: "btn", onclick: () => m.close() }, "Cancel"),
          el("button", { class: "btn primary", onclick: () => { m.close(); askSpeed(mode); } }, "Run it")));
      m.box.querySelector("button.primary").focus();
      return;
    }
    askSpeed(mode);
  }

  async function askSpeed(mode) {
    try {
      speed.job = await NT.post("/app/speedtest", { mode, provider: speed.pick });
    } catch (e) { toast(capFirst(e.message) + ".", "bad"); return; }
    renderSpeed();
    pollSpeed();
  }

  async function stopSpeed() {
    try { speed.job = await NT.post("/app/speedtest", { stop: true }); } catch (e) { /* it ends anyway */ }
    renderSpeed();
  }

  // pollSpeed follows a test while it runs. The monitor saves it to the
  // report itself; this only says so, once, when one this window saw running
  // ends.
  async function pollSpeed() {
    clearTimeout(speed.timer);
    let j;
    try { j = await NT.get("/app/speedtest"); } catch (e) { return; }
    const was = speed.job && speed.job.state === "running";
    if (speed.job && speed.job.phase === "download" && j.phase === "upload") j.down = speed.job.mbps;
    else if (speed.job && speed.job.down) j.down = speed.job.down;
    speed.job = j;
    if (j.state === "running") { renderSpeed(); speed.timer = setTimeout(pollSpeed, 400); return; }
    if (!was) { speed.job = null; renderSpeed(); return; } // an old result: the list shows it
    if (j.state === "done" && j.saved) toast("Speed test saved to the report", "good");
    else if (j.state === "done") toast("The speed test ran, but " + (j.error || "it wasn't saved to the report"), "bad");
    if (j.state !== "failed") speed.job = null;
    await loadSpeedTests();
  }

  // Details: the speed tests in the selected period, from the report.
  window.renderSpeedDetails = function (r) {
    const card = $("#speed-hist-card");
    if (!card) return;
    const list = (r.speed_tests || []).slice().reverse();
    const missed = (r.speed_missed || []).slice().reverse();
    card.hidden = !list.length && !missed.length;
    if (card.hidden) return;
    const mode = x => x.mode + (x.scheduled ? " · scheduled " + x.scheduled : "");
    const kids = [];
    if (list.length) kids.push(table(["When", "Download", "Upload", "Latency idle / loaded", "Jitter, loss", "Via", "Test"], list.map(x => [
      fmtWhen(x.at), num(fmtMbps(x.down_mbps) + (x.down_capped ? "+" : "") + " Mbps"), num(fmtMbps(x.up_mbps) + (x.up_capped ? "+" : "") + " Mbps"),
      num(fmtLat(x.idle_ms) + " / " + fmtLat(Math.max(x.down_load_ms || 0, x.up_load_ms || 0)) + " ms"),
      [x.jitter_ms ? fmtMs(x.jitter_ms) + " ms" : "", x.loss_pct !== undefined && x.loss_pct !== null ? x.loss_pct + "%" : ""].filter(Boolean).join(", "),
      [x.connection, via(x)].filter(Boolean).join(" · "), x.result_url ? el("span", null, mode(x) + " · ", resultLink(x.result_url)) : mode(x)])));
    const ranges = r.speed_ranges || [], sv = r.service || {};
    if (ranges.length) {
      const three = v => num(v.map(fmtMbps).join(" / ") + " Mbps");
      const rows = ranges.map(x => [x.name, num(x.tests + (x.capped ? " (" + x.capped + " capped)" : "")), three(x.down), three(x.up)]);
      const plan = v => num(v ? v + " Mbps" : "–");
      if (sv.plan_down || sv.plan_up) rows.push(["Your plan", "", plan(sv.plan_down), plan(sv.plan_up)]);
      kids.push(el("h3", { class: "speed-sub", text: "Busy hours and other times" }),
        table(["When", "Tests", "Download: slowest / middle / fastest", "Upload: slowest / middle / fastest"], rows),
        el("p", { class: "muted small", text: r.speed_ranges_note }));
    }
    if (missed.length) {
      kids.push(el("h3", { class: "speed-sub", text: "Scheduled tests with no result" }),
        table(["Given up on", "Scheduled for", "Why"], missed.map(x => [fmtWhen(x.at), num(x.scheduled), (x.started ? "Not finished: " : "Not run: ") + x.why])));
    }
    $("#dt-speed").replaceChildren(...kids);
  };

  /* ---------- Re-measure ---------- */

  function cmpRows(o, n) {
    const rows = [];
    const p = (b, k) => (b && b.probes && b.probes[k]) || null;
    const add = (label, ov, nv, unit) => rows.push({ label, ov, nv, unit });
    const pi = p(o, "internet"), ni = p(n, "internet");
    add("Internet, normal", pi && pi.median_ms, ni && ni.median_ms, "ms");
    add("Slow from", pi && pi.high_ms, ni && ni.high_ms, "ms");
    add("Severe from", pi && pi.severe_ms, ni && ni.severe_ms, "ms");
    add("Jitter", pi && pi.jitter_ms, ni && ni.jitter_ms, "ms");
    add("High jitter from", pi && pi.jitter_limit, ni && ni.jitter_limit, "ms");
    const keys = Object.keys((n && n.probes) || {}).filter(k => k !== "internet" && k !== "ipv6");
    const order = { target: 0, target6: 1, gateway: 2, lan: 3, hop: 4 };
    keys.sort((a, b) => order[n.probes[a].kind] - order[n.probes[b].kind]);
    for (const k of keys) {
      const np = n.probes[k], op = p(o, k);
      if (np.kind === "hop" && k !== n.isp_hop) continue;
      const name = np.kind === "gateway" ? "Your router" : np.kind === "hop" ? "ISP's first router" : np.name;
      add(name, op && op.median_ms, np.median_ms, "ms");
    }
    if ((o && o.dns_ms) || n.dns_ms) add("DNS lookups", o && o.dns_ms, n.dns_ms, "ms");
    if ((o && o.tcp_ms) || n.tcp_ms) add("TCP connects", o && o.tcp_ms, n.tcp_ms, "ms");
    add("Connection", o && (o.connection || "–"), n.connection || "–", "");
    return rows;
  }

  function compareGrid(o, n) {
    const g = el("div", { class: "cmp" }, el("span"), el("span", { class: "muted small", text: o ? "Before (" + fmtDay(o.measured) + ")" : "Before" }), el("span", { class: "muted small", text: "Now" }));
    for (const r of cmpRows(o, n)) {
      const fmt = v => (v === null || v === undefined || v === 0 ? "–" : typeof v === "number" ? fmtMs(v) + " " + r.unit : v);
      const changed = typeof r.ov === "number" && typeof r.nv === "number" && r.ov > 0 && Math.abs(r.nv - r.ov) / r.ov > 0.25 && Math.abs(r.nv - r.ov) >= 2;
      g.append(el("span", { text: r.label }), el("span", { text: fmt(r.ov) }), el("span", { class: changed ? "cmp-changed" : null, title: changed ? "Changed by more than 25%" : null, text: fmt(r.nv) }));
    }
    return g;
  }

  window.openRemeasure = async function () {
    let timer = 0, done = false;
    const m = modal("dlg-narrow", () => { clearTimeout(timer); if (!done) NT.post("/app/remeasure?stop=1").catch(() => {}); });
    const draw = j => {
      const head = el("div", { class: "card-head" }, el("h2", { text: j.state === "done" ? "New measurement" : "Measure your connection" }));
      if (j.state === "running" || j.state === "idle") {
        const left = Math.max(0, Math.round((j.secs || 300) * (1 - (j.frac || 0))));
        m.box.replaceChildren(head,
          el("p", { class: "muted small", text: "Pinging for about 5 minutes to learn what's normal. Keep the connection idle for a cleaner result (pause big downloads and streaming)." }),
          meter(j.frac), el("div", { class: "muted small", text: (j.note ? capFirst(j.note) + " · " : "") + (left ? fmtDur(left) + " to go" : "finishing") }),
          el("div", { class: "dlg-btns" }, el("button", { class: "btn", onclick: m.close }, "Cancel")));
      } else if (j.state === "failed") {
        m.box.replaceChildren(head,
          el("div", { class: "note warn", text: capFirst(j.error.replace(/^connection unstable: /, "The connection wasn't steady enough to measure: ")) + ". Nothing was changed." }),
          el("div", { class: "dlg-btns" }, el("button", { class: "btn", onclick: m.close }, "Close"), el("button", { class: "btn primary", onclick: start }, "Try again")));
      } else if (j.state === "done") {
        done = true;
        const save = el("button", { class: "btn primary", onclick: async () => {
          save.disabled = true;
          const r = await NT.native("save-baseline", { data: j.result }).catch(e => ({ error: e.message }));
          save.disabled = false;
          if (r.ok) { toast("Saved. The monitor uses it within a minute.", "good"); m.close(); refreshStatus(); }
          else if (r.error) toast("Not saved: " + r.error, "bad");
        } }, "Save the new one");
        const st = state.status || {};
        m.box.replaceChildren(...[head, compareGrid(j.old, j.result),
          st.settings && [st.settings.latency_high, st.settings.latency_severe, st.settings.jitter_high].some(v => v && !/^auto/.test(v)) ? el("div", { class: "note small", text: "Some latency or jitter limits are set to numbers in Settings, which win over measured limits." }) : null,
          j.old ? el("div", { class: "muted small", text: "The new one applies from when you save it. Earlier days keep the one they had, so their reports don't change." }) : null,
          el("div", { class: "muted small", text: userMode || st.web_page ? "" : "Saving asks for an administrator, because the baseline belongs to the service." }),
          el("div", { class: "dlg-btns" }, el("button", { class: "btn", onclick: m.close }, "Keep the old one"), save)].filter(Boolean)); // replaceChildren writes out a null
      }
    };
    async function poll() {
      let j;
      try { j = await NT.get("/app/remeasure"); } catch (e) { return; }
      draw(j);
      if (j.state === "running") timer = setTimeout(poll, 500);
    }
    async function start() {
      done = false;
      try { draw(await NT.post("/app/remeasure")); } catch (e) { toast(e.message, "bad"); m.close(); return; }
      poll();
    }
    start();
  };

  /* ---------- the Welcome Wizard ---------- */

  const STEPS = ["Welcome", "Your service", "Measure", "Alerts"];

  // first: shown by itself on a new install, where the update check starts on
  // for the person to leave or turn off (#147). Opened again, it starts as set.
  window.openWizard = async function (first) {
    let settings = {};
    try { settings = await NT.get("/app/settings"); } catch (e) { /* defaults below */ }
    const v = settings.values || {};
    const w = {
      step: 0,
      CUSTOMER_NAME: v.CUSTOMER_NAME || "", ISP_NAME: v.ISP_NAME || "", SERVICE_ID: v.SERVICE_ID || "", CONNECTION_TYPE: v.CONNECTION_TYPE || "", PLAN_DOWN: v.PLAN_DOWN || "", PLAN_UP: v.PLAN_UP || "",
      measure: "measure", NOTIFY_SEVERITY: v.NOTIFY_SEVERITY || "high", channel: null,
      UPDATE_CHECK: first === true || /^(on|yes|true|1)$/i.test((v.UPDATE_CHECK || "").trim()) ? "on" : "off",
    };
    if (v.LATENCY_HIGH && v.LATENCY_HIGH !== "auto") w.measure = "standard";
    // Alert channels already set up are changed in Settings; with none, the
    // wizard adds the first (#99). Its secrets are never shown.
    const channels = [1, 2, 3, 4, 5].filter(n => String(v["ALERT_" + n + "_TYPE"] || "").trim());
    let tick = 0;
    const m = modal("dlg-wizard", () => { clearInterval(tick); NT.post("/app/wizard", { done: true }).catch(() => {}); });

    const dots = () => el("div", { class: "wz-steps" }, STEPS.map((s, i) => [
      i ? el("span", { class: "wz-line" }) : null,
      el("span", { class: "wz-dot" + (i < w.step ? " done" : i === w.step ? " now" : ""), html: i < w.step ? WZ_ICONS.check : String(i + 1) }),
      el("span", { class: "wz-name" + (i === w.step ? " now" : ""), text: s })]).flat());
    const input = (key, attrs) => {
      const i = el("input", Object.assign({ type: "text", value: w[key], class: "wide" }, attrs));
      i.addEventListener("input", () => { w[key] = i.value; });
      return i;
    };
    const field = (label, ...kids) => el("div", { class: "dlg-field" }, el("label", { text: label }), el("div", { class: "row" }, kids));
    const choice = (value, icon, title, side, extra) => el("button", { class: "wz-choice" + (w.measure === value ? " on" : ""), onclick: () => { w.measure = value; draw(); } },
      el("div", { class: "wz-choice-row" }, el("span", { class: "wz-ic", html: icon }), el("b", { text: title }), el("span", { class: "muted small grow-r", text: side })), extra);

    function measureState() {
      const s = state.status || {};
      const b = s.baseline && s.baseline.probes && s.baseline.probes.internet;
      if (b) return el("div", { class: "muted small wz-sub", text: "Measured " + fmtWhen(s.baseline.measured) + ": normal " + fmtMs(b.median_ms) + " ms, slow from " + fmtMs(b.high_ms) + " ms. Re-measure any time from the Overview." });
      if (s.baseline_state === "measuring") {
        const left = Math.max(0, s.baseline_at - s.now);
        return el("div", { class: "wz-sub" }, meter(1 - left / (s.baseline_secs || 300)), el("div", { class: "muted small", text: "The monitor is measuring now · " + (left ? "about " + fmtDur(left) + " to go" : "finishing") }));
      }
      if (s.baseline_state === "postponed") return el("div", { class: "muted small wz-sub", text: "The connection wasn't steady at first; the monitor tries again at " + fmtClock(s.baseline_at) + ". Standard limits apply until then." });
      return el("div", { class: "muted small wz-sub", text: "The monitor measures for about 5 minutes after you finish, while the connection is healthy." });
    }

    function updateCheck() {
      const box = el("input", { type: "checkbox", id: "wz-update" });
      box.checked = w.UPDATE_CHECK === "on";
      box.addEventListener("change", () => { w.UPDATE_CHECK = box.checked ? "on" : "off"; });
      return el("div", { class: "wz-update" },
        el("label", { class: "row", for: "wz-update" }, box, el("span", { text: "Check for updates and warn about security fixes" })),
        el("div", { class: "muted small", text: "Asks GitHub for the latest release every six hours. Nothing is installed without you." }));
    }

    function stepBody() {
      switch (w.step) {
        case 0: return [
          el("p", { class: "wz-title", text: "Welcome to DropTrace" }),
          el("p", { class: "muted", text: "DropTrace pings the internet around the clock and records every dropout, slowdown and where it happened, so you have evidence to show your ISP." }),
          el("ul", { class: "tips" },
            el("li", { text: "A few quick questions set it up. Everything can be changed later in Settings." }),
            el("li", { text: "Nothing is uploaded: the logs and reports stay on this computer." }),
            el("li", { text: "For the best evidence, use a wired connection and leave the computer on." }))];
        case 1: return [
          el("p", { class: "wz-title", text: "Your internet service" }),
          el("p", { class: "muted small", text: "Printed at the top of the fault report, so the ISP knows which service it's about. All optional." }),
          field("Account holder", input("CUSTOMER_NAME", { placeholder: "Your name" })),
          field("Provider", input("ISP_NAME", { placeholder: "Your ISP" })),
          field("Service number", input("SERVICE_ID", { placeholder: "On your bill" })),
          field("Connection", window.DT_connectionType(w.CONNECTION_TYPE, val => { w.CONNECTION_TYPE = val; })),
          field("Plan speed", el("div", { class: "row plan-speed" }, input("PLAN_DOWN", { placeholder: "100", "aria-label": "Plan download speed, Mbps" }), el("span", { class: "muted small", text: "down" }),
            input("PLAN_UP", { placeholder: "20", "aria-label": "Plan upload speed, Mbps" }), el("span", { class: "muted small", text: "up, Mbps" })))];
        case 2: return [
          el("p", { class: "wz-title", text: "Learn what's normal for your connection" }),
          el("p", { class: "muted small", text: "A measurement of about 5 minutes sets the latency and jitter limits for your line, instead of guessing." }),
          choice("measure", WZ_ICONS.gauge, "Measure my connection", "about 5 minutes", w.measure === "measure" ? measureState() : null),
          choice("standard", WZ_ICONS.sliders, "Use standard settings", "slow 150 ms · severe 400 ms · jitter 30 ms")];
        case 3: {
          const sev = (key, opts) => {
            const s = el("select", null, opts.map(([val, t]) => el("option", { value: val, selected: val === w[key] }, t)));
            s.addEventListener("change", () => { w[key] = s.value; });
            return s;
          };
          const levels = [["critical", "Critical only"], ["high", "High and critical"], ["medium", "Medium and worse"], ["low", "Low and worse"], ["info", "Everything"], ["off", "Off"]];
          const secrets = {};
          for (const f of ["URL", "TOKEN", "PASSWORD"]) secrets[f] = (settings.secrets || {})["ALERT_1_" + f] || "not set";
          const open = () => window.DT_channelDialog({ n: 1, vals: Object.assign({}, v, w.channel || {}), saved: v, secrets, base: Object.assign({}, v, w.channel || {}),
            typed: w.channel ? Object.fromEntries(["URL", "TOKEN", "PASSWORD"].filter(f => w.channel["ALERT_1_" + f]).map(f => [f, w.channel["ALERT_1_" + f]])) : {},
            onApply: ch => { w.channel = ch; draw(); } });
          const ch = w.channel || {};
          let alerts;
          if (channels.length) alerts = el("div", { class: "muted small", text: "Alerts go to " + channels.length + " channel" + (channels.length === 1 ? "" : "s") + " already: change them in Settings, Alerts." });
          else if (w.channel) alerts = el("div", { class: "row" },
            el("span", { text: (ch.ALERT_1_NAME || ch.ALERT_1_TYPE) + " (" + (ch.ALERT_1_TYPE === "email" ? "email" : ch.ALERT_1_TYPE) + ")" }),
            el("button", { class: "btn small-btn", onclick: open }, "Edit"),
            el("button", { class: "link-btn small", onclick: () => { w.channel = null; draw(); } }, "Remove"));
          else alerts = el("button", { class: "btn", onclick: open }, "Add an alert channel…");
          return [
            el("p", { class: "wz-title", text: "How should it tell you?" }),
            el("p", { class: "muted small", text: "Every event is logged either way. These decide which ones interrupt you." }),
            field("Notifications", sev("NOTIFY_SEVERITY", levels)),
            field("Alerts", alerts),
            el("div", { class: "muted small", text: "Optional: alerts to your phone or inbox, through ntfy, Discord, Slack, Gotify, a JSON webhook or email. They wait in a queue during a dropout. Up to five channels, in Settings." }),
            updateCheck()];
        }
      }
    }

    async function finish(btn) {
      const values = {};
      for (const k of ["CUSTOMER_NAME", "ISP_NAME", "SERVICE_ID", "CONNECTION_TYPE", "PLAN_DOWN", "PLAN_UP", "NOTIFY_SEVERITY", "UPDATE_CHECK"]) values[k] = w[k].trim();
      if (w.channel) Object.assign(values, w.channel); // its secrets only as typed: they're never shown
      if (w.measure === "standard") Object.assign(values, { LATENCY_HIGH: "150", LATENCY_SEVERE: "400", JITTER_HIGH: "30", DYNAMIC_SETUP: "off" });
      else Object.assign(values, { LATENCY_HIGH: "auto", LATENCY_SEVERE: "auto", JITTER_HIGH: "auto", DYNAMIC_SETUP: "on" });
      btn.disabled = true;
      const r = await NT.native("save-settings", { values }).catch(e => ({ error: e.message }));
      btn.disabled = false;
      if (r.errors) { toast("Check: " + Object.entries(r.errors).map(([k, e]) => k + " " + e).join("; "), "bad"); return; }
      if (r.error) { toast("Not saved: " + r.error, "bad"); return; }
      if (r.cancelled) { toast("Not saved: the administrator prompt was cancelled or refused", ""); return; }
      toast(r.nothing ? "All set" : "Saved. You're all set.", "good");
      m.close();
      document.dispatchEvent(new CustomEvent("nt-settings-saved"));
      refreshStatus();
    }

    function draw() {
      const last = w.step === STEPS.length - 1;
      const next = el("button", { class: "btn primary", onclick: e => (last ? finish(e.currentTarget) : (w.step++, draw())) }, last ? "Finish" : w.step ? "Next" : "Get started");
      m.box.replaceChildren(dots(), el("div", { class: "wz-body" }, stepBody()),
        el("div", { class: "dlg-btns" },
          w.step ? el("button", { class: "btn", onclick: () => { w.step--; draw(); } }, "Back") : null,
          el("span", { class: "grow" }),
          el("button", { class: "link-btn", onclick: m.close }, "Skip setup"), next));
      const first = m.box.querySelector(".wz-body input, .wz-body select");
      if (first) first.focus();
    }
    tick = setInterval(() => { if (w.step === 2 && w.measure === "measure") draw(); }, 2000);
    draw();
  };

  /* ---------- start-up ---------- */

  async function maybeWelcome() {
    if (!inApp() || state.status.web_page) return; // the wizard is the desktop app's
    let r;
    try { r = await NT.get("/app/wizard"); } catch (e) { return; }
    userMode = !!r.user_mode;
    if (r.show && (NT.inApp || /[?&]wizard\b/.test(location.search))) window.openWizard(true);
  }

  // The service restarting (after `droptrace set`, or a settings change made
  // elsewhere) may have turned a provider on or off: the card follows (#76).
  let seenStart = 0, seenEnded;
  document.addEventListener("nt-status", () => {
    const started = state.status && state.status.started;
    if (started && seenStart && started !== seenStart) loadSpeedTests();
    // A test this page didn't ask for, a scheduled one say, began or ended.
    const st = state.status || {};
    if (st.speed_running && !st.stale && inApp() && !(speed.job && speed.job.state === "running")) pollSpeed();
    if (started === seenStart && seenEnded !== undefined && (st.speed_ended || 0) !== seenEnded && !(speed.job && speed.job.state === "running")) loadSpeedTests();
    if (started) { seenStart = started; seenEnded = st.speed_ended || 0; }
    renderSpeed();
  });
  window.addEventListener("load", () => {
    const wait = () => (state.status ? (maybeWelcome(), loadSpeedTests(), inApp() && pollSpeed()) : setTimeout(wait, 300));
    wait();
  });
})();
