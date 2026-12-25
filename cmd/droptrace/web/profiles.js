/* DropTrace: profiles. Separate settings and logs for each network this
   computer is used on (a laptop at home, at work, on a hotspot). One profile
   is monitored at a time; the window can show any of them. The server's web
   page shows the profile it's monitoring; while it may save (WEB_SETTINGS,
   #80) it can also make, monitor, rename and delete them, but not show
   another, import, remember a network, rename the one being monitored
   (unless it's an automatic one being named) or delete logs. */
"use strict";

(function () {
  const NAME_RE = /^[A-Za-z0-9_][A-Za-z0-9_-]{0,31}$/;
  const RESERVED = /^(con|prn|aux|nul|com[0-9]|lpt[0-9])$/i;
  const MAX_NETWORKS = 32; // config.MaxNetworks
  const ICON = '<svg viewBox="0 0 24 24" class="ic" aria-hidden="true"><path d="M3 9.5a13 13 0 0 1 18 0M6.5 13a8 8 0 0 1 11 0M10 16.5a3 3 0 0 1 4 0" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round"/><circle cx="12" cy="19.5" r="1.3" fill="currentColor"/></svg>';

  const profiles = () => (state.status && state.status.profiles) || [];
  const shown = () => (state.status && state.status.profile) || "";
  const active = () => (state.status && state.status.active_profile) || "";
  const automatic = p => ((state.status && state.status.automatic) || []).includes(p);
  // asking is the automatic profile being monitored while it can still be
  // added to another one (#118), or "".
  const asking = () => (state.status && state.status.auto && state.status.auto.prompt) || "";
  const web = () => !!(state.status && state.status.web_page);

  // nameProblem says what's wrong with a name, or "" when it's fine.
  function nameProblem(name, except) {
    if (!name) return "Give it a name.";
    if (!NAME_RE.test(name)) return name.length > 32 ? "At most 32 characters." : "Letters, numbers, - and _ only, not starting with -.";
    if (RESERVED.test(name)) return "Windows keeps that name for itself: pick another.";
    if (name.toLowerCase() === "default") return "\"default\" is always there: pick another name.";
    const taken = profiles().find(p => p.toLowerCase() === name.toLowerCase() && p !== except);
    if (taken) return "There's already a profile called " + taken + ".";
    return "";
  }

  // A text box that only takes the characters a profile name can have, so
  // nothing typed or pasted can make a bad folder name.
  function nameInput(value, oninput) {
    const i = el("input", { type: "text", value: value || "", maxlength: "32", class: "wide", spellcheck: "false", autocomplete: "off",
      placeholder: "e.g. Home, Work, Phone-hotspot", "aria-label": "Profile name" });
    i.addEventListener("input", () => {
      const clean = i.value.replace(/[^A-Za-z0-9_-]/g, "").replace(/^-+/, "");
      if (clean !== i.value) {
        const at = Math.max(0, i.selectionStart - (i.value.length - clean.length));
        i.value = clean;
        i.setSelectionRange(at, at);
      }
      oninput(i.value);
    });
    return i;
  }

  function dialog(title, body, buttons) {
    const box = el("div", { class: "card dlg dlg-narrow", role: "dialog", "aria-modal": "true" },
      el("div", { class: "card-head" }, el("h2", { text: title })), body,
      el("div", { class: "dlg-btns" }, buttons));
    const back = el("div", { class: "dlg-back", onclick: e => { if (e.target === back) close(); } }, box);
    const onKey = e => { if (e.key === "Escape") close(); };
    function close() { document.removeEventListener("keydown", onKey); back.remove(); }
    document.addEventListener("keydown", onKey);
    document.body.append(back);
    const first = box.querySelector("input, select, button.primary");
    if (first) first.focus();
    return { box, close };
  }

  // run sends one change to the app (which asks for an administrator on a
  // system install) and refreshes everything shown.
  async function run(args, okText) {
    const was = state.status && state.status.started;
    let r;
    try { r = await NT.native("profile", args); } catch (e) { r = { error: e.message }; }
    if (r.cancelled) return false;
    if (r.error) { toast(r.error, "bad"); return false; }
    if (okText) toast(okText, "good");
    if (r.restarting && web() && !await waitForService(was)) toast("The service hasn't come back yet. If the page stays unreachable, check it on the computer: droptrace status", "bad");
    await reloadAll();
    return true;
  }

  async function view(name) {
    try { await NT.post("/app/profile/view", { name }); } catch (e) { toast(e.message, "bad"); return; }
    await reloadAll();
  }

  // Everything on the page came from the old profile: read it all again.
  async function reloadAll() {
    state.ovReport = null;
    state.dtReport = null;
    await refreshStatus();
    if (window.resetSettings) window.resetSettings();
    if (window.loadSpeedTests) window.loadSpeedTests();
    showTab();
  }

  /* ---------- the header button ---------- */

  window.renderProfileButton = function (s) {
    let b = $("#profile-btn");
    const list = s.profiles || [];
    if (!list.length || !canChange(s)) { if (b) b.hidden = true; return; }
    if (!b) {
      b = el("button", { class: "profile-btn", id: "profile-btn", title: "Profiles: settings and logs for each network", onclick: openProfiles });
      $(".top-right").prepend(b);
    }
    b.hidden = false;
    const other = s.profile && s.profile !== s.active_profile;
    b.classList.toggle("other", !!other);
    b.innerHTML = ICON + " ";
    b.append(el("span", { text: s.profile || "default" }));
    if (other) b.append(el("span", { class: "profile-sub", text: "not monitored" }));
  };

  /* ---------- the banner when another profile is shown ---------- */

  window.profileBanner = function (s) {
    if (!s.profile || !s.active_profile || s.profile === s.active_profile) return null;
    return {
      title: "Showing " + s.profile + ", which isn't being monitored",
      sub: "DropTrace is monitoring " + s.active_profile + ". This is " + s.profile + "'s history, settings and exports. Switch when this computer is on " + s.profile + "'s network.",
      side: [
        el("button", { class: "btn", onclick: () => view("") }, "Show " + s.active_profile),
        el("button", { class: "btn primary", onclick: () => confirmUse(s.profile) }, "Monitor " + s.profile)],
    };
  };

  // networkBanner: the router isn't one of the monitored profile's networks
  // (#15). The desktop apps offer to switch or to remember it; the web page
  // only says so.
  window.networkBanner = function (s) {
    const n = s.network;
    if (!n || !n.wrong || !s.profile || s.viewer) return null;
    const p = s.profile;
    let router = n.router + " (MAC " + n.mac + (n.wifi ? ", Wi-Fi " + n.wifi : "") + ")";
    let sub = "The router here, " + router + ", isn't one " + p + " has been used on. Recording carries on, into " + p + "'s logs.";
    if (n.match) sub += " " + n.match + " has been used on it.";
    const side = [];
    if ((s.profiles || []).length && canChange(s)) { // as for the profile button
      if (n.match) side.push(el("button", { class: "btn primary", onclick: () => confirmUse(n.match) }, "Switch to " + n.match));
      if (!s.web_page) side.push(el("button", { class: "btn" + (n.match ? "" : " primary"), onclick: () => confirmRemember(p, router, n.count) }, "Remember for " + p));
      if (!s.auto_switch && !s.auto_switch_no) side.push(el("button", { class: "btn", onclick: offerAuto }, "Switch automatically…"));
    }
    return { title: "Not " + p + "'s network", sub, side: side.length ? [el("div", { class: "row" }, side)] : [] };
  };

  function confirmRemember(name, router, count) {
    const d = dialog("Remember this network for " + name + "?", el("div", { class: "dlg-body" },
      el("p", { text: name + " then treats the router " + router + " as one of its own networks, as for a new router or a second one at the same place. Recording carries on as now." }),
      el("p", { class: "muted small", text: "A profile remembers up to " + MAX_NETWORKS + " networks" + (count >= MAX_NETWORKS ? " (it has them all: clear them first with droptrace profile network forget " + name + ")" : "") + ". It asks for an administrator on a system install." })), [
      el("button", { class: "btn", onclick: () => d.close() }, "Cancel"),
      el("button", { class: "btn primary", onclick: async ev => {
        ev.target.disabled = true;
        if (await run({ action: "remember", name }, name + " remembers this network.")) d.close();
        else ev.target.disabled = false;
      } }, "Remember")]);
  }

  /* ---------- switching automatically (#118) ---------- */

  // autoRow is the switch for it, with what it does.
  function autoRow() {
    const s = state.status || {};
    if (s.viewer) return null;
    let on = !!s.auto_switch;
    const no = s.auto_switch_no || "";
    const b = el("button", { class: "switch" + (on ? " on" : ""), role: "switch", "aria-checked": String(on), "aria-label": "Switch profiles automatically",
      disabled: (no && !on) || null, onclick: async () => {
        b.disabled = true;
        if (await run({ action: "auto", on: !on }, on ? "Profiles are switched only by you." : "Profiles switch when the network changes.")) on = !on;
        b.disabled = false;
        b.classList.toggle("on", on);
        b.setAttribute("aria-checked", String(on));
      } }, el("span", { class: "knob" }));
    return el("div", { class: "profile-auto" }, b, el("div", null, el("b", { text: "Switch automatically when the network changes" }),
      el("div", { class: "muted small", text: no ? "Not available here: " + no + "." :
        "Monitors the profile that has been used on the network's router. A network no profile knows gets a new profile, which you can name or add to another one. For the whole computer." })));
  }

  function offerAuto() {
    const d = dialog("Switch profiles automatically?", el("div", { class: "dlg-body" }, autoRow()), [
      el("button", { class: "btn primary", onclick: () => d.close() }, "Close")]);
  }

  // autoBanner: a network no profile knew, with what to do about its new
  // profile; or results held apart while the router is identified.
  let later = ""; // the automatic profile put off with Later (the desktop windows have no sessionStorage)
  window.autoBanner = function (s) {
    const a = s.auto;
    if (!a || s.viewer) return null;
    const can = (s.profiles || []).length && canChange(s);
    if (a.prompt && a.prompt === s.profile && later !== a.prompt) {
      const side = can ? [el("div", { class: "row" },
        el("button", { class: "btn", onclick: () => { later = a.prompt; refreshStatus(); } }, "Later"),
        el("button", { class: "btn", onclick: () => openAddTo(a) }, "Add to a profile…"),
        el("button", { class: "btn primary", onclick: () => openRename(a.prompt) }, "Name it…"))] : [];
      return { title: "New network: recording to " + a.prompt, side,
        sub: (a.no_router ? "This network's router couldn't be identified" : "No profile had been used on this network") + ", so its results have a profile of their own. " +
          (a.suggest ? a.suggest + " has been used on Wi-Fi with the same name. " : "") + "It can be added to another profile only until the computer leaves this network." };
    }
    if (a.hold && s.now - a.hold > 15) {
      return { title: "Working out which network this is", side: [],
        sub: "Since " + fmtClockS(a.hold) + " (" + a.hold_why + ") results are kept apart, and go in the right profile's logs once the router is identified. Recording and alerts carry on; the history below stops there until then." };
    }
    if (a.warn) return { title: "The firewall still has another profile's web page settings", sub: a.warn, side: [] };
    return null;
  };

  function openAddTo(a) {
    const others = profiles().filter(p => p !== a.prompt);
    const to = el("select", { "aria-label": "Add to" }, others.map(p => el("option", { value: p, text: p, selected: p === (a.suggest || others[0]) || null })));
    const d = dialog("Add " + a.prompt + " to another profile", el("div", { class: "dlg-body" },
      el("div", { class: "dlg-field" }, el("label", { text: "Add to" }), to),
      el("p", { text: "Everything recorded in " + a.prompt + " goes on the end of that profile's logs, with its speed tests and Diagnostics entries. That profile is monitored from now on, and remembers this network. " + a.prompt + " is then removed." }),
      el("p", { class: "muted small", text: "This can't be undone. " + (web() ? "The service restarts: the page comes back once it has." : "The service restarts, so it asks for an administrator on a system install.") })), [
      el("button", { class: "btn", onclick: () => d.close() }, "Cancel"),
      el("button", { class: "btn primary", onclick: async ev => {
        ev.target.disabled = true;
        if (await run({ action: "merge", name: to.value }, a.prompt + " was added to " + to.value + ".")) d.close();
        else ev.target.disabled = false;
      } }, "Add")]);
  }

  // The automatic profiles nobody named, to delete the ones picked.
  function openTidy() {
    const picks = profiles().filter(p => automatic(p) && p !== active()).map(p => ({ p, box: el("input", { type: "checkbox" }) }));
    const logs = el("input", { type: "checkbox" });
    const go = el("button", { class: "btn primary", disabled: true, onclick: async () => {
      go.disabled = true;
      const names = picks.filter(x => x.box.checked).map(x => x.p);
      let ok = true;
      if (web()) for (const name of names) ok = ok && await run({ action: "delete", name }, "Deleted " + name + ".");
      else ok = await run({ action: "delete", names, logs: logs.checked }, "Deleted " + (names.length === 1 ? names[0] : names.length + " profiles") + ".");
      if (ok) d.close(); else go.disabled = false;
    } }, "Delete");
    for (const x of picks) x.box.addEventListener("change", () => { go.disabled = !picks.some(y => y.box.checked); });
    const d = dialog("Delete automatic profiles", el("div", { class: "dlg-body" },
      el("div", { class: "profile-list" }, picks.map(x => el("label", { class: "profile-row pick" }, x.box, el("b", { text: x.p })))),
      web() ? el("p", { class: "muted small", text: "Their settings are deleted. Their logs are kept (they're evidence: only the computer itself can delete them)." })
        : el("label", { class: "row" }, logs, el("span", { text: "Also delete their logs (the evidence). This can't be undone." }))), [
      el("button", { class: "btn", onclick: () => d.close() }, "Cancel"), go]);
  }

  /* ---------- the profiles dialog ---------- */

  function openProfiles() {
    const list = el("div", { class: "profile-list" });
    const d = dialog("Profiles", el("div", { class: "dlg-body" },
      el("div", { class: "muted small", text: "Each profile has its own settings and logs, so a laptop used on several networks keeps each network's evidence apart. One is monitored at a time." }),
      autoRow(), list), [
      el("button", { class: "btn", onclick: () => { d.close(); openNew(); } }, "New profile"),
      web() ? null : el("button", { class: "btn", title: "A new profile from a Viewer export: another computer's settings and logs", onclick: () => { d.close(); openImport(); } }, "Import…"),
      el("button", { class: "btn primary", onclick: () => d.close() }, "Close")]);
    const all = profiles(), auto = all.filter(automatic);
    for (const p of [...all.filter(p => !automatic(p)), ...auto]) {
      if (p === auto[0]) {
        list.append(el("div", { class: "row profile-group" }, el("span", { class: "muted small", text: "Automatic: for new networks, not named yet" }),
          auto.some(p => p !== active()) ? el("button", { class: "btn small-btn", onclick: () => { d.close(); openTidy(); } }, "Delete…") : null));
      }
      const isActive = p === active(), isShown = p === shown();
      const btns = [];
      if (!isShown && !web()) btns.push(el("button", { class: "btn small-btn", onclick: () => { d.close(); view(isActive ? "" : p); } }, "Show"));
      if (!isActive) btns.push(el("button", { class: "btn small-btn", onclick: () => { d.close(); confirmUse(p); } }, "Monitor"));
      if (p !== "default") {
        if (p === asking()) btns.push(el("button", { class: "btn small-btn", onclick: () => { d.close(); openAddTo(state.status.auto); } }, "Add to…"));
        if (!isActive || !web() || automatic(p)) btns.push(el("button", { class: "btn small-btn", onclick: () => { d.close(); openRename(p); } }, automatic(p) ? "Name" : "Rename"));
        if (!isActive) btns.push(el("button", { class: "btn small-btn", onclick: () => { d.close(); openDelete(p); } }, "Delete"));
      }
      list.append(el("div", { class: "profile-row" + (isShown ? " shown" : "") },
        el("div", { class: "profile-name" }, el("b", { text: p }),
          isActive ? el("span", { class: "badge live-ok", text: "monitored" }) : null,
          isShown ? el("span", { class: "badge", text: "showing" }) : null),
        el("div", { class: "row" }, btns)));
    }
  }

  function confirmUse(name) {
    const d = dialog("Monitor " + name + "?", el("div", { class: "dlg-body" },
      el("p", { text: "The service stops monitoring " + active() + " and starts monitoring " + name + ", with " + name + "'s settings and logs. Do this when the computer is on " + name + "'s network: anything recorded goes into " + name + "'s evidence." }),
      el("p", { class: "muted small", text: web() ? "This restarts the service: the page comes back once it has." : "This restarts the service, so it asks for an administrator on a system install." })), [
      el("button", { class: "btn", onclick: () => d.close() }, "Cancel"),
      el("button", { class: "btn primary", onclick: async ev => {
        ev.target.disabled = true;
        if (await run({ action: "use", name }, "Now monitoring " + name + ".")) d.close();
        else ev.target.disabled = false;
      } }, "Monitor " + name)]);
  }

  function openNew() {
    let name = "";
    const err = el("div", { class: "field-err small" });
    const from = el("select", { "aria-label": "Start from" },
      el("option", { value: "", text: web() ? "The standard settings, with this web page's" : "The standard settings" }),
      profiles().map(p => el("option", { value: p, text: p + "'s settings", selected: p === shown() || null })));
    const create = el("button", { class: "btn primary", disabled: true, onclick: async () => {
      create.disabled = true;
      const ok = await run({ action: "new", name, from: from.value }, "Made the profile " + name + ".");
      if (!ok) { create.disabled = false; return; }
      d.close();
      if (!web()) afterNew(name); // the web page shows only the profile being monitored
      else if (canOffer()) offerAuto();
    } }, "Make it");
    const input = nameInput("", v => { name = v; const p = nameProblem(v); err.textContent = v ? p : ""; create.disabled = !!p; });
    input.addEventListener("keydown", e => { if (e.key === "Enter" && !create.disabled) create.click(); });
    const d = dialog("New profile", el("div", { class: "dlg-body" },
      el("div", { class: "dlg-field" }, el("label", { text: "Name" }), el("div", null, input, err)),
      el("div", { class: "dlg-field" }, el("label", { text: "Start from" }), from),
      el("div", { class: "muted small", text: "Letters, numbers, - and _ only. It gets its own log folder and its own baseline; nothing is monitored with it until you switch to it." +
        (web() ? " From the web page, the standard settings keep this page's own (its port, HTTPS and login), so you can monitor the new profile from here and come back." : "") })), [
      el("button", { class: "btn", onclick: () => d.close() }, "Cancel"), create]);
  }

  // canOffer: a second profile is when switching automatically starts to be useful.
  const canOffer = () => state.status && !state.status.auto_switch && !state.status.auto_switch_no;

  // A new profile is shown straight away: offer to set it up for its network.
  function afterNew(name) {
    const d = dialog("Set up " + name + "?", el("div", { class: "dlg-body" },
      el("p", { text: "The window now shows " + name + ". The Welcome wizard can fill in its service details (for the ISP report) and how to set its limits. Its baseline is measured once it's being monitored." }),
      canOffer() ? autoRow() : null), [
      el("button", { class: "btn", onclick: () => d.close() }, "Later"),
      el("button", { class: "btn", onclick: () => { d.close(); confirmUse(name); } }, "Monitor it now"),
      window.openWizard ? el("button", { class: "btn primary", onclick: () => { d.close(); window.openWizard(); } }, "Welcome wizard") : null]);
  }

  /* Import…: a Viewer export (from another computer, or this one before a
     reinstall) becomes a new profile, as droptrace import does (#32). The app
     opens the file first, as this user, so anything that isn't an export is
     refused before an administrator is asked. */
  async function openImport() {
    let r;
    try { r = await NT.native("import-pick", {}); } catch (e) { r = { error: e.message }; }
    if (r.cancelled) return;
    if (r.error) { toast(r.error, "bad"); return; }
    let name = r.name || "";
    const err = el("div", { class: "field-err small" });
    const go = el("button", { class: "btn primary", onclick: async () => {
      go.disabled = true;
      let res;
      try { res = await NT.native("profile", { action: "import", name }); } catch (e) { res = { error: e.message }; }
      if (res.cancelled) { go.disabled = false; return; }
      if (res.error) { toast(res.error, "bad"); go.disabled = false; return; }
      d.close();
      await reloadAll();
      afterImport(name, r.summary, res.timezone);
    } }, "Import");
    const check = v => { const p = nameProblem(v); err.textContent = p; go.disabled = !!p; };
    const input = nameInput(name, v => { name = v; check(v); });
    input.addEventListener("keydown", e => { if (e.key === "Enter" && !go.disabled) go.click(); });
    check(name);
    const d = dialog("Import " + r.file, el("div", { class: "dlg-body" },
      el("p", { text: r.summary + "." }),
      el("div", { class: "dlg-field" }, el("label", { text: "New profile" }), el("div", null, input, err)),
      el("div", { class: "muted small", text: "It gets the export's settings and its logs, byte for byte, each checked against the export's list of files. " +
        "A Viewer export never holds the web page's settings, the webhook or passwords. " +
        (r.zone ? "Its times show in " + r.zone + ", as recorded. " : "") +
        "Nothing is monitored with it until you switch to it. It asks for an administrator on a system install." })), [
      el("button", { class: "btn", onclick: () => d.close() }, "Cancel"), go]);
  }

  function afterImport(name, summary, zone) {
    const d = dialog("Imported " + name, el("div", { class: "dlg-body" },
      el("p", { text: "The window now shows " + name + ": " + summary + "." }),
      el("p", { text: "Its settings came too, except the web page's settings, the webhook and passwords: a Viewer export never holds them." +
        (zone ? " Its times show in " + zone + ", as recorded (Time zone for logs in its settings)." : "") })), [
      el("button", { class: "btn", onclick: () => { d.close(); confirmUse(name); } }, "Monitor it here"),
      el("button", { class: "btn primary", onclick: () => d.close() }, "Close")]);
  }

  function openRename(old) {
    let name = old;
    const naming = automatic(old); // it may keep the name it has
    const err = el("div", { class: "field-err small" });
    const go = el("button", { class: "btn primary", disabled: !naming, onclick: async () => {
      go.disabled = true;
      if (await run({ action: "rename", name: old, to: name }, name === old ? old + " keeps its name." : "Renamed " + old + " to " + name + ".")) d.close();
      else go.disabled = false;
    } }, naming ? "Save" : "Rename");
    const input = nameInput(old, v => { name = v; const p = v === old ? "" : nameProblem(v, old); err.textContent = p; go.disabled = !!p || (v === old && !naming); });
    input.addEventListener("keydown", e => { if (e.key === "Enter" && !go.disabled) go.click(); });
    const d = dialog((naming ? "Name " : "Rename ") + old, el("div", { class: "dlg-body" },
      el("div", { class: "dlg-field" }, el("label", { text: "New name" }), el("div", null, input, err)),
      el("div", { class: "muted small", text: "Its config and log folders are renamed too." + (old === active() ? " The service restarts to pick up the new name." : "") })), [
      el("button", { class: "btn", onclick: () => d.close() }, "Cancel"), go]);
  }

  function openDelete(name) {
    const logs = el("input", { type: "checkbox", id: "del-logs" });
    const d = dialog("Delete " + name + "?", el("div", { class: "dlg-body" },
      web() ? el("p", { text: "This deletes " + name + "'s settings. Its logs are kept (they're evidence: only the computer itself can delete them); a new profile with the same name would pick them up again." })
        : el("p", { text: "This deletes " + name + "'s settings. Its logs are kept unless you tick the box below; a new profile with the same name would pick them up again." }),
      web() ? null : el("label", { class: "row", for: "del-logs" }, logs, el("span", { text: "Also delete its logs (the evidence). This can't be undone." }))), [
      el("button", { class: "btn", onclick: () => d.close() }, "Cancel"),
      el("button", { class: "btn primary", onclick: async ev => {
        ev.target.disabled = true;
        if (await run({ action: "delete", name, logs: logs.checked }, "Deleted " + name + ".")) d.close();
        else ev.target.disabled = false;
      } }, "Delete")]);
  }
})();
