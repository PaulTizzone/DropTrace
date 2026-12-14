/* The Diagnostics tab (#100): the person's own account of what they tried
   and what was going on, as a history. The form adds an entry (or edits
   one); the history lists them, newest first by when they happened, with
   Edit and Delete. The monitor saves every change (the page only asks), so
   the evidence log notes each one. Read-only in the Viewer, and on the web
   page unless it may save (WEB_SETTINGS and its login). Nothing here says
   an entry caused anything: it's shown as the person's note. */
"use strict";

(function () {
  const root = () => $("#diag-root");
  let data = null;     // the last GET /api/diagnostics
  let editing = null;  // the entry being edited, or null for a new one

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
      el("p", { class: "muted small", text: "Your own record of what you tried and what was going on: the steps the ISP's help desk asks about, the weather, what the lights showed, your contact with the ISP. Fill in only what applies. The fault report shows the latest in full and the earlier ones as a line each, and every export carries them all, always as your own account, apart from what DropTrace measured. An entry with a time is shown beside the incidents it overlaps." })));
    if (data.hidden) {
      kids.push(el("div", { class: "card" }, el("p", { class: "muted", text: data.why })));
      root().replaceChildren(...kids);
      return;
    }
    if (data.error) kids.push(el("div", { class: "note bad", text: data.error }));
    if (data.locked) kids.push(el("div", { class: "note", text: data.locked }));
    if (data.can_edit) kids.push(form());
    else if (data.why) kids.push(el("div", { class: "note", text: data.why }));
    if (!data.locked) kids.push(history());
    root().replaceChildren(...kids);
  }

  /* ---------- the form ---------- */

  function form() {
    const e = editing || {};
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
    const steps = ticks(ch.steps, e.steps, "steps");
    const stepsOther = text(e.steps_other, lim.text, "Anything else you tried");
    const conds = ticks(ch.conditions, e.conditions, "conditions");
    const condsOther = text(e.conditions_other, lim.short, "Anything else going on");
    const affected = el("select", { "aria-label": "What was affected" },
      el("option", { value: "", text: "Not filled in" }),
      ch.affected.map(c => el("option", { value: c.ID, text: c.Label, selected: e.affected === c.ID || null })));
    const reported = el("input", { type: "checkbox", checked: !!e.isp_reported || null });
    const ref = text(e.isp_ref, lim.ref, "Reference or ticket number (optional)", "");
    const lineTest = el("input", { type: "checkbox", checked: !!e.line_test || null });
    const lineNotes = text(e.line_test_notes, lim.text, "What it found, in your words (optional)");
    const lights = text(e.lights, lim.text, "For example: the optical light was red");
    const notes = el("textarea", { rows: 4, maxlength: lim.notes, class: "wide", placeholder: "Anything else worth noting" });
    notes.value = e.notes || "";
    const err = el("div", { class: "set-error", role: "alert" });

    const field = (label, help, ...controls) => el("div", { class: "set-field" },
      el("div", { class: "set-label" }, el("label", { text: label }), help ? el("div", { class: "set-help muted small", text: help }) : null),
      el("div", { class: "set-control" }, ...controls));
    const picked = box => $$("input:checked", box).map(i => i.value);

    async function save(btn) {
      err.textContent = "";
      const day = whenDay.value, time = whenTime.value;
      if (!day || !time) { err.textContent = "Give the date and the time."; return; }
      const change = { op: editing ? "edit" : "add", entry: {
        steps: picked(steps), steps_other: stepsOther.value, conditions: picked(conds), conditions_other: condsOther.value,
        affected: affected.value, isp_reported: reported.checked, isp_ref: ref.value, line_test: lineTest.checked,
        line_test_notes: lineNotes.value, lights: lights.value, notes: notes.value } };
      change.when_at = day + " " + time;
      if (period.checked) {
        if (!untilDay.value || !untilTime.value) { err.textContent = "Give the date and the time it ended, or untick \"Over a period\"."; return; }
        change.until_at = untilDay.value + " " + untilTime.value;
      }
      if (editing) change.id = editing.id;
      btn.disabled = true;
      const r = await send(change);
      btn.disabled = false;
      if (r.error) { err.textContent = r.error; return; }
      if (r.cancelled) return;
      toast(editing ? "Saved your changes to the entry." : "Added the entry.", "good");
      editing = null;
      await load();
    }

    const saveBtn = el("button", { class: "btn primary", onclick: ev => save(ev.target) }, editing ? "Save changes" : "Add entry");
    const buttons = el("div", { class: "row" }, saveBtn,
      editing ? el("button", { class: "btn", onclick: () => { editing = null; render(); } }, "Cancel") : null);
    return el("div", { class: "card", id: "diag-form" },
      el("div", { class: "card-head" }, el("h2", { text: editing ? "Edit the entry of " + editing.when_text : "New entry" })),
      el("p", { class: "muted small", text: "Times in " + ((state.status && state.status.tz) ? state.status.tz + ", " : "") + "the logs' time zone. Everything but the date is optional." }),
      field("When", "When it happened, or began.", el("div", { class: "row" }, whenDay, whenTime),
        el("label", { class: "check-item" }, period, "Over a period"), untilRow),
      field("Steps tried", "What the ISP's help desk usually asks about first.", steps, stepsOther),
      field("Conditions", "What was going on at the time. Noted as you saw it: DropTrace doesn't say it caused anything.", conds, condsOther),
      field("What was affected", null, affected),
      field("The ISP", null, el("label", { class: "check-item" }, reported, "Reported it to the ISP"), ref,
        el("label", { class: "check-item" }, lineTest, "The ISP ran a line test"), lineNotes),
      field("What the lights showed", "On the NTD, NTU or modem (the box where the line comes in), as you saw them.", lights),
      field("Notes", null, notes),
      err, buttons);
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
      const parts = el("dl", { class: "kv diag-kv" }, e.parts.flatMap(p => [el("dt", { text: p[0] }), el("dd", { class: "diag-v", text: p[1] })]));
      const meta = "Added " + e.added_text + (e.edited_text ? " · edited " + e.edited_text : "");
      const btns = data.can_edit ? el("div", { class: "row" },
        el("button", { class: "btn small-btn", onclick: () => { editing = e; render(); const f = $("#diag-form"); if (f) f.scrollIntoView({ block: "start" }); } }, "Edit"),
        el("button", { class: "btn small-btn", onclick: () => confirmDelete(e) }, "Delete")) : null;
      card.append(el("div", { class: "diag-entry" },
        el("div", { class: "diag-head" }, el("b", { text: e.when_text }), i === 0 ? el("span", { class: "badge", text: "Latest" }) : null, el("span", { class: "grow" }), btns),
        parts, el("div", { class: "muted small", text: meta })));
    });
    return card;
  }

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
