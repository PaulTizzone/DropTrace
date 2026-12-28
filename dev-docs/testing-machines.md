# Test machines

The machines behind docs/testing.md's checklists. Every system gets a quick smoke test (install, run, record, upgrade); three get extended testing left running on real data. For v1.0, a fresh VM of each system tests fresh installs, and these machines test upgrades.

## Where they run

- Proxmox host `tiz-pve01`. The test machines, the development container and the development VM share their own VLAN ("AI Lab"), which exits only through the NBN, with no failover (networks that fail over to 5G would hide or change real dropouts). Each guest gets its address from DHCP, with a fixed IP set in the router, so web page addresses stay put.
- The router's firewall lets the VLAN reach the internet and ping the gateway, and nothing else: not the router's own pages or the home network. The development container alone reaches the Proxmox API, with a token that sees every guest but may snapshot, roll back and power only the test machines and the development VM. The home network and the VPN can reach in (SSH, RDP, the web pages), so the Arch laptop opens the web pages and copies files to the machines.
- Claude reaches every machine over SSH from the development container, with a key accepted only from the container's address: root on the Linux machines, an administrator on Windows (OpenSSH Server, key only, ports 22 and ping opened in the Windows firewall). The key is `~/.ssh/dttest_ed25519`, and the hosts are in `~/.ssh/config`.
- Snapshot-capable storage. VMs: q35, VirtIO disk and network, the QEMU guest agent. Each machine's `base` snapshot is taken shut down.

## Machines

| Machine | Type | Name | vCPU / RAM / disk | Testing | Covers |
|---|---|---|---|---|---|
| Debian 13 | LXC, unprivileged, nesting=1 | tiz-dt-deb13 | 2 / 1 GB / 16 GB | Extended | Server (host install), CLI, scripts (bash) |
| Docker | LXC, unprivileged, nesting=1, keyctl=1, Debian 13 + Docker | tiz-dt-docker | 2 / 2 GB / 20 GB | Extended | The Docker image with the repo's Compose file |
| Windows 11 Pro | VM, UEFI, Secure Boot, vTPM | tiz-dt-win11 | 4 / 8 GB / 64 GB | Extended | MSI, tray, window, Viewer exe, scripts (PowerShell), later WDAC and ASR |
| RHEL 10 | VM, CPU type `host` (needs x86-64-v3), Minimal, SELinux enforcing, firewalld | tiz-dt-rhel10 | 2 / 2 GB / 20 GB | Smoke | Server and CLI under SELinux and firewalld |
| Windows Server 2022 | VM, Desktop Experience, evaluation, activated online | tiz-dt-srv22 | 2 / 4 GB / 50 GB | Smoke | Silent MSI as SYSTEM with TRAY=0, service, web page |
| CachyOS | VM, UEFI without Secure Boot, CPU type `host`, VirtIO-GPU, KDE Plasma (Wayland), btrfs | tiz-dt-cachyos | 4 / 8 GB / 40 GB | Smoke | Desktop app, Viewer AppImage, the Flatpak (when it comes) |
| Arch / CachyOS | Paul's KDE laptop on Wi-Fi, outside the VLAN | | | Smoke and real use | Desktop app, Viewer AppImage, Configurator |

Notes:
- Debian container: no NTP inside; DropTrace reads the kernel's sync state, which is the host's. A unit failing with `status=226/NAMESPACE` means nesting is off.
- Docker: if the container won't start under Compose's read-only root or capability drops, note what fails before loosening anything (a finding for docs/docker.md).
- RHEL: `ausearch -m avc -ts recent` for SELinux denials.
- Windows 11 Pro: a local administrator and a standard user (for LOGS_READABLE_BY=admins). Server 2022: WebView2 came with the install, so nothing tests running without it (the tray app offering it, the Viewer opening the browser) until the v1.0 VMs; `slmgr /dlv` for the expiry, `slmgr /rearm` extends it.
- CachyOS: Plasma Login signs `droptracer` in at boot (`/etc/plasmalogin.conf`), with no lock, dimming or idle suspend; CachyOS's automatic btrfs snapshots are removed (Proxmox snapshots only). Flatpak with Flathub is installed. WebKitGTK 4.1, Ayatana AppIndicator and fuse2 are left off on purpose: the desktop installer's library check and the AppImage's FUSE note are tests. Claude drives the desktop over SSH as `droptracer` (`XDG_RUNTIME_DIR=/run/user/1000`, the session's `WAYLAND_DISPLAY`): `spectacle -b -n -f -o FILE` for screenshots, `ydotool` (the `ydotoold` service) for typing and clicks.
- Windows 11 Pro and Server 2022 sign in at boot (Server 2022 through Sysinternals Autologon), with no sleep or lock when idle; Server Manager doesn't open at sign-in. Claude screenshots them through a scheduled task that runs as the signed-in account.

## Snapshots

| Snapshot | On | Holds |
|---|---|---|
| `base` | every machine | Clean, updated OS; smoke tests of a new release start here |
| `<release>` | every machine | Taken after that release's tests pass; the next upgrade test starts here |
| `hardened` | Windows 11 Pro | WDAC (audit, then enforced with hash rules), ASR in block mode, Credential Guard / LSA protection / memory integrity |
| `claude-<what>` | the machine being tested | Claude's own, for one test run: taken before it, rolled back and deleted after it. One left over is a mistake |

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

None are set up: the connection's own dropouts give real data. A rule for one of these is a policy from that guest's address to the External zone, above the VLAN's internet policy.

## Development container

Not a test machine: where Claude works on DropTrace from (Remote Control, SSH with tmux, or VS Code Remote-SSH), so sessions and tools live in one place. Paul doesn't edit code himself.

- LXC on the same Proxmox host: unprivileged Debian 13, nesting=1, hostname `droptrace-dev`, a DHCP address with a fixed IP set in the router, 8 vCPU / 8 GB / 64 GB, starts at boot. User `paul` with passwordless sudo (`/etc/sudoers.d/90-paul`); Australian time zone and en_AU locale.
- Go 1.27.5 from the go.dev tarball, matching the releases (Debian's golang is older).
- Set up by 2026-12-09: SSH keys, base tools, Go and `gh`, Claude Code and its login, the repo cloned to `/home/paul/Projects/DropTrace` with the git identity. Tailscale isn't set up yet.
- GitHub: `gh` (and git through it) signs in with a fine-grained token that reaches only this repository: Contents, Issues, Pull requests, Workflows and Code scanning alerts read and write, Actions read. It expires 2027-03-12; GitHub emails before then. To renew, generate a new one with the same settings and run `gh auth login --with-token` in the container (#67).
- Snapshot `vlan` (2026-12-12, after the move to the VLAN), taken live: rolled back only to recover from a broken update or setup, never routinely. It holds the only copy of the logs taken off the test machines before they were cleaned (`~/droptrace-test-logs/`).
- Remote Control starts at boot: systemd service `claude-remote` runs `claude remote-control --spawn same-dir` as `paul` in a tmux session named `claude`. One session changes files at a time.
- The full test suite passes in the container; pings needed no added permissions.
- Set up 2026-12-11 for building and checking more locally: the GTK, WebKitGTK and AppIndicator development packages, Xvfb and ImageMagick, Chromium with Playwright (global npm), shellcheck, traceroute; staticcheck 2026.1 and gosec v2.26.1 built with Go 1.26.12, govulncheck v1.6.0 (CI's versions). The desktop app builds, runs on Xvfb and is screenshotted; the dashboard is driven in Chromium.
- Added 2026-12-12: Docker with the Compose plugin from Docker's repository (`paul` in the `docker` group; works without `keyctl=1`; the image builds and runs under the repo's Compose file), PowerShell 7 from Microsoft's repository with PSScriptAnalyzer, Java 21 and unzip from Debian. xdotool from Debian (2026-12-12), to click in the desktop app under Xvfb (`Xvfb :77 &`, then `DISPLAY=:77`). unattended-upgrades updates everything from Debian, Docker, GitHub CLI and Microsoft daily. Go and the CI-pinned tools stay at their versions and are updated by hand.

## Development VM

Not a test machine: a Windows 11 VM Claude reaches from the development container over SSH, to build, test and look at Windows code before it's pushed (#57). It can be broken and rolled back freely; tiz-dt-win11 and tiz-dt-srv22 stay clean for release testing.

- VM `tiz-dt-windev` on the same Proxmox host: q35, UEFI with Secure Boot, vTPM, 4 vCPU (type `host`) / 8 GB / 80 GB, VirtIO, the guest agent, a DHCP reservation. Local administrator `dtdev`, signed in automatically at boot (Sysinternals Autologon), never locked or asleep. Australian region, format and system locale (en-AU), Sydney time.
- Tools (`packaging/windows/devvm/setup-tools.ps1`): Git, Go 1.27.5, PowerShell 7.7.1, the .NET 8 SDK, WiX 5.0.2 with the Util extension; WebView2 comes with Windows 11.
- SSH (`setup-ssh.ps1`): key only, from the development container's address only, PowerShell 7 as the shell. In the container: `ssh windev` (`~/.ssh/config`, key `~/.ssh/windev_ed25519`).
- The repository is cloned read-only at `C:\dev\droptrace`, with no GitHub credentials on the VM. `packaging/windows/devvm/sync.sh` puts the container's working tree there, pushed or not; nothing is pushed from the VM.
- Programs with a window (`setup-desktop.ps1`): `C:\dev\desktop\desktop.ps1 'command'` runs PowerShell in the signed-in desktop through the scheduled task `DropTraceDesktop`; `-Screenshot PATH` saves a PNG to copy back with `scp`.
- Paul's snapshots, rolled back to only when he says so (Claude takes its own for each test run and removes them after: CLAUDE.md, Build and test): `base` (Windows installed and updated), `tools` (the tools and SSH), `desktop` (auto sign-in and the desktop task), `vlan` (after the move to the VLAN, 2026-12-12). The SSH rule in the first three still names the container's earlier address, so rolling back to one of them needs `setup-ssh.ps1` run again at the console.
- Checked 2026-12-11: `go test ./...` and `-tags web` pass, `build.ps1` builds the MSI, the window opens in the desktop and is screenshotted. Not tried yet: Playwright on WebView2 through an SSH tunnel.
- Checked 2026-12-12: the MSI installs and uninstalls there silently, with `PURGE=1` from the session and as SYSTEM (#68).
