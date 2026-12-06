# Testing status

DropTrace was written, and its three predecessors merged, in a sandboxed Linux environment. Nothing has run on a real network, a real desktop, or Windows yet. Expect bugs, and try it somewhere that doesn't matter first. Updated as each one is tried:

| Where | Status |
|---|---|
| Debian / Ubuntu (systemd) | Not tested yet |
| Fedora / RHEL / Rocky / AlmaLinux (systemd) | Not tested yet |
| Arch / Manjaro / CachyOS (systemd) | Not tested yet |
| openSUSE (systemd) | Not tested yet |
| Alpine (OpenRC), Void (runit) | Not tested yet |
| Devuan and other SysV systems | Sandbox only (install, status, uninstall) |
| Proxmox LXC container, virtual machine | Not tested yet |
| Docker (host networking) | Not tested yet (built by CI) |
| Server web page in browsers | Sandbox only (served and answered; not viewed in a browser yet) |
| Linux desktop app: KDE, GNOME, XFCE, Cinnamon | Not tested yet: **never run**, only type-checked (see below) |
| Windows 10 / 11, Windows Server | Not tested yet (cross-compiled; CI runs Windows tests and builds the MSI) |
| Windows tray app, WebView2 window, UAC | Not tested yet |
| MSI install, upgrade, uninstall | Not tested yet |
| Scripts: Linux | Sandbox only, with stand-in `ping` and `traceroute` |
| Scripts: macOS, Windows | Not tested yet |
| RMM scripts (NinjaOne and others) | Not tested yet; [suspended](known-limitations.md#the-rmm-scripts-are-suspended) |
| Dashboard, welcome wizard, Re-measure, speed test card | Sandbox only, in a headless browser with simulated data (light and dark); not yet in WebView2 or WebKitGTK |
| Speed test against Cloudflare | Not tested yet (only against a stand-in server) |
| Measuring the baseline on a real connection | Not tested yet (unit tests only) |
| Flatpak / user mode | Not tested yet (no Flatpak built yet) |
| PDF report in viewers | Rendered from simulated data in the sandbox; not yet with real data |
| Webhooks: Discord, Slack, ntfy, Gotify | Generic JSON only, to a local test server |
| Verdicts on a real dropout (pull the modem's WAN cable), including double NAT and `HOP_COUNT=auto` | Not tested yet (unit tests with simulated probes) |
| The CGNAT check (a trace to your own public IP) on a router that owns its public IP, and on a CGNAT connection | Not tested yet (unit tests with simulated traces) |
| TCP checks every 2 s during a dropout | Not tested yet (unit tests only) |
| Ping reply checks: echo replies, time exceeded, unreachable | Echo replies on loopback only |
| Web page login (`WEB_USER`, hashed password) in browsers; `droptrace web-password` at a terminal | Not tested yet (unit tests only) |
| RMM script pinned to a real release | Not tested yet (the pinning tool is tested; no release yet) |
| Profiles: switching with a running service, admin prompts (UAC / pkexec), Windows folder permissions and firewall rule | Not tested yet (unit tests, the CLI in user mode, and the dashboard's profile dialogs in a headless browser) |
| `secrets.conf` as a normal user: the desktop app's Settings shows "set" / "not set", **Test the saved one**, the wizard; its permissions on Windows | Not tested yet (unit tests as root, and the Settings page in a headless browser) |
| pkexec run only for the app's own commands, with a password every time | Not tested yet (unit tests of the allowed commands) |
| The app windows refuse navigation away from their page; the Windows window's message source check | Not tested yet (never run) |
| Windows update through the admin-only folder; the WebView2 bootstrapper's signature check | Not tested yet (cross-compiled only) |
| Scripts on Windows: the engine in Program Files, the ProgramData lock-down, `off` stopping gracefully | Not tested yet (CI parses them) |
| `INTERFACE` for the DNS, TCP and public IP checks | Not tested yet (unit test of the dialer) |
| An IPv6 target in the scripts | Linux in the sandbox with stand-in `ping6` / `traceroute6` only |
| Web page over HTTPS (self-signed certificate), the redirect on port 80, the login lockout | Sandbox only (curl against a running monitor); not yet in browsers or behind HAProxy |
| Linux service as the `droptrace` user: systemd with its sandboxing | Not tested yet (unit text tested only) |
| Linux service as the `droptrace` user: SysV with file capabilities | Sandbox only: installed, pinged, served HTTPS on 443 as `droptrace`, uninstalled with `--purge` |
| OpenRC (`command_user`), runit (`chpst`) as the `droptrace` user | Not tested yet |
| Docker with every capability dropped but two, read-only filesystem | Not tested yet (no Docker in the sandbox) |
| `LOGS_READABLE_BY=admins`: Windows ACLs, Linux modes and config ownership; a custom `LOG_DIR` locked down (and refused when it holds other files) | Not tested yet (built and vetted; links skipped: unit tests on Linux) |
| Shortcuts for installs without the MSI, made through IShellLink (Start menu, and sign-in with `--background`) | Windows unit test in CI only |
| The tray app and window under `LOGS_READABLE_BY=admins` ("Only administrators can read DropTrace's logs", grey icon) | Not tested yet (tray text unit-tested; the banner in a headless browser only) |
| `LOGS_READABLE_BY` in the scripts: Windows ACLs on install and at each start | Not tested yet (bash modes checked in the sandbox with stand-in tools: 0700/0600 and back to 0755/0644) |
| Secrets piped to `set --stdin` by `install.ps1` and `DropTrace-RMM.ps1`; the RMM script's clean failure on a bad `Action` | Not tested yet (`set --stdin` unit tests only) |
| The web page refusing to start without a login | Sandbox only (`check` and unit tests) |
| Scripts' RMM installer staging the engine in Program Files; the SYSTEM task without hidden flags | Not tested yet (CI parses them) |
| CI's govulncheck, staticcheck, gosec and PSScriptAnalyzer jobs | Run in CI on every push |
| The Windows app's settings reaching its UAC prompt through `pending\` (secrets never on the command line) | Not tested yet (built and vetted; Windows unit test in CI) |
| PowerShell module logging (event 4103) while the scripts run | Not measured yet: the loop uses .NET calls, not cmdlets |
| Under WDAC, Defender ASR rules in block mode, and an EDR (Defender for Endpoint, Huntress) | Not tested yet: see [Hardened and managed installs](hardening.md) |
| Upgrading from v0.1.0-alpha: config files numbered and backed up, the password hashed, layout upgrade | Unit tests with the alpha's own files; not yet on a real install |
| Windows service as its own virtual account (`NT SERVICE\droptrace`): MSI install and upgrade from the alpha, `droptrace install`, folder permissions by service SID | Not tested yet (cross-compiled; the SID is checked against Windows' own for TrustedInstaller) |
| Linux `droptrace-logs` group: made on install, desktop users moved from `droptrace` on upgrade | Not tested yet (built; no real install) |
| Secret files created already locked down (Windows) | Not tested yet (cross-compiled) |
| The scripts' systemd service sandboxing | Not tested yet (unit text checked only) |
| The scripts' Windows folder lock-down without following links or junctions | Not tested yet (CI parses it) |
| The dashboard window's COM handlers answering only their own interfaces | Not tested yet (cross-compiled; the GUIDs are WebView2.h's) |
| Non-MSI uninstall removing its own folder at the next restart | Not tested yet (cross-compiled) |

## What was checked in the sandbox

- The Go tests for the shared code (config, dropouts and verdicts, sleep and Wi-Fi verdicts, cleanup, PDF, webhooks, the status file, the config writer), with and without the web page in use.
- Every CLI build for Linux (six CPUs) and Windows (x64, ARM64), and the macOS build, compile and pass `go vet`.
- The CLI ran with the web page on: its page and API answered, Settings was absent, `/metrics` and the PDF export worked, and logs were written as `droptrace-YYYY-MM-DD.log`. (Pings failed, as the sandbox blocks them.)
- `install.sh --from-source --server` installed and uninstalled cleanly (as a SysV service, since the sandbox has no systemd).
- `droptrace desktop-install` and `desktop-uninstall` wrote and removed the menu entry, autostart, polkit policy and icons.
- The Linux desktop app's logic (the page bridge, Save As, Settings, refusing invalid settings) passed its tests with a stand-in for GTK. **Its GTK code was only type-checked**, against hand-written declarations of the GTK, WebKitGTK and AppIndicator functions it uses, because the sandbox has no GTK. CI builds it against the real libraries.
- The bash engine checked its own config (and refused bad values), honoured `DT_` variables, logged a simulated dropout to both logs with stand-in tools, and cleaned up by age, size and free space.
- The PowerShell scripts weren't run or parsed (no PowerShell in the sandbox); CI parses them and runs the engine's `check` in Windows PowerShell 5.1.

## macOS

The scripts support macOS (bash and launchd). The programs build for macOS, and `droptrace run` should work there as root, but installing them as a service, the interface option, and a desktop app aren't done yet. The plan when it's picked up: a launchd service in `platform_darwin.go`, and the same dashboard window through WebKit.
