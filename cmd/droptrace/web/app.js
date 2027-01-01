/* DropTrace dashboard. Plain JavaScript, no libraries, so it works when the
   internet is down. One page for every edition: the service's web page serves it
   over HTTP (read-only, no Settings tab); the desktop apps show it in their
   own window and talk to the program through bridge.js, with no web server. */
"use strict";

const $ = (s, root = document) => root.querySelector(s);
const $$ = (s, root = document) => Array.from(root.querySelectorAll(s));
const SVGNS = "http://www.w3.org/2000/svg";

function el(tag, attrs, ...kids) {
  const svgTags = ["svg", "path", "line", "rect", "g", "text", "circle", "polyline", "defs", "clipPath"];
  const n = svgTags.includes(tag) ? document.createElementNS(SVGNS, tag) : document.createElement(tag);
  if (attrs) {
    for (const [k, v] of Object.entries(attrs)) {
      if (v === null || v === undefined || v === false) continue;
      if (k === "text") n.textContent = v;
      else if (k === "html") n.innerHTML = v;
      else if (k.startsWith("on")) n.addEventListener(k.slice(2), v);
      else n.setAttribute(k, v === true ? "" : v);
    }
  }
  for (const k of kids.flat()) {
    if (k === null || k === undefined || k === false) continue;
    n.append(k instanceof Node ? k : document.createTextNode(String(k)));
  }
  return n;
}

// canChange: this page may change things (Settings, Profiles, the speed
// test, Re-measure): the desktop apps, and the web page while it may save
// (WEB_SETTINGS, #80). In Docker nothing is saved: Settings prints lines to
// copy instead (web_print, #176). Never the Viewer.
function canChange(s) { return !!s && !s.viewer && (!s.web_page || !!s.web_settings); }

// waitForService: after a save from the web page that restarts it, the
// service (and the page with it) is gone for a few seconds. Back when it
// answers with a new start time (was is the old one), or false after a minute.
async function waitForService(was) {
  for (let i = 0; i < 60; i++) {
    await new Promise(r => setTimeout(r, 1000));
    try { const st = await NT.get("/api/status"); if (st.started && st.started !== was) return true; } catch (e) { /* still restarting */ }
  }
  return false;
}

function esc(s) {
  return String(s).replace(/[&<>"']/g, c => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" }[c]));
}

/* ---------- formatting ---------- */

function fmtDur(sec) {
  sec = Math.round(sec || 0);
  if (sec < 60) return sec + "s";
  if (sec < 3600) return Math.floor(sec / 60) + "m " + (sec % 60) + "s";
  if (sec < 86400) return Math.floor(sec / 3600) + "h " + Math.floor((sec % 3600) / 60) + "m";
  return Math.floor(sec / 86400) + "d " + Math.floor((sec % 86400) / 3600) + "h";
}
function fmtMs(v) {
  if (v === null || v === undefined || isNaN(v)) return "–";
  return v >= 100 ? Math.round(v).toString() : v.toFixed(1);
}
function fmtPct(v, d = 2) { return (v || 0).toFixed(d) + "%"; }
const pad = n => String(n).padStart(2, "0");

// Every time on the page is in the logs' time zone, not the browser's (#119).
// zones, from the status, lists that zone's offsets from UTC: [from, seconds],
// oldest first. A browser can't work them out itself for a zone it doesn't
// know, or one with only an offset (some Viewer files).
let zones = [];
function zoneOffset(t) {
  if (!zones.length) return -new Date(t * 1000).getTimezoneOffset() * 60;
  let i = zones.length - 1;
  while (i > 0 && t < zones[i][0]) i--;
  return zones[i][1];
}
// wall gives t's clock time there, in a Date's UTC fields; unwall turns such
// a clock time (in seconds) back. One the clocks skip becomes the time after.
function wall(t) { return new Date((t + zoneOffset(t)) * 1000); }
function unwall(w) {
  const t = w - zoneOffset(w - zoneOffset(w));
  return t + zoneOffset(t) === w ? t : w - Math.min(zoneOffset(w - 86400), zoneOffset(w + 86400));
}
function fmtClock(t) { const d = wall(t); return pad(d.getUTCHours()) + ":" + pad(d.getUTCMinutes()); }
function fmtClockS(t) { return fmtClock(t) + ":" + pad(wall(t).getUTCSeconds()); }
const MONTHS = ["Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"];
function fmtDay(t) { return dayLabel(isoDay(t)); }
function fmtDate(t) { return fmtDay(t) + " " + wall(t).getUTCFullYear(); }
function fmtWhen(t) {
  const day = isoDay(t), today = isoDay(Date.now() / 1000);
  if (day === today) return "Today " + fmtClockS(t);
  if (day === addDays(today, -1)) return "Yesterday " + fmtClockS(t);
  return fmtDay(t) + " " + fmtClockS(t);
}
function isoDay(t) { return wall(t).toISOString().slice(0, 10); }
// These work on the day itself (YYYY-MM-DD), which has no time zone.
function dayLabel(iso) { return Number(iso.slice(8)) + " " + MONTHS[Number(iso.slice(5, 7)) - 1]; }
function addDays(iso, n) { const d = new Date(iso + "T00:00:00Z"); d.setUTCDate(d.getUTCDate() + n); return d.toISOString().slice(0, 10); }

const LAYERS = {
  lan: { name: "Local network", color: "var(--layer-lan)", text: "Your router (or a device on your side before the ISP) stopped answering too, or this computer's Wi-Fi or adapter went down." },
  line: { name: "Router to ISP", color: "var(--layer-line)", text: "Your side kept answering, but the ISP's first hop didn't." },
  isp: { name: "Inside the ISP or beyond", color: "var(--layer-isp)", text: "Your side and the ISP's first hops kept answering, but nothing further did." },
  beyond: { name: "Past your network", color: "var(--layer-beyond)", text: "Your side kept answering, but no ISP hop was answering pings beforehand, so it can't be narrowed down to the line or inside the ISP." },
  icmp: { name: "Pings only", color: "var(--layer-icmp)", text: "Pings failed but TCP connections still worked." },
  unknown: { name: "Unknown", color: "var(--layer-unknown)", text: "Not enough data to place it." },
  ongoing: { name: "Still going", color: "var(--bad)", text: "" },
};
// Under "Where the pings stopped": each probe's pings are separate packets.
const PING_NOTE = "Each hop is pinged separately, and routers answer pings to themselves at low priority, so random packet loss can make one hop look down while traffic still passed it. Read this as where the pings stopped, with each incident's evidence.";

/* ---------- data ---------- */

// Go sends an empty list as null; the page always gets an array for these.
const LIST_FIELDS = ["bars", "dns", "events", "gaps", "incidents", "notes", "ongoing", "probes", "profiles", "recent", "series", "speed_tests", "targets", "tcp", "tls", "traces"];
// The first status brings the logs' time zone: nothing is drawn before it.
let gotStatus;
const firstStatus = new Promise(resolve => { gotStatus = resolve; });
async function api(path) {
  if (path !== "/api/status") await firstStatus;
  const r = await NT.get(path);
  if (r && typeof r === "object" && !Array.isArray(r)) for (const k of LIST_FIELDS) if (r[k] === null) r[k] = [];
  return r;
}

const state = {
  status: null,
  statusAt: 0,
  ovReport: null,
  dt: { range: "24h" },
  dtReport: null,
  log: { range: "24h" },
  ex: { range: "7d" },
};

function rangeQS(r) {
  if (r.range === "custom") return "from=" + encodeURIComponent(r.from) + "&to=" + encodeURIComponent(r.to);
  return "range=" + r.range;
}

/* ---------- theme ---------- */

function getStored(k) { try { return localStorage.getItem(k); } catch (e) { return null; } }
function setStored(k, v) { try { localStorage.setItem(k, v); } catch (e) { /* private window */ } }
function applyTheme(t) {
  if (t === "light" || t === "dark") document.documentElement.dataset.theme = t;
  else delete document.documentElement.dataset.theme;
}
applyTheme(getStored("nt-theme"));
$("#theme-btn").addEventListener("click", () => {
  const dark = document.documentElement.dataset.theme
    ? document.documentElement.dataset.theme === "dark"
    : matchMedia("(prefers-color-scheme: dark)").matches;
  const next = dark ? "light" : "dark";
  applyTheme(next);
  setStored("nt-theme", next);
  rerenderCharts();
});

/* ---------- tabs ---------- */

const TABS = ["overview", "details", "diagnostics", "logs", "export", "settings"];
function currentTab() {
  const h = location.hash.replace("#", "") || window.NT_START_TAB || "";
  return TABS.includes(h) ? h : "overview";
}
function showTab() {
  const t = currentTab();
  $$(".tab").forEach(s => (s.hidden = s.id !== "tab-" + t));
  $$(".tabs a").forEach(a => a.classList.toggle("active", a.dataset.tab === t));
  if (t === "overview") loadOverview();
  if (t === "details") loadDetails();
  if (t === "diagnostics" && window.loadDiagnostics) window.loadDiagnostics();
  if (t === "logs") loadLogs();
  if (t === "export") updateExportLinks();
  if (t === "settings" && window.loadSettings) window.loadSettings();
  window.scrollTo(0, 0);
}
window.addEventListener("hashchange", showTab);
// The tray menu's "Settings" while the window is already open.
document.addEventListener("nt-tab", e => { if (TABS.includes(e.detail)) location.hash = e.detail; });

/* ---------- tooltip ---------- */

const tip = $("#tooltip");
function showTip(x, y, node) {
  tip.replaceChildren(node);
  tip.hidden = false;
  const r = tip.getBoundingClientRect();
  let left = x + 14, top = y + 14;
  if (left + r.width > innerWidth - 8) left = x - r.width - 14;
  if (top + r.height > innerHeight - 8) top = y - r.height - 14;
  tip.style.left = Math.max(8, left) + "px";
  tip.style.top = Math.max(8, top) + "px";
}
function hideTip() { tip.hidden = true; }

/* ---------- charts ---------- */

const charts = new Map(); // container -> render function, re-run on resize/theme
const ro = new ResizeObserver(entries => {
  for (const e of entries) { const fn = charts.get(e.target); if (fn) fn(); }
});
function registerChart(box, fn) {
  if (!charts.has(box)) ro.observe(box);
  charts.set(box, fn);
  fn();
}
function dropChart(box) { charts.delete(box); ro.unobserve(box); }
function rerenderCharts() { for (const fn of charts.values()) fn(); }

function niceMax(v) {
  if (!(v > 0)) return 1;
  const raw = v / 4, e = Math.pow(10, Math.floor(Math.log10(raw)));
  for (const m of [1, 1.5, 2, 2.5, 3, 4, 5, 6, 8, 10]) if (m * e >= raw) return +(m * e * 4).toPrecision(6);
  return 40 * e;
}
function durAxis(v) {
  if (v < 60) return Math.round(v) + "s";
  if (v < 3600) return +(v / 60).toFixed(1) + "m";
  return +(v / 3600).toFixed(1) + "h";
}
function axisFmt(v) {
  if (v === Math.trunc(v)) return String(v);
  return v < 1 ? v.toFixed(2) : v.toFixed(1);
}
function timeLabel(t, span) {
  return span > 36 * 3600 ? fmtDay(t) : fmtClock(t);
}

// timeTicks are round clock times in the logs' time zone from one time to
// another, about count of them.
const TICK_STEPS = [60, 120, 300, 600, 900, 1800, 3600, 7200, 10800, 21600, 43200, 86400, 172800, 604800, 1209600];
function timeTicks(from, to, count) {
  const every = TICK_STEPS.find(s => (to - from) / s <= count) || 2592000;
  const out = [];
  for (let w = Math.ceil((from + zoneOffset(from)) / every) * every; w <= to + zoneOffset(to); w += every) {
    const t = unwall(w);
    if (t >= from && t <= to && t !== out[out.length - 1]) out.push(t);
  }
  return { times: out, text: t => every >= 86400 ? fmtDay(t) : to - from > 86400 && fmtClock(t) === "00:00" ? fmtDay(t) : fmtClock(t) };
}
// timeAxis draws them under a graph that has a domain.
function timeAxis(axis, o, xt, pw, H, W) {
  const tk = timeTicks(o.domain[0], o.domain[1], Math.max(2, Math.floor(pw / 80)));
  for (const t of tk.times) axis.append(el("text", { x: Math.min(W - 16, xt(t)), y: H - 6, "text-anchor": "middle", text: tk.text(t) }));
}
let clipSeq = 0;
// clipped is a group whose contents stay inside the plot.
function clipped(svg, m, pw, H) {
  const id = "plot-clip-" + (++clipSeq);
  svg.append(el("defs", null, el("clipPath", { id }, el("rect", { x: m.l, y: 0, width: pw, height: H }))));
  const g = el("g", { "clip-path": "url(#" + id + ")" });
  svg.append(g);
  return g;
}

/* lineChart: opts = {times, step, series:[{name,color,values}], down, threshold, unit, fmt, empty}.
   The full-screen graph (graphs.js) adds: domain [from, to], the times the
   plot spans, whichever points there are; marks, drawn above it; noLegend. */
function lineChart(box, opts) {
  registerChart(box, () => drawLine(box, opts));
}

function drawLine(box, o) {
  box.replaceChildren();
  const multi = o.series.length > 1 && !o.noLegend;
  let host = box;
  if (multi) {
    const wrap = el("div", { class: "chart-wrap" });
    const legend = el("div", { class: "legend" }, o.series.map(s => el("span", null, el("i", { style: "background:" + s.color }), s.name)));
    host = el("div", { class: "chart-area" });
    wrap.append(legend, host);
    box.append(wrap);
  }
  const W = Math.max(200, host.clientWidth), H = Math.max(80, host.clientHeight);
  const m = { l: 40, r: 8, t: o.marks ? 30 : 8, b: 22 };
  const pw = W - m.l - m.r, ph = H - m.t - m.b;
  const n = o.times.length, dom = o.domain, step = o.step || 60;
  box._plot = { l: m.l, w: pw };
  const svg = el("svg", { viewBox: `0 0 ${W} ${H}`, role: "img", "aria-label": o.label || "chart" });
  host.append(svg);
  const xt = t => m.l + ((t - dom[0]) / (dom[1] - dom[0])) * pw;
  const inView = i => !dom || (o.times[i] + step > dom[0] && o.times[i] < dom[1]);
  const anyData = o.series.some(s => s.values.some((v, i) => v !== null && v !== undefined && inView(i)));
  if (!n || !anyData) {
    if (dom) { // still a graph of that time, with its dropouts
      const axis = el("g", { class: "axis" });
      timeAxis(axis, o, xt, pw, H, W);
      svg.append(axis);
      if (o.marks) o.marks(svg, xt, m, pw, ph);
    }
    svg.append(el("text", { x: W / 2, y: H / 2, "text-anchor": "middle", class: "empty", text: o.empty || "No data for this period yet" }));
    return;
  }
  let max = 0;
  for (const s of o.series) s.values.forEach((v, i) => { if (v > max && inView(i)) max = v; });
  if (o.threshold > max) max = o.threshold * 1.1;
  if (o.minMax && max < o.minMax) max = o.minMax;
  max = niceMax(max);
  // With a domain a point sits in the middle of the time it covers.
  const x = i => dom ? xt(o.times[i] + step / 2) : m.l + (n === 1 ? pw / 2 : (i * pw) / (n - 1));
  const y = v => m.t + ph - (Math.min(v, max) / max) * ph;
  const bw = dom ? (step / (dom[1] - dom[0])) * pw : pw / Math.max(1, n - 1);
  const plot = dom ? clipped(svg, m, pw, H) : svg;

  // downtime bands
  if (o.down) {
    const g = el("g");
    o.down.forEach((d, i) => {
      if (d > 0) g.append(el("rect", { class: "down", x: x(i) - bw / 2, y: m.t, width: Math.max(bw, 2), height: ph }));
    });
    plot.append(g);
  }
  // grid + y axis
  const grid = el("g", { class: "grid" }), axis = el("g", { class: "axis" });
  for (let i = 0; i <= 4; i++) {
    const v = (max * i) / 4, gy = y(v);
    grid.append(el("line", { x1: m.l, x2: W - m.r, y1: gy, y2: gy }));
    axis.append(el("text", { x: m.l - 6, y: gy + 3.5, "text-anchor": "end", text: axisFmt(v) + (i === 4 && o.unit ? " " + o.unit : "") }));
  }
  const span = dom ? dom[1] - dom[0] : o.times[n - 1] - o.times[0];
  const ticks = Math.max(2, Math.min(6, Math.floor(pw / 110)));
  if (dom) timeAxis(axis, o, xt, pw, H, W);
  else for (let k = 0; k <= ticks; k++) {
    const i = Math.round((k * (n - 1)) / ticks);
    const anchor = k === 0 ? "start" : k === ticks ? "end" : "middle";
    axis.append(el("text", { x: x(i), y: H - 6, "text-anchor": anchor, text: timeLabel(o.times[i], span) }));
  }
  svg.append(grid, axis);
  if (o.threshold > 0) svg.append(el("line", { class: "thresh", x1: m.l, x2: W - m.r, y1: y(o.threshold), y2: y(o.threshold) }));
  // series
  for (const s of o.series) {
    let d = "", pen = false;
    s.values.forEach((v, i) => {
      if (v === null || v === undefined) { pen = false; return; }
      d += (pen ? "L" : "M") + x(i).toFixed(1) + " " + y(v).toFixed(1);
      pen = true;
    });
    // single isolated points need a dot to be visible
    s.values.forEach((v, i) => {
      const prev = s.values[i - 1], next = s.values[i + 1];
      if (v !== null && v !== undefined && (prev === null || prev === undefined) && (next === null || next === undefined))
        plot.append(el("circle", { cx: x(i), cy: y(v), r: 2, fill: s.color }));
    });
    plot.append(el("path", { class: "series", d, stroke: s.color }));
  }
  // hover layer
  const cross = el("line", { class: "cross", y1: m.t, y2: m.t + ph, visibility: "hidden" });
  const dots = o.series.map(s => el("circle", { r: 4, fill: s.color, stroke: "var(--surface)", "stroke-width": 2, visibility: "hidden" }));
  svg.append(cross, ...dots);
  const hit = el("rect", { x: m.l, y: 0, width: pw, height: H, fill: "transparent" });
  svg.append(hit);
  if (o.marks) o.marks(svg, xt, m, pw, ph);
  const leave = () => { cross.setAttribute("visibility", "hidden"); dots.forEach(d => d.setAttribute("visibility", "hidden")); hideTip(); };
  const move = ev => {
    if (ev.buttons) { leave(); return; } // choosing a period
    const r = svg.getBoundingClientRect();
    const px = ((ev.clientX - r.left) / r.width) * W;
    const i = dom ? Math.floor((dom[0] + ((px - m.l) / pw) * (dom[1] - dom[0]) - o.times[0]) / step)
      : Math.max(0, Math.min(n - 1, Math.round(((px - m.l) / pw) * (n - 1))));
    if (i < 0 || i >= n) { leave(); return; }
    cross.setAttribute("x1", x(i)); cross.setAttribute("x2", x(i)); cross.setAttribute("visibility", "visible");
    const body = el("div");
    const t0 = o.times[i], t1 = t0 + (o.step || 60);
    body.append(el("div", { class: "tt-time", text: (dom || span > 36 * 3600 ? fmtDay(t0) + " " : "") + fmtClock(t0) + "–" + fmtClock(t1) }));
    o.series.forEach((s, k) => {
      const v = s.values[i];
      if (v === null || v === undefined) { dots[k].setAttribute("visibility", "hidden"); return; }
      dots[k].setAttribute("cx", x(i)); dots[k].setAttribute("cy", y(v)); dots[k].setAttribute("visibility", "visible");
      body.append(el("div", { class: "tt-row" }, el("span", null, el("i", { style: "background:" + s.color }), s.name), el("b", { text: (o.fmt || fmtMs)(v) + " " + (o.unit || "") })));
    });
    if (o.extra) { const e = o.extra(i); if (e) body.append(e); }
    if (o.down && o.down[i] > 0) body.append(el("div", { class: "tt-bad", text: "No target answering for " + fmtDur(o.down[i]) }));
    showTip(ev.clientX, ev.clientY, body);
  };
  hit.addEventListener("mousemove", move);
  hit.addEventListener("mouseleave", leave);
}

/* barChart: opts = {labels, values, color, unit, fmt, tipLabels}, and for the
   full-screen graph domain with times and step, as in lineChart. */
function barChart(box, opts) {
  registerChart(box, () => drawBars(box, opts));
}

/* drawBars: opts = {labels, values, color, name, fmt, axisFmt, minMax, empty}.
   A graph along time adds times and step. The one by hour, day, week or month
   (#129) adds: marks, the text above a dashed line where a new day, week,
   month or year starts ("" for none; the first bar's has no line); hours, each
   bar's hour of the day; none, which bars have no data. */
function drawBars(box, o) {
  box.replaceChildren();
  const W = Math.max(200, box.clientWidth), H = Math.max(80, box.clientHeight);
  const m = { l: 40, r: 8, t: o.marks ? 24 : 8, b: 22 };
  const pw = W - m.l - m.r, ph = H - m.t - m.b;
  const n = o.values.length, dom = o.domain;
  box._plot = { l: m.l, w: pw };
  const svg = el("svg", { viewBox: `0 0 ${W} ${H}`, role: "img", "aria-label": o.label || "bar chart" });
  box.append(svg);
  const xt = t => m.l + ((t - dom[0]) / (dom[1] - dom[0])) * pw;
  const inView = i => !dom || (o.times[i] + o.step > dom[0] && o.times[i] < dom[1]);
  const seen = o.values.filter((v, i) => inView(i));
  const max = niceMax(Math.max(...seen, o.minMax || 0));
  if (seen.every(v => !v)) {
    svg.append(el("text", { x: W / 2, y: H / 2, "text-anchor": "middle", class: "empty", text: o.empty || "Nothing in this period" }));
  }
  const grid = el("g", { class: "grid" }), axis = el("g", { class: "axis" });
  for (let i = 0; i <= 4; i++) {
    const v = (max * i) / 4, gy = m.t + ph - (v / max) * ph;
    grid.append(el("line", { x1: m.l, x2: W - m.r, y1: gy, y2: gy }));
    axis.append(el("text", { x: m.l - 6, y: gy + 3.5, "text-anchor": "end", text: (o.axisFmt || axisFmt)(v) }));
  }
  svg.append(grid, axis);
  const plot = dom ? clipped(svg, m, pw, H) : svg;
  const slot = dom ? (o.step / (dom[1] - dom[0])) * pw : pw / Math.max(1, n);
  const bw = Math.max(1, Math.min(28, slot - 2));
  let every = Math.ceil(n / Math.max(2, Math.floor(pw / 70)));
  if (o.hours) every = [1, 2, 3, 4, 6, 8, 12].find(x => x >= every) || 24; // so they're round hours
  if (o.none) o.none.forEach((no, i) => { if (no) plot.append(el("rect", { class: "bar-none", x: m.l + slot * i, y: m.t, width: slot, height: ph })); });
  if (o.marks) barMarks(plot, o, m, slot, ph, W);
  if (dom) timeAxis(axis, o, xt, pw, H, W);
  o.values.forEach((v, i) => {
    const cx = dom ? xt(o.times[i] + o.step / 2) : m.l + slot * i + slot / 2;
    if (!dom && (o.hours ? o.hours[i] : i) % every === 0) axis.append(el("text", { x: cx, y: H - 6, "text-anchor": "middle", text: o.labels[i] }));
    if (!v || !inView(i)) return;
    const h = Math.max(2, (Math.min(v, max) / max) * ph);
    const r = Math.min(4, bw / 2);
    const x0 = cx - bw / 2, y0 = m.t + ph - h;
    const d = `M${x0} ${m.t + ph}V${y0 + r}Q${x0} ${y0} ${x0 + r} ${y0}H${x0 + bw - r}Q${x0 + bw} ${y0} ${x0 + bw} ${y0 + r}V${m.t + ph}Z`;
    plot.append(el("path", { d, fill: o.color }));
  });
  const hit = el("rect", { x: m.l, y: 0, width: pw, height: H, fill: "transparent" });
  svg.append(hit);
  hit.addEventListener("mousemove", ev => {
    if (ev.buttons) { hideTip(); return; } // choosing a period
    const r = svg.getBoundingClientRect();
    const px = ((ev.clientX - r.left) / r.width) * W;
    const i = dom ? Math.floor((dom[0] + ((px - m.l) / pw) * (dom[1] - dom[0]) - o.times[0]) / o.step)
      : Math.max(0, Math.min(n - 1, Math.floor((px - m.l) / slot)));
    if (i < 0 || i >= n) { hideTip(); return; }
    showTip(ev.clientX, ev.clientY, el("div", null, el("div", { class: "tt-time", text: o.tipLabels ? o.tipLabels[i] : o.labels[i] }),
      el("div", { class: "tt-row" }, el("span", { text: o.name }), el("b", { text: o.none && o.none[i] ? "no data" : (o.fmt || String)(o.values[i]) }))));
  });
  hit.addEventListener("mouseleave", hideTip);
}

// barMarks draws the dashed lines, each with its date on top. A date that
// would run past the next line is left out (its own line stays).
function barMarks(plot, o, m, slot, ph, W) {
  const at = o.marks.map((text, i) => ({ text, i, x: m.l + slot * i })).filter(k => k.text);
  at.forEach((k, j) => {
    if (k.i) plot.append(el("line", { class: "bar-mark", x1: k.x, x2: k.x, y1: 4, y2: m.t + ph }));
    const w = k.text.length * 6.6 + 4, x = k.x + (k.i ? 4 : 0);
    if (x + w > (at[j + 1] ? at[j + 1].x : W)) return;
    plot.append(el("text", { class: "bar-mark-text", x, y: 13, text: k.text }));
  });
}

function sparkline(values) {
  const W = 120, H = 26;
  const svg = el("svg", { class: "spark", viewBox: `0 0 ${W} ${H}`, preserveAspectRatio: "none", "aria-hidden": "true" });
  if (!values || !values.length) return svg;
  const ok = values.filter(v => v >= 0);
  const max = Math.max(1, ...ok) * 1.15;
  const n = 120, off = n - values.length, step = W / (n - 1);
  let d = "", pen = false;
  values.forEach((v, i) => {
    const x = (off + i) * step;
    if (v < 0) {
      pen = false;
      svg.append(el("rect", { x: x - 0.6, y: 0, width: 1.6, height: H, fill: "var(--bad)", opacity: 0.75 }));
      return;
    }
    d += (pen ? "L" : "M") + x.toFixed(1) + " " + (H - 2 - (v / max) * (H - 4)).toFixed(1);
    pen = true;
  });
  svg.append(el("path", { d, fill: "none", stroke: "var(--accent)", "stroke-width": 1.4, "vector-effect": "non-scaling-stroke" }));
  return svg;
}

/* ---------- shared pieces ---------- */

const ICONS = {
  ok: '<svg viewBox="0 0 24 24"><path d="M5 12.5l4.5 4.5L19 7.5" fill="none" stroke="currentColor" stroke-width="2.8" stroke-linecap="round" stroke-linejoin="round"/></svg>',
  down: '<svg viewBox="0 0 24 24"><path d="M6 6l12 12M18 6L6 18" fill="none" stroke="currentColor" stroke-width="2.8" stroke-linecap="round"/></svg>',
  warn: '<svg viewBox="0 0 24 24"><path d="M12 4v10M12 18.5v.5" fill="none" stroke="currentColor" stroke-width="3" stroke-linecap="round"/></svg>',
  info: '<svg viewBox="0 0 24 24" aria-hidden="true"><circle cx="12" cy="12" r="9.5" fill="none" stroke="currentColor" stroke-width="2"/><path d="M12 11v6M12 7v.5" fill="none" stroke="currentColor" stroke-width="2.4" stroke-linecap="round"/></svg>',
  arrow: '<svg viewBox="0 0 24 24"><path d="M4 12h15M14 6l6 6-6 6" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"/></svg>',
};

// key says which of TILE_ABOUT explains the block, for its (i) (#168).
function tile(key, label, value, unit, sub, status) {
  const lab = el("div", { class: "tile-label" });
  if (status) lab.append(el("span", { class: "status-dot " + (status === "bad" ? "bad" : status === "idle" ? "idle" : "") }));
  lab.append(label);
  return { key, label, parts: [lab,
    el("div", { class: "tile-value" }, value, unit ? el("small", { text: unit }) : null),
    el("div", { class: "tile-sub", text: sub || "\u00a0" })] };
}

// setTiles fills a row of blocks. They're kept from one refresh to the next, so
// an explanation being read, and the keyboard's place, survive it.
function setTiles(box, r, tiles) {
  if (box.children.length !== tiles.length) box.replaceChildren(...tiles.map(newTile));
  tiles.forEach((t, i) => {
    const n = box.children[i];
    n.about = () => aboutTile(t.key, t.label, r);
    n.querySelector(".tile-body").replaceChildren(...t.parts);
    n.querySelector(".tile-info").setAttribute("aria-label", "About " + t.label);
    if (about.tile === n) showAbout(n);
  });
}

function newTile() {
  const info = el("button", { type: "button", class: "tile-info", "aria-expanded": "false", html: ICONS.info });
  const n = el("div", { class: "tile" }, el("div", { class: "tile-body" }), info);
  // A mouse opens it by hovering, a finger by tapping, the keyboard by reaching
  // the (i); Enter and Escape close it.
  let touch = false;
  n.addEventListener("pointerenter", ev => { if (ev.pointerType === "mouse") showAbout(n); });
  n.addEventListener("pointerleave", ev => { if (ev.pointerType === "mouse" && about.tile === n && !info.matches(":focus-visible")) hideAbout(); });
  n.addEventListener("pointerdown", ev => { touch = ev.pointerType !== "mouse"; });
  n.addEventListener("click", ev => {
    const key = ev.detail === 0;
    if (!touch && !key) return;
    if (about.tile === n) hideAbout(); else showAbout(n);
  });
  info.addEventListener("focus", () => { if (info.matches(":focus-visible")) showAbout(n); });
  info.addEventListener("blur", () => { if (about.tile === n) hideAbout(); });
  return n;
}

const about = { box: $("#about"), tile: null };
function showAbout(n) {
  if (about.tile && about.tile !== n) hideAbout();
  about.tile = n;
  about.box.replaceChildren(...n.about());
  about.box.hidden = false;
  const info = n.querySelector(".tile-info");
  info.setAttribute("aria-expanded", "true");
  info.setAttribute("aria-describedby", "about");
  placeAbout();
}
function hideAbout() {
  if (!about.tile) return;
  const info = about.tile.querySelector(".tile-info");
  info.setAttribute("aria-expanded", "false");
  info.removeAttribute("aria-describedby");
  about.tile = null;
  about.box.hidden = true;
}
// Under its block, or over it when there's more room there. clientWidth leaves
// out the scrollbar, which innerWidth counts.
function placeAbout() {
  if (!about.tile) return;
  const t = about.tile.getBoundingClientRect();
  if (!t.width || t.bottom < 0 || t.top > innerHeight) { hideAbout(); return; }
  const b = about.box.getBoundingClientRect();
  const over = t.bottom + 6 + b.height > innerHeight - 8 && t.top > innerHeight - t.bottom;
  const top = over ? t.top - 6 - b.height : t.bottom + 6;
  about.box.style.left = Math.max(8, Math.min(t.left, document.documentElement.clientWidth - 8 - b.width)) + "px";
  about.box.style.top = Math.max(8, Math.min(top, innerHeight - 8 - b.height)) + "px";
}
addEventListener("scroll", placeAbout, { passive: true });
addEventListener("resize", placeAbout);
document.addEventListener("pointerdown", ev => { if (about.tile && !about.tile.contains(ev.target)) hideAbout(); });
document.addEventListener("keydown", ev => { if (ev.key === "Escape") hideAbout(); });

function everyText(sec) {
  for (const [n, unit] of [[3600, "hour"], [60, "minute"], [1, "second"]]) {
    if (sec >= n && sec % n === 0) return "every " + (sec === n ? unit : sec / n + " " + unit + "s");
  }
  return "every " + sec + " seconds";
}

// aboutTile explains a block: what's counted, how, what's left out, and what the
// figure is useful for. It has to match how analyser/report.go works it out.
function aboutTile(key, label, r) {
  const m = r.method || {}, n = m.drop_after || 3;
  const inRow = k => k === 1 ? "1 lost ping" : k + " pings lost in a row";
  const lost = inRow(n) + ((m.drop_after_changes || []).length > 1
    ? " (" + m.drop_after_changes.map((d, i) => d.after + (i ? " from " + fmtWhen(d.from).replace(/^[TY]/, c => c.toLowerCase()) : " at first")).join(", ") + ")" : "");
  // How often a check runs: the Viewer may not know, and a check can be off.
  const often = (sec, what) => sec ? what + " " + everyText(sec) + "." : m.partial ? "" : "This check is off in the settings now.";
  const [counted, left, use] = {
    uptime: ["The share of the monitored time that wasn't in a dropout: the monitored time less the time down, divided by the monitored time.",
      "Time with nothing recorded (the monitor off, or the computer asleep) counts as neither up nor down. Slow or lossy minutes still count as up.",
      "comparing one period with another, or with an uptime figure your ISP gives."],
    dropouts: ["Times every internet target stopped answering at once. One starts after " + lost + ", and ends when a target answers again.",
      "One target or only the router going quiet isn't counted here, and IPv6 dropouts are counted separately.",
      "showing how often the connection drops. Each one is listed with its times in the fault report."],
    down: ["The length of every dropout added together, each from its first lost ping until a target answered again. Only the part inside this period is added.",
      "Pings lost in a shorter run than makes a dropout aren't in it: they're in Packet loss. IPv6 dropouts aren't added.",
      "showing how much time was lost: a few long dropouts and many short ones can have the same count."],
    latency: ["How long a ping takes to reach an internet target and come back, averaged over every reply from all of the targets" + (m.ping_every ? " (each is pinged " + everyText(m.ping_every) + ")." : "."),
      "\u201c95% under\u201d takes each minute's average: 95% of the minutes were at or under it. Pings with no reply have no time, so they're left out.",
      "seeing how quickly the connection responds, which calls, games and remote desktops depend on."],
    loss: ["The share of pings to the internet targets that got no reply" + (m.ping_timeout ? " within " + m.ping_timeout + (m.ping_timeout === 1 ? " second." : " seconds.") : "."),
      "Pings lost in a dropout are left out, as Time down covers those. Shorter runs of lost pings are counted here.",
      "finding a connection that stays up but loses data, which can make calls choppy and pages stall."],
    jitter: ["How much the reply time changes from one ping to the next, for the same target, averaged over the targets and then over the minutes.",
      "A steady connection has low jitter even when its latency is high. Pings with no reply are left out.",
      "judging calls, video meetings and games, which need replies to arrive evenly."],
    incidents: ["Spells of trouble, each made of the events that happened together: a dropout, high latency, packet loss, or a check failing.",
      "Which events make one, and how severe it is, are set by the profile's event rules. Ones set off only by one of DropTrace's own speed tests aren't counted.",
      "seeing how many separate times something went wrong. Each one is listed further down with what was measured."],
    maxlat: ["The slowest single reply from any internet target, with the fastest one under it.",
      "One slow ping sets this figure, so read it beside Latency's average and 95% figure. Pings with no reply" + (m.ping_timeout ? " within " + m.ping_timeout + (m.ping_timeout === 1 ? " second" : " seconds") : "") + " have no time, so they're left out.",
      "seeing how bad the spikes were, which an average hides."],
    target: ["Times one internet target stopped answering while another still did: one starts after " + lost + ", and ends when it answers again.",
      "These aren't dropouts, as the connection was still up. When every target stops, it's counted in Dropouts instead.",
      "telling trouble reaching one target from trouble with the whole connection."],
    route: ["Times a step (hop) near the start of the route to the internet answered from a different address than before, comparing one traceroute with the next. " + often(m.partial ? 0 : m.trace_every, "Checked"),
      "Hops that don't answer are skipped, and traceroutes during a dropout aren't compared. A route can change without anything being wrong.",
      "comparing the times of changes with the times of dropouts and latency jumps."],
    degraded: ["Minutes in which the connection was up but one of the profile's quality rules was active, for high latency, packet loss or jitter. A period is one spell of it, start to end.",
      "The rules and their limits are the profile's event rules. A spell only during one of DropTrace's own speed tests isn't counted as a period, but its minutes are.",
      "showing trouble that never became a dropout."],
    dns: ["The average time to look up a name, over the lookups that worked. " + often(m.dns_every, "Checked"),
      "An outage is every lookup failing on every server, or this computer's usual DNS server failing by itself. Outages during a dropout aren't counted. \u201cFailed\u201d is the share of all lookups with no answer.",
      "telling a DNS fault from a dropout: when names can't be looked up, websites don't open even with the connection up."],
    tcp: ["The average time to open a connection to the servers checked, over the ones that opened. " + often(m.tcp_every, "Checked"),
      "An outage is every one failing while pings still got replies. Ones during a dropout aren't counted.",
      "finding times when pings got through but connections, which websites and apps use, didn't open."],
    tls: ["Times connections opened but no secure (TLS) handshake finished with any server checked. " + often(m.tls_every, "Checked"),
      "Ones during a dropout aren't counted.",
      "finding times when secure websites and apps couldn't load while the simpler checks still passed."],
    mtu: ["Times the largest packet that gets through to the first internet target changed, up to 1500 bytes. " + often(m.mtu_every, "Tested"),
      "It's measured with pings that aren't allowed to be split up, over IPv4.",
      "spotting a change in the path that can stop large packets while small ones, like pings, still get through."],
    ip: ["Times the address the internet sees for this connection changed. " + often(m.public_ip_every, "Checked") + (m.public_ip_every ? " Also checked as a dropout ends." : ""),
      "It can change when the connection is set up again, when the ISP gives out a new address, or when a VPN or backup connection starts or stops.",
      "comparing the times of changes with the times of dropouts."],
    router: ["Times your router stopped answering pings: one starts after " + lost + ", and ends when it answers again.",
      "This is measured inside your own network, so it isn't a count of internet dropouts. A router can leave pings unanswered while busy.",
      "seeing whether the router could still be reached during other trouble."],
    nodata: ["Time in this period with nothing recorded: gaps of more than 3 minutes, with the monitor not running or the computer asleep.",
      "It counts as neither up nor down. Time in logs of another format is left out here and listed below the blocks.",
      "knowing how complete the record is: a dropout in this time wouldn't have been seen."],
  }[key];
  return [el("div", { class: "about-title", text: label }), el("p", { text: counted.trim() }), el("p", { text: left }),
    el("p", null, el("b", { text: "Useful for " }), use)];
}

function eventColor(e) {
  if (e.type === "dropout") return LAYERS[e.layer || "ongoing"].color;
  return {
    ipv6: "var(--series-7)", degraded: "var(--series-4)", dns: "var(--series-3)", dns_system: "var(--series-3)", tcp: "var(--series-2)",
    target: "var(--series-5)", gateway: "var(--layer-lan)", public_ip: "var(--series-1)", route: "var(--series-1)",
    adapter: "var(--layer-lan)", wifi: "var(--layer-lan)", sleep: "var(--text-3)",
    cleanup: "var(--text-3)", monitor: "var(--text-3)", clock: "var(--series-4)", cgnat: "var(--text-3)",
  }[e.type] || "var(--text-3)";
}

function hopsTable(hops) {
  const g = el("div", { class: "hops" });
  for (const h of hops) {
    g.append(el("span", { text: String(h.ttl).padStart(2, " ") }));
    if (!h.ip) { g.append(el("span", { class: "silent", text: "*" }), el("span", { class: "silent", text: "no answer" })); continue; }
    g.append(el("span", { text: h.ip }), el("span", { text: fmtMs(h.rtt) + " ms" + (h.reached ? "  ✓ target" : h.unreach ? "  unreachable" : "") }));
  }
  return g;
}

// The live refreshes redraw the lists these are in, every 5 seconds on the
// Overview and every minute on Details. Each one that's open is remembered by
// what it shows, so it's still open when its list is drawn again (#45).
const openDetails = new Set();
function disclosure(key, attrs, summary, ...kids) {
  const d = el("details", attrs, summary, ...kids);
  if (openDetails.has(key)) d.open = true;
  d.addEventListener("toggle", () => { if (d.open) openDetails.add(key); else openDetails.delete(key); });
  return d;
}

// Details' long lists (#132) show their newest few until "Show all". One
// that's open stays open when it's drawn again, and draws LIST_STEP rows at a
// time as it's scrolled, so a period with thousands doesn't hold the page up.
const LIST_STEP = 200;
const lists = {}; // by the box's id: {items, o, open, drawn, more, watch}

/* shortList: o = {few, draw(box, items), empty, end}. draw puts these items in
   the box; end is a note for the bottom of the full list. */
function shortList(id, items, o) {
  const box = $("#" + id), l = lists[id] || (lists[id] = { open: false, drawn: 0 });
  Object.assign(l, { items, o });
  if (!l.more) {
    l.more = el("button", { class: "btn small-btn", type: "button", "aria-controls": id, onclick: () => toggleList(id) });
    box.after(el("div", { class: "list-more" }, l.more));
  }
  drawList(id);
}

function drawList(id) {
  const box = $("#" + id), l = lists[id], n = l.items.length;
  const shown = l.open ? Math.min(n, Math.max(l.drawn, LIST_STEP)) : Math.min(n, l.o.few);
  l.drawn = shown;
  box.replaceChildren();
  if (l.watch) { l.watch.disconnect(); l.watch = null; }
  box.hidden = n > 0 && !shown;
  if (!n) box.append(el("div", { class: "empty-note", text: l.o.empty }));
  else if (shown) l.o.draw(box, l.items.slice(0, shown));
  if (l.open && shown < n) { // the next ones, as the end comes near
    const end = el("div", { class: "empty-note", text: "Showing " + shown.toLocaleString() + " of " + n.toLocaleString() + "…" });
    box.append(end);
    l.watch = new IntersectionObserver(es => { if (es.some(e => e.isIntersecting)) { l.drawn = shown + LIST_STEP; drawList(id); } }, { rootMargin: "800px" });
    l.watch.observe(end);
  } else if (l.open && l.o.end) box.append(el("div", { class: "empty-note", text: l.o.end }));
  l.more.parentNode.hidden = n <= l.o.few;
  l.more.parentNode.classList.toggle("open", l.open);
  l.more.setAttribute("aria-expanded", String(l.open));
  l.more.textContent = l.open ? "Show less" : "Show all " + n.toLocaleString();
}

function toggleList(id) {
  const l = lists[id], card = $("#" + id).closest(".card");
  l.open = !l.open;
  l.drawn = 0;
  drawList(id);
  if (!l.open && card.getBoundingClientRect().top < 0) card.scrollIntoView({ block: "start" });
}

// openListAt opens a list far enough to show the item that matches.
function openListAt(id, match) {
  const l = lists[id], i = l ? l.items.findIndex(match) : -1;
  if (i < 0 || i < l.drawn) return;
  l.open = true;
  l.drawn = Math.ceil((i + 1) / LIST_STEP) * LIST_STEP;
  drawList(id);
}

// evKey names an event's row, for a graph's mark to find it.
function evKey(e) { return e.type + " " + (e.id || e.start || e.u); }

function eventRow(e, nowSec) {
  const live = !e.end && e.type !== "monitor" && e.start;
  const start = e.start || e.u;
  const dur = e.end ? (e.dur || e.end - e.start) : e.start ? (nowSec || Date.now() / 1000) - e.start : 0;
  let title = e.title || e.type;
  const titleEl = el("div", { class: "ev-title" }, title, live ? el("span", { class: "badge live", text: "NOW" }) : null,
    e.type === "dropout" && e.layer ? el("span", { class: "badge", text: LAYERS[e.layer].name }) : null,
    e.reason === "during-dropout" ? el("span", { class: "badge", text: "during a dropout" }) : null);
  const meta = el("div", { class: "ev-meta", text: fmtWhen(start) + (e.end ? " → " + fmtClockS(e.end) : "") + (e.detail && e.type !== "dropout" ? " · " + e.detail : "") });
  const body = el("div", null, titleEl, meta);
  if (e.verdict && e.reason !== "during-dropout") body.append(el("div", { class: "ev-verdict", text: e.verdict }));
  if (e.evidence && e.reason !== "during-dropout") body.append(el("div", { class: "ev-meta mono small", text: "Evidence: " + e.evidence }));
  if (e.hops && e.hops.length) {
    body.append(disclosure("event-trace " + (e.id || e.type + " " + start), null,
      el("summary", { text: e.type === "dropout" ? "Traceroute taken during the dropout" : "Traceroute" }), hopsTable(e.hops)));
  }
  const side = el("div", { class: "ev-side" });
  if (e.start) side.append(el("b", { text: fmtDur(dur) }), live ? "so far" : "long");
  return el("div", { class: "ev", "data-ev": evKey(e) }, el("div", { class: "ev-bar", style: "background:" + eventColor(e) }), body, side);
}

/* ---------- overview ---------- */

async function refreshStatus() {
  try {
    const s = await api("/api/status");
    state.status = s;
    state.statusAt = Date.now();
    zones = s.zones || [];
    renderStatus();
    document.dispatchEvent(new CustomEvent("nt-status")); // the speed test card and others follow it
  } catch (e) {
    const pill = $("#live-pill");
    pill.className = "pill stale";
    $("#live-text").textContent = "Can't reach the monitor";
  }
  gotStatus();
}

// notRecording says why there's no live data, or "" when the service is recording.
function notRecording(s) {
  if (s.viewer) return "Viewer: read-only";
  if (s.no_access) return s.no_access_why && s.no_access_why !== "admins" ? "No access yet" : "Administrators only";
  if (s.service === "not monitored") return "Not monitored";
  if (s.service && s.service !== "running" && s.service !== "starting") return s.service === "not installed" ? "Not installed" : "Service " + s.service;
  if (s.asleep) return "Paused (asleep)";
  if (s.stale) return "Not recording";
  return "";
}

function renderStatus() {
  const s = state.status;
  if (!s) return;
  $("#host").textContent = s.host + " · " + s.tz;
  for (const n of document.querySelectorAll(".tz-note:not(.bad)")) n.textContent = tzNote();
  $("#foot-ver").textContent = "DropTrace " + s.version + (s.edition ? " (" + s.edition + ")" : "");
  const server = !!s.web_page;
  $("#foot-note").textContent = s.viewer ? "DropTrace Viewer: shows " + s.viewer.file + " read-only. Nothing is changed or uploaded."
    : server && s.web_print ? "Web page with a login" + (location.protocol === "https:" ? ", over HTTPS" : ", over plain HTTP") + ". Speed tests run here, and Settings shows the lines to copy into docker-compose.yml. Keep the page on your own network."
    : server && s.web_settings ? "Web page with a login" + (location.protocol === "https:" ? ", over HTTPS" : ", over plain HTTP") + ". Settings can be changed here: treat its password like an administrator's, and keep the page on your own network."
    : server ? "Read-only page " + (s.web_login ? "with a login" : "with no login") + (location.protocol === "https:" ? ", over HTTPS" : ", over plain HTTP") + ": keep it on your own network." +
      (s.web_settings_no ? " Settings can't be changed here: " + s.web_settings_no + "." : "")
    : "Reads this computer's logs directly: nothing is served on the network, and the logs aren't uploaded.";
  $("#foot-out").hidden = !(server && s.web_login);
  const setTab = document.querySelector('[data-tab="settings"]');
  if (setTab) setTab.hidden = !canChange(s);
  if (!canChange(s) && currentTab() === "settings") location.hash = "overview";
  const exNote = $("#ex-note");
  if (exNote && s.viewer) exNote.textContent = "Pick a period, then save. Everything comes from " + s.viewer.file + ", as it was when it was exported.";
  // The Viewer's logs have no system log (exports leave it behind).
  const sysKinds = $("#log-kind optgroup[data-system]");
  if (sysKinds && s.viewer) {
    const was = $("#log-kind").value;
    sysKinds.remove();
    if ($("#log-kind").value !== was) $("#log-kind").value = "events";
  }
  const pill = $("#live-pill");
  const off = notRecording(s);
  pill.className = "pill " + (off ? "stale" : s.internet.down ? "down" : "up");
  $("#live-text").textContent = off || (s.internet.down ? "DOWN " + fmtDur(s.now - s.internet.since) : s.waking ? "Reconnecting" : "Connected");
  document.title = (!off && s.internet.down ? "● DOWN · " : "") + (s.viewer ? "DropTrace Viewer · " : "DropTrace · ") + s.host + (s.profile && s.profiles && s.profiles.length > 1 ? " · " + s.profile : "");
  if (window.renderProfileButton) window.renderProfileButton(s);
  if (currentTab() === "overview") {
    renderOverview();
    // The tiles follow a dropout as it starts and ends, and every 15 s while
    // it lasts, rather than once a minute (#76).
    const sig = (s.internet && s.internet.down ? "down " + s.internet.since : "up") + " " + (s.today ? s.today.dropouts : "");
    if (state.ovSig !== undefined && (sig !== state.ovSig || (s.internet && s.internet.down && Date.now() - (state.ovAt || 0) >= 15000))) loadOverview();
    state.ovSig = sig;
  }
}

function serviceButton(action, label) {
  return el("button", { class: "btn primary", onclick: async ev => {
    ev.target.disabled = true;
    try {
      const r = await NT.native("service", { action });
      if (r.ok) toast("Service " + (r.service || "updated"), "good");
      else if (r.error) toast(r.error, "bad");
    } catch (e) { toast(e.message, "bad"); }
    ev.target.disabled = false;
    refreshStatus();
  } }, label);
}

// viewerBanner says what's being shown in the Viewer: which file, from
// where, the period, and whether its files matched their checksums.
function viewerBanner(s) {
  const v = s.viewer, b = $("#banner");
  const from = fmtDate(v.from), to = fmtDate(v.to - 1);
  const bits = [(v.kind === "logs" ? "Logs" : v.kind.charAt(0).toUpperCase() + v.kind.slice(1)) + " from " + s.host, from === to ? from : from + " to " + to];
  if (v.made) bits.push("exported " + fmtDay(v.made) + " " + fmtClock(v.made));
  if (v.version) bits.push("recorded by DropTrace " + v.version + (v.edition === "scripts" ? " (scripts)" : ""));
  let sub = bits.join(" · ") + ".";
  b.className = "banner " + (v.problems && v.problems.length ? "warn" : "up");
  $("#banner-icon").innerHTML = v.problems && v.problems.length ? ICONS.warn : ICONS.ok;
  $("#banner-title").textContent = "Viewing " + v.file;
  if (v.problems && v.problems.length) sub += " ⚠ " + v.problems.length + " file" + (v.problems.length > 1 ? "s don't" : " doesn't") + " match the export's checksums: " + v.problems.slice(0, 3).join("; ") + (v.problems.length > 3 ? "; …" : "");
  else if (v.checked) sub += " All " + v.checked + " files match the export's checksums.";
  if (v.notes && v.notes.length) sub += " " + v.notes.join(" ");
  $("#banner-sub").textContent = sub;
  const side = [];
  if (v.can_open) side.push(el("button", { class: "btn", onclick: async ev => {
    ev.target.disabled = true;
    try {
      const r = await NT.post("/viewer/open");
      if (r.error) toast(r.error, "bad");
      else if (r.ok) toast("Opening it in a new Viewer", "good");
    } catch (e) { toast(e.message, "bad"); }
    ev.target.disabled = false;
  } }, "Open another file…"));
  $("#banner-side").replaceChildren(...side);
}

function renderBanner(s) {
  if (s.viewer) return viewerBanner(s);
  const b = $("#banner");
  const off = notRecording(s);
  const notShown = window.profileBanner && window.profileBanner(s);
  if (notShown) {
    b.className = "banner warn";
    $("#banner-icon").innerHTML = ICONS.warn;
    $("#banner-title").textContent = notShown.title;
    $("#banner-sub").textContent = notShown.sub;
    $("#banner-side").replaceChildren(...notShown.side);
    return;
  }
  if (off) {
    let title = "Monitoring is stopped", sub = "The DropTrace service isn't running, so nothing is being recorded. The history below is still here.", side = [];
    const who = s.user || "This account";
    if (s.no_access && s.no_access_why === "not-in-group") {
      // Linux: people read the logs through the droptrace-logs group (#77).
      title = "This account can't read DropTrace's logs yet";
      sub = who + " isn't in the droptrace-logs group, which reads them. Monitoring carries on as normal. " +
        (NT.inApp ? "Give access below (it asks for an administrator's password), or an administrator runs" : "An administrator runs") +
        " sudo usermod -aG droptrace-logs " + (s.user || "NAME") + "; then log out and back in once.";
      if (NT.inApp) side = [el("button", { class: "btn primary", onclick: async ev => {
        ev.target.disabled = true;
        try {
          const r = await NT.native("logs-access");
          if (r.ok) toast("Done. Log out and back in once to see the logs.", "good");
          else if (r.error) toast(r.error, "bad");
        } catch (e) { toast(e.message, "bad"); }
        ev.target.disabled = false;
        refreshStatus();
      } }, "Give access")];
    } else if (s.no_access && s.no_access_why === "log-in-again") {
      title = "Log out and back in to see DropTrace's logs";
      sub = who + " was added to the droptrace-logs group, which reads them, after you logged in. Linux applies a new group from the next login (or a restart). Monitoring carries on as normal.";
    } else if (s.no_access && s.no_access_why === "unreadable") {
      title = "This account can't read DropTrace's logs";
      sub = who + " is in the droptrace-logs group, but the log folder still refuses it. Restarting the service (sudo droptrace restart) sets its permissions again. Monitoring carries on as normal.";
    } else if (s.no_access) {
      title = "Only administrators can read DropTrace's logs on this machine";
      sub = "It's set up that way (LOGS_READABLE_BY=admins), so this window can't show anything. Monitoring carries on as normal. " +
        (s.os === "windows" ? "An administrator can see it with droptrace status, or the RMM script." : "Run sudo droptrace status to see it.");
    } else if (s.service === "not installed") {
      title = "The monitoring service isn't installed";
      sub = (s.os === "windows" ? "Install DropTrace with its installer (MSI) to start recording."
        : "Install the DropTrace service to start recording (sudo droptrace install).") + " This window can still show logs that are already here.";
    } else if (s.asleep) {
      title = "Paused while the computer was asleep";
      sub = "Monitoring carries on by itself when the computer wakes up.";
    } else if (s.service === "running") {
      title = "Waiting for the monitoring service";
      sub = "The service is running but hasn't reported in yet. If this lasts more than a minute, " +
        (s.os === "windows" ? "check the Application event log for droptrace." : "check its log: journalctl -u droptrace");
    } else if (NT.inApp) {
      side = [serviceButton("start", "Start the service")];
    }
    b.className = "banner warn";
    $("#banner-icon").innerHTML = ICONS.warn;
    $("#banner-title").textContent = title;
    $("#banner-sub").textContent = sub;
    $("#banner-side").replaceChildren(...side);
    return;
  }
  const targets = s.probes.filter(p => p.kind === "target");
  const answering = targets.filter(p => p.ok).length;
  const live = targets.filter(p => p.ok);
  const avg = live.length ? live.reduce((a, p) => a + p.rtt, 0) / live.length : null;
  const deg = (s.ongoing || []).find(e => e.type === "degraded");
  const inc = worstIncident(s.incidents);
  const other = (s.ongoing || []).filter(e => !["dropout", "degraded"].includes(e.type));
  let cls = "up", icon = ICONS.ok, title = "Internet is up", sub = `${answering} of ${targets.length} targets answering · ${fmtMs(avg)} ms average right now`;
  if (s.internet.down) {
    cls = "down"; icon = ICONS.down;
    title = "Internet is down";
    sub = `No target has answered since ${fmtClockS(s.internet.since)} (${fmtDur(s.now - s.internet.since)}). The verdict appears when it comes back.`;
  } else if (inc && SEV_RANK[inc.sev] >= 2) {
    cls = "warn"; icon = ICONS.warn;
    title = (inc.title || "Incident") + " · " + inc.sev;
    sub = [stepChain(inc), "since " + fmtClock(inc.start) + " (" + fmtDur(s.now - inc.start) + ")"].filter(Boolean).join(" · ");
  } else if (deg) {
    cls = "warn"; icon = ICONS.warn;
    title = "Connection degraded";
    sub = deg.detail + " · for " + fmtDur(deg.dur);
  } else if (other.length) {
    cls = "warn"; icon = ICONS.warn;
    title = "Internet is up, with a problem";
    sub = other.map(e => e.title).join(" · ");
  }
  if (s.waking) { cls = "warn"; icon = ICONS.warn; title = "Reconnecting after waking up"; sub = "Missed pings aren't counted until the network is back (up to a minute)."; }
  if (s.analyser && !s.internet.down) { cls = "warn"; icon = ICONS.warn; title = "Recording, but not analysing"; sub = s.analyser.charAt(0).toUpperCase() + s.analyser.slice(1) + "."; }
  if (s.clock === 0) sub += " · ⚠ clock not synced";
  b.className = "banner " + cls;
  $("#banner-icon").innerHTML = icon;
  $("#banner-title").textContent = title;
  $("#banner-sub").textContent = sub;
  const side = $("#banner-side");
  side.replaceChildren(
    el("div", null, el("b", { text: String(s.today.dropouts) }), " ", s.today.dropouts === 1 ? "dropout today" : "dropouts today"),
    el("div", { text: "Monitoring for " + fmtDur(s.uptime_sec) }));
}

/* ---------- incidents and the baseline ---------- */

const SEV_RANK = { critical: 4, high: 3, medium: 2, low: 1, info: 0 };
const SEV_COLOR = { critical: "var(--bad)", high: "var(--serious)", medium: "var(--warn)", low: "var(--accent)", info: "var(--text-3)" };

function worstIncident(list) {
  let w = null;
  for (const i of list || []) if (!w || SEV_RANK[i.sev] > SEV_RANK[w.sev]) w = i;
  return w;
}

// stepChain is "Packet lost → Consecutive loss → Dropout": each kind of step once.
function stepChain(inc) {
  return [...new Set((inc.steps || []).filter(x => !x.end).map(x => x.title))].join(" → ");
}

function sevChip(sev) {
  return el("span", { class: "sev-chip", style: "--c:" + (SEV_COLOR[sev] || "var(--text-3)"), text: sev });
}

function renderBaseline(s) {
  const box = $("#ov-baseline");
  const b = s.baseline;
  let parts = null;
  if (b && b.probes && b.probes.internet) {
    const i = b.probes.internet;
    parts = [el("b", { text: "Normal for this connection: " + fmtMs(i.median_ms) + " ms" }),
      el("span", { text: "slow from " + fmtMs(i.high_ms) + " ms · severe from " + fmtMs(i.severe_ms) + " ms · jitter " + fmtMs(i.jitter_ms) + " ms (high from " + fmtMs(i.jitter_limit) + " ms)" }),
      el("span", { class: "muted", text: "measured " + fmtWhen(b.measured) + (b.connection ? " over " + b.connection : "") + (i.samples ? " from " + i.samples + " pings" : "") })];
  } else if (s.baseline_state === "measuring") {
    const left = Math.max(0, s.baseline_at - s.now);
    parts = [el("b", { text: "Measuring your connection…" }), el("span", { class: "muted", text: left ? "about " + fmtDur(left) + " to go" : "finishing" }),
      el("div", { class: "meter" }, el("div", { style: "width:" + Math.max(0, Math.min(100, 100 - left / (s.baseline_secs || 300) * 100)) + "%" }))];
  } else if (s.baseline_state === "postponed") {
    parts = [el("b", { text: "Not measured yet:" }), el("span", { text: "the connection wasn't steady enough. Trying again at " + fmtClock(s.baseline_at) + "; standard limits (latency 150 / 400 ms, jitter 30 ms) until then." })];
  } else if (s.baseline_state === "off") {
    parts = [el("b", { text: "No baseline:" }), el("span", { text: "standard limits (slow from 150 ms, severe from 400 ms, jitter from 30 ms). DYNAMIC_SETUP is off." })];
  }
  if (parts && canChange(s) && window.openRemeasure && s.baseline_state !== "measuring")
    parts.push(el("span", { class: "grow" }), el("button", { class: "btn small-btn", onclick: () => window.openRemeasure() }, b ? "Re-measure" : "Measure now"));
  box.hidden = !parts || s.stale;
  if (parts) box.replaceChildren(...parts);
  renderRemeasure(s);
}

// renderRemeasure is the note that measuring again looks worthwhile (#152).
let keptNote = ""; // hidden here at once: the monitor takes up to a minute
function renderRemeasure(s) {
  const box = $("#ov-remeasure"), r = s.remeasure;
  const show = !!r && !!s.baseline && !s.stale && s.baseline_state !== "measuring" && r.text !== keptNote;
  if (!r) keptNote = "";
  box.hidden = !show;
  if (!show) { box.dataset.text = ""; return; }
  const can = canChange(s) && !!window.openRemeasure;
  if (box.dataset.text === r.text + can) return; // a button being used stays as it is
  box.dataset.text = r.text + can;
  const keep = el("button", { class: "btn small-btn", onclick: async () => {
    keep.disabled = true;
    const res = await NT.native("keep-baseline", { data: { measured: s.baseline.measured, now: r.now } }).catch(e => ({ error: e.message }));
    keep.disabled = false;
    if (res.ok) { keptNote = r.text; box.hidden = true; box.dataset.text = ""; toast("Kept. You'll be told if the figures move again.", "good"); }
    else if (res.error) toast("Not kept: " + res.error, "bad");
  } }, "Keep this baseline");
  box.replaceChildren(...[el("span", { text: r.text }),
    can ? el("div", { class: "remeasure-btns" }, el("button", { class: "btn small-btn", onclick: () => window.openRemeasure() }, "Re-measure"), keep) : null].filter(Boolean));
}

function incidentRow(inc, drops, nowSec) {
  const open = !inc.end;
  const end = inc.end || nowSec;
  const drop = drops.find(d => d.start >= inc.start - 10 && d.start <= end);
  const layer = drop && drop.layer && LAYERS[drop.layer];
  const steps = inc.steps || [];
  const titleEl = el("div", { class: "ev-title" }, sevChip(inc.sev), inc.title || "Incident",
    open ? el("span", { class: "badge live", text: "NOW" }) : null, layer ? el("span", { class: "badge", text: layer.name }) : null);
  const body = el("div", null, titleEl,
    el("div", { class: "ev-meta", text: fmtWhen(inc.start) + (inc.end ? " → " + fmtClockS(inc.end) : "") + " · " + stepChain(inc) }));
  if (drop && drop.verdict) body.append(el("div", { class: "ev-verdict", text: drop.verdict }));
  if (drop && drop.evidence) body.append(el("div", { class: "ev-meta mono small", text: "Evidence: " + drop.evidence }));
  if (inc.during) body.append(el("div", { class: "ev-meta", text: "Measured during " + inc.during + (inc.not_counted ? ", which loads the line on purpose: not counted." : ".") }));
  // The person's own Diagnostics entries whose time overlaps it (#100): their note, never a cause.
  for (const d of (state.diag || []).filter(d => d.when <= end && (d.until || d.when) >= inc.start).reverse())
    body.append(el("div", { class: "ev-meta diag-noted", text: "You noted (" + d.when_text + "): " + d.summary }));
  const list = el("div", { class: "steps" }, steps.map(x => el("div", { class: "step" + (x.end ? " end" : "") },
    el("span", { class: "mono small", text: fmtClockS(x.t) }), el("span", { class: "sev-dot sev-" + x.sev }),
    el("span", null, el("b", { text: (x.end ? "Ended: " : "") + x.title }), x.detail ? " · " + x.detail : "", x.repeats ? el("span", { class: "muted", text: " (+" + x.repeats + " repeats)" }) : null))));
  if (inc.detail) list.append(el("div", { class: "muted small", text: inc.detail }));
  const key = inc.id || inc.start;
  body.append(disclosure("incident-steps " + key, null, el("summary", { text: steps.length + (steps.length === 1 ? " event" : " events") }), list));
  if (drop && drop.hops && drop.hops.length) body.append(disclosure("incident-trace " + key, null, el("summary", { text: "Traceroute taken during the dropout" }), hopsTable(drop.hops)));
  return el("div", { class: "ev", "data-ev": evKey(inc) }, el("div", { class: "ev-bar", style: "background:" + SEV_COLOR[inc.sev] }), body,
    el("div", { class: "ev-side" }, el("b", { text: fmtDur(open ? nowSec - inc.start : (inc.dur || end - inc.start)) }), open ? "so far" : "long"));
}

// detailIncidents is every incident in the period, with any still going.
function detailIncidents(r) {
  const out = (r.events || []).filter(e => e.type === "incident");
  const s = state.status;
  if (s && r.to >= s.now - 60) for (const i of s.incidents || []) if (!out.some(o => o.id === i.id)) out.push(i);
  return out.sort((a, b) => b.start - a.start);
}

function renderIncidents() {
  const r = state.dtReport;
  if (!r) return;
  const min = Number($("#inc-filter").value);
  const now = r.as_at;
  const incs = detailIncidents(r).filter(i => SEV_RANK[i.sev] >= min);
  const drops = (r.events || []).filter(e => e.type === "dropout");
  shortList("dt-incidents", incs, { few: 5, empty: "No incidents of this severity in this period.",
    draw: (box, shown) => box.append(...shown.map(i => incidentRow(i, drops, now))) });
}

// renderInsights: incidents by severity, when downtime happens (day × hour),
// and the worst hours.
function renderInsights() {
  const r = state.dtReport;
  if (!r) return;
  const incs = detailIncidents(r).filter(i => !i.not_counted); // set off by a DropTrace speed test (#75)
  const box = $("#insights");
  const counts = { critical: 0, high: 0, medium: 0, low: 0, info: 0 };
  for (const i of incs) counts[i.sev] = (counts[i.sev] || 0) + 1;
  const total = incs.length;
  const sevBar = el("div", { class: "sevbar" }, Object.keys(counts).filter(k => counts[k]).map(k =>
    el("div", { style: "flex:" + counts[k] + ";background:" + SEV_COLOR[k], title: counts[k] + " " + k })));
  const legend = el("div", { class: "legend small" }, Object.keys(counts).map(k =>
    el("span", null, el("span", { class: "sev-dot sev-" + k }), " " + k + " " + counts[k])));

  // Heatmap rows: each day of the period (up to a month), or else days of the week.
  const days = Math.round((Math.min(r.to, r.as_at) - r.from) / 86400);
  const byDate = days <= 31;
  const rows = new Map();
  const rowKey = t => byDate ? isoDay(t) : String((wall(t).getUTCDay() + 6) % 7);
  const rowLabel = k => byDate ? dayLabel(k) : ["Mon", "Tue", "Wed", "Thu", "Fri", "Sat", "Sun"][Number(k)];
  // Step by calendar day, not 24 hours, so daylight saving changes don't skip or repeat one.
  if (byDate) {
    const last = isoDay(Math.min(r.to, r.as_at) - 1);
    for (let d = isoDay(r.from); d <= last; d = addDays(d, 1)) rows.set(d, []);
  }
  else for (let i = 0; i < 7; i++) rows.set(String(i), []);
  const cell = (t) => {
    const k = rowKey(t);
    if (!rows.has(k)) rows.set(k, []);
    const row = rows.get(k), h = wall(t).getUTCHours();
    return row[h] || (row[h] = { down: 0, inc: 0, has: false, t: t - (t % 3600) });
  };
  // Hour by hour, as a long period's points are hours apart: the time down is
  // each dropout's own.
  const nextHour = t => t + 3600 - (wall(t).getUTCMinutes() * 60 + wall(t).getUTCSeconds());
  for (const p of r.series || []) if (p.has) for (let t = p.t; t < p.t + r.step; t = nextHour(t)) cell(t).has = true;
  for (const e of r.events || []) {
    if (e.type !== "dropout") continue;
    const end = Math.min(e.end || r.as_at, r.to);
    for (let t = Math.max(e.start, r.from); t < end; t = nextHour(t)) cell(t).down += Math.min(nextHour(t), end) - t;
  }
  for (const i of incs) if (SEV_RANK[i.sev] >= 2) cell(i.start).inc++;
  const grid = el("div", { class: "heat" }, el("div"), [...Array(24).keys()].map(h => el("div", { class: "heat-h small muted", text: h % 3 ? "" : String(h) })));
  const cells = [];
  for (const [k, row] of rows) {
    grid.append(el("div", { class: "heat-l small muted", text: rowLabel(k) }));
    for (let h = 0; h < 24; h++) {
      const c = row[h];
      let bg = "transparent", tipText = rowLabel(k) + " " + pad(h) + ":00 · no data";
      if (c && c.has) {
        bg = "var(--surface-2)";
        tipText = rowLabel(k) + " " + pad(h) + ":00 · " + (c.down ? fmtDur(c.down) + " down" : "no downtime") + (c.inc ? " · " + c.inc + (c.inc === 1 ? " incident" : " incidents") : "");
        if (c.down) bg = `color-mix(in srgb, var(--bad) ${Math.round(20 + 80 * Math.min(1, Math.sqrt(c.down / 600)))}%, var(--surface-2))`;
        else if (c.inc) bg = "color-mix(in srgb, var(--warn) 45%, var(--surface-2))";
        cells.push({ label: (byDate ? rowLabel(k) : rowLabel(k) + "s") + ", " + pad(h) + ":00–" + pad((h + 1) % 24) + ":00", down: c.down, inc: c.inc });
      }
      grid.append(el("div", { class: "heat-c" + (c && c.has ? "" : " nodata"), style: "background:" + bg, title: tipText }));
    }
  }
  const worst = cells.filter(c => c.down || c.inc).sort((a, b) => b.down - a.down || b.inc - a.inc).slice(0, 5);
  box.replaceChildren(
    el("div", { class: "ins-grid" },
      el("div", null, el("h3", { text: "Incidents by severity" }), total ? sevBar : el("div", { class: "muted small", text: "No incidents in this period." }), total ? legend : null,
        el("h3", { text: "Worst " + (byDate ? "hours" : "times of the week") }),
        worst.length ? el("ol", { class: "worst" }, worst.map(w => el("li", null, el("b", { text: w.label }), " · " + (w.down ? fmtDur(w.down) + " down" : "no downtime") + (w.inc ? " · " + w.inc + (w.inc === 1 ? " incident" : " incidents") : ""))))
          : el("div", { class: "muted small", text: "Nothing stands out." })),
      el("div", null, el("h3", { text: "When it happens" }), grid,
        el("div", { class: "muted small", text: "Red: time down (darker is longer). Amber: medium or worse incidents without downtime. Blank: not monitored." }))),
    // Patterns over time (#93): the analyser's lines, facts only.
    el("div", { class: "patterns" }, el("h3", { text: "Patterns" }),
      (r.patterns || []).length
        ? [el("div", { class: "muted small", text: r.patterns_note || "" }), el("ul", { class: "pattern-list" }, r.patterns.map(l => el("li", { text: l })))]
        : el("div", { class: "muted small", text: "Patterns show once there are 3 or more dropouts in the period." })));
}

function renderPath(s) {
  const every = (s.settings || {}).ping_every;
  // The Viewer shows the path as the logs end.
  const asAt = s.viewer ? "As at " + fmtDay(s.now) + " " + fmtClock(s.now) + ", the end of the logs · " : "";
  $("#path-note").textContent = asAt + (every ? "Pinged every " + every + " · " : "") + "last " + (every ? fmtDur(Math.round(parseFloat(every) * 60)) : "2 minutes");
  $("#checks-note").textContent = s.viewer ? asAt + "latest results" : "latest results";
  $("#path").previousElementSibling.querySelector("h2").textContent = s.viewer ? "Path" : "Live path";
  const path = $("#path");
  path.replaceChildren();
  const node = (kind, name, ip, p) => {
    const bad = p && p.ip && !p.ok;
    const n = el("div", { class: "node" + (bad ? " bad" : "") + (p && !p.ip ? " silent" : "") },
      el("div", { class: "node-kind", text: kind }),
      el("div", { class: "node-name", title: name }, p ? el("span", { class: "status-dot " + (!p.ip ? "idle" : p.ok ? "" : "bad") }) : null, name),
      el("div", { class: "node-ip", text: ip || " " }));
    if (p && p.ip) {
      n.append(el("div", { class: "node-stats" },
        el("span", { class: "node-rtt" }, p.ok ? fmtMs(p.rtt) : "–", el("small", { text: p.ok ? " ms" : " no reply" })),
        el("span", { class: "node-loss", text: fmtPct(p.loss60, 0) + " loss · 1 min" })), sparkline(p.spark));
    } else if (p) {
      n.append(el("div", { class: "node-loss", text: "Doesn't answer traceroute" }));
    }
    return n;
  };
  const arrow = () => el("div", { class: "link", html: ICONS.arrow });
  const pc = node("This computer", s.host, s.wifi ? (s.wifi.connected ? "Wi-Fi" + (s.wifi.ssid ? " · " + s.wifi.ssid : "") : "Wi-Fi disconnected") : "", null);
  if (s.wifi && s.wifi.connected && s.wifi.quality) pc.append(el("div", { class: "node-stats" }, el("span", { class: "node-loss", text: "signal " + s.wifi.quality + "%" })));
  path.append(pc);
  const gw = s.probes.find(p => p.kind === "gateway");
  if (gw) { path.append(arrow(), node("Your router", "Router", gw.ip, gw)); }
  // LAN_ADDRESSES: devices on your side a traceroute never shows (a bridged modem, say).
  for (const l of s.probes.filter(p => p.kind === "lan")) {
    path.append(arrow(), node("LAN address", l.label || l.ip, l.ip, l));
  }
  // Private hops before the first public or shared-range (100.64.0.0/10) hop are on your side.
  let ispSeen = false;
  for (const h of s.probes.filter(p => p.kind === "hop")) {
    if (gw && h.ip === gw.ip) continue;
    if (h.ip && h.label !== "private") ispSeen = true;
    const kind = !h.ip ? "Silent hop" : ispSeen ? "ISP router" : "Your side";
    path.append(arrow(), node("Hop " + h.ttl + (h.label ? " · " + h.label : ""), kind, h.ip, h));
  }
  const col = el("div", { class: "targets" });
  for (const t of s.probes.filter(p => p.kind === "target" || p.kind === "target6")) {
    col.append(node(t.kind === "target6" ? "IPv6 target" : "Internet target", t.label || t.ip, t.ip, t));
  }
  path.append(arrow(), col);
}

function renderChecks(s) {
  const box = $("#ov-checks");
  box.replaceChildren();
  const group = (title, rows) => {
    const g = el("div", { class: "check-group" }, el("div", { class: "check-head", text: title }));
    rows.forEach(r => g.append(r));
    box.append(g);
  };
  const row = (ok, label, val) => el("div", { class: "check" }, el("span", null, el("span", { class: "status-dot " + (ok ? "" : "bad") }), label), el("span", { class: "val", text: val }));
  if (s.dns && s.dns.length) group("DNS", s.dns.map(c => row(c.ok, c.label, c.ok ? fmtMs(c.ms) + " ms" : c.err)));
  if (s.tcp && s.tcp.length) group("TCP connections", s.tcp.map(c => row(c.ok, c.label, c.ok ? fmtMs(c.ms) + " ms" : c.err)));
  if (s.tls && s.tls.length) group("TLS handshakes", s.tls.map(c => row(c.ok, c.label,
    c.ok ? fmtMs(c.handshake) + " ms" : c.connected ? "handshake: " + c.err : "no connection: " + c.err)));
  if (s.mtu) {
    const m = s.mtu;
    const val = m.largest ? m.largest + " bytes" + (m.next ? "; " + m.next + (m.by === "here" ? " too big for this computer" : m.by ? " refused by " + m.by : " got no reply") : "") : "failed: " + m.err;
    group("Path MTU", [el("div", { class: "check", title: "The largest ping that got through to " + m.dst + " with don't-fragment set, tested at " + fmtWhen(m.at) },
      el("span", { text: "To " + m.dst }), el("span", { class: "val", text: val }))]);
  }
  const ipRows = [];
  if (s.public_ip) ipRows.push(el("div", { class: "check" }, el("span", { text: "Public IP" }), el("span", { class: "val mono", text: s.public_ip })));
  if (s.cgnat) ipRows.push(el("div", { class: "check", title: s.cgnat_detail || "" }, el("span", { text: "CGNAT" }),
    el("span", { class: "val", text: s.cgnat === "yes" ? "Looks like it · public IP past your equipment" : "No · public IP on your equipment" })));
  if (ipRows.length) group("Public address", ipRows);
  if (!box.children.length) box.append(el("div", { class: "empty-note", text: s.viewer ? "No checks in the last day of these logs." : "The first checks run within 30 seconds of starting." }));
}

function renderMonitor(s) {
  const kv = $("#ov-monitor");
  kv.replaceChildren();
  const add = (k, v) => kv.append(el("div", { class: "k", text: k }), el("div", { class: "v" }, v));
  if (s.viewer) {
    // The Viewer: where the logs came from, instead of a live monitor.
    const v = s.viewer;
    kv.previousElementSibling.querySelector("h2").textContent = "This file";
    add("File", v.file);
    add("Computer", s.host);
    if (v.version) add("Recorded by", "DropTrace " + v.version + (v.edition === "scripts" ? " (scripts)" : ""));
    if (v.made) add("Exported", fmtDate(v.made) + " " + fmtClock(v.made));
    add("Days", String(v.days));
    add("Checksums", v.checked ? (v.problems && v.problems.length ? v.problems.length + " problem(s)" : "all " + v.checked + " match") : "none in this file");
    $("#ov-notes").replaceChildren(...(v.problems || []).map(p => el("div", { class: "note warn", text: p })));
    return;
  }
  add("Service", s.service || "unknown");
  if (!s.stale) add("Running for", fmtDur(s.uptime_sec));
  add("Clock", s.clock === 1 ? "synchronised" : s.clock === 0 ? el("span", { style: "color:var(--bad);font-weight:600", text: "NOT synchronised" }) : "unknown" + (s.clock_why ? " (" + s.clock_why + ")" : ""));
  if (s.wifi) add("Wi-Fi", s.wifi.connected ? (s.wifi.ssid || "connected") + (s.wifi.quality ? " · signal " + s.wifi.quality + "%" : "") : "disconnected");
  const c = s.cleanup || {};
  if (c.disk_total) add("Logs", `${humanBytes(c.log_bytes)} · disk ${humanBytes(c.disk_free)} free`);
  const st = s.settings || {};
  if (st.keep_days !== undefined) {
    let keep = st.keep_days === "0" ? "forever" : st.keep_days + " days";
    keep += " · until free space < " + st.disk_min_free;
    if (st.max_log_size) keep += " · max " + st.max_log_size;
    add("Keeps logs", keep);
    add("Pings", "every " + st.ping_every + (st.ping_timeout ? " · timeout " + st.ping_timeout : ""));
    add("Dropout after", st.drop_after + " lost pings in a row");
    add("Hops watched", st.hop_count === "0" ? "off" : st.hop_count);
  }
  if (s.metrics) add("Prometheus", el("a", { href: "/metrics", text: "/metrics" }));
  if (s.alerts) add("Alerts", s.alerts.enabled ? `${(s.alerts.channels || []).length} channel${(s.alerts.channels || []).length === 1 ? "" : "s"} · ${s.alerts.sent} sent${s.alerts.queued ? " · " + s.alerts.queued + " waiting" : ""}${s.alerts.failed ? " · " + s.alerts.failed + " failed" : ""}` : "off");
  const notes = [];
  if (c.warn) notes.push(el("div", { class: "note bad", text: c.warn }));
  if (s.clock === 0) notes.push(el("div", { class: "note warn", text: (s.os === "windows"
    ? "Turn on time sync (Settings > Time & language > Sync now, or w32tm /resync as administrator), so the timestamps can be trusted as evidence." + (s.clock_why ? " Windows Time says: " + s.clock_why + "." : "")
    : "Turn on time sync (NTP) for this machine or its host, e.g. sudo timedatectl set-ntp true, so the timestamps can be trusted as evidence.") }));
  if (s.wifi) notes.push(el("div", { class: "note", text: "This computer uses Wi-Fi. A dropout while this computer's Wi-Fi was disconnected is placed in the local network." }));
  $("#ov-notes").replaceChildren(...notes);
}

function humanBytes(b) {
  if (!b) return "0 B";
  const u = ["B", "KB", "MB", "GB", "TB"];
  let i = 0;
  while (b >= 1024 && i < u.length - 1) { b /= 1024; i++; }
  return (i ? b.toFixed(1) : b) + " " + u[i];
}

function renderOverview() {
  const s = state.status;
  if (s && s.stale) {
    renderBanner(s);
    renderMonitor(s);
    renderBaseline(s);
    $("#path").replaceChildren(el("div", { class: "empty-note", text: "The live path appears while the service is recording." }));
    $("#ov-checks").replaceChildren(el("div", { class: "empty-note", text: "No live checks while the service isn't recording." }));
    $("#ov-events").replaceChildren(el("div", { class: "empty-note", text: "See the Details tab for past events." }));
  } else if (s) {
    renderBanner(s);
    renderPath(s);
    renderChecks(s);
    renderMonitor(s);
    renderBaseline(s);
    const evs = [...(s.ongoing || []), ...(s.recent || []).filter(e => e.type !== "monitor")]
      .filter((e, i, a) => a.findIndex(x => x.id && x.id === e.id) === i || !e.id).slice(0, 8);
    const box = $("#ov-events");
    box.replaceChildren(...(evs.length ? evs.map(e => eventRow(e, s.now)) : [el("div", { class: "empty-note", text: s.viewer ? "Nothing happened in the last day of these logs." : "Nothing has happened since the monitor started. That's good." })]));
  }
  const r = state.ovReport;
  if (r) {
    const t = r.totals;
    setTiles($("#ov-tiles"), r, [
      tile("uptime", "Uptime · 24h", t.monitored_sec ? t.uptime_pct.toFixed(3) : "–", t.monitored_sec ? "%" : "", "of " + fmtDur(t.monitored_sec) + " monitored", t.dropouts ? "bad" : "ok"),
      tile("dropouts", "Dropouts · 24h", String(t.dropouts), "", t.dropouts ? "longest " + fmtDur(t.longest_sec) : "none", t.dropouts ? "bad" : "ok"),
      tile("down", "Time down · 24h", fmtDur(t.down_sec), "", t.ipv6_dropouts ? t.ipv6_dropouts + " IPv6 dropouts" : "all targets unreachable"),
      tile("latency", "Latency", fmtMs(t.avg_latency), "ms", "95% under " + fmtMs(t.p95_latency) + " ms"),
      tile("loss", "Packet loss", fmtPct(t.avg_loss), "", "outside dropouts"),
      tile("jitter", "Jitter", fmtMs(t.avg_jitter), "ms", t.degraded_min ? t.degraded_min + " min degraded" : "no degraded minutes")]);
    $("#ov-unread").replaceChildren(...(r.unread || []).map(u => el("div", { class: "note warn", text: u.text })));
    drawGraphs("ov", r);
    $("#ov-lat-note").textContent = "red = dropout";
  }
}

async function loadOverview() {
  renderOverview();
  state.ovAt = Date.now();
  try {
    state.ovReport = await api("/api/report?range=24h");
    renderOverview();
  } catch (e) { /* the status pill shows connection problems */ }
}

/* ---------- details ---------- */

function setSeg(seg, value) { $$("button", seg).forEach(b => b.classList.toggle("active", b.dataset.range === value)); }

function initRangeSeg(seg, holder, onChange, customBox) {
  setSeg(seg, holder.range);
  seg.addEventListener("click", ev => {
    const b = ev.target.closest("button");
    if (!b) return;
    setSeg(seg, b.dataset.range);
    if (customBox) customBox.hidden = b.dataset.range !== "custom";
    if (b.dataset.range === "custom") { holder.pendingCustom = true; return; }
    holder.range = b.dataset.range;
    onChange();
  });
}

// defaultDates fills a custom range's empty days with the last 7, ending today
// in the logs' time zone (the Viewer's: the logs' last day), not the browser's.
function defaultDates(p) {
  const day = (state.status && state.status.day) || isoDay(Date.now() / 1000);
  if (!$("#" + p + "-from").value) $("#" + p + "-from").value = addDays(day, -6);
  if (!$("#" + p + "-to").value) $("#" + p + "-to").value = day;
}

// customEnds reads a custom range's From and To (p: cr, lg or ex): a day and
// an optional time, in the logs' time zone, which the server reads
// (analyser.ParseWhen). A blank time is the whole day: From its start, To
// its end. Null, with the note saying so, if either can't be read.
function customEnds(p) {
  const day = v => /^\d{4}-\d{2}-\d{2}$/.test(v.trim()) ? v.trim() : null;
  const clock = v => {
    v = v.trim();
    if (!v) return "";
    const m = /^(\d{1,2}):(\d{2})(:\d{2})?$/.exec(v);
    return m && +m[1] < 24 && +m[2] < 60 ? pad(+m[1]) + ":" + m[2] : null;
  };
  // A browser's picker gives "" for a part-typed day or time: badInput says so.
  const val = (id, read) => { const e = $("#" + p + id); return e.validity && e.validity.badInput ? null : read(e.value); };
  const f = val("-from", day), t = val("-to", day), ft = val("-from-t", clock), tt = val("-to-t", clock);
  const note = $("#" + p + "-from").closest(".custom").querySelector(".tz-note");
  if (f === null || t === null || ft === null || tt === null) {
    note.classList.add("bad");
    note.textContent = "A day or time isn't complete: give each day (YYYY-MM-DD), and each time in full (HH:MM) or not at all.";
    return null;
  }
  note.classList.remove("bad");
  note.textContent = tzNote();
  return { from: f + (ft ? "T" + ft : ""), to: t + (tt ? "T" + tt : "") };
}
function tzNote() {
  const z = state.status && state.status.tz;
  return "Times in " + (z ? z + ", " : "") + "the logs' time zone. No time: the whole day.";
}
function showCustom(p, holder, onChange) {
  const e = customEnds(p);
  if (!e) return;
  holder.range = "custom"; holder.from = e.from; holder.to = e.to;
  onChange();
}

// diagEntries are the person's Diagnostics entries (#100), for the notes
// beside the incidents; none when they can't be read.
async function diagEntries() {
  try { const d = await NT.get("/api/diagnostics"); return d.entries || []; } catch (e) { return []; }
}

let detailsSeq = 0;
async function loadDetails() {
  const qs = rangeQS(state.dt), seq = ++detailsSeq;
  $("#dl-pdf-top").href = "/export/report.pdf?" + qs;
  try {
    const [r, diag] = await Promise.all([api("/api/report?" + qs), diagEntries()]);
    if (seq !== detailsSeq) return; // another period was picked meanwhile
    state.dtReport = r;
    state.diag = diag;
    renderDetails();
    showWanted();
  } catch (e) {
    if (seq !== detailsSeq) return;
    $("#range-label").textContent = "Couldn't load: " + e.message;
  }
}

const PROBE_COLORS = ["var(--series-1)", "var(--series-2)", "var(--series-3)", "var(--series-4)", "var(--series-5)", "var(--series-6)", "var(--series-7)", "var(--series-8)"];

const UNIT_HEAD = { hour: "Hour", day: "Day", week: "Week from", month: "Month" };

function renderDetails() {
  const r = state.dtReport;
  if (!r) return;
  const t = r.totals;
  $("#range-label").textContent = r.period || fmtWhen(r.from) + " → " + fmtWhen(Math.min(r.to, r.as_at));
  // 18 blocks fill whole rows at 6, 3 and 2 across. A row each: was it up, how
  // good was it, and what else failed or changed.
  const incs = detailIncidents(r).filter(i => !i.not_counted); // as Insights counts them
  setTiles($("#dt-tiles"), r, [
    tile("uptime", "Uptime", t.monitored_sec ? t.uptime_pct.toFixed(3) : "–", t.monitored_sec ? "%" : "", fmtDur(t.monitored_sec) + " monitored", t.dropouts ? "bad" : "ok"),
    tile("dropouts", "Dropouts", String(t.dropouts), "", t.ipv6_dropouts ? "+ " + t.ipv6_dropouts + " IPv6" : "all targets unreachable", t.dropouts ? "bad" : "ok"),
    tile("down", "Time down", fmtDur(t.down_sec), "", "longest " + fmtDur(t.longest_sec)),
    tile("incidents", "Incidents", String(incs.length), "", incs.length ? incs.filter(i => SEV_RANK[i.sev] >= SEV_RANK.medium).length + " medium or worse" : "none"),
    tile("degraded", "Degraded", String(t.degraded_min), "min", t.degraded + (t.degraded === 1 ? " period" : " periods")),
    tile("nodata", "Not monitored", fmtDur(t.no_data_sec), "", t.no_data_sec ? "off or asleep" : (r.unread || []).length ? "the rest is left out (below)" : "no gaps"),

    tile("latency", "Latency", fmtMs(t.avg_latency), "ms", "95% under " + fmtMs(t.p95_latency) + " ms"),
    tile("maxlat", "Highest latency", fmtMs(t.max_latency || undefined), "ms", "lowest " + fmtMs(t.min_latency || undefined) + " ms"),
    tile("jitter", "Jitter", fmtMs(t.avg_jitter), "ms", "average"),
    tile("loss", "Packet loss", fmtPct(t.avg_loss), "", "outside dropouts"),
    tile("dns", "DNS", fmtMs(t.dns_avg_ms), "ms", t.dns_outages + " outages · " + fmtPct(t.dns_fail_pct, 1) + " failed"),
    tile("tcp", "TCP connect", fmtMs(t.tcp_avg_ms), "ms", t.tcp_outages + " outages"),

    tile("router", "Router outages", String(t.gateway_downs), "", "stopped answering"),
    tile("target", "Target outages", String(t.target_downs), "", "others still answered"),
    tile("tls", "TLS outages", String(t.tls_outages || 0), "", "handshakes failing"),
    tile("route", "Route changes", String(t.route_changes), "", "path to the internet"),
    tile("mtu", "Path MTU changes", String(t.mtu_changes || 0), "", "largest packet"),
    tile("ip", "Public IP changes", String(t.ip_changes), "", t.ip_changes ? "a new address seen" : "none")]);
  $("#dt-unread").replaceChildren(...(r.unread || []).map(u => el("div", { class: "note warn", text: u.text })),
    ...(r.baseline_notes || []).map(n => el("div", { class: "note small", text: n })));

  // verdicts
  const vc = $("#verdict-card");
  vc.hidden = !t.dropouts;
  if (t.dropouts) {
    const total = Object.values(t.verdicts).reduce((a, b) => a + b, 0);
    const bar = el("div", { class: "vbar" }), leg = el("div", { class: "vlegend" });
    for (const k of ["lan", "line", "isp", "beyond", "icmp", "unknown", "ongoing"]) {
      const n = t.verdicts[k];
      if (!n) continue;
      bar.append(el("span", { style: `width:${(n * 100) / total}%;background:${LAYERS[k].color}`, title: LAYERS[k].name + ": " + n }));
      leg.append(el("span", null, el("i", { style: "background:" + LAYERS[k].color }), el("b", { text: n }), " " + LAYERS[k].name));
    }
    const explain = el("div", { class: "vexplain" });
    for (const k of ["lan", "line", "isp", "beyond", "icmp"]) if (t.verdicts[k]) explain.append(el("div", null, el("b", { text: LAYERS[k].name + ": " }), LAYERS[k].text));
    $("#verdicts").replaceChildren(bar, leg, explain, el("p", { class: "muted small vnote", text: PING_NOTE }));
  }

  drawGraphs("dt", r);
  const kindName = { gateway: "Your router", lan: "LAN address", hop: "Route hop", target: "Internet target", target6: "IPv6 target" };
  $("#dt-probe-table").replaceChildren(table(["Probe", "Type", "Latency", "Loss", "Jitter", "Pings sent", "Pings received", "Pings lost"], r.probes.map(p => [
    p.name, kindName[p.kind] || p.kind, num(fmtMs(p.avg) + " ms"), num(fmtPct(p.loss)), num(fmtMs(p.jit) + " ms"),
    num(p.sent.toLocaleString()), num(p.recv.toLocaleString()), num((p.sent - p.recv).toLocaleString())])));

  // by hour, day, week or month (#129)
  const dc = $("#days-card");
  dc.hidden = r.bars.length < 2;
  if (r.bars.length > 1) {
    $("#days-title").textContent = "By " + r.unit;
    const name = d => d.name + (d.partial ? " (part)" : "");
    $("#dt-days").replaceChildren(table([UNIT_HEAD[r.unit], "Dropouts", "Down", "Uptime", "Latency", "Loss", "Jitter", "Degraded"], r.bars.slice().reverse().map(d =>
      d.monitored_sec ? [name(d), num(d.dropouts), num(fmtDur(d.down_sec)), num(d.uptime_pct.toFixed(3) + "%"), num(fmtMs(d.avg_latency) + " ms"), num(fmtPct(d.loss)), num(fmtMs(d.jitter) + " ms"), num(d.degraded_min + " min")]
        : [name(d), num("no data"), "", "", "", "", "", ""])));
  }
  renderFacts();
  renderDetailEvents();
  if (window.renderSpeedDetails) renderSpeedDetails(r);
  renderInsights();
  renderIncidents();

  // traces
  shortList("dt-traces", r.traces.slice().reverse(), { few: 0, empty: "No traceroutes in this period.",
    end: r.traces_total > r.traces.length ? "The newest " + r.traces.length + " of " + r.traces_total.toLocaleString() + ". The logs have them all." : "",
    draw: (box, shown) => box.append(...shown.map(x => disclosure("trace " + x.u + " " + x.target, { class: "trace" },
      el("summary", null, el("b", { text: fmtWhen(x.u) }), el("span", { class: "badge", text: x.reason }), el("span", { class: "muted small", text: "to " + x.target + " · " + x.detail })),
      hopsTable(x.hops || [])))) });
  const gc = $("#gaps-card");
  gc.hidden = !(r.gaps && r.gaps.length);
  if (r.gaps && r.gaps.length) $("#dt-gaps").replaceChildren(table(["From", "To", "Length", "Why"], r.gaps.map(g => [fmtWhen(g.start), fmtWhen(g.end), num(fmtDur(g.end - g.start)), g.why === "asleep" ? "computer asleep" : g.why === "unread" ? "log in another format (left out)" : "monitor not running"])));
}

function num(v) { return { num: true, v: String(v) }; }
function table(head, rows) {
  const t = el("table");
  t.append(el("thead", null, el("tr", null, head.map((h, i) => el("th", { class: rows[0] && rows[0][i] && rows[0][i].num ? "num" : null, text: h })))));
  const tb = el("tbody");
  for (const r of rows) tb.append(el("tr", null, r.map(c => (c instanceof Node ? el("td", null, c) : c && c.num ? el("td", { class: "num", text: c.v }) : c && c.wrap ? el("td", { class: "wrap", text: c.v }) : el("td", { text: c === undefined ? "" : String(c) })))));
  t.append(tb);
  return t;
}

function wrapCell(v) { return { wrap: true, v: String(v) }; }

// What was measured (#44): the facts the backend lists, with no verdicts,
// newest first. Two or more of the same kind in a row are one group (#132),
// which opens to show each.
function renderFacts() {
  const r = state.dtReport;
  $("#dt-facts-note").textContent = r.facts_note || "";
  const groups = [];
  for (const f of (r.facts || []).slice().reverse()) {
    const g = groups[groups.length - 1];
    if (g && g[0].what === f.what) g.push(f);
    else groups.push([f]);
  }
  shortList("dt-facts", groups, { few: 5, empty: "Nothing in this period.", draw: (box, shown) => {
    const t = table(["When", "Lasted", "What happened", "Measured"], []);
    t.classList.add("facts");
    for (const g of shown) {
      if (g.length === 1) { t.append(el("tbody", null, factRow(g[0]))); continue; }
      const key = "facts " + g[g.length - 1].start + " " + g[0].what, rows = g.map(factRow);
      const body = el("tbody", { class: "fact-group" });
      const btn = el("button", { class: "link-btn", type: "button", onclick: () => { if (openDetails.has(key)) openDetails.delete(key); else openDetails.add(key); show(); } }, g[0].what);
      const show = () => { const on = openDetails.has(key); btn.setAttribute("aria-expanded", String(on)); rows.forEach(x => { x.hidden = !on; }); };
      show();
      body.append(el("tr", null, el("td", { text: groupWhen(g) }), el("td"), el("td", { class: "wrap" }, btn), el("td", { class: "wrap", text: g.length + " in a row" })), ...rows);
      t.append(body);
    }
    box.append(t);
  } });
}

function factRow(f) {
  return el("tr", null, el("td", { text: fmtWhen(f.start) }), el("td", { text: f.lasted || "" }), el("td", { class: "wrap", text: f.what }), el("td", { class: "wrap", text: f.measured }));
}

// groupWhen: when a group's first event started and its last stopped. Events
// with no length (a change, a test) have only a first and a last.
function groupWhen(g) {
  const first = g[g.length - 1].start, last = Math.max(...g.map(f => f.end || f.start));
  if (g.some(f => f.lasted && !f.end)) return fmtWhen(first) + " → still going";
  if (g.every(f => !f.lasted)) return "First " + fmtWhen(first) + ", last " + fmtWhen(last);
  return fmtWhen(first) + " → " + fmtWhen(last);
}

function renderDetailEvents() {
  const r = state.dtReport;
  if (!r) return;
  const f = $("#ev-filter").value;
  const known = ["dropout", "degraded", "ipv6", "dns", "dns_system", "tcp", "tls", "mtu", "target", "gateway", "public_ip", "route", "adapter", "wifi", "adapter_health", "address", "sleep"];
  let evs = (r.events || []).slice().reverse();
  if (f === "dns") evs = evs.filter(e => e.type === "dns" || e.type === "dns_system");
  else if (f === "adapter") evs = evs.filter(e => ["adapter", "wifi", "adapter_health", "address"].includes(e.type));
  else if (f === "other") evs = evs.filter(e => !known.includes(e.type));
  else if (f) evs = evs.filter(e => e.type === f);
  shortList("dt-events", evs, { few: 5, empty: "No events of this kind in this period.",
    draw: (box, shown) => box.append(...shown.map(e => eventRow(e, r.as_at))) });
}

/* ---------- logs ---------- */

let logTimer = null;
function logQS() {
  return rangeQS(state.log) + "&kind=" + encodeURIComponent($("#log-kind").value) + "&q=" + encodeURIComponent($("#log-q").value.trim());
}
async function loadLogs() {
  const qs = logQS();
  $("#log-dl").href = "/export/log.txt?format=txt&" + qs;
  $("#log-info").textContent = "Loading…";
  try {
    const r = await api("/api/logs?limit=3000&" + qs);
    const out = $("#log-out");
    out.innerHTML = (r.lines || []).map(l => colorLine(l.text)).join("\n") || '<span class="l-dim">Nothing matches in this period.</span>';
    $("#log-info").textContent = (r.truncated ? "Showing the newest " : "") + r.total + (r.total === 1 ? " entry" : " entries") + (r.truncated ? ". Download to get them all." : "");
    out.scrollTop = out.scrollHeight;
  } catch (e) {
    $("#log-info").textContent = "Couldn't load the log: " + e.message;
  }
}
function colorLine(t) {
  const s = esc(t);
  // The raw log's lines (docs/log-format.md), and the events and system logs' (docs/logs.md).
  if (/DROPOUT DETECTED|GATEWAY DOWN|DNS OUTAGE|TCP FAILING|TLS FAILING|SYSTEM DNS FAILING|\*\*\* DEGRADED|TARGET DOWN|\] ADAPTER .* down|\] WIFI .* disconnected$|\] EVENT (high|critical) |\] INCIDENT (high|critical) |WEB LOGIN LOCKED OUT/.test(t)) return '<span class="l-bad">' + s + "</span>";
  if (/CONNECTION RESTORED|IPV6 RESTORED| ENDED \(|GATEWAY UP|TARGET UP|DEGRADED END|\] ADAPTER .* up$|\] WIFI .* connected$|\] EVENT END /.test(t)) return '<span class="l-good">' + s + "</span>";
  if (/VERDICT|PUBLIC IP CHANGED|ROUTE CHANGED|CGNAT|WARNING|CLEANUP|LOG ENDS|ALERT failed|WEB LOGIN FAILED|UPDATE CHECK .*: failed|\] UPDATE FAILED |\] EVENT medium |\] INCIDENT |\] PING .*( \*( \||$)| !)|\] (DNS|TCP|PUBLIC IP) .*failed \(|\] CLOCK not/.test(t)) return '<span class="l-warn">' + s + "</span>";
  if (/\] (START|STOP|DROPTRACE|SETTINGS|SLEEP|RESUME|ROUTER|SPEEDTEST|ANALYSER|BASELINE|NOTE|NETWORK|UPDATED|UPDATE CHECK|UPDATE STARTED|UPDATE CANCELLED|REINSTALLED|PROFILES|WEB LOGIN) |MONITOR (STARTED|STOPPED)/.test(t)) return '<span class="l-info">' + s + "</span>";
  if (/\] PING /.test(t)) return '<span class="l-dim">' + s + "</span>";
  return s;
}

/* ---------- export ---------- */

function exportQS() {
  if (state.ex.range === "custom") {
    defaultDates("ex");
    const e = customEnds("ex");
    if (!e) return null;
    return "from=" + encodeURIComponent(e.from) + "&to=" + encodeURIComponent(e.to);
  }
  return "range=" + state.ex.range;
}
function updateExportLinks() {
  const qs = exportQS();
  if (qs === null) {
    // An end that can't be read: no link until it's fixed (the note says why).
    for (const a of document.querySelectorAll("#tab-export a.export")) a.removeAttribute("href");
    return;
  }
  $("#ex-pdf").href = "/export/report.pdf?" + qs;
  $("#ex-zip").href = "/export/logs.zip?" + qs;
  $("#ex-viewer").href = "/export/viewer.zip?" + qs;
  $("#ex-ai").href = "/export/ai.zip?" + qs;
  $("#ex-sum").href = "/export/summary.txt?" + qs;
  $("#ex-csv").href = "/export/table.csv?table=incidents&" + qs;
  $("#ex-log").href = "/export/log.txt?" + qs;
  $("#ex-evlog").href = "/export/log.txt?format=txt&kind=events&" + qs;
}

/* ---------- start ---------- */

initRangeSeg($("#range-seg"), state.dt, loadDetails, $("#custom-range"));
$("#cr-go").addEventListener("click", () => showCustom("cr", state.dt, loadDetails));
$("#range-seg").addEventListener("click", () => { if ($("#range-seg .active").dataset.range === "custom") { defaultDates("cr"); customEnds("cr"); } });
$("#ev-filter").addEventListener("change", renderDetailEvents);
$("#inc-filter").addEventListener("change", renderIncidents);
initRangeSeg($("#log-range-seg"), state.log, loadLogs, $("#log-custom"));
$("#lg-go").addEventListener("click", () => showCustom("lg", state.log, loadLogs));
$("#log-range-seg").addEventListener("click", () => { if ($("#log-range-seg .active").dataset.range === "custom") { defaultDates("lg"); customEnds("lg"); } });
$("#log-kind").addEventListener("change", loadLogs);
$("#log-q").addEventListener("input", () => { clearTimeout(logTimer); logTimer = setTimeout(loadLogs, 350); });
initRangeSeg($("#ex-range-seg"), state.ex, updateExportLinks, $("#ex-custom"));
$("#ex-range-seg").addEventListener("click", () => { if (state.ex.range !== "custom" && $("#ex-range-seg .active").dataset.range === "custom") { state.ex.range = "custom"; updateExportLinks(); } });
for (const id of ["ex-from", "ex-from-t", "ex-to", "ex-to-t"]) $("#" + id).addEventListener("change", updateExportLinks);
// Read the period again at the click: a part-typed time fires no change.
$("#tab-export").addEventListener("click", ev => {
  const a = ev.target.closest("a.export");
  if (!a) return;
  updateExportLinks();
  if (!a.hasAttribute("href")) ev.preventDefault();
});
// Enter in a custom range's fields shows it, as Show does.
for (const [p, go] of [["cr", "#cr-go"], ["lg", "#lg-go"]]) {
  $("#" + p + "-from").closest(".custom").addEventListener("keydown", ev => { if (ev.key === "Enter" && ev.target.matches("input")) $(go).click(); });
}

/* ---------- the update banner (#81) ---------- */

// Shown on the Overview while a newer release is out, from the last update
// check (the desktop app's or the service's; both only with UPDATE_CHECK on),
// red when it fixes a security issue (#147). It stays until DropTrace is
// updated.
async function loadUpdateBanner() {
  const b = $("#update-banner");
  let u = null;
  try { u = await NT.get("/app/update"); } catch (e) { u = null; }
  if (!u || !u.available) { b.hidden = true; return; }
  b.classList.toggle("security", !!u.security);
  $("#update-title").textContent = u.security ? "Security update: DropTrace " + u.latest : "DropTrace " + u.latest + " is available";
  $("#update-sub").textContent = (u.security ? "It fixes: " + u.security + " " : "") + "You have " + u.current + "." +
    (u.unchecked ? " Whether it fixes a security issue couldn't be checked." : "") + (u.package_note ? " " + u.package_note : "");
  const btns = $("#update-btns");
  btns.replaceChildren(el("button", { class: "btn", onclick: () => updateInfo(u) }, "More info"));
  if (u.install) btns.append(el("button", { class: "btn primary", onclick: () => NT.native("install-update") }, "Install update"));
  b.hidden = false;
}

// More info: how to update this install, its commands set apart, and the
// release page.
function updateInfo(u) {
  const body = el("div", { class: "dlg-body" });
  let cmds = null;
  for (const line of (u.how && u.how.text || "").split("\n")) {
    if (line.startsWith("  ")) {
      if (!cmds) { cmds = el("pre", { class: "update-cmd" }); body.append(cmds); }
      cmds.textContent += (cmds.textContent ? "\n" : "") + line.slice(2);
    } else if (line.trim()) { cmds = null; body.append(el("p", { text: line })); }
  }
  body.append(el("p", null, "What's new: ", el("a", { href: u.url, target: "_blank", rel: "noopener noreferrer" }, "the release notes for " + u.latest), "."));
  const box = el("div", { class: "card dlg update-dlg", role: "dialog", "aria-modal": "true", "aria-labelledby": "update-dlg-title" },
    el("h2", { id: "update-dlg-title", text: "Updating to " + u.latest }), body);
  const back = el("div", { class: "dlg-back" }, box);
  const onKey = e => { if (e.key === "Escape") close(); };
  function close() { document.removeEventListener("keydown", onKey); back.remove(); }
  const btns = el("div", { class: "dlg-btns" });
  if (u.install) btns.append(el("button", { class: "btn primary", onclick: () => { close(); NT.native("install-update"); } }, "Install update"));
  const done = el("button", { class: "btn", onclick: close }, "Close");
  btns.append(done);
  box.append(btns);
  back.addEventListener("click", e => { if (e.target === back) close(); });
  document.addEventListener("keydown", onKey);
  document.body.append(back);
  done.focus();
}

$("#sign-out").addEventListener("click", () => NT.signOut().catch(() => { window.location.href = "/login"; }));
showTab();
refreshStatus();
loadUpdateBanner();
setInterval(() => { if (!document.hidden) loadUpdateBanner(); }, 10 * 60000);
setInterval(refreshStatus, 5000);
setInterval(() => {
  if (document.hidden) return;
  const t = currentTab();
  if (t === "overview") loadOverview();
  if (t === "details" && state.dt.range !== "custom") loadDetails();
}, 60000);
setInterval(() => { if (state.statusAt && Date.now() - state.statusAt > 20000) { $("#live-pill").className = "pill stale"; $("#live-text").textContent = "Not answering"; } }, 5000);
