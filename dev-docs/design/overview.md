# Overview

The design as agreed with Paul. Ask before deviating. When a decision changes, edit the file that covers it in the same commit.

## Purpose and principles

- Log internet dropouts as evidence an ISP will accept. The seven-section fault report and the evidence ZIP are the end product (logs-and-reports.md).
- **Programs first:** the CLI, server and desktop app share one backbone and are the focus. The scripts and RMM scripts are on hold for a rewrite built to match the programs (#20).
- **Facts, not guesses:** everything said about the connection states what was measured ("hop 2 answered 0 of 8 pings"), never "most likely", "would have" or likely causes.
- **Fit for managed fleets** (RMM, EDR, application control; managed-deployment.md): nothing listens unless asked, secrets never on a command line, least privilege for the service, every locked-down option documented (docs/hardening.md). Deliberate limitations and not-yet-fixed items, with why and a workaround, are in docs/known-limitations.md: keep it current.
- **A computer that stays put:** DropTrace is made for a system that stays on one network. Following a laptop between networks is out of scope (config.md, Profiles).
- **Built at zero cost:** paid controls (certificates, audits, professional review) are out of scope; docs/security-baselines.md says where that leaves it.

## Code and platforms

- One Go codebase, `cmd/droptrace`, standard library only. One web page, `cmd/droptrace/web`, for every front end (desktop windows, server, Viewer, and the Settings page reused by the Configurator).
- Linux and Windows for the programs. macOS: the scripts only, for now; keep platform code behind seams (service, ping, tray/window, paths, firewall).

## Licence

- GPL-3.0-or-later (#115, Paul, 2026-12-18), from the release after v0.7.2-beta: v0.7.2-beta and earlier stay MIT (from 28b38fb), and commits before 28b38fb under The Unlicense. Paul chose the GPL over a non-commercial licence knowing it allows selling: it stays open source (OSI-approved, as SignPath's free signing needs), and anyone passing on a copy must pass on the source.
- LICENSE is the GPLv3 text unchanged from gnu.org, so GitHub and Scorecard recognise it. NOTICE holds the copyright, the "or later" grant and a section 7 additional permission for Microsoft's WebView2Loader.dll; it ships beside LICENSE (MSI and Windows ZIP as NOTICE.txt, the Docker image as /NOTICE). Every Go file starts with `// SPDX-License-Identifier: GPL-3.0-or-later`: new ones too.
- The licence is named in LICENSE and NOTICE, the README's badge and Caution box, the Windows tray About box, the Docker image label, docs/SIGNING.md, and the Wiki's Caution and Security Baselines (PA3) pages. Keep them in step.

## Testing scope

- Tested on five x64 systems only, each standing in for its family:
  - **Arch Linux / CachyOS:** a KDE laptop on Wi-Fi on the home connection. Everything on Linux: desktop app, real dropouts and verdicts. Stands in for Arch-based distros.
  - **Debian 13:** a headless Proxmox LXC container. Server, CLI and scripts; Docker in a second container. Stands in for Debian, Ubuntu, Mint and Raspberry Pi OS.
  - **RHEL 10:** a VM, Minimal Install, SELinux enforcing, firewalld on. Server and CLI. Stands in for the RHEL family and Fedora.
  - **Windows 11 Pro:** a VM. Everything on Windows: MSI, tray, window, scripts, WDAC/ASR. Stands in for Windows 10 and 11.
  - **Windows Server 2022:** Desktop Experience, evaluation. Silent MSI as SYSTEM with TRAY=0, service, web page, no WebView2. Stands in for Server 2016–2025 and Core.
- Everything else is supported in theory (built for, checked by CI where possible), with a disclaimer.
- docs/testing.md holds a GitHub task-list checklist per system, ticked only when passed. A new feature that needs real-system testing gets a line on the system(s) that cover it. The README warning, the supported-systems sections of server.md, windows.md and scripts.md, and security-baselines.md (PO1, SD8) name the five systems.
- The machines: testing-machines.md. Bugs and requests found in testing go in GitHub issues.

## Editions (details in editions.md)

Each edition builds on the one before it (architecture.md).

| Edition | Built from | Packaged as |
|---|---|---|
| CLI | Engine + analyser: the `droptrace` command, every export, `run` in the foreground | Portable binary; in every install |
| Server | The CLI as a service, with alert channels and the web page (off until `WEB_PORT`) | Linux service, Windows service, Docker |
| Desktop app (GUI) | The server + window, tray, notifications: Windows (Win32 + WebView2), Linux (GTK3, WebKitGTK 4.1, Ayatana) | MSI, Linux desktop install; Flatpak in user mode (#23) |
| Viewer | Analyser + window, no engine: read-only dashboard for logs from elsewhere (viewer-and-configurator.md) | Portable exe, AppImage; `droptrace viewer` in every edition |
| Scripts, RMM scripts | Their own engine; on hold for a rewrite (#20) | bash, PowerShell, RMM |

The Configurator isn't an edition: a GitHub Pages page making config files (viewer-and-configurator.md).

docs/editions.md and the README's "Features by edition" table describe them for users: keep both in step when an edition gains or loses a feature.
