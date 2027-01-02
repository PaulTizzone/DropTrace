/* DropTrace Settings page (desktop apps only; the server's page has none).
   Edits the same KEY="value" config file every edition uses.
   Anyone can look and try changes; saving asks for an administrator (UAC on
   Windows, the polkit prompt on Linux), so only an administrator can change
   what the service does. Every change is checked with the service's own
   rules before it's saved.
   The Configurator (configurator/) uses this page too, with
   window.DT_CONFIGURATOR set: no secrets, no tests, no saving, and its own
   intro and footer; it makes files instead. */
"use strict";

(function () {
  const root = () => document.getElementById("settings-root");
  const CONF = window.DT_CONFIGURATOR || null;

  /* What each setting looks like on the page. Help text comes from the
     program, so it matches the config file's comments. */
  /* The connection type is any text: these are only suggestions, shown as
     you type (Australia, Europe and the US). The wizard uses them too. */
  const CONNECTION_TYPES = [["FTTP / FTTH", "fibre to the premises or home"], ["FTTB", "fibre to the building"], ["FTTC", "fibre to the curb"],
    ["FTTN", "fibre to the node"], ["VDSL", "fibre to the cabinet, then the phone line"], ["G.fast"], ["ADSL"], ["HFC / Cable"], ["Fixed Wireless"],
    ["5G home internet"], ["4G home internet"], ["Satellite (Starlink)", "low Earth orbit"], ["Satellite (geostationary)", "e.g. Sky Muster, HughesNet, Viasat"],
    ["Mobile hotspot"], ["Dedicated fibre / leased line"]];
  // A plain text box (laid out like the others), joined to one list of
  // suggestions kept on the page.
  window.DT_connectionType = function (value, oninput) {
    const id = "dt-conn-types";
    if (!document.getElementById(id))
      document.body.append(el("datalist", { id }, CONNECTION_TYPES.map(([val, hint]) => el("option", { value: val, label: hint || null }))));
    const i = el("input", { type: "text", value: value || "", list: id, placeholder: "Type it, or choose a common one", class: "wide" });
    i.addEventListener("input", () => oninput(i.value));
    return i;
  };

  // A setting's on/off, as the config reads it. LibreSpeed and Ookla each
  // show their own settings only while they're on (#60).
  const isOn = s => ["on", "yes", "true", "1"].includes(String(s || "").trim().toLowerCase());
  const libreOn = v => isOn(v.SPEEDTEST_LIBRESPEED);
  const ooklaOn = v => isOn(v.SPEEDTEST_OOKLA);
  // Automatic updates (#148).
  const AUTO_KEYS = ["UPDATE_AUTO", "UPDATE_WHEN", "UPDATE_SECURITY_NOW", "UPDATE_DELAY"];
  const autoOn = v => ["security", "all"].includes(String(v.UPDATE_AUTO || "").trim().toLowerCase());
  const scheduleOn = v => isOn(v.SPEEDTEST_SCHEDULE);
  // The most data the scheduled speed tests can use, in a 30-day month.
  const speedData = v => {
    const n = split(v.SPEEDTEST_TIMES).length, mb = v.SPEEDTEST_SCHEDULE_TEST === "full" ? 250 : 50;
    return "Up to " + +(n * mb * 30 / 1000).toFixed(1) + " GB a month: " + n + (n === 1 ? " test" : " tests") + " a day of up to " + mb + " MB.";
  };

  const SECTIONS = [
    { id: "targets", title: "Targets", intro: "What gets pinged to tell whether the internet is up. A dropout is only recorded when every target stops answering at once, so use a few independent ones.",
      fields: [
        { key: "TARGETS", label: "Internet targets", type: "targets", v6: false },
        { key: "IPV6", label: "IPv6 testing", type: "seg", options: [["auto", "Automatic"], ["on", "On"], ["off", "Off"]] },
        { key: "TARGETS6", label: "IPv6 targets", type: "targets", v6: true, showIf: v => v.IPV6 !== "off" },
      ] },
    { id: "route", title: "Router & route", intro: "Pinging your router and the ISP's first routers is how the program tells where a dropout happened.",
      fields: [
        { key: "GATEWAY", label: "Your router", type: "gateway" },
        { key: "LAN_ADDRESSES", label: "LAN addresses", type: "targets", lan: true,
          note: "Devices on your side that a traceroute never shows, such as a bridged modem. They count as your side when placing a dropout. Not every router passes traffic to a modem's own address: Ping shows whether it answers." },
        { key: "HOP_COUNT", label: "Route hops to watch", type: "auto", unit: "hops", def: "3", min: 0, max: 10, step: 1,
          autoText: "Up to the first ISP hop and one more (past any modem or second router). 0 turns hop monitoring off." },
        { key: "TRACE_EVERY", label: "Traceroute every", type: "seconds", min: 30, max: 86400 },
        { key: "TRACE_MAX_HOPS", label: "Traceroute max hops", type: "number", min: 1, max: 64, unit: "hops" },
      ] },
    { id: "checks", title: "Checks", intro: "DNS lookups, TCP connections, TLS handshakes, the path MTU and your public IP catch problems pings can't see.",
      fields: [
        { key: "DNS_EVERY", label: "DNS checks", type: "every", min: 5, max: 86400 },
        { key: "DNS_CHECK_NAMES", label: "Names to look up", type: "list", placeholder: "example.com", showIf: v => v.DNS_EVERY !== "0" },
        { key: "DNS_SERVERS", label: "DNS servers to ask", type: "dns", showIf: v => v.DNS_EVERY !== "0" },
        { key: "TCP_EVERY", label: "TCP checks", type: "every", min: 5, max: 86400 },
        { key: "TCP_CHECKS", label: "Connect to", type: "list", placeholder: "1.1.1.1:443", test: "tcp", showIf: v => v.TCP_EVERY !== "0" },
        { key: "TLS_EVERY", label: "TLS checks", type: "every", min: 5, max: 86400 },
        { key: "TLS_CHECKS", label: "Handshake with", type: "list", placeholder: "1.1.1.1:443", test: "tls", showIf: v => v.TLS_EVERY !== "0",
          note: "A TLS (HTTPS) handshake after the connection opens, with the certificate checked. A connection that opens but whose handshake fails or stalls is how \"some sites won't load\" shows up." },
        { key: "MTU_EVERY", label: "Path MTU test", type: "every", min: 60, max: 604800,
          note: "Pings with don't-fragment set, finding the largest packet (576 to 1500 bytes) that gets through to the first target. IPv4 only." },
        { key: "PUBLIC_IP_CHECK", label: "Public IP check", type: "toggle" },
        { key: "PUBLIC_IP_URLS", label: "Services to ask", type: "list", placeholder: "https://api.ipify.org", test: "publicip", showIf: v => v.PUBLIC_IP_CHECK === "on" },
        { key: "PUBLIC_IP_EVERY", label: "Ask every", type: "seconds", min: 60, max: 86400, showIf: v => v.PUBLIC_IP_CHECK === "on" },
      ] },
    { id: "speed", title: "Speed test", intro: "Speed tests run when you ask (the Overview's card, or droptrace speedtest), and at set times of day if you turn on scheduled tests. Cloudflare is always there, with nothing to set up: it tests to Cloudflare's nearest server. LibreSpeed tests to a server you run or one you trust. Ookla is speedtest.net, whose results many ISPs know: you install Ookla's program and accept its licence (personal use only). Each provider tests to its own servers, so results can differ: a second provider helps tell whether a slowdown is on the line or with one provider.",
      fields: [
        { key: "SPEEDTEST_LIBRESPEED", label: "LibreSpeed", type: "provider", provider: "librespeed",
          note: "A LibreSpeed server, your own or one you trust. On, the speed test card offers it beside Cloudflare." },
        { key: "SPEEDTEST_SERVER", label: "LibreSpeed server", type: "text", placeholder: "https://speed.example.com/backend/", showIf: libreOn,
          note: "The address of the folder holding garbage.php and empty.php. Over http:// anything on the way could change the result: https:// is better." },
        { key: "SPEEDTEST_OOKLA", label: "Ookla", type: "provider", provider: "ookla",
          note: "Ookla's Speedtest CLI. DropTrace never includes or installs it: you install it yourself (the steps are linked below once it's on), and DropTrace runs it only from where an administrator put it. On, the speed test card offers it." },
        { key: "_OOKLA", label: "Ookla's Speedtest CLI", type: "ookla", showIf: v => !CONF && ooklaOn(v), note: "Whether it's installed on this computer." },
        { key: "SPEEDTEST_OOKLA_ACCEPT", label: "Ookla's terms", type: "ooklaaccept", showIf: ooklaOn,
          note: "The service runs the card's tests as its own account, which can't answer the question Ookla's program asks the first time. On passes your acceptance on. Ookla's licence is for personal, non-commercial use on a personal computer. Each result goes to Ookla, which gives it a result page." },
        { key: "SPEEDTEST_OOKLA_SERVER", label: "Ookla server ID", type: "text", placeholder: "Empty: Ookla picks the nearest", showIf: ooklaOn },
        { key: "SPEEDTEST_PROVIDER", label: "Default provider", type: "seg",
          options: v => [["cloudflare", "Cloudflare"]].concat(libreOn(v) ? [["librespeed", "LibreSpeed"]] : [], ooklaOn(v) ? [["ookla", "Ookla"]] : []),
          showIf: v => libreOn(v) || ooklaOn(v) || v.SPEEDTEST_PROVIDER !== "cloudflare",
          note: "What the speed test card picks first, and what scheduled tests and droptrace speedtest without --provider use." },
        { key: "SPEEDTEST_SCHEDULE", label: "Scheduled tests", type: "toggle",
          note: "Runs a speed test by itself at the times you choose, so the report shows how the speed changes over the day. It uses data every day: not for a small plan." },
        { key: "SPEEDTEST_TIMES", label: "Times", type: "times", showIf: scheduleOn,
          note: "In the logs' time zone, at least 30 minutes apart. Busy hours are 7 to 11 pm. Each test starts at a random point in the 10 minutes after its time. During a dropout, or while this computer is using the connection, it waits up to 30 minutes, then is skipped." },
        { key: "SPEEDTEST_SCHEDULE_TEST", label: "Which test", type: "speeddata", options: [["quick", "Quick"], ["full", "Full"]], showIf: scheduleOn,
          note: v => "Quick stops too soon to measure a fast line. Full is accurate up to gigabit." + (v.SPEEDTEST_PROVIDER === "ookla" ? " Scheduled tests use Cloudflare while Ookla is the default provider: Ookla's test has no data limit." : "") },
      ] },
    { id: "timing", title: "Timing & thresholds", intro: "How often everything is pinged, and what counts as slow or unsteady. Automatic latency and jitter limits come from measuring your connection when it's healthy.",
      fields: [
        { key: "PING_EVERY", label: "Ping every", type: "number", min: 0.5, max: 60, step: 0.5, unit: "seconds" },
        { key: "PING_TIMEOUT", label: "Reply timeout", type: "number", min: 0.1, max: 10, step: 0.1, unit: "seconds" },
        { key: "LATENCY_HIGH", label: "High latency", type: "auto", unit: "ms", def: "150" },
        { key: "LATENCY_SEVERE", label: "Severe latency", type: "auto", unit: "ms", def: "400" },
        { key: "JITTER_HIGH", label: "High jitter", type: "auto", unit: "ms", def: "30" },
        { key: "DYNAMIC_SETUP", label: "Measure the connection on first start", type: "toggle" },
      ] },
    { id: "alerts", title: "Alerts", intro: "Every event is logged. These decide which ones tell you: the desktop app's notifications, and up to five alert channels (ntfy, Discord, Slack, Gotify, a JSON webhook or email), each with its own severity, sending each alert or a digest.",
      fields: [
        { key: "NOTIFY_SEVERITY", label: "Desktop notifications", type: "severity" },
        { key: "_ALERTS", label: "Alert channels", type: "channels" },
      ] },
    { id: "rules", title: "Event rules", intro: "Every event is logged. A rule's severity decides how it's shown and whether it alerts (see Alerts above). Rules are saved in events.conf.",
      fields: [
        { key: "_RULES", label: "Rules", type: "rules" },
      ] },
    { id: "service", title: "Your service", intro: "Printed at the top of the ISP fault report, so the ISP knows which service it's about. All optional. Saved in report.conf.",
      fields: [
        { key: "CUSTOMER_NAME", label: "Account holder", type: "text", placeholder: "Your name" },
        { key: "ISP_NAME", label: "Internet provider", type: "text", placeholder: "Your ISP" },
        { key: "SERVICE_ID", label: "Service or account number", type: "text", placeholder: "On your bill" },
        { key: "CONNECTION_TYPE", label: "Connection type", type: "connection" },
        { key: "PLAN_DOWN", label: "Plan download speed", type: "text", unit: "Mbps", placeholder: "100", note: "Your plan's speeds are printed beside the speed tests." },
        { key: "PLAN_UP", label: "Plan upload speed", type: "text", unit: "Mbps", placeholder: "20" },
      ] },
    { id: "storage", title: "Storage", intro: "Logs are kept as one pair of files per day. Today's are never deleted.",
      fields: [
        { key: "LOG_DIR", label: "Log folder", type: "folder" },
        { key: "KEEP_DAYS", label: "Keep logs for", type: "keep" },
        { key: "DISK_MIN_FREE", label: "Keep the disk this free", type: "size", pct: true },
        { key: "MAX_LOG_SIZE", label: "Most space logs may use", type: "size", pct: false },
        { key: "LOGS_READABLE_BY", label: "Who can read the logs", type: "seg", options: [["users", "Users"], ["admins", "Administrators only"]],
          note: "The logs, live status and settings show your public IP, router and Wi-Fi name. Administrators only suits shared or managed machines, but then this window and the tray icon can't show anything." },
      ] },
    { id: "advanced", title: "Advanced",
      fields: [
        { key: "INTERFACE", label: "Network adapter", type: "adapter" },
        { key: "TRAFFIC", label: "This computer's traffic", type: "toggle", note: "Records what this computer sends and receives every 10 seconds, from the adapter's counters, so a report can show it when a dropout began. Not other devices on the network." },
        { key: "ADAPTER_HEALTH", label: "Adapter health", type: "toggle", note: "Records the adapter's link speed, its receive and send errors, and link drops too short to see otherwise (Linux). None counted shows the ISP it isn't the cabling." },
        { key: "ADDRESS_CHANGES", label: "Address changes", type: "toggle", note: "Records this computer's IPv4 address and IPv6 prefix, and every change, so one can be tied to a dropout." },
        { key: "TIMEZONE", label: "Time zone for logs", type: "timezone" },
      ] },
    { id: "updates", title: "Updates",
      fields: [
        { key: "UPDATE_CHECK", label: "Check for updates and warn about security fixes", type: "toggle", action: "update", note: "Asks GitHub for the latest release every six hours. One that fixes a security issue raises a critical alert (Events, Security update); any newer one shows a banner, and the desktop app offers to install it, with an administrator's OK. Checking installs nothing. Off by default." },
        { key: "UPDATE_AUTO", label: "Automatic updates", type: "autoupdate", options: [["off", "Off"], ["security", "Security updates only"], ["all", "All updates"]], note: "Works whether or not the check above is on: it asks GitHub itself. Installs a release by itself, after the same checks as Install update, and sees that the monitor is recording again. The monitor stops for a few seconds while it does, which the logs show as a gap. The desktop app isn't opened again after one." },
        { key: "UPDATE_WHEN", label: "Install them", type: "updatewhen", showIf: autoOn, note: "In the logs' time zone, within the hour after the time. An incident or a speed test is never cut short: the update waits for it to end. If the computer is off at the time, soon after it's back." },
        { key: "UPDATE_SECURITY_NOW", label: "Security updates straight away", type: "toggle", showIf: autoOn, note: "Installs a release that fixes a security issue once it's found (GitHub is asked every six hours), not at the time above." },
        { key: "UPDATE_DELAY", label: "Wait after a release", type: "updatedelay", showIf: v => autoOn(v) && v.UPDATE_AUTO.trim().toLowerCase() === "all", note: "How long a release must have been out first, so a bad one can be noticed and replaced. 0 days: no wait, so the next install time takes it. Never holds back a security update." },
      ] },
  ];

  // The Configurator also makes the server's and Docker's settings, which the
  // desktop app's page leaves out.
  // Everything but the port shows only while the page is on (#60).
  const WEB_SECTION = { id: "web", title: "Web page", intro: "The read-only dashboard in a browser (the server edition and Docker). Its password is never set here: set it on the machine with droptrace web-password, or in Docker's .env file.",
    fields: [
      { key: "WEB_PORT", label: "Port", type: "number", min: 0, max: 65535, redraw: true, unit: "0 turns it off (the Docker Compose file always turns it on, on 443)" },
      { key: "WEB_TLS", label: "HTTPS", type: "toggle", showIf: v => webOn(v) },
      { key: "WEB_REDIRECT_PORT", label: "Redirect port", type: "number", min: 0, max: 65535, showIf: v => webOn(v) && isOn(v.WEB_TLS) },
      { key: "WEB_FIREWALL", label: "Open the firewall", type: "toggle", showIf: v => webOn(v), note: "Off unless turned on. On opens the page's ports in Windows Firewall (private and domain networks), firewalld or ufw, and follows them when they change; off leaves the firewall to you." },
      { key: "WEB_BIND", label: "Listen on", type: "text", placeholder: "0.0.0.0", showIf: v => webOn(v) },
      { key: "WEB_NO_LOGIN", label: "Login", type: "seg", options: [["no", "Required"], ["yes", "None (anyone who can reach it)"]], showIf: v => webOn(v) },
      { key: "WEB_USER", label: "User name", type: "text", placeholder: "droptrace", showIf: v => webLogin(v) },
      { key: "WEB_LOGIN_ATTEMPTS", label: "Wrong logins before lockout", type: "number", min: 0, max: 1000, showIf: v => webLogin(v) },
      { key: "WEB_LOGIN_LOCKOUT", label: "Lockout", type: "text", placeholder: "1h", showIf: v => webLogin(v) },
      { key: "WEB_SESSION_IDLE", label: "Sign out when unused for", type: "text", placeholder: "15m", showIf: v => webLogin(v), note: "0: never, until the browser closes." },
      { key: "WEB_SESSION_REMEMBER", label: "Remember me lasts", type: "text", placeholder: "30d", showIf: v => webLogin(v), note: "0 takes Remember me off the sign-in page." },
      { key: "WEB_TRUSTED_PROXY", label: "Trusted reverse proxies", type: "list", placeholder: "192.168.1.2", showIf: v => webOn(v) },
      { key: "WEB_CERT", label: "Your own certificate", type: "text", placeholder: "/etc/ssl/droptrace.pem", showIf: v => webOn(v) && isOn(v.WEB_TLS) },
      { key: "WEB_KEY", label: "Its key", type: "text", placeholder: "/etc/ssl/droptrace.key", showIf: v => webOn(v) && isOn(v.WEB_TLS) },
      { key: "METRICS", label: "Prometheus metrics", type: "toggle", showIf: v => webOn(v) },
    ] };

  // The desktop apps' Web page section (#29): on or off and the login on top,
  // the rest under More. The password is a secret: typed twice, sent once to
  // the administrator prompt (which saves only its hash), never shown.
  const webOn = v => String(v.WEB_PORT || "0").trim() !== "0";
  const webLogin = v => webOn(v) && v.WEB_NO_LOGIN !== "yes";
  const webMore = v => webOn(v);
  const DESKTOP_WEB_SECTION = { id: "web", title: "Web page", intro: "The same dashboard in a browser, from other computers on your network. Anyone with the login can see your public IP, router and route, download the reports and, unless Settings from the page is off under More, change the settings. Off by default: nothing listens until it's turned on. Saving it opens its ports in the firewall (Windows: private and domain networks only).",
    fields: [
      { key: "_WEB_ON", label: "Web page", type: "webon", note: "Turns the page on, on the port under More (443 for HTTPS unless changed)." },
      { key: "WEB_USER", label: "User name", type: "text", placeholder: "droptrace", showIf: webLogin, note: "For the page's sign-in. No colons." },
      { key: "WEB_PASSWORD", label: "Password", type: "webpass", note: "What the page's sign-in asks for, with the user name.", showIf: webLogin },
      { key: "_WEB_MFA", label: "Two-step sign-in", type: "webmfa", showIf: webLogin },
      { key: "_WEB_URL", label: "Address", type: "weburl", note: "Open it from another computer on your network.", showIf: webOn },
      { key: "WEB_PORT", label: "Port", type: "number", min: 1, max: 65535, more: true, showIf: webMore },
      { key: "WEB_TLS", label: "HTTPS", type: "toggle", more: true, showIf: webMore, note: "Encrypts the page and its login, with a self-signed certificate your browser warns about once. Off: plain HTTP, readable on the way." },
      { key: "WEB_REDIRECT_PORT", label: "Redirect port", type: "number", min: 0, max: 65535, more: true, showIf: v => webMore(v) && v.WEB_TLS !== "off" },
      { key: "WEB_FIREWALL", label: "Open the firewall", type: "toggle", more: true, showIf: webMore },
      { key: "WEB_BIND", label: "Listen on", type: "text", placeholder: "0.0.0.0", more: true, showIf: webMore },
      { key: "WEB_NO_LOGIN", label: "Login", type: "seg", options: [["no", "Required"], ["yes", "None (anyone who can reach it)"]], more: true, showIf: webMore,
        note: "With no login, anyone on your network sees the page (your public IP, router and route), and its reports leave your service details out." },
      { key: "WEB_SETTINGS", label: "Settings from the page", type: "toggle", more: true, showIf: webLogin,
        note: () => PRINT() ? "Lets someone signed in run a speed test, re-measure, and see this page. Off: the page is read-only."
          : "Lets someone signed in change the settings and profiles, run a speed test and re-measure, as here. Its login then counts like an administrator's password. Off: the page is read-only." },
      { key: "WEB_LOGIN_ATTEMPTS", label: "Wrong logins before lockout", type: "number", min: 0, max: 1000, more: true, showIf: webLogin },
      { key: "WEB_LOGIN_LOCKOUT", label: "Lockout", type: "text", placeholder: "1h", more: true, showIf: webLogin },
      { key: "WEB_SESSION_IDLE", label: "Sign out when unused for", type: "text", placeholder: "15m", more: true, showIf: webLogin,
        note: "The dashboard refreshing itself doesn't count as using it. 0: never, until the browser closes. A service restart signs everyone out." },
      { key: "WEB_SESSION_REMEMBER", label: "Remember me lasts", type: "text", placeholder: "30d", more: true, showIf: webLogin,
        note: "How long Remember me on the sign-in page keeps a browser signed in, used or not (for a wall display). 0 takes it off the sign-in page." },
      { key: "WEB_TRUSTED_PROXY", label: "Trusted reverse proxies", type: "list", placeholder: "192.168.1.2", more: true, showIf: webMore },
      { key: "WEB_CERT", label: "Your own certificate", type: "text", placeholder: "Full path to a .pem file (empty: the self-signed one)", more: true, showIf: v => webMore(v) && v.WEB_TLS !== "off" },
      { key: "WEB_KEY", label: "Its key", type: "text", placeholder: "Full path to its key", more: true, showIf: v => webMore(v) && v.WEB_TLS !== "off" },
    ] };

  // The sections this page shows.
  function sections() {
    if (!CONF) {
      if (!S.data || S.data.user_mode || !S.data.can_save) return SECTIONS; // the Flatpak has no service, so no web page
      const out = SECTIONS.slice();
      out.splice(out.findIndex(s => s.id === "storage"), 0, DESKTOP_WEB_SECTION);
      if (PRINT()) return out.map(s => s === DESKTOP_WEB_SECTION ? Object.assign({}, s, { intro: "This page. Anyone with its login can see your public IP, router and route, download the reports, run speed tests and see these settings." }) : s);
      return out;
    }
    const out = SECTIONS.map(s => s.id === "alerts" ? Object.assign({}, s, { intro: s.intro + " A channel's URL, token or password is a secret, so it's set on the machine, never here." }) : s);
    out.splice(out.findIndex(s => s.id === "storage"), 0, WEB_SECTION);
    return out;
  }

  const S = { data: null, values: {}, errors: {}, checkTimer: null, checking: 0, changes: {}, format: "", outside: false, saving: false, rows: {},
    webPw: { a: "", b: "" }, webMoreOpen: false };

  // List editors keep their rows (blank ones included) between redraws, for
  // as long as the setting's value is what they last wrote.
  function rowsFor(id, value, parse) {
    const cur = S.rows[id];
    if (cur && cur.ser === value) return cur;
    S.rows[id] = { rows: parse(value), ser: value };
    return S.rows[id];
  }

  /* ---------- helpers ---------- */

  const h = (tag, attrs, ...kids) => el(tag, attrs, ...kids);
  const split = s => (s || "").split(/[,;\n]/).map(x => x.trim()).filter(Boolean);
  const join = a => a.map(x => x.trim()).filter(Boolean).join(", ");
  function parseTargets(s) {
    return split(s).map(item => {
      const f = item.split(/\s+/);
      return { ip: f[0].replace(/^\[|\]$/g, ""), label: f.slice(1).join(" ").replace(/^\(|\)$/g, "") };
    });
  }
  const joinTargets = rows => rows.filter(r => r.ip.trim()).map(r => (r.ip.trim() + " " + r.label.trim()).trim()).join(", ");
  const isIPv4 = s => /^(25[0-5]|2[0-4]\d|1?\d?\d)(\.(25[0-5]|2[0-4]\d|1?\d?\d)){3}$/.test(s);
  const isIPv6 = s => s.includes(":") && /^[0-9a-fA-F:.]+$/.test(s);
  // A private or link-local IPv4 address: what LAN_ADDRESSES takes.
  const isLan4 = s => isIPv4(s) && /^(10\.|192\.168\.|169\.254\.|172\.(1[6-9]|2\d|3[01])\.)/.test(s);
  function fmtSecs(v) {
    const n = Number(v);
    if (!n) return "";
    if (n % 3600 === 0) return n / 3600 + (n === 3600 ? " hour" : " hours");
    if (n % 60 === 0) return n / 60 + (n === 60 ? " minute" : " minutes");
    return n + " seconds";
  }
  const capFirst = s => (s || "").charAt(0).toUpperCase() + (s || "").slice(1);
  const OOKLA_TERMS = [["EULA", "https://www.speedtest.net/about/eula"], ["Terms of Use", "https://www.speedtest.net/about/terms"], ["Privacy Policy", "https://www.speedtest.net/about/privacy"]];
  // A setting's help from the config file, without its leading "on or off."
  // (the switch beside it says that).
  const helpFor = key => (S.data.help[key] || "").replace(/\n/g, " ").replace(/^on or off\.\s*/, "");

  // secrets.conf's settings: "set", "not set" or "unknown" (never the value)
  function secretState(key) { return (S.data && S.data.secrets && S.data.secrets[key]) || "unknown"; }

  function set(key, value, rerender) {
    S.values[key] = value;
    scheduleCheck();
    if (rerender) render();
    else updateFooter();
  }

  /* ---------- loading and checking ---------- */

  async function load(quiet) {
    try {
      S.data = await NT.get("/app/settings");
    } catch (e) {
      root().replaceChildren(h("div", { class: "card" }, h("div", { class: "note bad", text: "Couldn't read the settings: " + e.message })));
      return;
    }
    S.values = Object.assign({}, S.data.values);
    S.errors = Object.assign({}, S.data.errors || {});
    S.changes = {};
    S.outside = false;
    S.rows = {};
    S.webPw = { a: "", b: "" };
    S.ruleInfo = Object.assign({}, S.data.rules || {});
    render();
    if (!quiet && Object.keys(S.errors).length) toast("The config file has problems: they're marked below.", "bad");
  }
  window.loadSettings = () => { if (!S.data || !dirty()) load(); };
  // The Welcome Wizard saved settings: show them (unless there are unsaved edits here).
  document.addEventListener("nt-settings-saved", () => { if (!dirty()) { S.data = null; if (currentTab() === "settings") load(true); } });
  // Another profile was picked: what was being edited belongs to the old one.
  window.resetSettings = () => { S.data = null; if (currentTab() === "settings") load(true); };
  const otherProfile = () => S.data && S.data.profile && S.data.profile !== S.data.active_profile;
  // The service's web page, saving through DropTrace's settings helper (#80):
  // what it can't change, and secrets only over HTTPS.
  const WEB = () => (S.data && S.data.web) || null;
  // In Docker nothing can be saved: Settings prints the DT_ lines to copy (#176).
  const PRINT = () => !!(WEB() && WEB().print);
  const SECRET_FIELDS = ["WEB_PASSWORD"];
  function webLocked(key) {
    const a = S.data && S.data.auto;
    if (a && !a.available && AUTO_KEYS.includes(key)) return a.why;
    const w = WEB();
    if (!w) return "";
    if (w.print) {
      if (w.fixed && w.fixed[key]) return capFirst(w.fixed[key]) + ".";
      if (key === "WEB_PASSWORD") return "A secret, so it's never typed or shown here: change DROPTRACE_PASSWORD in .env, beside docker-compose.yml.";
      if (/^ALERT_\d_(URL|TOKEN|PASSWORD)$/.test(key)) return "A secret (" + secretState(key) + "), so it's never typed or shown here: it goes in .env as DROPTRACE_" + key + ". The lines to copy have a place for it.";
      return "";
    }
    if (w.fixed && w.fixed[key]) return capFirst(w.fixed[key]) + ". On the computer: droptrace set " + key + "=…";
    if ((SECRET_FIELDS.includes(key) || /^ALERT_\d_(URL|TOKEN|PASSWORD)$/.test(key)) && !w.secrets) return "Secrets can be changed from the web page only over HTTPS (WEB_TLS on).";
    return "";
  }

  // The window may open straight onto Settings (the tray menu's "Settings"),
  // before this script had loaded.
  if (currentTab() === "settings") load();

  function dirty() { return Object.keys(S.changes).length > 0; }

  // The desktop Web page section's own checks: it can't be turned on without
  // a login unless "None" is chosen on purpose.
  function webErrors() {
    const e = {};
    if (CONF || !sections().some(s => s.id === "web") || !webLogin(S.values)) return e;
    if (!String(S.values.WEB_USER || "").trim()) e.WEB_USER = "The web page needs a user name (or choose no login under More).";
    const pw = S.webPw;
    if (pw.a !== pw.b) e.WEB_PASSWORD = "The two passwords don't match.";
    else if (!pw.a && secretState("WEB_PASSWORD_HASH") === "not set") e.WEB_PASSWORD = "Type a password for the web page.";
    else if (pw.a && !pw.a.trim()) e.WEB_PASSWORD = "The password can't be only spaces.";
    return e;
  }

  function scheduleCheck() {
    clearTimeout(S.checkTimer);
    S.checkTimer = setTimeout(check, 300);
  }

  async function check() {
    const n = ++S.checking;
    try {
      const r = await NT.post("/app/settings/check", { values: S.values });
      if (n !== S.checking) return;
      S.errors = Object.assign(r.errors || {}, webErrors());
      S.changes = r.changes || {};
      showErrors();
      updateFooter();
    } catch (e) { /* keep the last answer */ }
  }

  // Notice when the file is changed outside this window (a script, Notepad,
  // or the Settings page in another session).
  if (!CONF) setInterval(async () => {
    if (currentTab() !== "settings" || !S.data || S.saving || document.hidden) return;
    try {
      const d = await NT.get("/app/settings");
      if (d.modified === S.data.modified) return;
      if (!dirty()) { await load(true); toast("The config file changed outside this window, so the settings were reloaded."); }
      else { S.outside = true; updateFooter(); }
    } catch (e) { /* ignore */ }
  }, 5000);

  /* ---------- saving ---------- */

  async function save() {
    await check();
    if (Object.keys(S.errors).length) { toast("Fix the marked settings first.", "bad"); jumpToFirstError(); return; }
    if (!dirty()) { toast("Nothing has changed."); return; }
    S.saving = true;
    updateFooter();
    try {
      const was = state.status && state.status.started;
      const r = await NT.native("save-settings", { values: S.values });
      if (r.ok && r.restarting && WEB()) {
        NT.restarting("restart");
        toast("Saved. The service is restarting with the new settings…", "good");
        if (!await waitForService(was)) toast("The service hasn't come back yet. If the page stays unreachable, check it on the computer: droptrace status", "bad");
        S.saving = false;
        await load(true);
        refreshStatus();
        if (window.loadSpeedTests) window.loadSpeedTests();
        updateFooter();
        return;
      }
      if (r.cancelled) toast("Not saved: the administrator prompt was cancelled or refused.", "bad");
      else if (r.errors) { S.errors = r.errors; showErrors(); toast("Fix the marked settings first.", "bad"); }
      else if (r.error) toast(capFirst(r.error), "bad");
      else if (r.nothing) toast("Nothing has changed.");
      else {
        toast(r.warning || (otherProfile() ? "Saved. " + S.data.profile + " uses them once it's the profile being monitored."
          : "Saved. The service restarted with the new settings."), r.warning ? "bad" : "good");
        S.saving = false;
        await load(true);
        if (window.loadSpeedTests) window.loadSpeedTests(); // the speed test settings decide what the card offers
        setTimeout(refreshStatus, 2500);
      }
    } catch (e) {
      toast("Saving failed: " + e.message, "bad");
    }
    S.saving = false;
    updateFooter();
  }

  // printLines asks for the environment variables that make the changes, and
  // shows them to copy (Docker, #176).
  async function printLines() {
    await check();
    if (Object.keys(S.errors).length) { toast("Fix the marked settings first.", "bad"); jumpToFirstError(); return; }
    if (!dirty()) { toast("Nothing has changed."); return; }
    try {
      const r = await NT.native("print-settings", { values: S.values });
      if (r.errors) { S.errors = r.errors; showErrors(); toast("Fix the marked settings first.", "bad"); jumpToFirstError(); }
      else if (r.error) toast(r.error, "bad");
      else linesDialog(r.lines || []);
    } catch (e) { toast("Couldn't make the lines: " + e.message, "bad"); }
  }

  const LINE_FORMATS = [["compose", "Compose"], ["values", "Names and values"], ["run", "docker run"]];
  const LINE_GROUPS = [["add", "Add"], ["replace", "Replace the ones with the same name"], ["remove", "Remove"]];

  function linesDialog(lines) {
    const body = h("div", { class: "dlg-body" });
    const box = h("div", { class: "card dlg lines-dlg", role: "dialog", "aria-modal": "true", "aria-labelledby": "lines-dlg-title" },
      h("h2", { id: "lines-dlg-title", text: "Copy your changes" }), body,
      h("div", { class: "dlg-btns" }, h("button", { class: "btn primary", onclick: () => close() }, "Close")));
    const back = h("div", { class: "dlg-back", onclick: e => { if (e.target === back) close(); } }, box);
    const block = text => {
      const pre = h("pre", { class: "lines-text mono", tabindex: "0", text });
      return h("div", { class: "lines-block" }, pre, copyButton(text, pre));
    };
    const table = ls => h("table", { class: "lines-table" }, h("thead", null, h("tr", null, h("th", { text: "Name" }), h("th", { text: "Value" }))),
      h("tbody", null, ls.map(l => {
        const name = h("span", { class: "mono", text: l.name }), value = h("span", { class: "mono", text: l.value });
        return h("tr", null, h("td", null, name, " ", copyButton(l.name, name)),
          h("td", null, l.secret ? h("span", { class: "muted", text: "Your own: a secret, so it isn't shown" }) : l.value === "" ? h("span", { class: "muted", text: "(empty)" }) : [value, " ", copyButton(l.value, value)]));
      })));
    function draw() {
      const fmt = S.lineFormat || "compose";
      const secrets = lines.filter(l => l.secret && l.action !== "remove");
      body.replaceChildren(...[
        h("p", { class: "small", text: "Nothing is saved here: the container's settings are its environment variables. Change these, then start it again." }),
        segmented(LINE_FORMATS, fmt, v => { S.lineFormat = v; draw(); }),
        h("p", { class: "small muted", text: {
          compose: "In docker-compose.yml, under environment: (six spaces in, like the lines there). Then: docker compose up -d",
          values: "For a form with a name and a value for each variable, such as TrueNAS's or Portainer's. Saving the form starts the container again.",
          run: "Options for docker run, before the image's name. Stop and remove the container, then run it again with all of its options: the logs stay in /data.",
        }[fmt] }),
        ...LINE_GROUPS.map(([action, title]) => {
          const ls = lines.filter(l => l.action === action);
          if (!ls.length) return null;
          return h("section", { class: "lines-group" }, h("h3", { text: title }),
            action === "remove" ? h("ul", { class: "note-list" }, ls.map(l => h("li", { class: "mono", text: l.name })))
              : fmt === "values" ? table(ls)
              : block(ls.map(l => fmt === "run" ? l.run + " \\" : "      " + l.compose).join("\n") + "\n"));
        }),
        secrets.length && fmt !== "values" ? h("div", { class: "note warn" }, "Secrets are never shown here. ",
          fmt === "run" ? "Before docker run, give each one to the shell without it showing: " : "Put each one in .env, beside docker-compose.yml, with your own value: ",
          h("ul", { class: "note-list" }, secrets.map(l => h("li", { class: "mono", text: fmt === "run" ? "read -rs " + l.name + " && export " + l.name : l.dotenv + "='…'" })))) : null,
      ].filter(Boolean));
    }
    const onKey = e => { if (e.key === "Escape") close(); };
    function close() { document.removeEventListener("keydown", onKey); back.remove(); }
    document.addEventListener("keydown", onKey);
    document.body.append(back);
    draw();
    box.querySelector(".seg button").focus();
  }

  // clearRemoved takes the lines of settings DropTrace no longer has out of
  // the files, nothing else: only that key is sent, so other edits on the
  // page stay unsaved (#107). Lines with the person's own dates and notes are
  // shown first (#134).
  async function clearRemoved() {
    if ((S.data.removed_notes || []).length && !await okToClear(S.data.removed_notes)) return;
    S.saving = true;
    render();
    try {
      const was = state.status && state.status.started;
      const r = await NT.native("save-settings", { values: { CLEAR_REMOVED_SETTINGS: "1" } });
      if (r.ok && r.restarting && WEB()) {
        NT.restarting("restart");
        await waitForService(was);
      }
      if (r.cancelled) toast("Not removed: the administrator prompt was cancelled or refused.", "bad");
      else if (r.error) toast(capFirst(r.error), "bad");
      else if (r.errors) toast(Object.values(r.errors).join("; "), "bad");
      else toast(r.nothing ? "There was nothing to remove." : "Removed. The service restarted with the same settings.", "good");
    } catch (e) {
      toast("Removing failed: " + e.message, "bad");
    }
    S.saving = false;
    await load(true);
  }

  function okToClear(notes) {
    return new Promise(done => {
      const cancel = h("button", { class: "btn", onclick: () => close(false) }, "Cancel");
      const back = h("div", { class: "dlg-back", onclick: e => { if (e.target === back) close(false); } },
        h("div", { class: "card dlg", role: "dialog", "aria-modal": "true", "aria-labelledby": "clear-dlg-title" },
          h("h2", { id: "clear-dlg-title", text: "Remove your old dates and notes?" }),
          h("div", { class: "dlg-body" },
            h("p", { text: "These old settings hold your own dates and notes. The Diagnostics tab replaces them: add there anything you want to keep, as removing them can't be undone." }),
            noteList(notes.map(n => [h("b", { text: n.label + ": " }), n.value]))),
          h("div", { class: "dlg-btns" }, cancel, h("button", { class: "btn primary", onclick: () => close(true) }, "Remove them"))));
      const onKey = e => { if (e.key === "Escape") close(false); };
      function close(yes) { document.removeEventListener("keydown", onKey); back.remove(); done(yes); }
      document.addEventListener("keydown", onKey);
      document.body.append(back);
      cancel.focus();
    });
  }

  /* ---------- the page ---------- */

  function render() {
    const d = S.data;
    if (!d) return;
    const scrollY = window.scrollY;
    const nav = h("nav", { class: "set-nav" }, sections().map(s => h("a", { href: "#settings", "data-sec": s.id, onclick: e => { e.preventDefault(); document.getElementById("sec-" + s.id).scrollIntoView({ behavior: "smooth", block: "start" }); } }, s.title)));
    const top = CONF ? CONF.intro(d) : h("div", { class: "card set-intro" },
      h("div", { class: "set-intro-row" },
        h("div", null,
          h("h2", { text: "Settings" }),
          PRINT() ? h("div", { class: "muted small", text: "What this container is running with" }) : h("div", { class: "muted small" }, "Saved in ", h("span", { class: "mono", text: d.file }),
            " (rules and alerts in ", h("span", { class: "mono", text: (d.files || {})["events.conf"] || "events.conf" }), ")",
            d.exists ? "" : ". Not created yet: the defaults are in use")),
        h("div", { class: "set-intro-btns" },
          window.openWizard && !PRINT() ? h("button", { class: "btn", onclick: () => window.openWizard() }, "Welcome wizard") : null,
          NT.inApp ? h("button", { class: "btn", onclick: () => NT.native("open-config").then(r => r.error && toast(r.error, "bad")) }, "View config file") : null)),
      otherProfile() ? h("div", { class: "note warn" }, "These are the settings of the profile " + d.profile + ", which isn't being monitored (" + d.active_profile +
        " is). Saving them doesn't restart anything: they're used once you switch to " + d.profile + ".") : null,
      PRINT() ? h("div", { class: "note" }, "In Docker the settings are the container's environment variables, so nothing is saved here. Change what you like (it's checked as you go), then Show the lines to copy gives you what to change in docker-compose.yml, or wherever you set them. They're used once the container starts again. Secrets are never shown.") :
      WEB() ? h("div", { class: "note" }, "Saving here hands the changes to DropTrace's settings helper on the computer, which checks them again, saves them into these files only, and restarts the service. " +
        "Settings shown greyed out can be changed only on the computer itself." + (WEB().secrets ? "" : " Secrets (the password, alert channels' URLs and passwords) need HTTPS.")) :
      h("div", { class: "note" }, "Anyone can look around and try changes here. Saving asks for an administrator (" + (S.data.os === "windows" ? "Windows' UAC prompt" : "your desktop's password prompt") + ")" + (otherProfile() ? "" : ", then restarts the service with the new settings") + "."),
      (d.warnings || []).length ? h("div", { class: "note warn" }, "Notes about the file:", noteList(d.warnings),
        (d.removed || []).length && !S.saving ? h("div", { class: "set-intro-btns" }, h("button", { class: "btn small-btn", onclick: clearRemoved },
          "Remove " + d.removed.join(", ") + " from the file")) : null) : null,
      d.env ? h("div", { class: "note warn" }, "Some settings are also set by environment variables (" + Object.keys(d.env).map(k => "DT_" + k).join(", ") + "), which win over this file.") : null);
    const body = h("div", { class: "set-body" }, top, sections().map(renderSection));
    const footer = h("div", { class: "set-footer", id: "set-footer" });
    root().replaceChildren(h("div", { class: "set-layout" }, nav, body), footer);
    showErrors();
    updateFooter();
    window.scrollTo(0, scrollY);
  }

  function renderSection(sec) {
    const fields = sec.fields.filter(f => !f.showIf || f.showIf(S.values));
    const main = fields.filter(f => !f.more), more = fields.filter(f => f.more);
    let moreBox = null;
    if (more.length) {
      moreBox = h("details", { class: "set-more", open: S.webMoreOpen || more.some(f => S.errors[f.key]) },
        h("summary", { text: "More" }), more.map(renderField));
      moreBox.addEventListener("toggle", () => { S.webMoreOpen = moreBox.open; });
    }
    return h("section", { class: "card set-sec", id: "sec-" + sec.id },
      h("div", { class: "card-head" }, h("h2", { text: sec.title })),
      sec.intro ? h("p", { class: "muted small set-sec-intro", text: sec.intro }) : null,
      main.map(renderField), moreBox);
  }

  function renderField(f) {
    const v = S.values[f.key] ?? "";
    const def = S.data.defaults[f.key];
    const locked = webLocked(f.key);
    let control = (CONTROLS[f.type] || CONTROLS.text)(f, v);
    if (f.type === "rules" || f.type === "channels") return control;
    if (locked) control = h("div", null, h("fieldset", { class: "set-locked", disabled: true }, control), h("div", { class: "small muted", text: locked }));
    const reset = !locked && def !== undefined && v !== def ? h("button", { class: "link-btn small", title: "Default: " + (def || "(empty)"), onclick: () => set(f.key, def, true) }, "Reset to default") : null;
    const env = S.data.env && S.data.env[f.key] !== undefined ? h("div", { class: "note warn small", text: "Overridden by DT_" + f.key + "=" + S.data.env[f.key] }) : null;
    return h("div", { class: "set-field", "data-key": f.key },
      h("div", { class: "set-label" },
        h("label", { text: f.label }),
        h("div", { class: "set-help small muted", text: (typeof f.note === "function" ? f.note(S.values) : f.note) || helpFor(f.key) }),
        reset),
      h("div", { class: "set-control" }, control, f.action === "update" ? updateButton() : null, env, h("div", { class: "set-error small", "data-err": f.key })));
  }

  /* "Check now" beside UPDATE_CHECK: asks GitHub straight away and always
     answers. Only in the desktop apps (they do the installing). */
  function updateButton() {
    if (CONF || !NT.inApp) return null;
    const out = h("span", { class: "test-out small" });
    const more = h("span", {});
    const btn = h("button", { class: "btn small-btn", onclick: async () => {
      btn.disabled = true;
      out.className = "test-out small";
      out.textContent = "Checking…";
      more.replaceChildren();
      try {
        const r = await NT.native("check-update");
        out.className = "test-out small " + (r.ok ? "" : "bad");
        out.textContent = r.text || r.error || "No answer";
        if (r.install) more.append(h("button", { class: "btn small-btn primary", onclick: () => NT.native("install-update") }, "Install update"));
        else if (r.url) more.append(h("button", { class: "btn small-btn", onclick: () => NT.native("open-url", { url: r.url }) }, "Release page"));
        if (typeof loadUpdateBanner === "function") loadUpdateBanner(); // the Overview's banner (#81) shows it now, not at its next refresh
      } catch (e) { out.className = "test-out small bad"; out.textContent = e.message; }
      btn.disabled = false;
    } }, "Check now");
    return h("span", { class: "test" }, btn, out, more);
  }

  function showErrors() {
    const shown = new Set();
    document.querySelectorAll("[data-err]").forEach(e => {
      shown.add(e.dataset.err);
      const msg = S.errors[e.dataset.err];
      e.textContent = msg || "";
      e.closest(".set-field").classList.toggle("has-error", !!msg);
    });
    // Problems with settings this page doesn't show (WEB_USER, a hidden
    // field, a general one) would otherwise stop Save with nothing to fix.
    const other = Object.entries(S.errors || {}).filter(([k]) => !shown.has(k));
    let box = document.getElementById("set-other-errors");
    if (!box && other.length) {
      box = h("div", { id: "set-other-errors", class: "note bad set-other-errors" });
      const body = document.querySelector("#settings-root .set-body");
      if (body) body.insertBefore(box, body.children[1] || null); // under the intro card
    }
    if (box) {
      box.hidden = !other.length;
      box.replaceChildren(...(other.length ? ["Settings that aren't shown here have problems:", noteList(other.map(([k, m]) => (k === "_" ? "" : k + ": ") + m)),
        PRINT() ? null : h("div", null, "Fix them in the config file or with: ", h("span", { class: "mono", text: "droptrace set KEY=value" }))].filter(Boolean) : []));
    }
  }

  function jumpToFirstError() {
    const f = document.querySelector(".set-field.has-error") || document.querySelector("#set-other-errors:not([hidden])");
    if (f) f.scrollIntoView({ behavior: "smooth", block: "center" });
  }

  function updateFooter() {
    const f = document.getElementById("set-footer");
    if (!f) return;
    const n = Object.keys(S.changes).length;
    const errs = Object.keys(S.errors).filter(k => k !== "_").length;
    if (CONF) {
      let note = n ? n + (n === 1 ? " setting changed" : " settings changed") : (d => d.loaded.length ? "Nothing changed yet" : "The defaults")(S.data);
      if (errs) note += " · " + errs + (errs === 1 ? " setting needs fixing" : " settings need fixing");
      f.classList.add("show");
      f.replaceChildren(h("div", { class: "set-footer-msg" }, h("span", { text: note })),
        h("div", { class: "set-footer-btns" },
          h("button", { class: "btn", disabled: !n, onclick: () => load(true) }, "Undo changes"),
          h("button", { class: "btn primary", disabled: errs > 0, onclick: async () => { await check(); if (Object.keys(S.errors).length) { toast("Fix the marked settings first.", "bad"); jumpToFirstError(); return; } CONF.make(S.values); } }, "Make the files")));
      return;
    }
    let msg = n ? n + (PRINT() ? " change" : " unsaved change") + (n === 1 ? "" : "s") : PRINT() ? "Nothing changed" : "No unsaved changes";
    if (errs) msg += " · " + errs + (errs === 1 ? " setting needs fixing" : " settings need fixing");
    f.classList.toggle("show", n > 0 || errs > 0 || S.outside);
    f.replaceChildren(
      h("div", { class: "set-footer-msg" },
        !PRINT() && S.outside ? h("b", { text: "The config file was changed outside this window. " }) : null,
        h("span", { text: msg })),
      h("div", { class: "set-footer-btns" },
        h("button", { class: "btn", disabled: (!n && !S.outside) || S.saving, onclick: () => load(true) }, S.outside ? "Reload" : "Discard"),
        PRINT() ? h("button", { class: "btn primary", disabled: !n || errs > 0, onclick: printLines }, "Show the lines to copy") :
        h("button", { class: "btn primary", disabled: !n || errs > 0 || S.saving || !S.data.can_save, onclick: save },
          h("span", { class: "shield", html: SHIELD }), S.saving ? "Saving…" : "Save")));
  }

  const SHIELD = '<svg viewBox="0 0 16 16" aria-hidden="true"><path d="M8 1 2.5 3v4.3c0 3.4 2.3 6.2 5.5 7.2 3.2-1 5.5-3.8 5.5-7.2V3L8 1z" fill="#ffd24a" stroke="#7a5b00" stroke-width=".8"/><path d="M8 1v13.5c3.2-1 5.5-3.8 5.5-7.2V3L8 1z" fill="#3a7bd5"/></svg>';

  /* ---------- tests (ping, DNS, TCP, alerts...) ---------- */

  function testButton(what, args, label) {
    if (CONF) return null; // tests need the program on the machine
    const out = h("span", { class: "test-out small" });
    const btn = h("button", { class: "btn small-btn", onclick: async () => {
      if (!NT.inApp && !WEB()) { out.textContent = "Tests run in the app"; return; }
      btn.disabled = true;
      out.className = "test-out small";
      out.textContent = "Testing…";
      try {
        const r = await NT.native("test-" + what, args());
        out.className = "test-out small " + (r.ok ? "good" : "bad");
        out.textContent = r.ok ? (r.ms !== undefined ? "✓ " + r.ms + " ms" : r.ip ? "✓ " + r.ip : "✓ Sent") : r.cancelled ? "Not sent: the administrator prompt was cancelled or refused" : "✗ " + (r.error || "failed");
      } catch (e) { out.className = "test-out small bad"; out.textContent = "✗ " + e.message; }
      btn.disabled = false;
    } }, label || "Test");
    return h("span", { class: "test" }, btn, out);
  }

  /* ---------- event rules ---------- */

  const RULE_GROUPS = [["fix", "Needs fixing"], ["critical", "Critical"], ["high", "High"], ["medium", "Medium"], ["low", "Low"], ["info", "Info"], ["off", "Off"]];
  const SEVERITIES = ["critical", "high", "medium", "low", "info", "off"];
  const WATCH_NAMES = {
    "any target": "Any internet target", "all targets": "All internet targets", "target": "One target…", "router": "Your router",
    "lan": "One LAN address…", "any lan": "Any LAN address",
    "hop": "One hop…", "any hop": "Any watched hop", "internet": "The internet as a whole", "ipv6": "IPv6", "dns": "DNS",
    "tcp": "TCP checks", "tls": "TLS checks", "mtu": "The path MTU", "public ip": "Your public IP", "route": "The route", "adapter": "Network adapter (Windows)", "system": "The monitor itself",
  };
  const COND_NAMES = {
    "lost": "Pings lost", "slow": "Slow replies", "loss": "Packet loss over a time", "latency": "Average latency over a time",
    "jitter": "Jitter over a time", "down": "Down for a time", "dropouts": "Repeated dropouts", "fails": "Fails",
    "all lookups fail": "Every lookup fails", "system fails": "Your usual DNS server fails", "any check fails": "Any check fails",
    "changes": "Changes", "goes down": "Goes down", "clock not synced": "Clock not synchronised",
    "disk below DISK_MIN_FREE": "Free disk space low", "monitor starts or stops": "Starts or stops",
    "web login locked out": "Web page login locked out", "re-measure suggested": "Re-measuring suggested", "security update available": "A security update is available",
  };
  const isCustom = k => S.data.defaults[k] === undefined;
  const shippedSeverity = k => (S.data.defaults[k] || "medium |").split("|")[0].trim();

  async function ruleInfo(key, value) {
    try { return await NT.post("/app/settings/rule", { key, value }); }
    catch (e) { return { error: e.message, title: key }; }
  }

  function ruleRow(k) {
    const info = S.ruleInfo[k] || { title: k };
    const on = !info.error && info.severity !== "off";
    const locked = k === "EVENT_DROPOUT";
    const sw = toggle(on, async val => {
      const rest = S.values[k].split("|").slice(1).join("|");
      const value = (val ? shippedSeverity(k) : "off") + " |" + rest;
      S.ruleInfo[k] = await ruleInfo(k, value);
      set(k, S.ruleInfo[k].canonical || value, true);
    });
    if (info.error) { sw.disabled = true; sw.title = "Fix this rule first."; }
    return h("div", { class: "rule-row set-field", "data-key": k },
      locked && !info.error ? h("span", { class: "switch-fixed", role: "img", "aria-label": "Always on", title: "Always on", text: "On" }) : sw,
      h("div", { class: "rule-main" },
        h("div", { class: "rule-title" }, h("span", { text: info.title }), isCustom(k) ? h("span", { class: "badge", text: "yours" }) : null),
        h("div", { class: "small muted", text: info.error ? S.values[k] : info.sentence }),
        locked ? h("div", { class: "small muted", text: "It decides when the internet counts as down, so it can't be turned off. Edit changes its severity, count, alerts and cooldown." }) : null,
        h("div", { class: "set-error small", "data-err": k })),
      h("div", { class: "rule-btns" },
        h("button", { class: "btn small-btn", onclick: () => openRuleDialog(k) }, "Edit"),
        isCustom(k) ? h("button", { class: "link-btn small", onclick: () => { delete S.ruleInfo[k]; set(k, "", true); } }, "Remove") : null));
  }

  // The edit dialog: dropdowns that write the EVENT_ line, checked by the
  // same parser the service uses as you go.
  function openRuleDialog(key) {
    const isNew = key === null;
    const info = isNew ? {} : (S.ruleInfo[key] || {});
    const locked = key === "EVENT_DROPOUT";
    const d = {
      name: "", severity: info.severity || "medium", watch: info.watch || "any target", ip: info.ip || "", hop: info.hop || 2,
      cond: info.cond || "lost", count: info.count || 4, mode: info.in_a_row ? "row" : info.window ? "within" : (info.cond ? "each" : "row"),
      window: info.window || "60s", for: info.for || "2m", value: info.value || "",
      limit: info.limit && info.limit !== "JITTER_HIGH" ? info.limit : (info.value && info.cond !== "jitter" ? "" : "LATENCY_HIGH"),
      jlimit: info.cond === "jitter" ? (info.limit || "") : "JITTER_HIGH",
      alert: info.alert || "", cooldown: info.cooldown || "",
    };
    let result = null, timer = null;
    const keyFor = () => isNew ? "EVENT_" + d.name.toUpperCase().replace(/[^A-Z0-9]+/g, "_").replace(/^_+|_+$/g, "") : key;

    function line() {
      const watch = d.watch === "target" || d.watch === "lan" ? d.watch + " " + d.ip.trim() : d.watch === "hop" ? "hop " + d.hop : d.watch;
      const tail = d.mode === "row" ? " in a row" : d.mode === "within" ? " within " + d.window.trim() : "";
      const limit = d.limit || (d.value + "ms");
      const n = Number(d.count) || 1;
      const cond = {
        lost: n + " lost" + tail,
        slow: n + (n === 1 ? " reply" : " replies") + " over " + limit + tail,
        loss: "loss over " + d.value + "% for " + d.for.trim(),
        latency: "latency over " + limit + " for " + d.for.trim(),
        jitter: "jitter over " + (d.jlimit || d.value + "ms") + " for " + d.for.trim(),
        down: "down for " + d.for.trim(),
        dropouts: n + " dropouts within " + d.window.trim(),
      }[d.cond] || d.cond;
      const opts = [d.alert && "alert=" + d.alert, d.cooldown.trim() && "cooldown=" + d.cooldown.trim()].filter(Boolean);
      return d.severity + " | " + watch + " | " + cond + (opts.length ? " | " + opts.join(" ") : "");
    }

    function check() {
      clearTimeout(timer);
      timer = setTimeout(async () => {
        const k = keyFor();
        let r;
        if (isNew && k === "EVENT_") r = { error: "Give the rule a name." };
        else if (isNew && (S.values[k] || "").trim()) r = { error: "There's already a rule called " + k + "." };
        else r = await ruleInfo(k, line());
        result = r;
        preview.replaceChildren(
          h("div", { class: "mono small", text: k + '="' + (r.canonical || line()) + '"' }),
          r.error ? h("div", { class: "set-error small", text: capFirst(r.error) }) : h("div", { class: "small", text: r.sentence }));
        apply.disabled = !!r.error;
      }, 200);
    }

    const field = (label, ...kids) => h("div", { class: "dlg-field" }, h("label", { text: label }), h("div", { class: "row" }, kids.filter(Boolean)));
    const select = (opts, value, onchange) => {
      const s = h("select", null, opts.map(([v, t]) => h("option", { value: v, selected: v === value }, t)));
      s.addEventListener("change", () => onchange(s.value));
      return s;
    };
    const text = (value, attrs, onchange) => {
      const i = h("input", Object.assign({ type: "text", value }, attrs));
      i.addEventListener("input", () => onchange(i.value));
      return i;
    };
    const upd = (k, rerender) => v => { d[k] = v; if (rerender) draw(); else check(); };
    const body = h("div", { class: "dlg-body" });
    const preview = h("div", { class: "dlg-preview" });
    const apply = h("button", { class: "btn primary", onclick: () => {
      if (!result || result.error) return;
      const k = keyFor();
      S.ruleInfo[k] = result;
      close();
      set(k, result.canonical, true);
    } }, isNew ? "Add" : "Apply");

    function draw() {
      const conds = Object.keys(S.data.conditions).filter(c => S.data.conditions[c].includes(d.watch));
      if (!conds.includes(d.cond)) d.cond = conds[0];
      const counted = d.cond === "lost" || d.cond === "slow";
      if (counted && Number(d.count) > 1 && d.mode === "each") d.mode = "row";
      const latencyLimit = d.cond === "slow" || d.cond === "latency";
      const limitSel = select([["LATENCY_HIGH", "High latency limit"], ["LATENCY_SEVERE", "Severe latency limit"], ["", "A set number…"]], d.limit, v => { d.limit = v; if (!v && !d.value) d.value = "200"; draw(); });
      const sevs = (locked ? SEVERITIES.filter(s => s !== "off") : SEVERITIES).map(s => [s, capFirst(s)]);
      const watches = S.data.watches.map(w => [w, WATCH_NAMES[w] || w]);
      const fixed = t => h("span", { text: t }); // the Dropout rule's own parts: nothing to choose
      body.replaceChildren(...[
        isNew ? field("Name", text(d.name, { class: "wide", placeholder: "e.g. Google flaky", autofocus: true }, upd("name"))) : null,
        field("Severity", select(sevs, d.severity, upd("severity"))),
        field("Watch", locked ? fixed(WATCH_NAMES["all targets"]) : select(watches, d.watch, upd("watch", true)),
          d.watch === "target" ? text(d.ip, { class: "ip", placeholder: "8.8.8.8" }, upd("ip")) : null,
          d.watch === "lan" ? text(d.ip, { class: "ip", placeholder: "192.168.1.2" }, upd("ip")) : null,
          d.watch === "hop" ? numberInput(d.hop, { min: 1, max: 64, class: "num" }, upd("hop")) : null),
        field("Condition", locked ? fixed(COND_NAMES.lost) : select(conds.map(c => [c, COND_NAMES[c] || c]), d.cond, upd("cond", true))),
        counted || d.cond === "dropouts" ? field(d.cond === "dropouts" ? "How many" : "How many",
          numberInput(d.count, { min: 1, max: 10000, class: "num" }, v => { d.count = v; draw(); }),
          locked ? fixed("in a row") : counted ? select((Number(d.count) === 1 ? [["each", "each one"]] : []).concat([["row", "in a row"], ["within", "within…"]]), d.mode, upd("mode", true)) : null,
          (counted && d.mode === "within") || d.cond === "dropouts" ? text(d.window, { class: "num", placeholder: "60s" }, upd("window")) : null) : null,
        latencyLimit ? field("Slower than", limitSel, !d.limit ? numberInput(d.value, { min: 1, class: "num" }, upd("value")) : null, !d.limit ? h("span", { class: "muted", text: "ms" }) : null) : null,
        d.cond === "loss" ? field("More than", numberInput(d.value || "10", { min: 0.1, max: 99, step: 0.5, class: "num" }, upd("value")), h("span", { class: "muted", text: "% of pings" })) : null,
        d.cond === "jitter" ? field("More than", select([["JITTER_HIGH", "High jitter limit"], ["", "A set number…"]], d.jlimit, v => { d.jlimit = v; if (!v && !d.value) d.value = "30"; draw(); }),
          !d.jlimit ? numberInput(d.value || "30", { min: 1, class: "num" }, upd("value")) : null, !d.jlimit ? h("span", { class: "muted", text: "ms" }) : null) : null,
        ["loss", "latency", "jitter", "down"].includes(d.cond) ? field("For", text(d.for, { class: "num", placeholder: "2m" }, upd("for")), h("span", { class: "muted small", text: "e.g. 30s, 5m, 1h" })) : null,
        field("Alerts", segmented([["", "By severity"], ["always", "Always"], ["never", "Never"]], d.alert, upd("alert", true))),
        field("Cooldown", text(d.cooldown, { class: "num", placeholder: "5m" }, upd("cooldown")), h("span", { class: "muted small", text: "before a repeat is shown or alerts again" })),
      ].filter(Boolean));
      if (d.cond === "loss" && !d.value) d.value = "10";
      if (d.cond === "jitter" && !d.jlimit && !d.value) d.value = "30";
      check();
    }

    const back = h("div", { class: "dlg-back", onclick: e => { if (e.target === back) close(); } },
      h("div", { class: "card dlg", role: "dialog", "aria-modal": "true" },
        h("div", { class: "card-head" }, h("h2", { text: isNew ? "Add a rule" : "Edit: " + (info.title || key) })),
        body, preview,
        h("div", { class: "dlg-btns" }, h("button", { class: "btn", onclick: () => close() }, "Cancel"), apply)));
    const onKey = e => { if (e.key === "Escape") close(); };
    function close() { document.removeEventListener("keydown", onKey); back.remove(); }
    document.addEventListener("keydown", onKey);
    document.body.append(back);
    draw();
    const first = back.querySelector("input, select");
    if (first) first.focus();
  }

  /* ---------- alert channels (#99) ---------- */

  // Up to five, ALERT_1_ to ALERT_5_: each a type, a severity and when it
  // sends. Their URLs, tokens and passwords are secrets: never shown, only
  // replaced when typed (or removed).
  const MAX_CHANNELS = 5;
  const CH_TYPES = [["ntfy", "ntfy"], ["discord", "Discord"], ["slack", "Slack"], ["gotify", "Gotify"], ["json", "JSON webhook"], ["email", "Email"]];
  const CH_FIELDS = ["TYPE", "NAME", "SEVERITY", "SEND", "URL", "TOKEN", "SMTP_HOST", "SMTP_PORT", "SMTP_TLS", "SMTP_USER", "PASSWORD", "FROM", "TO"];
  const CH_SECRETS = ["URL", "TOKEN", "PASSWORD"];
  const CH_LEVELS = [["critical", "Critical only"], ["high", "High and critical"], ["medium", "Medium and worse"], ["low", "Low and worse"], ["info", "Everything"], ["off", "Off (kept, sends nothing)"]];
  const CH_DAYS = [["mon", "Monday"], ["tue", "Tuesday"], ["wed", "Wednesday"], ["thu", "Thursday"], ["fri", "Friday"], ["sat", "Saturday"], ["sun", "Sunday"]];
  const chKey = (n, f) => "ALERT_" + n + "_" + f;
  const isSecretKey = k => SECRET_FIELDS.includes(k) || /^ALERT_\d_(URL|TOKEN|PASSWORD)$/.test(k);
  const chTypeName = t => (CH_TYPES.find(x => x[0] === t) || [t, t])[1];
  // The schedule in words: "each as it happens", "a digest daily at 08:00".
  function sendText(v) {
    const s = String(v || "each").trim().toLowerCase().split(/\s+/);
    if (s[0] === "every") return "a digest every " + s[1].replace(/m$/, " min").replace(/h$/, " h");
    if (s[0] === "daily") return "a digest daily at " + s[1];
    if (s[0] === "weekly") return "a digest " + ((CH_DAYS.find(d => d[0] === (s[1] || "").slice(0, 3)) || [0, s[1]])[1]) + "s at " + s[2];
    return "each as it happens";
  }
  // A channel setting with its default filled in, to compare.
  const chNorm = (k, v) => String(v || "").trim().toLowerCase() || ({ SEVERITY: "high", SEND: "each", SMTP_TLS: "starttls" })[k.replace(/^ALERT_\d_/, "")] || "";
  const levelText = v => ((CH_LEVELS.find(l => l[0] === (v || "high")) || [0, v])[1]);

  // The dialog to add or edit channel n, used by Settings and the wizard.
  // o: { n, vals (the channel's settings as they stand), secrets (each
  // secret's "set", "not set" or "unknown"), typed (secrets typed already),
  // base (every value, to check with), conf, locked(key), onApply(changes) }.
  // onApply gets the channel's settings, and each secret only when typed
  // (or "" to remove it).
  window.DT_channelDialog = function (o) {
    const n = o.n, isNew = !String(o.vals[chKey(n, "TYPE")] || "").trim();
    const d = {};
    for (const f of CH_FIELDS) d[f] = isSecret(f) ? (o.typed && o.typed[f] !== undefined ? o.typed[f] : undefined) : String(o.vals[chKey(n, f)] || "");
    if (!d.TYPE) d.TYPE = "ntfy";
    if (!d.SEVERITY) d.SEVERITY = "high";
    const sendParts = String(d.SEND || "each").trim().toLowerCase().split(/\s+/);
    const sch = { mode: ["every", "daily", "weekly"].includes(sendParts[0]) ? sendParts[0] : "each", num: "30", unit: "m", day: "mon", at: "08:00" };
    if (sch.mode === "every") { const m = /^(\d+)([mh])$/.exec(sendParts[1] || ""); if (m) { sch.num = m[1]; sch.unit = m[2]; } }
    if (sch.mode === "daily") sch.at = sendParts[1] || "08:00";
    if (sch.mode === "weekly") { sch.day = (sendParts[1] || "mon").slice(0, 3); sch.at = sendParts[2] || "08:00"; }
    function isSecret(f) { return CH_SECRETS.includes(f); }
    const email = () => d.TYPE === "email";
    const sendValue = () => sch.mode === "every" ? "every " + (Number(sch.num) || 30) + sch.unit : sch.mode === "daily" ? "daily " + sch.at : sch.mode === "weekly" ? "weekly " + sch.day + " " + sch.at : "each";

    // What the channel's settings become: the fields its type uses, the
    // others emptied; secrets only when typed.
    function result() {
      const out = {};
      const uses = email() ? ["TYPE", "NAME", "SEVERITY", "SEND", "SMTP_HOST", "SMTP_PORT", "SMTP_TLS", "SMTP_USER", "PASSWORD", "FROM", "TO"]
        : ["TYPE", "NAME", "SEVERITY", "SEND", "URL"].concat(d.TYPE === "ntfy" || d.TYPE === "gotify" ? ["TOKEN"] : []);
      for (const f of CH_FIELDS) {
        const k = chKey(n, f);
        if (isSecret(f)) {
          if (!uses.includes(f)) { if (o.secrets[f] === "set") out[k] = ""; continue; }
          if (d[f] !== undefined) out[k] = d[f].trim();
          continue;
        }
        const v = f === "SEND" ? sendValue() : String(d[f] || "").trim();
        out[k] = uses.includes(f) ? (f === "SEND" && v === "each" ? "" : f === "SEVERITY" && v === "high" ? "" : v) : "";
      }
      return out;
    }

    const errs = h("div", { class: "set-error small" });
    let timer = null, problems = {};
    function check() {
      clearTimeout(timer);
      timer = setTimeout(async () => {
        try {
          const r = await NT.post("/app/settings/check", { values: Object.assign({}, o.base, result()) });
          problems = {};
          for (const [k, msg] of Object.entries(r.errors || {})) if (k.startsWith("ALERT_" + n + "_")) problems[k] = msg;
        } catch (e) { problems = {}; }
        body.querySelectorAll("[data-cerr]").forEach(e => { e.textContent = capFirst(problems[e.dataset.cerr] || ""); });
        const shown = new Set([...body.querySelectorAll("[data-cerr]")].map(e => e.dataset.cerr));
        errs.textContent = Object.entries(problems).filter(([k]) => !shown.has(k)).map(([k, m]) => k + ": " + m).join(" · ");
        apply.disabled = Object.keys(problems).length > 0;
      }, 250);
    }

    const field = (label, f, ...kids) => h("div", { class: "dlg-field" }, h("label", { text: label }),
      h("div", null, h("div", { class: "row" }, kids.filter(Boolean)), f ? h("div", { class: "set-error small", "data-cerr": chKey(n, f) }) : null));
    const select = (opts, value, onchange) => {
      const s = h("select", null, opts.map(([v, t]) => h("option", { value: v, selected: v === value }, t)));
      s.addEventListener("change", () => onchange(s.value));
      return s;
    };
    const text = (f, attrs) => {
      const i = h("input", Object.assign({ type: "text", value: d[f] || "" }, attrs));
      i.addEventListener("input", () => { d[f] = i.value; check(); });
      return i;
    };
    // A secret: write-only. Empty leaves the saved one; Remove clears it.
    const secret = (f, attrs) => {
      const k = chKey(n, f);
      const locked = o.locked ? o.locked(k) : "";
      if (o.conf) return h("span", { class: "muted small", text: "A secret: set it on the computer (" + k + " in secrets.conf, or DT_" + k + " in Docker's .env)." });
      if (locked) return h("span", { class: "muted small", text: locked });
      const saved = o.secrets[f] || "not set";
      const i = h("input", Object.assign({ type: "password", autocomplete: "off", value: d[f] || "",
        placeholder: saved === "set" ? "Saved (hidden): type a new one to replace it" : saved === "unknown" ? "Only an administrator can see whether one is saved" : "" }, attrs));
      i.addEventListener("input", () => { d[f] = i.value.trim() ? i.value : undefined; check(); });
      const kids = [i];
      if (d[f] === "") kids.push(h("span", { class: "small bad", text: "Removed when you save" }));
      else if (saved !== "not set" && f === "TOKEN") kids.push(h("button", { class: "btn small-btn", onclick: () => { d.TOKEN = ""; draw(); } }, "Remove"));
      return kids;
    };

    const body = h("div", { class: "dlg-body" });
    const testOut = h("span", { class: "test-out small" });
    const testBtn = o.conf ? null : h("button", { class: "btn", onclick: async () => {
      if (!NT.inApp && !WEB()) { testOut.textContent = "Tests run in the app"; return; }
      testBtn.disabled = true;
      testOut.className = "test-out small";
      testOut.textContent = "Sending…";
      // As typed, with only typed secrets; or the saved channel when nothing
      // here differs from it.
      const vals = result();
      const same = !isNew && Object.entries(vals).every(([k, v]) => isSecretKey(k) ? v === "" : chNorm(k, v) === chNorm(k, (o.saved || o.vals)[k]));
      if (PRINT() && !same && (d.TYPE !== "email" || (d.SMTP_USER || "").trim())) {
        testBtn.disabled = false;
        testOut.className = "test-out small bad";
        testOut.textContent = "Its secret isn't typed here: test it once it's in .env and the container has started again.";
        return;
      }
      const r = await NT.native("test-alert", same ? { n } : { n, values: vals }).catch(e => ({ error: e.message }));
      testBtn.disabled = false;
      testOut.className = "test-out small " + (r.ok ? "good" : "bad");
      testOut.textContent = r.ok ? "✓ Sent" : r.cancelled ? "Not sent: the administrator prompt was cancelled or refused" : "✗ " + (r.error || "failed");
    } }, "Send a test");
    const apply = h("button", { class: "btn primary", onclick: () => { if (Object.keys(problems).length) return; close(); o.onApply(result()); } }, isNew ? "Add" : "Apply");

    function draw() {
      const tls = d.SMTP_TLS || "starttls";
      body.replaceChildren(...[
        field("Type", "TYPE", select(CH_TYPES, d.TYPE, v => { d.TYPE = v; draw(); })),
        field("Name", "NAME", text("NAME", { class: "wide", placeholder: email() ? "e.g. My email" : "e.g. Phone", maxlength: 40 })),
        h("div", { class: "muted small", text: "The name is what the logs and Settings call this channel, instead of its address." }),
        field("Send", "SEVERITY", select(CH_LEVELS, d.SEVERITY, v => { d.SEVERITY = v; check(); })),
        field("When", "SEND", select([["each", "Each as it happens"], ["every", "A digest every…"], ["daily", "A digest daily at…"], ["weekly", "A digest weekly on…"]], sch.mode, v => { sch.mode = v; draw(); }),
          sch.mode === "every" ? numberInput(sch.num, { min: 1, class: "num" }, v => { sch.num = v; check(); }) : null,
          sch.mode === "every" ? select([["m", "minutes"], ["h", "hours"]], sch.unit, v => { sch.unit = v; check(); }) : null,
          sch.mode === "weekly" ? select(CH_DAYS, sch.day, v => { sch.day = v; check(); }) : null,
          sch.mode === "daily" || sch.mode === "weekly" ? (() => { const t = h("input", { type: "time", value: sch.at, class: "num" }); t.addEventListener("input", () => { sch.at = t.value; check(); }); return t; })() : null),
        sch.mode !== "each" ? h("div", { class: "muted small", text: "A digest lists what happened since the last one; with nothing to list, nothing is sent. Critical alerts still go straight away." }) : null,
        !email() ? field("URL", "URL", ...[].concat(secret("URL", { class: "wide", placeholder: d.TYPE === "ntfy" ? "https://ntfy.sh/your-topic" : "https://…" }))) : null,
        d.TYPE === "ntfy" || d.TYPE === "gotify" ? field(d.TYPE === "gotify" ? "App token" : "Access token", "TOKEN", ...[].concat(secret("TOKEN", { class: "wide", placeholder: "Optional" }))) : null,
        email() ? field("Mail server", "SMTP_HOST", text("SMTP_HOST", { class: "wide", placeholder: "smtp.gmail.com" })) : null,
        email() ? field("Security", "SMTP_TLS", select([["starttls", "STARTTLS (usually port 587)"], ["tls", "TLS (usually port 465)"], ["none", "None: only a server on your network"]], tls, v => { d.SMTP_TLS = v === "starttls" ? "" : v; draw(); })) : null,
        email() ? field("Port", "SMTP_PORT", text("SMTP_PORT", { class: "num", placeholder: { starttls: "587", tls: "465", none: "25" }[tls] })) : null,
        email() ? field("User name", "SMTP_USER", text("SMTP_USER", { class: "wide", placeholder: "Usually your email address (empty: no sign-in)" })) : null,
        email() && (d.SMTP_USER || "").trim() ? field("Password", "PASSWORD", ...[].concat(secret("PASSWORD", { class: "wide" }))) : null,
        email() ? field("From", "FROM", text("FROM", { class: "wide", placeholder: "DropTrace <you@example.com>" })) : null,
        email() ? field("To", "TO", text("TO", { class: "wide", placeholder: "you@example.com, someone@example.com" })) : null,
        email() ? h("div", { class: "muted small", text: "Gmail: smtp.gmail.com with an app password (Google Account, Security, App passwords). Some providers, Outlook.com and Microsoft 365 among them, no longer take a password here: see docs/configuration.md." })
          : h("div", { class: "muted small", text: "Alerts wait in a queue during a dropout and go when the internet is back." }),
        errs,
      ].filter(Boolean));
      check();
    }

    const back = h("div", { class: "dlg-back", onclick: e => { if (e.target === back) close(); } },
      h("div", { class: "card dlg", role: "dialog", "aria-modal": "true" },
        h("div", { class: "card-head" }, h("h2", { text: isNew ? "Add an alert channel" : "Edit: channel " + n + (d.NAME ? ", " + d.NAME : "") })),
        body,
        h("div", { class: "dlg-btns" }, testBtn, testOut, h("span", { class: "grow" }), h("button", { class: "btn", onclick: () => close() }, "Cancel"), apply)));
    // Escape closes this dialog only, not the wizard under it.
    const onKey = e => { if (e.key === "Escape") { e.stopPropagation(); close(); } };
    function close() { document.removeEventListener("keydown", onKey, true); back.remove(); }
    document.addEventListener("keydown", onKey, true);
    document.body.append(back);
    draw();
    const first = back.querySelector("input, select");
    if (first) first.focus();
  };

  // This page's channels: the numbers with a TYPE.
  const channelsOn = () => Array.from({ length: MAX_CHANNELS }, (_, i) => i + 1).filter(n => String(S.values[chKey(n, "TYPE")] || "").trim());
  // A channel's secrets as they'll be saved: typed, removed, or as saved.
  function chSecrets(n) {
    const out = {};
    for (const f of CH_SECRETS) out[f] = S.values[chKey(n, f)] === "" ? "not set" : S.values[chKey(n, f)] ? "set" : secretState(chKey(n, f));
    return out;
  }
  function chTyped(n) {
    const out = {};
    for (const f of CH_SECRETS) if (S.values[chKey(n, f)] !== undefined) out[f] = S.values[chKey(n, f)];
    return out;
  }
  function openChannel(n) {
    window.DT_channelDialog({ n, vals: S.values, saved: S.data.values, secrets: chSecrets(n), typed: chTyped(n), base: S.values, conf: !!CONF, locked: webLocked,
      onApply: ch => { for (const [k, v] of Object.entries(ch)) S.values[k] = v; scheduleCheck(); render(); } });
  }
  function removeChannel(n) {
    for (const f of CH_FIELDS) {
      const k = chKey(n, f);
      if (isSecretKey(k)) { if (secretState(k) !== "not set") S.values[k] = ""; else delete S.values[k]; }
      else S.values[k] = "";
    }
    scheduleCheck();
    render();
  }

  function channelRow(n) {
    const v = k => String(S.values[chKey(n, k)] || "").trim();
    const type = v("TYPE"), email = type === "email";
    const sec = chSecrets(n);
    const changed = Object.keys(S.changes || {}).some(k => k.startsWith("ALERT_" + n + "_"));
    const where = email ? "email to " + (v("TO") || "nobody yet") : chTypeName(type);
    const lines = [levelText(v("SEVERITY")) + " · " + sendText(v("SEND")) + " · " + where];
    let warn = "";
    if (!CONF && !email && sec.URL === "not set") warn = "No URL is set, so it sends nothing.";
    if (!CONF && email && v("SMTP_USER") && sec.PASSWORD === "not set") warn = "No password is set, so it sends nothing.";
    const live = !CONF && !changed && !otherProfile() && state.status && state.status.alerts && (state.status.alerts.channels || []).find(c => c.n === n);
    if (live) {
      const bits = [live.sent + " sent"];
      if (live.queued) bits.push(live.queued + " waiting");
      if (live.gathered) bits.push(live.gathered + " for the next digest" + (live.due ? " (" + fmtClock(live.due) + ")" : ""));
      if (live.failed) bits.push(live.failed + " failed");
      lines.push(bits.join(" · ") + (live.last_error ? " · last error: " + live.last_error : ""));
    }
    return h("div", { class: "rule-row set-field", "data-key": chKey(n, "TYPE") },
      h("span", { class: "badge", text: String(n) }),
      h("div", { class: "rule-main" },
        h("div", { class: "rule-title" }, h("span", { text: v("NAME") || chTypeName(type) }), h("span", { class: "badge", text: chTypeName(type) }), changed ? h("span", { class: "muted small", text: PRINT() ? "changed" : "unsaved" }) : null),
        lines.map(t => h("div", { class: "small muted", text: t })),
        warn ? h("div", { class: "small bad", text: warn }) : null,
        h("div", { class: "set-error small", "data-err": chKey(n, "TYPE") })),
      h("div", { class: "rule-btns" },
        h("button", { class: "btn small-btn", onclick: () => openChannel(n) }, "Edit"),
        !CONF && !changed ? testButton("alert", () => ({ n }), "Test") : null,
        h("button", { class: "link-btn small", onclick: () => removeChannel(n) }, "Remove")));
  }

  /* ---------- two-step sign-in (#109) ---------- */

  // mfaQR draws the setup link's QR code: rows of "1" (dark) and "0", black
  // on white whatever the theme, with the quiet zone scanners need.
  function mfaQR(rows) {
    const n = rows.length, q = 4;
    let d = "";
    rows.forEach((row, r) => { for (let c = 0; c < n; c++) if (row[c] === "1") d += "M" + (c + q) + " " + (r + q) + "h1v1h-1z"; });
    return h("svg", { viewBox: "0 0 " + (n + 2 * q) + " " + (n + 2 * q), class: "mfa-qr", role: "img", "aria-label": "QR code for the authenticator app", "shape-rendering": "crispEdges" },
      h("rect", { width: n + 2 * q, height: n + 2 * q, fill: "#fff" }), h("path", { d, fill: "#000" }));
  }

  // copyText copies to the clipboard, or selects the text for Ctrl+C where
  // the browser won't.
  function copyButton(text, target) {
    return h("button", { class: "btn small-btn", type: "button", onclick: async () => {
      try { await navigator.clipboard.writeText(text); toast("Copied.", "good"); }
      catch (e) { const r = document.createRange(); r.selectNodeContents(target); const s = getSelection(); s.removeAllRanges(); s.addRange(r); toast("Selected: press Ctrl+C (or ⌘C) to copy."); }
    } }, "Copy");
  }

  // mfaDialog walks through setting up two-step sign-in, new recovery codes,
  // or turning it off. Nothing is saved until the last step; the service
  // then restarts, which signs everyone out.
  function mfaDialog(kind) {
    const title = { setup: "Set up two-step sign-in", codes: "New recovery codes", off: "Turn off two-step sign-in" }[kind];
    const body = h("div", { class: "dlg-body" });
    const btns = h("div", { class: "dlg-btns" });
    const err = h("div", { class: "small bad", role: "alert" });
    const back = h("div", { class: "dlg-back", onclick: e => { if (e.target === back && !busy) close(); } },
      h("div", { class: "card dlg", role: "dialog", "aria-modal": "true", "aria-label": title }, h("div", { class: "card-head" }, h("h2", { text: title })), body, err, btns));
    let busy = false;
    const onKey = e => { if (e.key === "Escape" && !busy) { e.stopPropagation(); close(); } };
    function close() { document.removeEventListener("keydown", onKey, true); back.remove(); }
    document.addEventListener("keydown", onKey, true);
    document.body.append(back);

    function show(kids, buttons) {
      body.replaceChildren(...kids.filter(Boolean));
      btns.replaceChildren(h("span", { class: "grow" }), ...buttons);
      err.textContent = "";
      const first = body.querySelector("input");
      if (first) first.focus();
    }
    async function step(what, args, then) {
      if (busy) return;
      busy = true;
      btns.querySelectorAll("button").forEach(b => { b.disabled = true; });
      let r;
      try { r = await NT.native(what, args); } catch (e) { r = { error: e.message }; }
      busy = false;
      btns.querySelectorAll("button").forEach(b => { b.disabled = false; });
      if (r.error) { err.textContent = r.error.charAt(0).toUpperCase() + r.error.slice(1) + "."; return; }
      then(r);
    }
    const input = (attrs, onEnter) => {
      const i = h("input", Object.assign({ class: "wide" }, attrs));
      i.addEventListener("keydown", e => { if (e.key === "Enter") { e.preventDefault(); onEnter(); } });
      return i;
    };
    const cancel = () => h("button", { class: "btn", onclick: close }, "Cancel");
    const pwField = () => input({ type: "password", autocomplete: "current-password", "aria-label": "Password" }, () => go());
    const codeField = (label, onEnter) => input({ type: "text", inputmode: "numeric", autocomplete: "one-time-code", maxlength: 20, placeholder: label, "aria-label": label }, onEnter);
    let go = () => {};

    // The last step: saved, the service restarts, and everyone signs in again.
    async function save(args, done) {
      await step(kind === "off" ? "mfa-off" : "mfa-save", args, r => {
        busy = true;
        if (r.restarting) NT.restarting("mfa");
        show([h("p", { text: done }), r.restarting ? h("p", { class: "muted", text: "The service is restarting, which signs everyone out. Sign in again in a moment" + (kind === "off" ? "." : ", with a code from the app.") }) : null],
          [h("button", { class: "btn primary", onclick: () => { window.location.href = "/login?why=mfa"; } }, "Sign in again")]);
      });
    }

    function codesStep(codes) {
      const list = h("div", { class: "mfa-codes mono" }, codes.map(c => h("span", { text: c })));
      const saved = h("input", { type: "checkbox" });
      const finish = h("button", { class: "btn primary", disabled: true, onclick: () => save({}, kind === "setup" ? "Two-step sign-in is on." : "The new recovery codes are saved; the old ones no longer work.") }, "Finish");
      saved.addEventListener("change", () => { finish.disabled = !saved.checked; });
      show([h("p", { text: "Recovery codes: each signs in once instead of a code from the app, if you lose your phone. Keep them somewhere safe (a password manager, or printed). They're shown only now." }),
        list, h("div", { class: "row" }, copyButton(codes.join("\n"), list)),
        h("label", { class: "row" }, saved, h("span", { text: "I've saved these codes" })),
        h("p", { class: "small muted", text: "Nothing is saved until Finish. The service then restarts, which signs everyone out." })],
        [cancel(), finish]);
    }

    if (kind === "setup") {
      const pw = pwField();
      go = () => step("mfa-start", { password: pw.value }, r => {
        const secret = h("div", { class: "mfa-secret mono", text: r.secret });
        const code = codeField("6-digit code", () => go());
        go = () => step("mfa-verify", { code: code.value }, v => codesStep(v.codes));
        show([h("p", { text: "1. In your authenticator app, add an account and scan this QR code:" }),
          r.qr ? mfaQR(r.qr) : null,
          h("p", { text: "Or type in this secret key (time-based; the app may call it a setup key):" }),
          secret, h("div", { class: "row" }, copyButton(r.secret.replace(/ /g, ""), secret), h("a", { href: r.uri, class: "small" }, "Open in an authenticator app on this device")),
          h("p", { class: "small muted", text: "The account shows as DropTrace (" + r.account + ")." }),
          h("p", { text: "2. Type the code the app shows now, to check it went in right:" }), code],
          [cancel(), h("button", { class: "btn primary", onclick: () => go() }, "Check")]);
      });
      show([h("p", { text: "Type your password again to start." }), pw], [cancel(), h("button", { class: "btn primary", onclick: () => go() }, "Continue")]);
      return;
    }
    const pw = pwField();
    const code = codeField("Code from the app, or a recovery code", () => go());
    go = kind === "codes" ? () => step("mfa-codes", { password: pw.value, code: code.value }, r => codesStep(r.codes))
      : () => save({ password: pw.value, code: code.value }, "Two-step sign-in is off: the sign-in asks only for the password.");
    show([h("p", { text: kind === "codes" ? "New codes replace the old ones, used or not. Type your password and a code to make them." : "The sign-in will ask only for the password. Type your password and a code to turn it off." }),
      h("label", { class: "small", text: "Password" }), pw, h("label", { class: "small", text: "Code" }), code,
      kind === "off" ? h("p", { class: "small muted", text: "Lost your phone and your recovery codes? Turn it off on the computer itself: droptrace web-mfa off" }) : null],
      [cancel(), h("button", { class: "btn primary", onclick: () => go() }, kind === "codes" ? "Make new codes" : "Turn off")]);
  }

  /* ---------- controls ---------- */

  function rowList(rows, makeRow, addLabel, onAdd) {
    return h("div", { class: "rows" }, rows.map(makeRow), h("button", { class: "link-btn add", onclick: onAdd }, "+ " + addLabel));
  }

  function numberInput(value, attrs, onchange) {
    const i = h("input", Object.assign({ type: "number", value, inputmode: "decimal" }, attrs));
    i.addEventListener("input", () => onchange(i.value.trim()));
    return i;
  }

  const CONTROLS = {
    // UPDATE_AUTO (#148), and what automatic updates are doing, as saved.
    autoupdate(f, v) {
      const a = S.data.auto || {};
      return h("div", null, CONTROLS.seg(f, (v || "off").toLowerCase()),
        a.text ? h("div", { class: "small muted set-now", text: a.text }) : null,
        CONF && autoOn(S.values) ? h("div", { class: "small muted set-now", text: "Works on Linux installed with install.sh on systemd, and on Windows installed with the MSI. Left out of the Docker Compose file: the host updates a container." }) : null);
    },

    // UPDATE_WHEN: now, daily 03:00 or weekly sun 03:00.
    updatewhen(f, v) {
      const p = (v || "daily 03:00").toLowerCase().split(/\s+/);
      const mode = ["now", "daily", "weekly"].includes(p[0]) ? p[0] : "daily";
      let day = mode === "weekly" ? (p[1] || "sun").slice(0, 3) : "sun", at = (mode === "weekly" ? p[2] : p[1]) || "03:00";
      const put = (m, redraw) => set(f.key, m === "now" ? "now" : m === "daily" ? "daily " + at : "weekly " + day + " " + at, redraw);
      const parts = [segmented([["now", "Once found"], ["daily", "Daily"], ["weekly", "Weekly"]], mode, m => put(m, true))];
      if (mode === "weekly") {
        const s = h("select", { "aria-label": "Day" }, CH_DAYS.map(([d, t]) => h("option", { value: d, selected: d === day }, t)));
        s.addEventListener("change", () => { day = s.value; put(mode); });
        parts.push(s);
      }
      if (mode !== "now") {
        const t = h("input", { type: "time", value: at.padStart(5, "0"), class: "num", "aria-label": "Time" });
        t.addEventListener("input", () => { at = t.value; put(mode); });
        parts.push(h("span", { class: "muted", text: "at" }), t);
      }
      return h("div", { class: "row" }, parts);
    },

    // UPDATE_DELAY: 0, or days as 3d.
    updatedelay(f, v) {
      const i = numberInput(String(v || "0").replace(/d$/i, ""), { min: 0, max: 30, step: 1, class: "num" }, val => set(f.key, val === "0" || val === "" ? "0" : val + "d"));
      return h("div", { class: "row" }, i, h("span", { class: "muted", text: "days" }));
    },

    // The web page on or off: WEB_PORT 0, or back to its last port (443, or
    // 80 with HTTPS off).
    webon() {
      const on = webOn(S.values);
      return h("div", { class: "row" }, toggle(on, val => {
        if (!val) { S.lastWebPort = S.values.WEB_PORT; set("WEB_PORT", "0", true); return; }
        const back = S.lastWebPort && S.lastWebPort !== "0" ? S.lastWebPort : S.values.WEB_TLS === "off" ? "80" : "443";
        set("WEB_PORT", back, true);
      }), h("span", { class: "muted", text: on ? "On" : "Off" }));
    },

    // The password: never shown, typed twice. Only a matching new one is
    // sent (as WEB_PASSWORD, saved as its hash).
    webpass() {
      const saved = secretState("WEB_PASSWORD_HASH");
      const pw = S.webPw;
      const a = h("input", { type: "password", value: pw.a, autocomplete: "new-password", "aria-label": "New password",
        placeholder: saved === "set" ? "Type a new one to change it" : "New password" });
      const b = h("input", { type: "password", value: pw.b, autocomplete: "new-password", "aria-label": "The new password again", placeholder: "Again" });
      const upd = () => {
        pw.a = a.value; pw.b = b.value;
        if (pw.a && pw.a === pw.b) S.values.WEB_PASSWORD = pw.a; else delete S.values.WEB_PASSWORD;
        scheduleCheck();
      };
      a.addEventListener("input", upd);
      b.addEventListener("input", upd);
      const state = { set: "A password is set.", "not set": "No password is set yet.", unknown: "Only an administrator can see whether one is set." }[saved] || "";
      if (PRINT()) return h("span", { class: "small muted", text: state });
      return h("div", null, h("div", { class: "row" }, a, b),
        h("div", { class: "small muted", text: state + " It's kept only as a hash, in secrets.conf, and never shown here." }));
    },

    // Two-step sign-in (#109): set up, new recovery codes and off, from the
    // web page only (over HTTPS); the desktop app shows whether it's on.
    webmfa() {
      const w = WEB();
      const cmd = h("span", { class: "mono", text: "droptrace web-mfa setup" });
      if (!w) {
        const on = secretState("WEB_TOTP_SECRET");
        return h("div", { class: "small muted" },
          on === "set" ? "On: the web page asks for a code from an authenticator app after the password. " : on === "not set" ? "Off. " : "",
          "Set it up, or turn it off, from the web page's Settings, or on this computer with ", cmd, " (", h("span", { class: "mono", text: "web-mfa off" }), " turns it off).");
      }
      if (w.print) return h("div", { class: "small muted" }, secretState("WEB_TOTP_SECRET") === "set" ? "On. " : "Off. ",
        "In Docker it's set up on the host: ", h("span", { class: "mono", text: "docker exec -it droptrace droptrace web-mfa setup --print" }), " gives two lines for .env.");
      const st = w.mfa || {};
      const note = "After the password, the sign-in asks for a code from an authenticator app on your phone (Google or Microsoft Authenticator, Aegis, 1Password…), or a one-time recovery code. Remember me covers both. Prometheus' /metrics still takes the password only.";
      if (!w.secrets) return h("div", { class: "small muted" }, (st.on ? "On. " : "Off. ") + "It can be changed here only over HTTPS; on the computer itself, use ", cmd, ".");
      if (!st.on) return h("div", null, h("div", { class: "row" }, h("span", { class: "muted", text: "Off" }), h("button", { class: "btn small-btn", onclick: () => mfaDialog("setup") }, "Set up…")),
        h("div", { class: "small muted", text: note }));
      return h("div", null, h("div", { class: "row" },
        h("span", { text: "On · " + st.left + " of " + st.total + " recovery codes left" }),
        h("button", { class: "btn small-btn", onclick: () => mfaDialog("codes") }, "New recovery codes…"),
        h("button", { class: "link-btn small", onclick: () => mfaDialog("off") }, "Turn off…")),
        st.left <= 2 ? h("div", { class: "small bad", text: "Few recovery codes left: make new ones." }) : null,
        h("div", { class: "small muted", text: note }));
    },

    weburl() {
      const d = S.data;
      if (!webOn(d.values)) return h("span", { class: "muted small", text: "The page starts when you save." });
      if (d.web_state === "login") return h("span", { class: "small bad", text: "Off until it has a login: set the user name and password, then save." });
      if (!d.web_url) return h("span", { class: "muted small", text: "Shown here once it's saved." });
      return h("div", { class: "row" }, h("span", { class: "mono", text: d.web_url }),
        WEB() ? null : h("button", { class: "btn small-btn", onclick: () => NT.native("open-url", { url: d.web_url }).then(r => r && r.error && toast(r.error, "bad")) }, "Open"));
    },

    text(f, v) {
      const i = h("input", { type: "text", value: v, placeholder: f.placeholder || "", class: f.unit ? null : "wide" });
      i.addEventListener("input", () => set(f.key, i.value));
      return f.unit ? h("div", { class: "row" }, i, h("span", { class: "muted", text: f.unit })) : i;
    },

    connection(f, v) {
      return window.DT_connectionType(v, val => set(f.key, val));
    },

    targets(f, v) {
      const st = rowsFor(f.key, v, parseTargets);
      const rows = st.rows;
      if (!rows.length) rows.push({ ip: "", label: "" });
      const commit = rerender => { st.ser = joinTargets(rows); set(f.key, st.ser, rerender); };
      return rowList(rows, (r, i) => {
        const ip = h("input", { type: "text", value: r.ip, placeholder: f.lan ? "192.168.1.2" : f.v6 ? "2606:4700:4700::1111" : "1.1.1.1", class: "ip", "aria-label": "IP address" });
        const label = h("input", { type: "text", value: r.label, placeholder: "Label (optional)", class: "label", "aria-label": "Label" });
        const ok = x => f.lan ? isLan4(x) : f.v6 ? isIPv6(x) : isIPv4(x);
        const mark = () => ip.classList.toggle("bad-input", ip.value.trim() !== "" && !ok(ip.value.trim()));
        ip.addEventListener("input", () => { r.ip = ip.value; mark(); commit(false); });
        label.addEventListener("input", () => { r.label = label.value; commit(false); });
        mark();
        return h("div", { class: "row" }, ip, label, testButton("ping", () => ({ ip: ip.value.trim() })),
          h("button", { class: "icon-x", title: "Remove", "aria-label": "Remove", onclick: () => { rows.splice(i, 1); commit(true); } }, "×"));
      }, f.lan ? "Add a LAN address" : f.v6 ? "Add an IPv6 target" : "Add a target", () => { rows.push({ ip: "", label: "" }); render(); });
    },

    list(f, v) {
      const st = rowsFor(f.key, v, split);
      const items = st.rows;
      if (!items.length) items.push("");
      const commit = rerender => { st.ser = join(items); set(f.key, st.ser, rerender); };
      return rowList(items, (it, i) => {
        const inp = h("input", { type: "text", value: it, placeholder: f.placeholder || "", class: "wide" });
        inp.addEventListener("input", () => { items[i] = inp.value; commit(false); });
        let test = null;
        if (f.test === "tcp" || f.test === "tls") test = testButton(f.test, () => ({ hostport: inp.value.trim() }));
        if (f.test === "publicip") test = testButton("publicip", () => ({ url: inp.value.trim() }));
        return h("div", { class: "row" }, inp, test,
          h("button", { class: "icon-x", title: "Remove", "aria-label": "Remove", onclick: () => { items.splice(i, 1); commit(true); } }, "×"));
      }, "Add", () => { items.push(""); render(); });
    },

    // SPEEDTEST_TIMES: up to 8 times of day.
    times(f, v) {
      const st = rowsFor(f.key, v, split);
      const items = st.rows;
      if (!items.length) items.push("");
      const commit = rerender => {
        st.ser = join(items);
        set(f.key, st.ser, rerender);
        const data = document.getElementById("speed-data");
        if (data) data.textContent = speedData(S.values);
      };
      const box = rowList(items, (it, i) => {
        const inp = h("input", { type: "time", value: it.padStart(5, "0"), required: true, "aria-label": "Time of day" });
        inp.addEventListener("input", () => { items[i] = inp.value; commit(false); });
        return h("div", { class: "row" }, inp,
          h("button", { class: "icon-x", title: "Remove", "aria-label": "Remove", onclick: () => { items.splice(i, 1); commit(true); } }, "×"));
      }, "Add a time", () => { items.push(""); render(); });
      if (items.length >= 8) box.lastChild.remove();
      return box;
    },

    // SPEEDTEST_SCHEDULE_TEST, with what the schedule can use in a month.
    speeddata(f, v) {
      return h("div", null, CONTROLS.seg(f, v), h("div", { class: "small muted", id: "speed-data", text: speedData(S.values) }));
    },

    dns(f, v) {
      const hasSystem = split(v).some(x => x.toLowerCase() === "system");
      const st = rowsFor(f.key, v, val => split(val).filter(x => x.toLowerCase() !== "system"));
      const others = st.rows;
      const commit = (sys, list, rerender) => { st.ser = join((sys ? ["system"] : []).concat(list)); set(f.key, st.ser, rerender); };
      const sysToggle = toggle(hasSystem, on => commit(on, others, true));
      if (!others.length) others.push("");
      const name = () => split(S.values.DNS_CHECK_NAMES)[0] || "google.com";
      return h("div", null,
        h("div", { class: "row" }, sysToggle, h("span", { text: "This computer's own DNS servers" }),
          testButton("dns", () => ({ server: "system", name: name() }))),
        rowList(others, (it, i) => {
          const inp = h("input", { type: "text", value: it, placeholder: "1.1.1.1", class: "ip" });
          inp.addEventListener("input", () => { others[i] = inp.value; commit(hasSystem, others, false); });
          return h("div", { class: "row" }, inp, testButton("dns", () => ({ server: inp.value.trim(), name: name() })),
            h("button", { class: "icon-x", title: "Remove", "aria-label": "Remove", onclick: () => { others.splice(i, 1); commit(hasSystem, others, true); } }, "×"));
        }, "Add a DNS server", () => { others.push(""); render(); }));
    },

    seg(f, v) {
      return segmented(typeof f.options === "function" ? f.options(S.values) : f.options, v, val => set(f.key, val, true));
    },

    select(f, v) {
      const s = h("select", null, f.options.map(([val, label]) => h("option", { value: val, selected: val === v }, label)));
      s.addEventListener("change", () => set(f.key, s.value, true));
      return h("div", { class: "row" }, s);
    },

    toggle(f, v) {
      const on = isOn(v);
      return h("div", { class: "row" }, toggle(on, val => set(f.key, val ? "on" : "off", true)), h("span", { class: "muted", text: on ? "On" : "Off" }));
    },

    // SPEEDTEST_LIBRESPEED and SPEEDTEST_OOKLA: turning off the default
    // provider makes Cloudflare the default, so the two can't disagree.
    provider(f, v) {
      const on = isOn(v);
      const sw = toggle(on, val => {
        if (!val && S.values.SPEEDTEST_PROVIDER === f.provider) S.values.SPEEDTEST_PROVIDER = "cloudflare";
        set(f.key, val ? "on" : "off", true);
      });
      sw.setAttribute("aria-label", f.label);
      return h("div", { class: "row" }, sw, h("span", { class: "muted", text: on ? "On" : "Off" }));
    },

    // SPEEDTEST_OOKLA_ACCEPT: the person's own acceptance, with the links to
    // what they're accepting (#54). Off unless they turn it on.
    ooklaaccept(f, v) {
      const on = (v || "").toLowerCase() === "on";
      const link = ([name, url]) => h("a", { href: url, target: "_blank", rel: "noopener noreferrer" }, name);
      const sw = toggle(on, val => set(f.key, val ? "on" : "off", true));
      sw.setAttribute("aria-label", "I've read and accept Ookla's EULA, Terms of Use and Privacy Policy");
      return h("div", { class: "row" }, sw, h("span", null, "I've read and accept Ookla's ", link(OOKLA_TERMS[0]), ", ", link(OOKLA_TERMS[1]), " and ", link(OOKLA_TERMS[2])));
    },

    // Whether Ookla's CLI is installed here, and its version or why it
    // can't be used (with the install guide). Check again looks afresh, for
    // someone who's just installed it (#78).
    ookla() {
      const o = S.data.ookla || {};
      const again = h("button", { class: "btn small-btn", onclick: async () => {
        again.disabled = true;
        try { S.data.ookla = await NT.post("/app/settings/ookla"); render(); }
        catch (e) { again.disabled = false; toast("Couldn't look for it: " + e.message, "bad"); }
      } }, "Check again");
      if (o.path && !o.problem) return h("div", { class: "row" }, h("span", { class: "small", text: "Version " + o.version + ", at " + o.path }), again);
      const what = o.path ? o.problem : (o.problem || "Not found") + ".";
      const guide = o.guide ? h("a", { href: o.guide, target: "_blank", rel: "noopener noreferrer" }, "How to install it") : null;
      return h("div", null, h("div", { class: "small " + (o.path ? "bad" : "muted"), text: what }), h("div", { class: "row" }, guide, again));
    },

    number(f, v) {
      const i = numberInput(v, { min: f.min, max: f.max, step: f.step || 1, class: "num" }, val => set(f.key, val));
      // A setting others show by (the Configurator's port) redraws once it's
      // changed, not while it's typed.
      if (f.redraw) i.addEventListener("change", () => render());
      return h("div", { class: "row" }, i, h("span", { class: "muted", text: f.unit || "" }));
    },

    auto(f, v) {
      const auto = (v || "auto").toLowerCase() === "auto";
      const parts = [segmented([["auto", "Automatic"], ["set", "Set by hand"]], auto ? "auto" : "set", m => set(f.key, m === "auto" ? "auto" : f.def, true))];
      if (auto) parts.push(h("span", { class: "muted small", text: f.autoText || "From the measured baseline, or " + f.def + " " + f.unit + " until there is one" }));
      else parts.push(numberInput(v, { min: f.min ?? 1, max: f.max, step: f.step || 10, class: "num" }, val => set(f.key, val)), h("span", { class: "muted", text: f.unit }));
      return h("div", { class: "row" }, parts);
    },

    severity(f, v) {
      const names = { off: "Off", info: "Everything (info and up)", low: "Low and up", medium: "Medium and up", high: "High and up", critical: "Critical only" };
      const s = h("select", null, S.data.severities.map(x => h("option", { value: x, selected: x === v }, names[x] || x)));
      s.addEventListener("change", () => set(f.key, s.value, true));
      return h("div", { class: "row" }, s);
    },

    channels() {
      const on = channelsOn();
      const free = Array.from({ length: MAX_CHANNELS }, (_, i) => i + 1).find(n => !on.includes(n));
      return h("div", { class: "rules" },
        on.length ? on.map(channelRow) : h("div", { class: "muted small", text: "No alert channels: events are only logged" + (CONF ? "." : " and shown here.") }),
        free ? h("button", { class: "link-btn add", onclick: () => openChannel(free) }, "+ Add a channel") : h("div", { class: "muted small", text: "Five channels is the most." }));
    },

    rules() {
      const keys = Object.keys(S.values).filter(k => k.startsWith("EVENT_") && S.values[k].trim() !== "");
      const groupOf = k => { const i = S.ruleInfo[k]; return !i || i.error ? "fix" : i.severity; };
      const groups = RULE_GROUPS.map(([sev, title]) => {
        const ks = keys.filter(k => groupOf(k) === sev);
        if (!ks.length) return null;
        return h("div", { class: "rule-group" },
          h("div", { class: "rule-group-head" }, h("span", { class: "sev-dot sev-" + sev }), h("span", { text: title }), h("span", { class: "muted small", text: String(ks.length) })),
          ks.map(ruleRow));
      });
      return h("div", { class: "rules" }, groups,
        h("button", { class: "link-btn add", onclick: () => openRuleDialog(null) }, "+ Add rule"));
    },

    slider(f, v) {
      const out = h("output", { class: "slider-val", text: v === "0" && f.zero ? f.zero : v });
      const r = h("input", { type: "range", min: f.min, max: f.max, step: 1, value: v });
      r.addEventListener("input", () => { out.textContent = r.value === "0" && f.zero ? f.zero : r.value; set(f.key, r.value); });
      return h("div", { class: "row" }, r, out);
    },

    seconds(f, v) {
      const hint = h("span", { class: "muted", text: "seconds" + (fmtSecs(v) && Number(v) >= 60 ? " (" + fmtSecs(v) + ")" : "") });
      return h("div", { class: "row" }, numberInput(v, { min: f.min, max: f.max, class: "num" }, val => {
        hint.textContent = "seconds" + (fmtSecs(val) && Number(val) >= 60 ? " (" + fmtSecs(val) + ")" : "");
        set(f.key, val);
      }), hint);
    },

    every(f, v) {
      const on = v !== "0" && v !== "";
      const last = on ? v : (S.data.defaults[f.key] !== "0" ? S.data.defaults[f.key] : "30");
      const parts = [toggle(on, val => set(f.key, val ? last : "0", true))];
      if (on) parts.push(h("span", { class: "muted", text: "every" }), numberInput(v, { min: f.min, max: f.max, class: "num" }, val => set(f.key, val)), h("span", { class: "muted", text: "seconds" }));
      else parts.push(h("span", { class: "muted", text: "Off" }));
      return h("div", { class: "row" }, parts);
    },

    threshold(f, v) {
      const on = v !== "0" && v !== "";
      const parts = [toggle(on, val => set(f.key, val ? f.def : "0", true))];
      if (on) parts.push(h("span", { class: "muted", text: "at" }), numberInput(v, { min: 0, step: f.step, class: "num" }, val => set(f.key, val)), h("span", { class: "muted", text: f.unit + " or more" }));
      else parts.push(h("span", { class: "muted", text: "Not checked" }));
      return h("div", { class: "row" }, parts);
    },

    gateway(f, v) {
      const mode = v === "auto" || v === "off" ? v : "manual";
      const detected = CONF ? "Found by the program when it starts" : S.data.gateway ? "Found: " + S.data.gateway : "No router found right now";
      const parts = [segmented([["auto", "Automatic"], ["manual", "Set by hand"], ["off", "Off"]], mode, m => set(f.key, m === "manual" ? (S.data.gateway || "192.168.1.1") : m, true))];
      if (mode === "auto") parts.push(h("span", { class: "muted small", text: detected }));
      if (mode === "manual") {
        const ip = h("input", { type: "text", value: v, class: "ip" });
        ip.addEventListener("input", () => set(f.key, ip.value.trim()));
        parts.push(ip, testButton("ping", () => ({ ip: ip.value.trim() })));
      }
      if (mode === "off") parts.push(h("span", { class: "muted small", text: "Without it, a fault in your home network can't be told apart from the ISP's." }));
      return h("div", { class: "row" }, parts);
    },

    folder(f, v) {
      if (CONF) {
        const c = h("input", { type: "text", value: v, class: "wide mono", placeholder: "Empty: the standard place for the system" });
        c.addEventListener("input", () => set(f.key, c.value.trim()));
        return h("div", null, c, h("div", { class: "small muted", text: "A full path on the machine that will use this file. Pick a folder of its own: the service is given write access to it." }));
      }
      const i = h("input", { type: "text", value: v, class: "wide mono", placeholder: S.data.log_dir_auto + "  (standard place)" });
      i.addEventListener("input", () => set(f.key, i.value.trim()));
      const browse = h("button", { class: "btn", onclick: async () => {
        if (!NT.inApp) return;
        const r = await NT.native("pick-folder", {});
        if (r.path) set(f.key, r.path, true);
      } }, "Browse…");
      const open = h("button", { class: "btn", onclick: async () => { const r = await NT.native("open-folder", { path: S.data.values.LOG_DIR || S.data.log_dir_auto }); if (r.error) toast(r.error, "bad"); } }, "Open");
      const usage = S.data.disk_total ? h("div", { class: "small muted", text: `Logs use ${humanBytes(S.data.log_bytes)}. The disk has ${humanBytes(S.data.disk_free)} free of ${humanBytes(S.data.disk_total)}.` }) : null;
      const clean = h("button", { class: "btn", onclick: async () => {
        const r = await NT.native("cleanup", {});
        if (r.ok) { toast("Cleanup done.", "good"); load(true); } else if (r.cancelled) toast("Cleanup cancelled."); else toast("Cleanup failed" + (r.error ? ": " + r.error : "."), "bad");
      } }, h("span", { class: "shield", html: SHIELD }), "Run cleanup now");
      return h("div", null, h("div", { class: "row" }, i, NT.inApp ? browse : null, NT.inApp ? open : null), usage, NT.inApp ? h("div", { class: "row" }, clean) : null,
        h("div", { class: "small muted", text: WEB() ? "From the web page: empty (the standard place), or a folder of its own directly inside " + WEB().log_root + ", such as " + WEB().log_root + (S.data.os === "windows" ? "\\" : "/") + "Home. Moving the folder doesn't move old logs."
          : "Pick a folder of its own: the service is given write access to it. Moving the folder doesn't move old logs." }));
    },

    keep(f, v) {
      const forever = v === "0";
      const parts = [segmented([["days", "Days"], ["forever", "Forever"]], forever ? "forever" : "days", m => set(f.key, m === "forever" ? "0" : "90", true))];
      if (!forever) parts.push(numberInput(v, { min: 1, max: 36500, class: "num" }, val => set(f.key, val)), h("span", { class: "muted", text: "days" }));
      else parts.push(h("span", { class: "muted small", text: "Disk space limits below still apply." }));
      return h("div", { class: "row" }, parts);
    },

    size(f, v) {
      const val = (v || "0").trim();
      const kind = val === "0" || val === "" ? "off" : val.endsWith("%") ? "pct" : "size";
      const opts = f.pct ? [["pct", "% of disk"], ["size", "Size"], ["off", "Off"]] : [["size", "Size"], ["off", "No limit"]];
      const parts = [segmented(opts, kind, m => set(f.key, m === "off" ? "0" : m === "pct" ? "10%" : (f.pct ? "2G" : "1G"), true))];
      if (kind === "pct") parts.push(numberInput(val.replace("%", ""), { min: 0, max: 99, step: 1, class: "num" }, x => set(f.key, x + "%")), h("span", { class: "muted", text: "% free" }));
      if (kind === "size") {
        const i = h("input", { type: "text", value: val, class: "num", placeholder: "2G" });
        i.addEventListener("input", () => set(f.key, i.value.trim()));
        parts.push(i, h("span", { class: "muted small", text: "e.g. 500M, 2G" }));
      }
      return h("div", { class: "row" }, parts);
    },

    adapter(f, v) {
      if (CONF) {
        const c = h("input", { type: "text", value: v, class: "wide", placeholder: "Empty: the default route" });
        c.addEventListener("input", () => set(f.key, c.value.trim()));
        return h("div", null, c, h("div", { class: "small muted", text: "e.g. eth0 or enp3s0 (Linux), Ethernet or Wi-Fi (Windows: the name in Network Connections)." }));
      }
      const s = h("select", null, h("option", { value: "", selected: v === "" }, "Automatic (whichever adapter the system uses)"),
        (S.data.adapters || []).map(a => h("option", { value: a.name, selected: a.name === v },
          a.name + (a.kind === "wifi" ? " · Wi-Fi" : a.kind === "ethernet" ? " · Ethernet" : "") + (a.up ? "" : " · disconnected"))));
      if (v && !(S.data.adapters || []).some(a => a.name === v)) s.append(h("option", { value: v, selected: true }, v + " (not found)"));
      s.addEventListener("change", () => set(f.key, s.value, true));
      return s;
    },

    timezone(f, v) {
      let zones = [];
      try { zones = Intl.supportedValuesOf("timeZone"); } catch (e) { /* older engines */ }
      const id = "tz-list";
      const i = h("input", { type: "text", value: v, list: id, placeholder: "Use the system's time zone", class: "wide" });
      const sys = S.data.system_zone; // not in the Configurator
      const now = h("div");
      const showNow = () => {
        const utc = sys === "UTC" && !i.value.trim();
        now.className = utc ? "note warn small" : "small muted";
        now.textContent = !sys ? "" : i.value.trim() ? "The system's is " + sys + "." :
          utc ? "Now: UTC (the system's), so the logs and reports show UTC times. Reports go to your ISP: choose the time zone where the service is." :
          "Now: " + sys + " (the system's).";
      };
      i.addEventListener("input", () => { set(f.key, i.value.trim()); showNow(); });
      showNow();
      return h("div", null, i, h("datalist", { id }, zones.map(z => h("option", { value: z }))),
        now, h("div", { class: "small muted", text: "Leave empty to use the system's own time zone. Names look like Australia/Sydney." }));
    },
  };

  // noteList is a note's items as a list, one to a line.
  function noteList(items) {
    return h("ul", { class: "note-list" }, items.map(i => h("li", null, i)));
  }

  function toggle(on, onchange) {
    const b = h("button", { class: "switch" + (on ? " on" : ""), role: "switch", "aria-checked": on ? "true" : "false" }, h("span", { class: "knob" }));
    b.addEventListener("click", () => onchange(!on));
    return b;
  }

  function segmented(options, value, onchange) {
    return h("div", { class: "seg" }, options.map(([val, label]) => h("button", { class: val === value ? "active" : null, onclick: () => onchange(val) }, label)));
  }
})();
