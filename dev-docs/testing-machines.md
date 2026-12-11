# Test machines

The machines behind docs/testing.md's checklists. Every system gets a quick smoke test (install, run, record, upgrade); three get extended testing left running on real data.

## Where they run

- Proxmox host `tiz-pve01`, on a network that exits only through the NBN (networks that fail over to 5G would hide or change real dropouts). A DHCP reservation per guest, so web page addresses and certificates stay put.
- Reachable from the Arch laptop for the web pages (443, redirect on 80) and for copying files to them.
- Snapshot-capable storage. VMs: q35, VirtIO disk and network, the QEMU guest agent.

## Machines

| Machine | Type | Name | vCPU / RAM / disk | Testing | Covers |
|---|---|---|---|---|---|
| Debian 13 | LXC, unprivileged, nesting=1 | tiz-dt-deb13 | 2 / 1 GB / 16 GB | Extended | Server (host install), CLI, scripts (bash) |
| Docker | LXC, unprivileged, nesting=1, keyctl=1, Debian 13 + Docker | tiz-dt-docker | 2 / 2 GB / 20 GB | Extended | The Docker image with the repo's Compose file |
| Windows 11 Pro | VM, UEFI, Secure Boot, vTPM | tiz-dt-win11 | 4 / 8 GB / 64 GB | Extended | MSI, tray, window, Viewer exe, scripts (PowerShell), later WDAC and ASR |
| RHEL 10 | VM, CPU type `host` (needs x86-64-v3), Minimal, SELinux enforcing, firewalld | tiz-dt-rhel10 | 2 / 2 GB / 20 GB | Smoke | Server and CLI under SELinux and firewalld |
| Windows Server 2022 | VM, Desktop Experience, evaluation, activated online | tiz-dt-srv22 | 2 / 4 GB / 50 GB | Smoke | Silent MSI as SYSTEM with TRAY=0, service, web page, no WebView2 |
| Arch / CachyOS | Paul's KDE laptop on Wi-Fi | | | Smoke and real use | Desktop app, Viewer AppImage, Configurator |

Notes:
- Debian container: no NTP inside; DropTrace reads the kernel's sync state, which is the host's. A unit failing with `status=226/NAMESPACE` means nesting is off.
- Docker: if the container won't start under Compose's read-only root or capability drops, note what fails before loosening anything (a finding for docs/docker.md).
- RHEL: `ausearch -m avc -ts recent` for SELinux denials.
- Windows 11 Pro: a local administrator and a standard user (for LOGS_READABLE_BY=admins). Server 2022: no WebView2 (its absence is a test); `slmgr /dlv` for the expiry, `slmgr /rearm` extends it.

## Snapshots

| Snapshot | On | Holds |
|---|---|---|
| `base` | every machine | Clean, updated OS; smoke tests of a new release start here |
| `<release>` | every machine | Taken after that release's tests pass; the next upgrade test starts here |
| `hardened` | Windows 11 Pro | WDAC (audit, then enforced with hash rules), ASR in block mode, Credential Guard / LSA protection / memory integrity |

## A smoke test (about 15 minutes)

1. Roll back to `base` (or the previous `<release>` for the upgrade test).
2. Install the release the documented way.
3. `droptrace check` is clean, the service runs, the web page opens where there is one.
4. Make a dropout (below) and see it recorded with a verdict.
5. Make an export (PDF and Viewer ZIP) and open it.
6. Tick what passed in docs/testing.md, then snapshot `<release>`.

## Making dropouts on purpose

- Local network: `qm set <id> --net0 <same settings>,link_down=1` (VM) or `pct set <id> --net0 <same settings>,link_down=1` (container), then back to 0.
- Past the router: a router rule dropping the guest's outbound internet traffic for a minute.
- Pings only: the same rule for ICMP only, so the TCP checks keep working.

## Development container

Not a test machine: where Claude works on DropTrace from (Remote Control, SSH with tmux, or VS Code Remote-SSH), so sessions and tools live in one place. Paul doesn't edit code himself.

- LXC on the same Proxmox host: unprivileged Debian 13, nesting=1, hostname `droptrace-dev`, static address, 4 vCPU / 4 GB / 40 GB, starts at boot. User `paul` with sudo; Australian time zone and en_AU locale.
- Go 1.27.5 from the go.dev tarball, matching the releases (Debian's golang is older).
- Set up by 2026-12-09: SSH keys, base tools, Go and `gh`, Claude Code and its login, the repo cloned to `/home/paul/Projects/DropTrace` with `gh auth` and the git identity. Tailscale isn't set up yet.
- Remote Control starts at boot: systemd service `claude-remote` runs `claude remote-control --spawn same-dir` as `paul` in a tmux session named `claude`. One session changes files at a time.
- The full test suite passes in the container; pings needed no added permissions.
- Set up 2026-12-11 for building and checking more locally: the GTK, WebKitGTK and AppIndicator development packages, Xvfb and ImageMagick, Chromium with Playwright (global npm), shellcheck, traceroute; staticcheck 2026.1 and gosec v2.26.1 built with Go 1.26.12, govulncheck v1.6.0 (CI's versions). The desktop app builds, runs on Xvfb and is screenshotted; the dashboard is driven in Chromium.
