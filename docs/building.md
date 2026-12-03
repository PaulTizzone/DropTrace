# Building and releasing

DropTrace is one Go program (standard library only, no outside packages), a web page in plain JavaScript, and the scripts. Everything is in this repository.

## One program, several editions

The editions are the same code in `cmd/droptrace`, built with different options:

| Edition | Build | Notes |
|---|---|---|
| CLI | `go build ./cmd/droptrace` | Any OS. Static, no cgo. |
| Server | `go build -tags web ./cmd/droptrace` | Adds the web page and `/metrics`. Static, no cgo. |
| Linux desktop app | `CGO_ENABLED=1 go build -tags gui -ldflags "-X main.defaultCommand=tray" ./cmd/droptrace` | Needs GTK 3, WebKitGTK 4.1 and Ayatana AppIndicator development packages (below). |
| Windows | `GOOS=windows go build ./cmd/droptrace` | Every Windows build includes the tray and window (plain Win32 calls, no cgo). Built with `-H=windowsgui -X main.defaultCommand=tray` it's `droptrace-gui.exe`, the tray app. |

So every edition reads the config, pings, works out verdicts, writes logs and makes reports with exactly the same code. Only the front end differs.

## Building

With [Go](https://go.dev/dl/) 1.22 or newer:

```bash
./build.sh             # the CLI for this machine        -> dist/droptrace-cli
./build.sh server      # the server for this machine     -> dist/droptrace-server
./build.sh gui         # the Linux desktop app            -> dist/droptrace-gui
./build.sh --all       # every CLI and server build for Linux and Windows, every CPU, plus SHA256SUMS
go test ./... && go test -tags web ./...
go run -tags preview ./cmd/droptrace preview   # the dashboard with simulated data, at http://127.0.0.1:8765 (testing only)
```

**The Linux desktop app** needs the development packages:

| Distro | Command |
|---|---|
| Debian, Ubuntu | `sudo apt install build-essential pkg-config libgtk-3-dev libwebkit2gtk-4.1-dev libayatana-appindicator3-dev` |
| Fedora | `sudo dnf install gcc pkgconf gtk3-devel webkit2gtk4.1-devel libayatana-appindicator-gtk3-devel` |
| Arch | `sudo pacman -S base-devel gtk3 webkit2gtk-4.1 libayatana-appindicator` |

Then install what you built: `sudo ./install.sh --from-source --gui` (or `--server`).

**The Windows MSI** is built on Windows, with Go, the [.NET SDK](https://dotnet.microsoft.com/download) and [WiX](https://wixtoolset.org/) (`dotnet tool install --global wix --version 5.0.2` and `wix extension add -g WixToolset.Util.wixext/5.0.2`):

```powershell
.\packaging\windows\build.ps1 -Version v1.0.0 -Arch x64     # -> dist\ (MSI, ZIP, programs)
.\packaging\windows\build.ps1 -Version v1.0.0 -Arch arm64
```

**The Docker image:** `docker build -t droptrace .`

**The scripts:** the engines are edited directly in `scripts/engine/`. After changing an engine, `droptrace.conf`, or the RMM templates, run `scripts/tools/build-scripts.sh`: it copies `droptrace.conf` into both engines (so the scripts write the same file as the programs) and rebuilds the self-contained RMM install scripts. CI fails if they're out of date.

**`droptrace.conf`** is written by the program: after changing a setting's default or help text in `config.go`, run `go run ./cmd/droptrace default-config --out droptrace.conf`, then `scripts/tools/build-scripts.sh`. Tests check that all three match.

## Releasing

To publish a release (which the installers, the RMM scripts and the update checks download), either:

- on GitHub, go to **Releases → Draft a new release**, type a new tag like `v1.0.0` in **Choose a tag**, pick **Create new tag on publish**, and click **Publish release**; or
- from a clone: `git tag v1.0.0 && git push origin v1.0.0`

GitHub Actions then tests everything and builds, in parallel:

| Job | Makes |
|---|---|
| CLI and server | `droptrace-cli-linux-*`, `droptrace-server-linux-*` (amd64, arm64, armv7, armv6, 386, riscv64), and `droptrace-scripts-vX.Y.Z.zip` (stamped with the version) |
| Linux desktop app | `droptrace-gui-linux-amd64` and `-arm64` (built on Ubuntu 22.04, so they run on newer distros) |
| Windows | `DropTrace-vX.Y.Z-x64.msi` / `-arm64.msi`, portable ZIPs, `droptrace-cli-windows-*.exe`, `install.ps1`, `DropTrace-RMM.ps1` |
| Docker (`docker.yml`) | `ghcr.io/paultizzone/droptrace` for amd64, arm64 and armv7 |

and attaches them all to one release with `install.sh`, `droptrace.conf` and `SHA256SUMS`. Watch it in the **Actions** tab. Every push and pull request is also tested: Go tests on Linux and Windows, every edition builds (including the GTK app and an MSI), the scripts parse in bash and Windows PowerShell 5.1, and the scripts still write the same config as the program.

Version numbers come from the tag only: `droptrace version` and the scripts show it.

## Repository layout

| Path | What it is |
|---|---|
| `README.md`, `docs/` | The documentation |
| `droptrace.conf` | The default config, with every setting explained (written by the program) |
| `install.sh` | The Linux installer for every edition (downloads a release, or `--from-source`) |
| `build.sh` | Builds the programs |
| `Dockerfile`, `docker-compose.yml` | The server edition's Docker image, and a ready-to-use Compose file |
| `cmd/droptrace/` | The program (all editions) |
| `cmd/droptrace/web/` | The dashboard page, shared by the server and both desktop apps |
| `cmd/droptrace/desktop/` | The Linux desktop files (menu entry, autostart, polkit policy, icon), embedded in the program |
| `scripts/` | The scripts edition: `engine/` (bash and PowerShell), installers, `rmm/` scripts, `tools/build-scripts.sh` |
| `packaging/windows/` | The MSI (WiX), its build script, `install.ps1`, and the RMM script for the desktop app |
| `.github/workflows/` | CI, the release, and the Docker image |

Inside `cmd/droptrace/`:

| Files | What they do |
|---|---|
| `main.go` | Commands |
| `config.go`, `settings.go` | The shared config: defaults, the file, `DT_` variables, the careful config writer, and the Settings page's checks |
| `monitor.go`, `probe.go`, `checks.go` | The monitor: pings, traceroutes, dropouts, verdicts, degraded minutes, DNS / TCP / public IP checks |
| `icmp_other.go`, `icmp_windows.go` | Ping and traceroute: raw sockets on Linux, the IP Helper API on Windows |
| `store.go`, `report.go`, `status.go`, `cleanup.go` | The daily files, the numbers for a period, the live status file, log cleanup |
| `pdf.go`, `exports.go`, `notify.go` | The PDF report, the text summary and ZIP, webhook alerts |
| `app.go`, `traystate.go`, `icon.go` | The dashboard's API (used by every front end), the tray icon's state, the icons |
| `web_server.go`, `web_none.go` | The server edition's HTTP page and Prometheus metrics (`-tags web`) |
| `platform_linux.go`, `linux_desktop.go`, `gui_linux.go`, `gui_linux.c` | Linux: services (systemd, OpenRC, runit, SysV), the desktop app's logic, and its GTK side (`-tags gui`) |
| `*_windows.go` | Windows: the service, install, permissions, event log, adapters and Wi-Fi, the tray app and WebView2 window |
| `platform_other.go`, `gui_none.go` | Everything else (macOS for now): the shared code runs, the platform parts say they're not available |
