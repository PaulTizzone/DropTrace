/* DropTrace: the graphs, and each one opened full screen (#116).
   GRAPHS describes every graph once: the small one in its card and the
   full-screen one are drawn from the same description, so they can't differ.
   Zooming asks for the report again over the shorter period, which has finer
   points, down to one minute. */
"use strict";

(() => {

/* ---------- what each graph shows ---------- */

const positive = v => (v > 0 ? v : null);
const col = (r, f) => r.series.map(p => f(p));

// graphLines is which lines a report's graphs have. An open graph keeps those
// it opened with, so lines don't change colour or come and go as it's zoomed.
function graphLines(r) {
  return { six: r.series.some(p => p.lat6 > 0), probes: r.probes.filter(p => r.probe_series[p.key]).slice(0, 8).map(p => ({ key: p.key, name: p.name })) };
}
// Each probe's colour follows the probe order, never re-cycled.
function probeLines(r, lines, value) {
  return lines.probes.map((p, i) => ({ name: p.name, color: PROBE_COLORS[i], values: r.probe_series[p.key] ? r.probe_series[p.key].map(value) : r.series.map(() => null) }));
}
// timed is what every graph along time has.
function timed(r, o) { return Object.assign({ times: col(r, p => p.t), step: r.step }, o); }

// GRAPHS, by the id of the small graph's box. tab: ov (Overview) or dt
// (Details); file: its name in a saved picture's file name (graphNames in
// graphimage.go); note: what's drawn besides the lines.
const RED = "Red: no target answering.";
const DASHED = "Dashed: the degraded threshold.";
const GRAPHS = {
  "ov-lat": { tab: "ov", title: "Latency", file: "latency", note: RED + " " + DASHED, marks: true, line: r => timed(r, { unit: "ms", down: col(r, p => p.down), threshold: r.thresholds.latency,
    series: [{ name: "Latency", color: "var(--series-1)", values: col(r, p => (p.has ? positive(p.lat) : null)) }] }) },
  "ov-loss": { tab: "ov", title: "Packet loss outside dropouts", file: "packet-loss", note: RED + " " + DASHED, marks: true, line: r => timed(r, { unit: "%", down: col(r, p => p.down), threshold: r.thresholds.loss, minMax: 1, fmt: v => v.toFixed(2),
    series: [{ name: "Loss", color: "var(--series-2)", values: col(r, p => (p.has ? p.loss : null)) }] }) },
  "dt-lat": { tab: "dt", title: "Latency", file: "latency", note: "Average across the internet targets. " + RED + " " + DASHED, marks: true, line: (r, lines) => {
    const series = [{ name: "IPv4", color: "var(--series-1)", values: col(r, p => (p.has ? positive(p.lat) : null)) }];
    if (lines.six) series.push({ name: "IPv6", color: "var(--series-7)", values: col(r, p => positive(p.lat6)) });
    return timed(r, { unit: "ms", down: col(r, p => p.down), threshold: r.thresholds.latency, series,
      extra: i => { const p = r.series[i]; return p.has && p.lmax ? el("div", { class: "tt-row" }, el("span", { text: "min / max" }), el("span", { text: fmtMs(p.lmin) + " / " + fmtMs(p.lmax) + " ms" })) : null; } });
  } },
  "dt-loss": { tab: "dt", title: "Packet loss outside dropouts", file: "packet-loss", note: RED + " " + DASHED, marks: true, line: (r, lines) => {
    const series = [{ name: "IPv4", color: "var(--series-2)", values: col(r, p => (p.has ? p.loss : null)) }];
    if (lines.six) series.push({ name: "IPv6", color: "var(--series-7)", values: col(r, p => (p.lat6 > 0 || p.loss6 > 0 ? p.loss6 : null)) });
    return timed(r, { unit: "%", down: col(r, p => p.down), threshold: r.thresholds.loss, minMax: 1, fmt: v => v.toFixed(2), series });
  } },
  "dt-jit": { tab: "dt", title: "Jitter", file: "jitter", note: RED + " " + DASHED, marks: true, line: r => timed(r, { unit: "ms", down: col(r, p => p.down), threshold: r.thresholds.jitter,
    series: [{ name: "Jitter", color: "var(--series-7)", values: col(r, p => (p.has && p.lat > 0 ? p.jit : null)) }] }) },
  "dt-down": { tab: "dt", title: "Downtime", file: "downtime", note: "Time with no target answering.", bars: r => timed(r, { labels: col(r, p => timeLabel(p.t, r.to - r.from)), tipLabels: col(r, p => fmtWhen(p.t)), values: col(r, p => p.down),
    color: "var(--bad)", name: "Down", fmt: v => fmtDur(v), axisFmt: durAxis, minMax: 10, empty: "No downtime in this period" }) },
  "dt-dns": { tab: "dt", title: "DNS lookups and TCP connections: time taken", file: "dns-tcp", note: "", marks: true, line: r => timed(r, { unit: "ms", series: [
    { name: "DNS lookup", color: "var(--series-3)", values: col(r, p => positive(p.dns)) },
    { name: "TCP connect", color: "var(--series-2)", values: col(r, p => positive(p.tcp)) }],
  extra: i => { const p = r.series[i]; return p.dnsf || p.tcpf ? el("div", { class: "tt-bad", text: `Failed: DNS ${fmtPct(p.dnsf || 0, 0)} · TCP ${fmtPct(p.tcpf || 0, 0)}` }) : null; } }) },
  "dt-probes": { tab: "dt", title: "Each probe: latency", file: "probes-latency", note: RED, marks: true, line: (r, lines) => timed(r, { unit: "ms", down: col(r, p => p.down),
    series: probeLines(r, lines, x => (x.h && x.a > 0 ? x.a : null)) }) },
  "dt-probes-loss": { tab: "dt", title: "Each probe: packet loss, dropouts included", file: "probes-loss", note: "", marks: true, line: (r, lines) => timed(r, { unit: "%", minMax: 1, fmt: v => v.toFixed(1),
    series: probeLines(r, lines, x => (x.h ? x.l : null)) }) },
  // A bar each hour, day, week or month (#129): it opens bigger, but there's
  // nothing finer to zoom to.
  "dt-days-chart": { tab: "dt", name: "Time down by hour, day, week or month", title: r => "Time down each " + r.unit, file: r => ({ hour: "by-hour", day: "by-day", week: "by-week", month: "by-month" })[r.unit], note: "Grey: no data.", noZoom: true, bars: r => ({
    labels: r.bars.map(b => b.label), tipLabels: r.bars.map(b => b.name + (b.partial ? " (part)" : "")), values: r.bars.map(b => b.down_sec),
    marks: r.bars.map(b => b.mark || ""), hours: r.unit === "hour" ? r.bars.map(b => b.hour) : null, none: r.bars.map(b => !b.monitored_sec),
    color: "var(--bad)", name: "Time down", fmt: v => fmtDur(v), axisFmt: durAxis, minMax: 60, empty: "No downtime in this period" }) },
};

// titleOf and fileOf: a graph's title and saved name can depend on its report.
const titleOf = (g, r) => (typeof g.title === "function" ? g.title(r) : g.title);
const fileOf = (g, r) => (typeof g.file === "function" ? g.file(r) : g.file);

// drawGraphs draws a tab's graphs from its report, and an open one with it.
function drawGraphs(tab, r) {
  const lines = graphLines(r);
  for (const [id, g] of Object.entries(GRAPHS)) {
    if (g.tab !== tab || (id === "dt-days-chart" && r.bars.length < 2)) continue;
    const o = (g.line || g.bars)(r, lines);
    (g.line ? lineChart : barChart)($("#" + id), Object.assign(o, { label: titleOf(g, r) }));
  }
  if (view && view.g.tab === tab && !view.zoomed && view.base !== r) { view.base = view.rep = r; resetPeriod(); draw(); }
}

/* ---------- the full-screen graph ---------- */

const MIN_SPAN = 600; // the shortest period to zoom to, in seconds
let view = null;      // the open graph

// repEnd is where a report's data ends: its period's end, or when it was made.
function repEnd(r) { return Math.min(r.to, r.generated); }

function openGraph(id) {
  const g = GRAPHS[id], base = g.tab === "ov" ? state.ovReport : state.dtReport;
  if (!base || view) return;
  const btn = (name, text, onclick, key) => el("button", { class: "btn small-btn gv-btn", type: "button", "aria-label": name, title: name + (key ? " (" + key + ")" : ""), onclick: ev => { if (ev.currentTarget.getAttribute("aria-disabled") !== "true") onclick(); } }, text);
  const v = view = { id, g, base, rep: base, lines: graphLines(base), hidden: new Set(), zoomed: false, from: 0, to: 0, error: "", fetching: false, timer: 0 };
  v.in = btn("Zoom in", "+", () => zoomBy(0.5), "+");
  v.out = btn("Zoom out", "−", () => zoomBy(2), "−");
  v.back = btn("Earlier", "←", () => pan(-0.5), "left arrow");
  v.fwd = btn("Later", "→", () => pan(0.5), "right arrow");
  v.reset = btn("Reset to the period it opened with", "Reset", () => { reset(); }, "0");
  v.show = btn("Show this period in Details", "Show this period in Details", showPeriod);
  const save = btn("Save as image", "Save as image", saveImage);
  const shut = btn("Close", "Close", closeGraph, "Esc");
  shut.classList.add("gv-close");
  v.period = el("span", { class: "muted small", role: "status" });
  v.legend = el("div", { class: "legend gv-legend" });
  v.box = el("div", { class: "chart" });
  v.sel = el("div", { class: "gv-sel", hidden: true });
  v.stage = el("div", { class: "gv-stage" + (g.noZoom ? "" : " zooms") }, v.box, v.sel);
  const dlg = el("div", { class: "card dlg gv", role: "dialog", "aria-modal": "true", "aria-label": titleOf(g, base) },
    el("div", { class: "gv-head" }, el("h2", { text: titleOf(g, base) }), g.noZoom ? null : [v.in, v.out, v.back, v.fwd, v.reset, v.show], save, shut),
    v.period, v.legend, v.stage,
    el("div", { class: "muted small", text: noteText(g) + (g.noZoom ? "" : (noteText(g) ? " " : "") + "Drag across the graph, scroll or pinch to zoom.") }));
  v.root = el("div", { class: "dlg-back" }, dlg);
  // A drag that ends outside the graph isn't a click outside it.
  let downOutside = false;
  v.root.addEventListener("pointerdown", ev => { downOutside = ev.target === v.root; });
  v.root.addEventListener("click", ev => { if (ev.target === v.root && downOutside) closeGraph(); });
  document.addEventListener("keydown", graphKey, true);
  document.body.append(v.root);
  document.documentElement.style.overflow = "hidden";
  hideTip();
  if (!g.noZoom) pointers(v);
  resetPeriod();
  registerChart(v.box, () => { if (view === v) paint(v.box); });
  update();
  shut.focus();
}

function closeGraph() {
  const v = view;
  if (!v) return;
  view = null;
  clearTimeout(v.timer);
  document.removeEventListener("keydown", graphKey, true);
  dropChart(v.box);
  v.root.remove();
  document.documentElement.style.overflow = "";
  hideTip();
  const from = $("#" + v.id).closest(".card").querySelector(".expand");
  if (from) from.focus({ preventScroll: true });
}

function graphKey(ev) {
  if (!view) return;
  if (ev.key === "Escape") { ev.preventDefault(); ev.stopPropagation(); closeGraph(); return; }
  if (ev.key === "Tab") { // stay in the dialog
    const all = $$("button, [tabindex='0']", view.root), first = all[0], last = all[all.length - 1];
    const inside = view.root.contains(document.activeElement);
    if (ev.shiftKey ? document.activeElement === first || !inside : document.activeElement === last || !inside) { ev.preventDefault(); (ev.shiftKey ? last : first).focus(); }
    return;
  }
  if (view.g.noZoom || ev.ctrlKey || ev.metaKey || ev.altKey) return;
  const act = { "+": () => zoomBy(0.5), "=": () => zoomBy(0.5), "-": () => zoomBy(2), ArrowLeft: () => pan(-0.5), ArrowRight: () => pan(0.5), "0": reset }[ev.key];
  if (act) { ev.preventDefault(); act(); }
}

/* ---------- its period ---------- */

function resetPeriod() { view.from = view.base.from; view.to = repEnd(view.base); }

function reset() {
  // It followed nothing while zoomed: take the newest report there is.
  const now = view.g.tab === "ov" ? state.ovReport : state.dtReport;
  if (now) view.base = now;
  view.zoomed = false;
  view.rep = view.base;
  view.error = "";
  clearTimeout(view.timer);
  resetPeriod();
  draw();
}

// setView shows from to to, kept inside the period the graph opened with, and
// asks for its finer points once it has stayed put for wait milliseconds.
function setView(from, to, wait) {
  const v = view, lo = v.base.from, hi = repEnd(v.base), full = hi - lo;
  let span = Math.max(MIN_SPAN, to - from);
  if (span >= full - 1) { if (v.zoomed) reset(); return; }
  const mid = (from + to) / 2;
  if (to - from < MIN_SPAN) from = mid - span / 2;
  from = Math.max(lo, Math.min(hi - span, from));
  v.zoomed = true;
  v.from = from;
  v.to = from + span;
  draw();
  clearTimeout(v.timer);
  v.timer = setTimeout(() => { if (view === v) fetchFiner(); }, wait || 0);
}
function zoomBy(f, at) {
  const v = view, span = v.to - v.from;
  if (at === undefined) at = v.from + span / 2;
  const to = Math.max(MIN_SPAN, span * f), left = (at - v.from) / span;
  setView(at - to * left, at + to * (1 - left), 200);
}
function pan(f) {
  if (!view.zoomed) return;
  const d = (view.to - view.from) * f;
  setView(view.from + d, view.to + d, 200);
}

// minutes is the open period in whole minutes, as it's asked for and named.
function minutes() { return [Math.floor(view.from / 60) * 60, Math.ceil(view.to / 60) * 60]; }

// covers: a report has all of the open period.
function covers(r) { const [f, t] = minutes(); return r.from <= f + 60 && Math.min(repEnd(r), repEnd(view.base)) >= Math.min(t, repEnd(view.base)) - 60; }

// fetchFiner gets the open period's own report, one at a time: while one is
// on its way, only the newest period asked for is fetched after it.
async function fetchFiner() {
  const v = view;
  if (v.fetching) return;
  v.fetching = true;
  while (view === v && v.zoomed && !(covers(v.rep) && (v.rep.step === 60 || v.repFor === minutes().join()))) {
    const [f, t] = minutes();
    update();
    try {
      const r = await api("/api/report?from=" + f + "&to=" + t);
      if (view !== v) return;
      if (v.zoomed) { v.rep = r; v.repFor = f + "," + t; }
      v.error = "";
    } catch (e) {
      if (view !== v) return;
      if (minutes().join() === f + "," + t) { v.error = e.message || "no answer"; break; }
    }
  }
  v.fetching = false;
  draw();
}

/* ---------- drawing it ---------- */

function noteText(g) { return g.note + (g.marks ? (g.note ? " " : "") + "Dots above: dropouts, and incidents of medium severity or worse." : ""); }

function draw() { paint(view.box); update(); }

// paint draws the open graph in a box: its own, or a saved picture's.
function paint(box, picture) {
  const v = view, g = v.g;
  // Zoomed out past the finer points: the ones it opened with, meanwhile.
  const r = v.zoomed && !covers(v.rep) ? v.base : v.rep;
  const o = (g.line || g.bars)(r, v.lines);
  o.label = titleOf(g, r);
  if (!g.noZoom) o.domain = [v.from, v.to];
  if (g.bars) { drawBars(box, o); return o; }
  o.series = o.series.filter(s => !v.hidden.has(s.name));
  o.noLegend = true;
  const focused = !picture && document.activeElement && document.activeElement.classList.contains("gmark") ? document.activeElement.dataset.mark : null;
  if (g.marks) o.marks = (svg, xt, m, pw, ph) => drawMarks(svg, xt, m, pw, ph);
  drawLine(box, o);
  if (focused) { const again = $$(".gmark", box).find(n => n.dataset.mark === focused); (again || v.stage.closest(".gv").querySelector(".gv-close")).focus({ preventScroll: true }); }
  return o;
}

function stepText(s) {
  return "a point every " + (s === 60 ? "minute" : s < 3600 ? s / 60 + " minutes" : s === 3600 ? "hour" : s < 86400 ? s / 3600 + " hours" : "day");
}
function periodText(from, to) {
  return fmtDate(from) + " " + fmtClock(from) + " to " + (isoDay(from) === isoDay(to) ? "" : fmtDate(to) + " ") + fmtClock(to);
}
// zoneText names the logs' time zone with its offset at those times (the
// zone's short name is today's, which can be wrong for another season).
function zoneText(from, to) {
  const off = t => { const o = zoneOffset(t), a = Math.abs(o); return "UTC" + (o < 0 ? "−" : "+") + pad(Math.floor(a / 3600)) + ":" + pad(Math.floor((a % 3600) / 60)); };
  const name = (view.base.tz || "").replace(/ \(.*/, ""), a = off(from), b = off(to);
  return (name.includes("/") ? name + ", " : "") + a + (a === b ? "" : " to " + b);
}

// update refreshes everything around the graph: its period, buttons and names.
function update() {
  const v = view, g = v.g;
  const [f, t] = v.zoomed ? minutes() : [v.from, v.to];
  const shown = v.zoomed && !covers(v.rep) ? v.base : v.rep;
  v.period.textContent = periodText(f, t) + " · " + zoneText(f, t) + (g.noZoom ? "" : " · " + stepText(shown.step))
    + (v.error ? " · Couldn't get finer points: " + v.error : v.fetching ? " · Getting finer points…" : "");
  const off = (b, no) => b.setAttribute("aria-disabled", no ? "true" : "false"); // not disabled: the keyboard's place would be lost
  off(v.in, v.to - v.from <= MIN_SPAN);
  off(v.out, !v.zoomed);
  off(v.reset, !v.zoomed);
  off(v.back, !v.zoomed || v.from <= v.base.from);
  off(v.fwd, !v.zoomed || v.to >= repEnd(v.base));
  off(v.show, !v.zoomed && g.tab === "dt"); // Details shows it already
  const names = g.line ? g.line(shown, v.lines).series : [];
  if (v.legend.childElementCount !== (names.length > 1 ? names.length : 0)) {
    v.legend.replaceChildren(...(names.length > 1 ? names.map(s => el("button", { type: "button", title: "Show or hide " + s.name, "data-name": s.name, onclick: () => toggleLine(s.name) },
      el("i", { style: "background:" + s.color }), s.name)) : []));
  }
  v.legend.hidden = names.length < 2;
  for (const b of v.legend.children) b.setAttribute("aria-pressed", v.hidden.has(b.dataset.name) ? "false" : "true");
}

function toggleLine(name) {
  const h = view.hidden;
  if (h.has(name)) h.delete(name);
  else if (h.size < view.legend.childElementCount - 1) h.add(name);
  else { toast("At least one line stays showing."); return; }
  draw();
}

/* ---------- dropouts and incidents above it ---------- */

// graphMarks are the dropouts and the incidents of medium severity or worse
// in the period the graph opened with; a dropout in one of those incidents is
// marked once, as the incident.
function graphMarks(r) {
  const now = repEnd(r), drops = (r.events || []).filter(e => e.type === "dropout");
  const incs = detailIncidents(r).filter(i => SEV_RANK[i.sev] >= 2 && !i.not_counted);
  const dropOf = i => drops.find(d => d.start >= i.start - 10 && d.start <= (i.end || now));
  const taken = new Set(incs.map(dropOf).filter(Boolean));
  return [
    ...incs.map(e => { const d = dropOf(e); return { e, title: e.title || "Incident", verdict: d && d.verdict, color: d ? eventColor(d) : SEV_COLOR[e.sev] }; }),
    ...drops.filter(d => !taken.has(d) && d.reason !== "during-dropout").map(e => ({ e, title: e.title || "Dropout", verdict: e.verdict, color: eventColor(e) })),
  ].map(m => Object.assign(m, { start: m.e.start, end: m.e.end || now, open: !m.e.end })).sort((a, b) => a.start - b.start);
}

function markLine(m) {
  return fmtWhen(m.start) + (m.open ? ", still going" : ", " + fmtDur(m.e.dur || m.end - m.start));
}

function drawMarks(svg, xt, m, pw, ph) {
  const v = view;
  if (v.marksFor !== v.base) { v.marks = graphMarks(v.base); v.marksFor = v.base; }
  const near = []; // marks too close together to click are joined
  for (const k of v.marks) {
    if (k.end < v.from || k.start > v.to) continue;
    const x = Math.max(m.l, Math.min(m.l + pw, xt(k.start))), last = near[near.length - 1];
    if (last && x - last.x < 18) last.all.push(k);
    else near.push({ x, all: [k] });
  }
  for (const n of near) {
    const one = n.all.length === 1 ? n.all[0] : null, first = n.all[0];
    const act = () => {
      const a = n.all[0].start, b = n.all[n.all.length - 1].start;
      hideTip();
      // Joined marks zoom in until they come apart.
      if (one || v.to - v.from <= MIN_SPAN + 1) goToEvent(first.e);
      else { const gap = Math.max(MIN_SPAN / 2, (b - a) * 0.6); setView((a + b) / 2 - gap, (a + b) / 2 + gap); }
    };
    const about = () => {
      const d = el("div");
      for (const k of n.all.slice(0, 4)) d.append(el("div", { class: "tt-time", text: markLine(k) }), el("div", null, el("b", { text: k.title }), k.verdict ? ": " + k.verdict : ""));
      d.append(el("div", { class: "muted", text: one ? "Click to see it in Details" : (n.all.length > 4 ? "and " + (n.all.length - 4) + " more. " : "") + "Click to zoom in" }));
      return d;
    };
    const mark = el("g", { class: "gmark", tabindex: "0", role: "button", "data-mark": evKey(first.e),
      "aria-label": one ? one.title + ", " + markLine(one) + (one.verdict ? ". " + one.verdict.replace(/\.$/, "") : "") + ". Show it in Details" : n.all.length + " dropouts or incidents from " + fmtWhen(first.start) + ". Zoom in" },
    el("line", { x1: n.x, x2: n.x, y1: 20, y2: m.t + ph }),
    el("circle", { cx: n.x, cy: 13, r: one ? 6 : 9, fill: one ? one.color : "var(--text-2)" }),
    one ? null : el("text", { x: n.x, y: 16.5, "text-anchor": "middle", text: n.all.length > 99 ? "99+" : n.all.length }));
    mark.addEventListener("click", act);
    mark.addEventListener("keydown", ev => { if (ev.key === "Enter" || ev.key === " ") { ev.preventDefault(); act(); } });
    mark.addEventListener("mousemove", ev => showTip(ev.clientX, ev.clientY, about()));
    mark.addEventListener("mouseleave", hideTip);
    mark.addEventListener("focus", () => { if (mark.matches(":focus-visible")) { const b = mark.querySelector("circle").getBoundingClientRect(); showTip(b.right, b.bottom, about()); } });
    mark.addEventListener("blur", hideTip);
    svg.append(mark);
  }
}

/* ---------- mouse, wheel and touch ---------- */

function pointers(v) {
  const down = new Map(); // each finger or button held: where it is
  let start = null;       // one: where the drag began; two: where each finger's time was
  const xOf = ev => ev.clientX - v.box.getBoundingClientRect().left;
  const plot = () => v.box._plot;
  const timeAt = x => { const p = plot(); return v.from + (Math.max(0, Math.min(p.w, x - p.l)) / p.w) * (v.to - v.from); };
  const drop = () => { v.sel.hidden = true; start = null; };
  v.stage.addEventListener("pointerdown", ev => {
    if (ev.button || ev.target.closest(".gmark")) return;
    v.stage.setPointerCapture(ev.pointerId);
    down.set(ev.pointerId, xOf(ev));
    drop();
    hideTip();
    if (down.size === 1) start = { x: xOf(ev) };
    else if (down.size === 2) {
      const [a, b] = [...down.values()].sort((x, y) => x - y);
      start = { two: true, ta: timeAt(a), tb: timeAt(b) };
    }
  });
  v.stage.addEventListener("pointermove", ev => {
    if (!down.has(ev.pointerId) || !start) return;
    down.set(ev.pointerId, xOf(ev));
    const p = plot();
    if (start.two) {
      // Each finger keeps the time it was put on: this zooms and moves.
      const [a, b] = [...down.values()].sort((x, y) => x - y);
      const span = Math.max(MIN_SPAN, ((start.tb - start.ta) / Math.max(20, b - a)) * p.w), mid = (start.ta + start.tb) / 2;
      const from = mid - (((a + b) / 2 - p.l) / p.w) * span;
      setView(from, from + span, 250);
      return;
    }
    const lim = x => Math.max(p.l, Math.min(p.l + p.w, x)), a = lim(Math.min(start.x, xOf(ev))), b = lim(Math.max(start.x, xOf(ev)));
    v.sel.hidden = b - a < 5;
    v.sel.style.left = a + "px";
    v.sel.style.width = b - a + "px";
  });
  const up = ev => {
    if (!down.delete(ev.pointerId)) return;
    const s = start, chosen = !v.sel.hidden;
    drop();
    if (ev.type === "pointerup" && s && !s.two && chosen) {
      const a = timeAt(s.x), b = timeAt(xOf(ev));
      setView(Math.min(a, b), Math.max(a, b));
    }
  };
  v.stage.addEventListener("pointerup", up);
  v.stage.addEventListener("pointercancel", up);
  v.stage.addEventListener("wheel", ev => {
    ev.preventDefault();
    hideTip();
    const px = ev.deltaMode === 1 ? 16 : ev.deltaMode === 2 ? 400 : 1; // lines, pages or pixels
    const dx = (ev.shiftKey && !ev.deltaX ? ev.deltaY : ev.deltaX) * px, dy = ev.deltaY * px;
    if (ev.shiftKey || Math.abs(dx) > Math.abs(dy)) {
      if (v.zoomed) { const d = (dx / plot().w) * (v.to - v.from); setView(v.from + d, v.to + d, 250); }
    } else zoomBy(Math.exp(Math.max(-1, Math.min(1, dy / 300))), timeAt(xOf(ev)));
  }, { passive: false });
}

/* ---------- to Details ---------- */

// detailsPeriod sets Details to a period (unix seconds), or "24h", and shows it.
function detailsPeriod(from, to) {
  const d = state.dt;
  if (from === "24h") {
    d.range = "24h";
  } else {
    // The exact times, which a clock time repeated by daylight saving isn't.
    d.range = "custom"; d.from = String(from); d.to = String(to);
    for (const [id, t] of [["cr-from", from], ["cr-to", to]]) { $("#" + id).value = isoDay(t); $("#" + id + "-t").value = fmtClock(t); }
    customEnds("cr"); // clears a complaint about what was typed before
  }
  setSeg($("#range-seg"), d.range);
  $("#custom-range").hidden = d.range !== "custom";
  if (currentTab() === "details") loadDetails();
  else location.hash = "details";
}

function showPeriod() {
  const v = view, [f, t] = minutes();
  closeGraph();
  if (v.zoomed) detailsPeriod(f, t);
  else detailsPeriod("24h"); // the Overview's own
  window.scrollTo(0, 0);
}

// goToEvent closes the graph and shows a mark's row in Details.
function goToEvent(e) {
  const tab = view.g.tab;
  closeGraph();
  state.wanted = { e, tried: false };
  if (tab === "ov") detailsPeriod("24h");
  else showWanted();
}

// showWanted finds the row a mark asked for, once Details has it.
function showWanted() {
  const w = state.wanted;
  if (!w || !state.dtReport) return;
  const inc = w.e.type === "incident", now = state.dtReport.generated;
  const f = $(inc ? "#inc-filter" : "#ev-filter");
  if (inc ? SEV_RANK[w.e.sev] < Number(f.value) : f.value && f.value !== w.e.type) { f.value = inc ? "0" : ""; if (inc) renderIncidents(); else renderDetailEvents(); }
  openListAt(inc ? "dt-incidents" : "dt-events", e => evKey(e) === evKey(w.e));
  const row = $$("[data-ev]", $(inc ? "#dt-incidents" : "#dt-events")).find(n => n.dataset.ev === evKey(w.e));
  if (!row && !w.tried) { // not in the period Details shows: one of its own
    w.tried = true;
    detailsPeriod(Math.floor(w.e.start / 60) * 60 - 1800, Math.ceil((w.e.end || now) / 60) * 60 + 1800);
    return;
  }
  state.wanted = null;
  if (!row) return;
  row.tabIndex = -1;
  row.classList.add("wanted");
  row.focus({ preventScroll: true });
  row.scrollIntoView({ block: "center" });
}

/* ---------- save as image ---------- */

const DRAWN = ["fill", "stroke", "stroke-width", "stroke-dasharray", "stroke-linecap", "stroke-linejoin", "opacity", "font-size", "font-weight", "font-family", "text-anchor"];

// graphPicture is the open graph as an SVG of its own, always in the light
// colours: the page's styles written into it, with its title, period, time
// zone and names.
function graphPicture() {
  const v = view, root = document.documentElement, was = root.dataset.theme;
  const W = 1200, P = 28, [f, t] = v.zoomed ? minutes() : [v.from, v.to];
  const holder = el("div", { class: "chart gv-shot" });
  const parts = [];
  let chart, names, font;
  root.dataset.theme = "light"; // put back before anything is shown
  document.body.append(holder);
  try {
    const o = paint(holder, true);
    chart = holder.querySelector("svg");
    for (const n of chart.querySelectorAll('[visibility="hidden"], [fill="transparent"]')) n.remove();
    const all = [...chart.querySelectorAll("*")], styles = all.map(n => { const c = getComputedStyle(n); return DRAWN.map(p => c.getPropertyValue(p)); });
    all.forEach((n, i) => DRAWN.forEach((p, k) => { if (styles[i][k]) n.setAttribute(p, styles[i][k]); }));
    font = getComputedStyle(document.body).fontFamily;
    names = (o.series || []).map(s => { holder.style.color = s.color; return { name: s.name, color: getComputedStyle(holder).color }; });
  } finally {
    holder.remove();
    if (was) root.dataset.theme = was; else delete root.dataset.theme;
  }
  const words = (text, x, y, size, color, weight) => el("text", { x, y, "font-family": font, "font-size": size, "font-weight": weight || 400, fill: color, text });
  parts.push(words(titleOf(v.g, v.base), P, 42, 22, "#191b1f", 650), words(periodText(f, t) + " · " + zoneText(f, t) + (v.g.noZoom ? "" : " · " + stepText((v.zoomed && !covers(v.rep) ? v.base : v.rep).step)), P, 66, 14, "#5d6370"));
  let y = 82;
  if (names.length > 1) {
    const c = document.createElement("canvas").getContext("2d");
    c.font = "13px " + font;
    let x = P;
    y = 94;
    for (const n of names) {
      const w = 22 + c.measureText(n.name).width + 20;
      if (x + w > W - P && x > P) { x = P; y += 22; }
      parts.push(el("rect", { x, y: y - 6, width: 14, height: 3, fill: n.color }), words(n.name, x + 20, y, 13, "#191b1f"));
      x += w;
    }
    y += 14;
  }
  chart.setAttribute("overflow", "visible"); chart.setAttribute("x", 16); chart.setAttribute("y", y); chart.setAttribute("width", W - 32); // room for what sticks out of the plot
  chart.setAttribute("height", 480);
  y += 480 + 26;
  parts.push(words(noteText(v.g), P, y, 13, "#5d6370"));
  const mark = words("DropTrace", W - P, 42, 14, "#5d6370", 650);
  mark.setAttribute("text-anchor", "end");
  const H = y + 20;
  return { W, H, from: f, to: t, svg: el("svg", { xmlns: SVGNS, viewBox: `0 0 ${W} ${H}`, width: W, height: H }, el("rect", { width: W, height: H, fill: "#ffffff" }), parts, chart, mark) };
}

async function saveImage() {
  const v = view;
  try {
    const pic = graphPicture(), img = new Image(), c = document.createElement("canvas");
    await new Promise((ok, no) => {
      img.onload = ok;
      img.onerror = () => no(new Error("the picture couldn't be drawn"));
      img.src = "data:image/svg+xml;charset=utf-8," + encodeURIComponent(new XMLSerializer().serializeToString(pic.svg));
    });
    c.width = pic.W * 2; c.height = pic.H * 2;
    c.getContext("2d").drawImage(img, 0, 0, c.width, c.height);
    const from = Math.floor(pic.from), to = Math.ceil(pic.to);
    if (NT.inApp) {
      const r = await NT.saveImage({ graph: fileOf(v.g, v.base), from, to, png: c.toDataURL("image/png").split(",")[1] });
      if (r.ok) toast("Saved " + (r.file || ""), "good");
      else if (r.error) toast("Couldn't save: " + r.error, "bad");
      return;
    }
    const blob = await new Promise(ok => c.toBlob(ok, "image/png"));
    const stamp = t => isoDay(t) + "-" + fmtClock(t).replace(":", "");
    const a = el("a", { href: URL.createObjectURL(blob), download: "droptrace-graph-" + fileOf(v.g, v.base) + "-" + stamp(from) + "-to-" + (isoDay(from) === isoDay(to) ? stamp(to).slice(-4) : stamp(to)) + ".png" });
    document.body.append(a);
    a.click();
    a.remove();
    setTimeout(() => URL.revokeObjectURL(a.href), 60000);
  } catch (e) { toast("Couldn't save the image: " + e.message, "bad"); }
}

/* ---------- opening one ---------- */

for (const [id, g] of Object.entries(GRAPHS)) {
  const box = $("#" + id), head = box.closest(".card").querySelector(".card-head");
  head.classList.add("has-expand");
  head.append(el("button", { class: "icon-btn expand", type: "button", title: "Open this graph full screen", "aria-label": "Open full screen: " + (g.name || g.title), onclick: () => openGraph(id),
    html: '<svg viewBox="0 0 24 24" aria-hidden="true"><path d="M14 4h6v6M20 4l-7 7M10 20H4v-6M4 20l7-7" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"/></svg>' }));
  box.classList.add("opens");
  box.addEventListener("click", () => openGraph(id));
}
// A page change (the tray's Settings, Back) closes it.
window.addEventListener("hashchange", closeGraph);

window.drawGraphs = drawGraphs;
window.showWanted = showWanted;
})();
