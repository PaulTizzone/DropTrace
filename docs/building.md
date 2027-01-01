# Building and releasing

DropTrace is one Go program (standard library only, no outside packages), and a web page in plain JavaScript. Everything is in this repository.

## One program, several editions

The editions are the same code in `cmd/droptrace`, and each builds on the one before it ([Editions](editions.md)). Three builds make them all:

| Build | Command | Makes |
|---|---|---|
| `droptrace` | `go build ./cmd/droptrace` | The **CLI** (any OS; static, no cgo), and the **server**: the same file installed as a service, which starts it with `droptrace service`. Its web page and `/metrics` are built in, off until `WEB_PORT` is set. On Windows it includes the tray and window too (plain Win32 calls, no cgo). |
| `droptrace-gui` | Linux: `CGO_ENABLED=1 go build -tags gui -ldflags "-X main.defaultCommand=tray" ./cmd/droptrace`. Windows: `-H=windowsgui -X main.defaultCommand=tray` | The **desktop app**'s tray and window, beside the server. The Linux build needs GTK 3, WebKitGTK 4.1 and Ayatana AppIndicator development packages (below). |
| [Viewer](viewer.md) | `go build -ldflags "-X main.defaultCommand=viewer" ./cmd/droptrace` | The **Viewer**: the program that only opens the Viewer, so the monitor never runs (every edition also has `droptrace viewer`). Released as `droptrace-viewer.exe` (with `-H=windowsgui`), portable and in its own MSI (`packaging/windows/droptrace-viewer.wxs`), and as an AppImage (`packaging/linux/build-appimage.sh`) and .deb, .rpm and Arch packages (`packaging/linux/build-packages.sh`). The Flatpak's is built with `CGO_ENABLED=1 -tags viewergui` instead: the Viewer in its own GTK window, with GTK 3 and WebKitGTK 4.1 but no AppIndicator (`packaging/linux/build-flatpak.sh`). |

`about.Edition()` names what's running, in `droptrace version`, the dashboard and each log's first line: `viewer` and `gui` from the build, `server` for `droptrace service`, and `cli` otherwise. So every edition reads the config, pings, works out verdicts, writes logs and makes reports with exactly the same code. Only the front end differs.

## Build prerequisites

| To build | You need |
|---|---|
| The CLI (any OS, any CPU) | [Go](https://go.dev/dl/) 1.22 or newer, and git. No C compiler: it's built without cgo. |
| `./build.sh --all` | The above, on Linux or macOS, plus `sha256sum` |
| The Linux desktop app | Go, a C compiler, `pkg-config`, and the GTK 3, WebKitGTK 4.1 and Ayatana AppIndicator development packages |
| The Windows MSI | Windows, Go, the [.NET SDK](https://dotnet.microsoft.com/download) (8 or newer) and WiX 5 |
| The Docker image | Docker with Buildx (Go isn't needed: it builds inside the image) |

Installing them:

| System | Command |
|---|---|
| Arch, CachyOS, Manjaro | `sudo pacman -S --needed go git base-devel gtk3 webkit2gtk-4.1 libayatana-appindicator` |
| Debian 13, Ubuntu 24.04+ | `sudo apt install golang-go git build-essential pkg-config libgtk-3-dev libwebkit2gtk-4.1-dev libayatana-appindicator3-dev` |
| Debian 12, Ubuntu 22.04 | As above, but their `golang-go` is too old: install Go from [go.dev/dl](https://go.dev/dl/) (or `sudo snap install go --classic`) and leave `golang-go` out |
| Fedora | `sudo dnf install golang git gcc pkgconf gtk3-devel webkit2gtk4.1-devel libayatana-appindicator-gtk3-devel` |
| Windows | `winget install GoLang.Go Git.Git Microsoft.DotNet.SDK.8`, then `dotnet tool install --global wix --version 5.0.2` and `wix extension add -g WixToolset.Util.wixext/5.0.2` |
| macOS (the CLI only) | `brew install go` |

The GTK packages are only for the desktop app; leave them out to build the CLI.

## Building

```bash
./build.sh             # the CLI for this machine         -> dist/droptrace
./build.sh gui         # the Linux desktop app            -> dist/droptrace-gui
./build.sh viewer      # the Viewer for this machine       -> dist/droptrace-viewer
packaging/linux/build-appimage.sh v1.0.0 amd64   # the Viewer AppImage (x86_64 build machine; downloads the pinned appimagetool and runtime)
packaging/linux/build-packages.sh v1.0.0 amd64   # the Viewer's .deb, .rpm and Arch packages (needs dpkg-deb, rpmbuild and Docker)
packaging/linux/build-flatpak.sh v1.0.0 amd64    # the Viewer's Flatpak bundle (on that CPU; needs flatpak and flatpak-builder, and user namespaces)
./build.sh viewer-gtk  # the Viewer in its own GTK window, as in the Flatpak -> dist/droptrace-viewer
configurator/build.sh  # the Configurator (the program built for WebAssembly) -> dist/configurator/
website/build.sh       # the website: its front page, the Configurator and the Viewer in the browser -> dist/site/ (website/test.sh checks it, in Node)
./build.sh --all       # the CLI for Linux and Windows, every CPU, plus SHA256SUMS
go test ./...           # the tests (CI also runs them with -race)
go run -tags preview ./cmd/droptrace preview   # the dashboard with simulated data, at http://127.0.0.1:8765 (testing only)
```

**Installing what you built** on Linux: `sudo ./install.sh --from-source` (the server), `--server` (the server with its web page on) or `--gui` (the desktop app too). It builds with `build.sh`, then installs exactly as the release installer does.

**The Windows MSI** is built on Windows (prerequisites above). `build.ps1` downloads the pinned WebView2 SDK from NuGet and checks its loader's Microsoft signature:

```powershell
.\packaging\windows\build.ps1 -Version v1.0.0 -Arch x64     # -> dist\ (MSI, ZIP, programs)
.\packaging\windows\build.ps1 -Version v1.0.0 -Arch arm64
.\packaging\windows\build.ps1 -Version v0.99.0 -TestRelease    # for packaging/testrelease only, never a release
```

**The Docker image:** `docker build -t droptrace .`

**The [Configurator](configurator.md)** is the program built with `GOOS=js GOARCH=wasm`: `configurator_js.go` hands the page `config/configurator.go`'s answers (`ConfCall`: loading, checking and writing config text, and the Compose file), and `platform_js.go` stands in for the few parts that need an operating system. The page (`cmd/droptrace/web/configurator/`) reuses the dashboard's `app.css` and `settings.js`, which has a Configurator mode. `configurator/build.sh` puts them, Go's `wasm_exec.js` and `droptrace.wasm` in `dist/configurator/`, and leaves the last two in `cmd/droptrace/web/configurator-saved/` for builds with `-tags configurator`, which carry them for `droptrace configurator --out` (`build.sh`'s CLI and desktop app, and the MSI's `droptrace.exe`; about 2.6 MB; not the Viewer or the Docker image). `droptrace configurator` itself works in every build: the program answers the page. In the repo, CI runs `configurator/smoke-test.js` against it in Node.

**The [Viewer in the browser](viewer.md#in-your-browser)** is the program built the same way with `-tags webviewer`: `viewer_js.go` answers the dashboard's requests in a web worker, on an in-memory file system. Its page (`cmd/droptrace/web/viewer/`) picks the file, then loads the dashboard's own page and scripts. `website/build.sh` puts it beside the Configurator and the front page in `dist/site/`, which `pages.yml` publishes to GitHub Pages from each release tag (or by hand from the Actions tab). To try it: `python3 -m http.server -d dist/site 8000`.

**`droptrace.conf`, `events.conf`, `report.conf`, `secrets.conf` and `docker-compose.yml`** are written by the program: after changing a setting's default or help text in `config.go`, run `go run ./cmd/droptrace default-config --out droptrace.conf` (and `default-config events --out events.conf`, `default-config report --out report.conf`, `default-config secrets --out secrets.conf`, `default-config compose --out docker-compose.yml`). Tests check that they match.

## Releasing

First, the changelog: in [CHANGELOG.md](../CHANGELOG.md), rename the `## Unreleased` heading to the new tag and today's date (`## v0.5.1-beta - 2026-12-13`), put a new, empty `## Unreleased` above it, and push that to `main` (Claude does this when asked). A release that fixes a security issue has a line under its heading saying so in one sentence, which installed versions show in their alert: `**Security update:** yes: What was wrong.`, or `yes (Windows): …` when it's only for some of Windows, Linux, Docker and Flatpak. A section with a `### Security` heading and no such line is refused; write `**Security update:** no` when nobody needs to be told. That section becomes the release's notes, followed by GitHub's link to every commit since the release before. The workflow refuses a tag without a section, before building anything; a test checks the file's headings on every push.

To publish a release (which the installers and the update checks download), either:

- on GitHub, go to **Actions → Release → Run workflow**, pick the branch (usually `main`), type the new tag (like `v0.5.1-beta`) and click **Run workflow**. The tag is made on that branch's newest commit when the release is published, and the workflow then starts the Docker image and the Configurator for it; or
- from a clone: `git tag v0.5.1-beta && git push origin v0.5.1-beta`.

When the builds are done, the **Publish the release** job waits for you: open the run in the **Actions** tab, click **Review deployments**, tick `release` and click **Approve and deploy**. That job signs `SHA256SUMS` with the release key, which only it can use ([SIGNING.md](SIGNING.md#signed-checksums)). By then the files are built, their provenance is signed, and the run has checked that each one's names `build-release.yml` and this commit; the publish job checks again. A run you don't approve publishes nothing, but its provenance stays in Sigstore's public log.

**Rehearsal.** To try the release build without releasing: **Actions → Release → Run workflow**, pick the branch, tick **Rehearsal** and leave the tag empty. It builds every file and the Docker image, signs and checks their provenance, then stops: no approval, tag, release, published image or website change. Do one after changing the release workflows or the packaging. The files are on the run's page for a while (`release-files`), marked v0.0.0-rehearsal.

Don't publish a release on the website (**Draft a new release**): the workflow makes the release itself, as a draft with every file attached, and publishes it only once they're all there. That's what lets releases be **immutable** (Settings → General → Releases): once published, nobody can change or swap a release's files or move its tag. A failed run leaves only a draft (and, for a pushed tag, the tag): re-run it, or delete the draft and start again. A tag that already has a published release is refused.

The scripts and RMM scripts [aren't available yet](known-limitations.md#the-scripts-and-rmm-scripts-arent-available-yet), so releases don't include them.

Releases are never marked pre-release, because the installers and update checks use GitHub's "latest". A test release says so in its name instead (`v0.5.0-beta`, `v1.0.0-beta.1`).

GitHub Actions then tests everything and builds, in parallel:

| Job | Makes |
|---|---|
| CLI | `droptrace-linux-*` (amd64, arm64, armv7, armv6, 386, riscv64) and the Viewer's `DropTrace-Viewer-vX.Y.Z-amd64.AppImage`, `.deb`, `.rpm`, `.pkg.tar.zst` and `.flatpak` / `-arm64` |
| Linux desktop app | `droptrace-gui-linux-amd64` and `-arm64` (built on Ubuntu 22.04, so they run on newer distros) |
| Windows | `DropTrace-vX.Y.Z-x64.msi` / `-arm64.msi`, portable ZIPs, `droptrace-windows-*.exe`, the Viewer's `DropTrace-Viewer-vX.Y.Z-x64-setup.msi` / `-arm64-setup.msi` and `droptrace-viewer-windows-amd64.exe` / `-arm64.exe`, `install.ps1` |
| Docker (`docker.yml`, with `build-image.yml`) | `ghcr.io/paultizzone/droptrace` for amd64, arm64 and armv7, with an SBOM and signed build provenance |
| Website (`pages.yml`) | The [Configurator](configurator.md) and the [Viewer in the browser](viewer.md#in-your-browser) on GitHub Pages, for this version |

and attaches them all to one release with `install.sh`, the example config files, `release.json` (made from the changelog by `cmd/droptrace/releasetool`: which releases fixed a security issue, and the formats this one uses), `SHA256SUMS` and its signature `SHA256SUMS.sig`, an SBOM (`droptrace-vX.Y.Z.spdx.json`) and the signed build provenance for every file (`droptrace-vX.Y.Z.sigstore.json`; also stored as GitHub artifact attestations, so [anyone can check a download](SIGNING.md#build-provenance)). The files are built and their provenance signed in `build-release.yml`, which `release.yml` calls: its build jobs can only read the repository, and only its last job can sign. Watch it in the **Actions** tab. Every push and pull request is also tested: Go tests on Linux and Windows, every edition builds (including the GTK app and an MSI), the scripts parse in bash and Windows PowerShell 5.1, `install.ps1`'s signature check passes its tests under Windows PowerShell 5.1 and PowerShell 7, and the scripts still write the same config as the program. CI also runs `govulncheck` (it fails on a known vulnerability), PSScriptAnalyzer under Windows PowerShell 5.1 (it fails on any error or warning; the rules left out, and why, are in `PSScriptAnalyzerSettings.psd1`), `staticcheck` over every build (CLI, GTK desktop, preview, Windows) with the results merged, so code one build uses isn't reported unused (it fails the build), and `gosec` over the same builds (it fails the build; single by-design findings carry a `#nosec <rule> -- why` comment, and the rules left out whole are listed with their reasons in `ci.yml`). Every change also runs the fuzz tests' seeds (`fuzz_test.go`).

`scheduled.yml` runs on its own as well: daily, `govulncheck` on main and on the latest release's own programs (so a newly published Go vulnerability is found within a day); weekly, each fuzz test for five minutes. A failed scheduled run is emailed to whoever last changed its schedule. `scorecard.yml` runs the [OpenSSF Scorecard](https://scorecard.dev/viewer/?uri=github.com/PaulTizzone/DropTrace) weekly and on every push to main: its results are in the **Security** tab (code scanning) and published to OpenSSF, which serves the README's badge.

Releases are built with a pinned Go version (`1.27.5`, in `build-release.yml`, the `Dockerfile` (also pinned by digest), the govulncheck jobs in `ci.yml` and `scheduled.yml`, and `install.sh`, which warns when `--from-source` finds an older Go), so the same tag always builds the same way. Bump them all together (with the `Dockerfile`'s new digest), and the analysis tools' versions in `ci.yml` now and then: Dependabot updates the Actions but not these. staticcheck and gosec run on the previous Go (1.26.12), since they lag behind new Go releases.

Every action the workflows use is pinned to a commit SHA (with its version in a comment); `.github/dependabot.yml` opens a pull request each month when one has a newer release.

Version numbers come from the tag only: `droptrace version` shows it.

## Repository layout

| Path | What it is |
|---|---|
| `README.md`, `docs/`, `SECURITY.md` | The documentation, and how to report a security problem |
| `CHANGELOG.md` | What changed in each release: each release's notes |
| `dev-docs/` | The design and where development is up to (for contributors) |
| `CLAUDE.md` | Instructions for Claude, which writes the code |
| `droptrace.conf`, `events.conf`, `report.conf`, `secrets.conf` | The default config files, with every setting explained (written by the program) |
| `install.sh` | The Linux installer for every edition (downloads a release, or `--from-source`) |
| `build.sh` | Builds the programs |
| `Dockerfile`, `docker-compose.yml` | The Docker image (the server packaged), and a ready-to-use Compose file (written by the program) |
| `configurator/` | The [Configurator](configurator.md)'s build script and its Node smoke test (its page is in `cmd/droptrace/web/configurator/`) |
| `website/` | The website's front page, its build script, and its test in Node (the [Viewer](viewer.md#in-your-browser)'s page is in `cmd/droptrace/web/viewer/`) |
| `cmd/droptrace/` | The program (all editions) |
| `cmd/droptrace/web/` | The dashboard page and its Go package, shared by the web page, both desktop apps and the Viewer |
| `cmd/droptrace/desktop/` | The Linux desktop files (menu entry and icon named after the app ID `io.github.paultizzone.DropTrace`, autostart, polkit policy), embedded in the program |
| `packaging/windows/` | The MSIs (WiX: `droptrace.wxs`, and the Viewer's `droptrace-viewer.wxs`), their build script (which also builds the Viewer's `.exe`), `install.ps1`, and `devvm/`: setup scripts for the Windows development VM (not for installed systems) |
| `packaging/linux/` | The Viewer's Linux packaging: `build-appimage.sh` (AppImage), `build-packages.sh` (.deb, .rpm, Arch), `build-flatpak.sh` (the Flatpak and its manifest), and `viewer/`: its menu entry and AppStream metadata |
| `packaging/testrelease/` | A stand-in for GitHub's releases, for testing update checks and whole updates without publishing one. Its builds (`-tags testrelease`) trust a key and certificate made for the test; no release is built with the tag |
| `.github/workflows/` | CI, the release, the Docker image, the Configurator's GitHub Pages site, and the scheduled checks; `.github/release-notes.sh` takes a release's notes from `CHANGELOG.md` |

Inside `cmd/droptrace/`, one Go package per folder. Each one uses only the packages above it in this table:

| Package | What it does |
|---|---|
| `about/` | The program's name, version and edition (which edition is running) |
| `human/` | Numbers, durations and sizes for people, and small shared helpers |
| `platform/` | The operating system's side, without the settings: the system log, secret files and permissions, user mode (the Flatpak), the service's state, terminals, Windows calls |
| `netprobe/` | Ping and traceroute: raw sockets on Linux (unprivileged ping sockets and their error queue as a fallback, traceroutes too), the IP Helper API on Windows; the router |
| `config/` | The settings: defaults, the four files, `DT_` variables, the event rule parser, the careful config writer, profiles and their folders, format versions, and the [Configurator](configurator.md)'s side |
| `logstore/` | The daily log files: writing, reading, compressing; the raw log's lines, made and read back in one place ([format](log-format.md)) |
| `trigger/` | The dropout rule the engine and the analyser share: which ping rounds count (not while asleep, not while waiting for the network after a pause) and when rounds in a row with no answer make a dropout |
| `system/` | The installed service's side that needs the settings: the service account and folder permissions, profiles' admin actions, the web page's certificate and firewall ports (`WEB_FIREWALL`), the install layout |
| `update/` | Checking for, downloading and verifying releases, and deciding what automatic updates install and when |
| `analyser/` | What was measured, from the raw log alone: the analyser (dropouts and verdicts, outages, changes, the per-minute figures) the live follower that runs it in the monitor (and the status's picture of the connection), the batch analysis (a day at a time, cached) that reports and the Viewer read, the rules engine and incidents, the baseline's limits, reports, the PDF, CSV, text and ZIP exports, the alert channels (webhooks and email), and the [Viewer](viewer.md)'s reading of other computers' logs |
| `engine/` | The measuring, written to the raw log: pings, traceroutes, the dropout trigger, DNS / TCP / TLS / public IP checks, the path MTU test, adapters and Wi-Fi, speed tests, the baseline's measuring; the live status file, log cleanup |
| `web/` | The dashboard: the page (HTML, CSS, JavaScript) and its API, shared by the web page, both desktop apps and the Viewer; the web page's server, login, HTTPS and Prometheus metrics |
| `backend/` | A running monitor: the engine, alerts and the web page together |
| `window/` | The desktop app and the Viewer's window: tray, dashboard window and icons (Win32 and WebView2 on Windows; on Linux GTK and WebKitGTK in `gtk_linux.go` and `gtk_linux.c` with `-tags gui` or `viewergui`, and the desktop app's AppIndicator tray in `gui_linux.go` and `tray_linux.c` with `-tags gui` only) |
| `.` (`main`) | The commands, the services and installs (systemd, OpenRC, runit, SysV; the Windows service and MSI's helpers), and the Configurator's WebAssembly entry (`configurator_js.go`) |

Each system's code is in files named for it (`*_linux.go`, `*_windows.go`, `*_other.go` for macOS and the rest, where the platform parts say they're not available). `release-key.pem` and `testdata/` stay in `cmd/droptrace/`, where the docs and the release workflow find them.
