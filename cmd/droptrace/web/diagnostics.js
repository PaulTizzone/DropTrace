/* The Diagnostics tab (#100): the person's own account of what they tried
   and what was going on, as a history. The form adds an entry (or edits
   one); the history lists them, newest first by when they happened, with
   Edit and Delete. The monitor saves every change (the page only asks), so
   the evidence log notes each one. Read-only in the Viewer, and on the web
   page unless it may save (WEB_SETTINGS and its login). Nothing here says
   an entry caused anything: it's shown as the person's note.
   Photos (#106): up to four an entry, each sent on its own after the entry
   (the first with a new entry, so one can be just a photo). The monitor
   keeps a copy without EXIF; the page shows them as data: URLs.
   An entry from an older DropTrace (#131) is shown in its own words, with
   Upgrade in place of Edit: the wizard goes through them one at a time, the
   entry as it is beside the form filled in from it, and saves each one the
   person has checked. */
"use strict";

(function () {
  const root = () => $("#diag-root");
  let data = null;     // the last GET /api/diagnostics
  let editing = null;  // the entry being edited, or null for a new one
  let wizard = null;   // while upgrading: { ids: the old entries', at }

  async function load() {
    try {
      data = await NT.get("/api/diagnostics");
    } catch (e) {
      root().replaceChildren(el("div", { class: "empty-note", text: "The entries can't be read: " + e.message }));
      return;
    }
    if (!data.entries) data.entries = [];
    render();
  }
  window.loadDiagnostics = load;
  // The page may have opened on this tab before this script loaded.
  if (document.getElementById("tab-diagnostics") && !document.getElementById("tab-diagnostics").hidden) load();


  function render() {
    const kids = [];
    kids.push(el("div", { class: "card" },
      el("div", { class: "card-head" }, el("h2", { text: "Diagnostics" })),
      el("p", { class: "muted small", text: "Your own record of what you tried and what was going on: the steps the ISP's help desk asks about, the weather, what the indicators showed, your contact with the ISP. Fill in only what applies. The fault report shows the latest in full and the earlier ones as a line each, and every export carries them all, always as your own account, apart from what DropTrace measured. An entry with a time is shown beside the incidents it overlaps." })));
    if (data.hidden) {
      kids.push(el("div", { class: "card" }, el("p", { class: "muted", text: data.why })));
      root().replaceChildren(...kids);
      return;
    }
    if (data.error) kids.push(el("div", { class: "note bad", text: data.error }));
    if (data.locked) kids.push(el("div", { class: "note", text: data.locked }));
    if (wizard) findStep();
    if (data.can_edit && wizard) { root().replaceChildren(...kids, upgradeStep()); return; }
    const old = data.can_edit ? data.entries.filter(e => e.upgraded) : [];
    if (old.length) kids.push(el("div", { class: "note diag-old" },
      el("span", { text: (old.length === 1 ? "1 entry is" : old.length + " entries are") + " from an older DropTrace, and can be brought into the new layout. You check each one before it's saved. Until then " + (old.length === 1 ? "it stays" : "they stay") + " as " + (old.length === 1 ? "it is" : "they are") + ", in the reports too." }),
      el("button", { class: "btn small-btn", type: "button", onclick: () => startWizard(old.map(e => e.id).reverse()) }, old.length === 1 ? "Upgrade it…" : "Upgrade them…")));
    if (data.can_edit) kids.push(form());
    else if (data.why) kids.push(el("div", { class: "note", text: data.why }));
    if (!data.locked) kids.push(history());
    root().replaceChildren(...kids);
  }

  /* ---------- the form ---------- */

  // form is the card that adds an entry, edits one, or (with up, the old
  // entry) saves its upgrade: filled in from it, for the person to check.
  function form(up) {
    const e = up ? Object.assign({}, up.upgraded, { when_at: up.when_at, until_at: up.until_at }) : editing || {};
    const from = up || editing; // the entry it changes, or null
    const ch = data.choices;
    const lim = ch.limits;
    const [nowDay, nowTime] = (data.now || "").split("T");
    const [wDay, wTime] = e.when_at ? e.when_at.split("T") : [nowDay, nowTime];
    const [uDay, uTime] = e.until_at ? e.until_at.split("T") : ["", ""];
    const whenDay = el("input", { type: "date", value: wDay || "", max: nowDay, "aria-label": "Date" });
    const whenTime = el("input", { type: "time", value: wTime || "", "aria-label": "Time" });
    const period = el("input", { type: "checkbox", checked: !!e.until_at || null });
    const untilDay = el("input", { type: "date", value: uDay || wDay || "", max: nowDay, "aria-label": "Until: date" });
    const untilTime = el("input", { type: "time", value: uTime, "aria-label": "Until: time" });
    const untilRow = el("div", { class: "row", hidden: !e.until_at || null }, el("span", { class: "muted small", text: "until" }), untilDay, untilTime);
    period.addEventListener("change", () => { untilRow.hidden = !period.checked; });

    const ticks = (list, picked, name) => el("div", { class: "checks" }, list.map(c =>
      el("label", { class: "check-item" }, el("input", { type: "checkbox", name, value: c.ID, checked: (picked || []).includes(c.ID) || null }), c.Label)));
    const text = (value, max, placeholder, cls) => el("input", { type: "text", value: value || "", maxlength: max, placeholder: placeholder || "", class: cls || "wide" });
    const by = el("select", { "aria-label": "Who did it" }, ch.by.map(c => el("option", { value: c.ID, text: c.Label, selected: e.by === c.ID || null })));
    const steps = stepRows(e.tried || []);
    const conds = ticks(ch.conditions, e.conditions, "conditions");
    const condsOther = text(e.conditions_other, lim.short, "Anything else going on");
    const reported = el("input", { type: "checkbox", checked: !!e.isp_reported || null });
    const ref = text(e.isp_ref, lim.ref, "Reference or ticket number (optional)", "");
    const lineTest = el("input", { type: "checkbox", checked: !!e.line_test || null });
    const lineNotes = text(e.line_test_notes, lim.text, "Who ran it and what it found (optional)");
    const indicators = text(e.indicators, lim.text, "For example: the optical light was red");
    const notes = el("textarea", { rows: 4, maxlength: lim.notes, class: "wide", placeholder: "Anything else worth noting" });
    notes.value = e.notes || "";
    const compare = el("input", { type: "checkbox", checked: !!e.compare || null });
    const err = el("div", { class: "set-error", role: "alert" });
    const photos = photoPicker(e, lim);

    const field = (label, help, ...controls) => el("div", { class: "set-field" },
      el("div", { class: "set-label" }, el("label", { text: label }), help ? el("div", { class: "set-help muted small", text: help }) : null),
      el("div", { class: "set-control" }, ...controls));
    const picked = box => $$("input:checked", box).map(i => i.value);

    async function save(btn) {
      err.textContent = "";
      const day = whenDay.value, time = whenTime.value;
      if (!day || !time) { err.textContent = "Give the date and the time."; return; }
      if (photos.busy()) { err.textContent = "Wait for the photos to finish loading."; return; }
      const missing = steps.missing();
      if (missing) { err.textContent = missing; return; }
      const change = { op: up ? "upgrade" : editing ? "edit" : "add", entry: {
        by: by.value, tried: steps.value(), conditions: picked(conds), conditions_other: condsOther.value,
        isp_reported: reported.checked, isp_ref: ref.value, line_test: lineTest.checked,
        line_test_notes: lineNotes.value, indicators: indicators.value, notes: notes.value, compare: compare.checked } };
      change.when_at = day + " " + time;
      if (period.checked) {
        if (!untilDay.value || !untilTime.value) { err.textContent = "Give the date and the time it ended, or untick \"Over a period\"."; return; }
        change.until_at = untilDay.value + " " + untilTime.value;
      }
      const fresh = photos.added();
      if (from) {
        change.id = from.id;
        change.entry.photos = photos.kept();
      } else if (fresh.length) {
        const first = fresh.shift();
        change.photo = first.data;
        change.caption = first.caption;
      }
      const label = btn.textContent;
      btn.disabled = true;
      if (change.photo) btn.textContent = "Sending the photo…";
      const r = await send(change);
      if (r.error) { btn.disabled = false; btn.textContent = label; err.textContent = r.error; return; }
      if (r.cancelled) { btn.disabled = false; btn.textContent = label; return; }
      const id = from ? from.id : r.id;
      const failed = [];
      for (let i = 0; i < fresh.length; i++) {
        btn.textContent = "Sending photo " + (i + 1) + " of " + fresh.length + "…";
        const p = await send({ op: "photo", id, photo: fresh[i].data, caption: fresh[i].caption });
        if (p.error) failed.push(fresh[i].name + ": " + p.error);
      }
      btn.disabled = false;
      btn.textContent = label;
      if (failed.length) toast("The entry was saved, but not " + (failed.length === 1 ? "this photo" : "these photos") + ". " + failed.join(" "), "bad");
      else toast(up ? "Upgraded the entry." : editing ? "Saved your changes to the entry." : "Added the entry.", "good");
      editing = null;
      await load(); // the wizard goes on to the next one: this one isn't old now
      if (up) shownStep();
    }

    const saveBtn = el("button", { class: "btn primary", onclick: ev => save(ev.target) }, up ? "Save and go on" : editing ? "Save changes" : "Add entry");
    const buttons = el("div", { class: "row" }, saveBtn, up ? [
      el("button", { class: "btn", onclick: skipStep }, "Skip this one"),
      el("button", { class: "btn", onclick: () => { wizard = null; render(); } }, "Stop here")] : null,
      !up && editing ? el("button", { class: "btn", onclick: () => { editing = null; render(); } }, "Cancel") : null);
    return el("div", { class: "card", id: "diag-form" },
      el("div", { class: "card-head" }, el("h2", { text: up ? "After the upgrade" : editing ? "Edit the entry of " + editing.when_text : "New entry" })),
      el("p", { class: "muted small", text: "Times in " + ((state.status && state.status.tz) ? state.status.tz + ", " : "") + "the logs' time zone. Everything but the date is optional." }),
      field("When", "When it happened, or began.", el("div", { class: "row" }, whenDay, whenTime),
        el("label", { class: "check-item" }, period, "Over a period"), untilRow),
      field("Who did it", "You, or a technician who worked on the line or your equipment. The reports say which. Give each visit its own entry.", by),
      field("Steps tried, or work done", "A row for each: the device, and what was done to it or what happened to it. The ISP's help desk usually asks about the modem and router first.", steps.node),
      field("Conditions", "What was going on at the time. Noted as you saw it: DropTrace doesn't say it caused anything.", conds, condsOther),
      field("Support and tests", null, el("label", { class: "check-item" }, reported, "Reported it to the ISP"), ref,
        el("label", { class: "check-item" }, lineTest, "A line test was run"), lineNotes),
      field("Indicator status", "What the lights or screens showed, as you saw them: on the NTD, NTU or modem (the box where the line comes in), for example.", indicators),
      field("Notes", null, notes),
      field("Before and since", "For work on the line, say: did the figures change? It takes what's already logged, for the same length of time each side, from a day up to a week.",
        el("label", { class: "check-item" }, compare, "Show what was measured before and since this, here and in the fault report")),
      data.locked ? null : field("Photos", "Of the lights, a cable or the pit outside, say: JPEG or PNG, up to " + (lim.photos || 4) + ", " + Math.round((lim.photo_bytes || 10485760) / 1048576) + " MB each. They're kept without the location and camera details a phone adds, at most 2048 pixels across.", photos.node),
      err, buttons);
  }

  // stepRows is the steps tried: a row each of a device, an event that goes
  // with it, their own words where either is Other, and a note.
  function stepRows(tried) {
    const ch = data.choices, lim = ch.limits;
    const rows = (tried.length ? tried : [{}]).map(r => Object.assign({}, r));
    const list = el("div", { class: "step-rows" });
    const add = el("button", { class: "btn small-btn", type: "button", onclick: () => { rows.push({}); draw(); $("select", list.lastChild).focus(); } }, "Add a step");
    const blank = r => !r.device && !r.event && !(r.note || "").trim();
    function words(r, key, max, label) {
      const i = el("input", { type: "text", value: r[key] || "", maxlength: max, placeholder: label, "aria-label": label });
      i.addEventListener("input", () => { r[key] = i.value; });
      return i;
    }
    function row(r, n) {
      const pick = (label, first, choices, value, change) => {
        const s = el("select", { "aria-label": label + ", step " + (n + 1) }, el("option", { value: "", text: first }),
          choices.map(c => el("option", { value: c.ID, text: c.Label, selected: value === c.ID || null })));
        s.addEventListener("change", () => { change(s.value); draw(); const again = $$("select", list.children[n]).find(x => x.getAttribute("aria-label") === s.getAttribute("aria-label")); if (again) again.focus(); });
        return s;
      };
      const dev = ch.devices.find(d => d.ID === r.device);
      const events = dev ? ch.events.filter(e => dev.Events.includes(e.ID)) : [];
      const device = pick("Device", "Device…", ch.devices, r.device, v => {
        r.device = v;
        const d = ch.devices.find(x => x.ID === v);
        if (!d || !d.Events.includes(r.event)) r.event = ""; // only what goes with it
      });
      const event = pick("Event", dev ? "What was done, or happened…" : "Pick a device first", events, r.event, v => { r.event = v; });
      event.disabled = !dev;
      return el("div", { class: "step-row", role: "group", "aria-label": "Step " + (n + 1) }, device, event,
        r.device === "other" ? words(r, "device_other", lim.short, r.event === "other" ? "Which device, in your words (optional)" : "Which device, in your words") : null,
        r.event === "other" ? words(r, "event_other", lim.text, "What was done, or happened, in your words") : null,
        words(r, "note", lim.short, "Note (optional)"),
        el("button", { class: "icon-x", type: "button", title: "Remove this step", "aria-label": "Remove step " + (n + 1), onclick: () => { rows.splice(n, 1); if (!rows.length) rows.push({}); draw(); add.focus(); } }, "×"));
    }
    function draw() {
      list.replaceChildren(...rows.map(row));
      add.hidden = rows.length >= (lim.tried || 20);
    }
    draw();
    return {
      node: el("div", {}, list, el("div", { class: "row" }, add)),
      value: () => rows.filter(r => !blank(r)).map(r => ({ device: r.device || "", device_other: r.device_other || "", event: r.event || "", event_other: r.event_other || "", note: r.note || "" })),
      missing: () => {
        const i = rows.findIndex(r => !blank(r) && (!r.device || !r.event));
        if (i < 0) return "";
        return "Step " + (i + 1) + ": pick " + (rows[i].device ? "what was done to it, or what happened to it" : "the device") + ", or remove the step.";
      },
    };
  }

  /* ---------- upgrading old entries (#131) ---------- */

  function startWizard(ids) {
    wizard = { ids, at: 0 };
    editing = null;
    render();
    shownStep();
  }

  const stepEntry = () => data.entries.find(e => e.id === wizard.ids[wizard.at] && e.upgraded);
  // findStep passes over the ones that aren't old any more (just upgraded, or
  // changed or deleted elsewhere), and ends the wizard after the last.
  function findStep() {
    while (wizard.at < wizard.ids.length && !stepEntry()) wizard.at++;
    if (wizard.at >= wizard.ids.length) wizard = null;
  }
  function skipStep() {
    wizard.at++;
    render();
    shownStep();
  }
  // shownStep brings the step just drawn into view, or the tab when it's over.
  function shownStep() {
    const w = $("#diag-wizard");
    if (w) $("h2", w).focus({ preventScroll: true });
    (w || root()).scrollIntoView({ block: "start" });
  }

  function upgradeStep() {
    const e = stepEntry();
    const n = wizard.ids.length;
    return el("div", { id: "diag-wizard" },
      el("div", { class: "card" }, el("div", { class: "card-head" },
        el("h2", { tabindex: "-1", text: (n > 1 ? "Upgrade old entries: " + (wizard.at + 1) + " of " + n : "Upgrade an old entry") })),
        el("p", { class: "muted small", text: "The entry as it is, and how it would be. Check it, change anything you like, then save it: it replaces the old one. The ones you skip stay as they are, and you can come back to them any time." })),
      el("div", { class: "diag-compare" },
        el("div", { class: "card diag-before" }, el("div", { class: "card-head" }, el("h2", { text: "As it is now" })), el("b", { text: e.when_text }), entryBody(e), entryMeta(e)),
        form(e)));
  }

  /* ---------- photos ---------- */

  const shown = new Map(); // a kept photo's hash -> its data: URL

  // photoURL loads a kept photo for an img (once; then it's remembered).
  async function photoURL(hash) {
    if (!shown.has(hash)) {
      const r = await NT.get("/api/diagnostics/photo?h=" + encodeURIComponent(hash));
      shown.set(hash, "data:image/jpeg;base64," + r.jpeg);
    }
    return shown.get(hash);
  }

  function photoImg(hash, alt) {
    const img = el("img", { class: "diag-thumb", alt: alt || "A photo with no caption" });
    photoURL(hash).then(u => { img.src = u; }, () => { img.alt = "This photo can't be shown."; });
    return img;
  }

  // photoPicker is the form's photos: those the entry has (each with its
  // caption, and Remove), and new ones picked from files.
  function photoPicker(e, lim) {
    const max = lim.photos || 4;
    const maxBytes = lim.photo_bytes || 10485760;
    const kept = (e.photos || []).map(p => ({ sha256: p.sha256, caption: p.caption || "" }));
    const fresh = []; // { name, data (base64), url, caption }
    let loading = 0;
    const list = el("div", { class: "diag-photos" });
    const note = el("div", { class: "set-error", role: "alert" });
    const input = el("input", { type: "file", accept: "image/jpeg,image/png", multiple: true, hidden: true });
    const add = el("button", { class: "btn small-btn", type: "button", onclick: () => input.click() }, "Add photos…");
    input.addEventListener("change", () => {
      note.textContent = "";
      for (const f of Array.from(input.files)) {
        if (kept.length + fresh.length >= max) { note.textContent = "An entry takes " + max + " photos at most."; break; }
        if (!/^image\/(jpeg|png)$/.test(f.type) && !/\.(jpe?g|png)$/i.test(f.name)) {
          note.textContent = f.name + ": only JPEG and PNG photos can be added. An iPhone's HEIC photo: share it as a JPEG, or set Settings > Camera > Formats to Most Compatible.";
          continue;
        }
        if (f.size > maxBytes) { note.textContent = f.name + " is " + (f.size / 1048576).toFixed(1) + " MB: " + Math.round(maxBytes / 1048576) + " MB at most."; continue; }
        const p = { name: f.name, data: "", url: "", caption: "" };
        fresh.push(p);
        loading++;
        const rd = new FileReader();
        rd.onload = () => { p.url = rd.result; p.data = String(rd.result).replace(/^data:[^,]*,/, ""); loading--; draw(); };
        rd.onerror = () => { fresh.splice(fresh.indexOf(p), 1); note.textContent = f.name + " can't be read."; loading--; draw(); };
        rd.readAsDataURL(f);
      }
      input.value = "";
      draw();
    });
    function tile(img, p, label, remove) {
      const cap = el("input", { type: "text", value: p.caption, maxlength: lim.caption || 200, placeholder: "Caption (optional)", "aria-label": "Caption for " + label });
      cap.addEventListener("input", () => { p.caption = cap.value; });
      return el("div", { class: "diag-photo" }, img, cap,
        el("button", { class: "btn small-btn", type: "button", "aria-label": "Remove " + label, onclick: remove }, "Remove"));
    }
    function draw() {
      list.replaceChildren(
        ...kept.map((p, i) => tile(photoImg(p.sha256, p.caption), p, "photo " + (i + 1), () => { kept.splice(i, 1); draw(); })),
        ...fresh.map(p => tile(p.url ? el("img", { class: "diag-thumb", src: p.url, alt: p.caption || p.name }) : el("div", { class: "diag-thumb muted small", text: "Loading…" }),
          p, p.name, () => { fresh.splice(fresh.indexOf(p), 1); draw(); })));
      add.hidden = kept.length + fresh.length >= max;
    }
    draw();
    return {
      node: el("div", {}, list, el("div", { class: "row" }, add), input, note),
      kept: () => kept.map(p => ({ sha256: p.sha256, caption: p.caption })),
      added: () => fresh.filter(p => p.data).map(p => ({ name: p.name, data: p.data, caption: p.caption })),
      busy: () => loading > 0,
    };
  }

  // showPhoto opens a photo at its full size.
  function showPhoto(hash, caption) {
    const back = el("div", { class: "dlg-back" });
    const close = () => { document.removeEventListener("keydown", onKey); back.remove(); };
    const onKey = k => { if (k.key === "Escape") { k.stopPropagation(); close(); } };
    const shut = el("button", { class: "btn", onclick: close }, "Close");
    back.append(el("div", { class: "card dlg diag-big", role: "dialog", "aria-modal": "true", "aria-label": caption || "Photo" },
      photoImg(hash, caption), caption ? el("p", { class: "small", text: caption }) : null,
      el("div", { class: "dlg-btns" }, shut)));
    back.addEventListener("click", ev => { if (ev.target === back) close(); });
    document.addEventListener("keydown", onKey, true);
    document.body.append(back);
    shut.focus();
  }

  // send hands a change to the program: on a system install where the
  // requests folder is for administrators only, through the admin prompt.
  async function send(change) {
    let r;
    try { r = await NT.post("/app/diagnostics", change); } catch (e) { return { error: e.message }; }
    if (r.needs_admin) {
      try { r = await NT.native("save-diagnostics", { data: change }); } catch (e) { return { error: e.message }; }
    }
    return r;
  }

  /* ---------- the history ---------- */

  function history() {
    const es = data.entries;
    const card = el("div", { class: "card" }, el("div", { class: "card-head" },
      el("h2", { text: "History" }), el("span", { class: "muted small", text: es.length ? es.length + (es.length === 1 ? " entry, newest first" : " entries, newest first") : "" })));
    if (!es.length) {
      card.append(el("div", { class: "empty-note", text: data.can_edit ? "No entries yet. Add one above whenever you try something or notice something." : "No entries." }));
      return card;
    }
    es.forEach((e, i) => {
      const btns = data.can_edit ? el("div", { class: "row" },
        e.upgraded ? el("button", { class: "btn small-btn", onclick: () => startWizard([e.id]) }, "Upgrade…") : el("button", { class: "btn small-btn", onclick: () => { editing = e; render(); const f = $("#diag-form"); if (f) f.scrollIntoView({ block: "start" }); } }, "Edit"),
        el("button", { class: "btn small-btn", onclick: () => confirmDelete(e) }, "Delete")) : null;
      card.append(el("div", { class: "diag-entry" },
        el("div", { class: "diag-head" }, el("b", { text: e.when_text }), i === 0 ? el("span", { class: "badge", text: "Latest" }) : null, e.upgraded && data.can_edit ? el("span", { class: "badge", text: "Older layout" }) : null, el("span", { class: "grow" }), btns),
        entryBody(e), e.compare ? beforeSince(e) : null, entryMeta(e)));
    });
    return card;
  }

  // beforeSince is a marked entry's figures from either side of it (#138).
  // Worked out by the program when it's shown, as it reads two weeks of logs.
  function beforeSince(e) {
    const box = el("div", { class: "diag-sides", role: "group", "aria-label": "Measured before and since" },
      el("div", { class: "small muted", text: "Measured before and since: working it out…" }));
    NT.get("/api/diagnostics/compare?id=" + e.id).then(r => {
      if (r.wait) { box.replaceChildren(el("div", { class: "small muted", text: "Measured before and since: " + r.wait.charAt(0).toLowerCase() + r.wait.slice(1) })); return; }
      box.replaceChildren(el("div", { class: "table-wrap" }, el("table", { class: "sides" },
        el("thead", {}, el("tr", {}, ["Measured", "Before", "Since"].map(t => el("th", { scope: "col", text: t })))),
        el("tbody", {}, r.rows.map(row => el("tr", {}, row.map((c, i) => i ? el("td", { text: c }) : el("th", { scope: "row", text: c }))))))),
        el("div", { class: "small muted", text: r.note }));
    }, () => box.replaceChildren(el("div", { class: "small muted", text: "Measured before and since: the logs can't be read just now." })));
    return box;
  }

  // entryBody is what an entry says, and its photos.
  function entryBody(e) {
    return [e.parts.length ? el("dl", { class: "kv diag-kv" }, e.parts.flatMap(p => [el("dt", { text: p[0] }), el("dd", { class: "diag-v", text: p[1] })])) : null,
      (e.photos || []).length ? el("div", { class: "diag-photos" }, e.photos.map((p, k) =>
        el("figure", { class: "diag-photo" },
          el("button", { class: "diag-thumb-btn", type: "button", "aria-label": "Open photo " + (k + 1) + (p.caption ? ": " + p.caption : ""), onclick: () => showPhoto(p.sha256, p.caption) }, photoImg(p.sha256, p.caption)),
          p.caption ? el("figcaption", { class: "muted small", text: p.caption }) : null))) : null];
  }
  function entryMeta(e) { return el("div", { class: "muted small", text: "Added " + e.added_text + (e.edited_text ? " · edited " + e.edited_text : "") }); }

  function confirmDelete(e) {
    const back = el("div", { class: "dlg-back" });
    const close = () => { document.removeEventListener("keydown", onKey); back.remove(); };
    const onKey = k => { if (k.key === "Escape") close(); };
    const del = el("button", { class: "btn primary", onclick: async () => {
      del.disabled = true;
      const r = await send({ op: "delete", id: e.id });
      if (r.error) { toast(r.error, "bad"); del.disabled = false; return; }
      close();
      if (r.cancelled) return;
      toast("Deleted the entry.", "good");
      if (editing && editing.id === e.id) editing = null;
      await load();
    } }, "Delete");
    back.append(el("div", { class: "card dlg dlg-narrow", role: "dialog", "aria-modal": "true" },
      el("div", { class: "card-head" }, el("h2", { text: "Delete the entry of " + e.when_text + "?" })),
      el("div", { class: "dlg-body" }, el("p", { class: "muted", text: e.summary }),
        el("p", { class: "small", text: "It goes from the history and the reports. The evidence log keeps a line saying an entry was deleted, and when, without what it said." })),
      el("div", { class: "dlg-btns" }, el("button", { class: "btn", onclick: close }, "Cancel"), del)));
    back.addEventListener("click", ev => { if (ev.target === back) close(); });
    document.addEventListener("keydown", onKey);
    document.body.append(back);
    del.focus();
  }
})();
