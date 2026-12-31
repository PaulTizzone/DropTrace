# DropTrace Viewer

The Viewer shows DropTrace logs from another computer in the same dashboard as the desktop app: **Overview**, **Details**, **Logs** and **Export**, read-only. Use it when the logs were recorded somewhere without a dashboard (the CLI, a server with its web page off, Docker) or when you want to look at them on another machine, or hand them to someone who doesn't have DropTrace installed.

Nothing is sent anywhere, and the files you open are never changed. Install it, run it portable without installing anything, or [use it in your browser](#in-your-browser).

> **More detail:** the [Viewer page in the Wiki](https://github.com/PaulTizzone/droptrace/wiki/Viewer) has the AppImage and file-dialog troubleshooting, what's in a Viewer export, how files are unpacked and where it shows.

## Get it

Download it from the [latest release](https://github.com/PaulTizzone/droptrace/releases/latest).

**Installed:**

| System | File | Install |
|---|---|---|
| Windows 10/11, Server 2016+ | `DropTrace-Viewer-<version>-x64-setup.msi` (or `-arm64-setup.msi`) | Double-click it: it installs for you alone, with no administrator needed. For everyone on the computer, from an administrator's command prompt: `msiexec /i DropTrace-Viewer-<version>-x64-setup.msi ALLUSERS=1` |
| Debian, Ubuntu | `DropTrace-Viewer-<version>-amd64.deb` (or `-arm64`) | `sudo apt install ./DropTrace-Viewer-<version>-amd64.deb` |
| Fedora, RHEL, openSUSE | `DropTrace-Viewer-<version>-amd64.rpm` (or `-arm64`) | `sudo dnf install ./DropTrace-Viewer-<version>-amd64.rpm` (openSUSE: `sudo zypper install`). The package isn't signed, so dnf says it skipped the OpenPGP check, and plain `rpm -i` refuses it on Fedora: check it against `SHA256SUMS` instead |
| Arch, CachyOS, Manjaro | `DropTrace-Viewer-<version>-amd64.pkg.tar.zst` (or `-arm64`) | `sudo pacman -U DropTrace-Viewer-<version>-amd64.pkg.tar.zst` |
| Any Linux with Flatpak | `DropTrace-Viewer-<version>-amd64.flatpak` (or `-arm64`) | `flatpak install --user DropTrace-Viewer-<version>-amd64.flatpak` (it fetches the GNOME runtime from Flathub, so add Flathub first if you haven't: [flathub.org/setup](https://flathub.org/setup)). It shows the dashboard in its own window, and it can only reach the files you open with it |

Open it from the Start menu or your desktop's app menu (**DropTrace Viewer**), or right-click a ZIP, `.tar.gz` or `.tgz` → **Open with** → **DropTrace Viewer** (it's offered there, never made the default). It doesn't update itself: install a newer release's file over it. Remove it in Settings → Apps on Windows, or with your package manager (`sudo apt remove droptrace-viewer`, `sudo dnf remove droptrace-viewer`, `sudo pacman -R droptrace-viewer`, `flatpak uninstall io.github.paultizzone.DropTrace.Viewer`). The .deb, .rpm and Arch packages hold the same program as the AppImage, so they show the dashboard in your browser, and the Open box needs kdialog or zenity: apt and dnf install them with it, and on Arch install `zenity` or `kdialog` yourself.

**Portable** (one file, nothing installed, nothing left behind):

| System | File | To open a file |
|---|---|---|
| Windows 10/11, Server 2016+ | `droptrace-viewer-windows-amd64.exe` (or `-arm64`) | Double-click it and pick the file, or drag the file onto it |
| Linux | `DropTrace-Viewer-<version>-amd64.AppImage` (or `-arm64`) | Make it executable (`chmod +x`, or Properties → Allow executing), then double-click it and pick the file, or run `./DropTrace-Viewer-*.AppImage FILE` |

Releases list each file's SHA-256 in `SHA256SUMS`, with [signed build provenance](SIGNING.md). The Viewer isn't code-signed yet, so Windows SmartScreen may warn the first time (More info → Run anyway); see [Known limitations](known-limitations.md#releases-arent-code-signed).

Every other edition has the Viewer built in too: `droptrace viewer FILE`.

If the AppImage won't start (an error about FUSE), run it with `--appimage-extract-and-run` or install `fuse3`. Picking a file needs `kdialog` or `zenity`; otherwise give the file on the command line.

### In your browser

**<https://paultizzone.github.io/DropTrace/viewer/>** is the Viewer as a web page, with nothing to download or install: choose a file, or drop it on the page. It's DropTrace itself, built for WebAssembly, so the dashboard and every export come out the same.

- **The file stays in the browser.** It's read into the page's memory, never uploaded, and it's gone when you close or reload the page. The page may only talk to its own address, for its own files, and the part that reads your file can't use the network at all.
- **Up to 31 days of logs and a 100 MB file.** Bigger ones are refused: use the Viewer for Windows or Linux, or export a shorter period.
- **It's much slower than the installed Viewer.** Opening a file takes up to a minute, 7 days one or two minutes, and 30 days around 10 minutes. It shows how far it's got, and the page stays usable. Each day is worked out once, so asking for it again is quick.
- It opens ZIP and `.tar.gz` files, not folders. It's always the latest release's version. It needs a current browser (WebAssembly), and up to about 1 GB of memory for a month of logs.

## Make a Viewer export

On the computer that recorded the logs, make a **DropTrace Viewer export**: a ZIP holding exactly what the Viewer needs.

- **Dashboard** (desktop app or web page): **Export → DropTrace Viewer export (ZIP)**, for the period picked.
- **Command line**: `droptrace export viewer` (the last 7 days), or with a period: `droptrace export viewer --days 30` or `--from 2026-11-01 --to 2026-11-30`. Add `--out FILE` to name it, `--all` for every day on record, or `--all-profiles` for one export per profile (each named after its profile, in the folder `--out` names).

What's in it:

| In the ZIP | What it is |
|---|---|
| `manifest.json` | What made it, the computer's name, the period, the time zone, and every file's size and SHA-256 |
| `config/` | The settings in use (`droptrace.conf`, `events.conf`) and your [service details](configuration.md#service-details) (`report.conf`). Never the web page's password or login, the alert channels, or where the logs were kept |
| `logs/` | The raw and events logs for each day in the period, exactly as stored (finished days stay `.gz`), with the connection's [baseline](configuration.md#baseline) and saved speed tests |
| `README.txt` | A note for whoever opens it |

From the web page with no login, the service details are left out, as they are from its other exports.

A Viewer export also moves a profile to another computer: `droptrace import` makes a profile from it, with its settings and logs ([Moving to another computer](configuration.md#moving-to-another-computer)).

## Open a file

```bash
droptrace viewer droptrace-viewer-2026-11-01-to-2026-11-30.zip
```

The Viewer opens:

| File | What you see |
|---|---|
| **A Viewer export** | Everything: the same dashboard as the app, with the export's own settings. The Viewer checks every file against the manifest's SHA-256 and says if anything was changed, added or is missing since the export was made. |
| **An evidence ZIP** (Export → Evidence pack) | Everything the logs hold. The settings aren't in an evidence ZIP, so only what the logs record (targets, ping timing, traceroutes, when a dropout counts) is shown, and the rest of the report's "How it was tested" says "not recorded"; the computer's name and your service details come from its summary. |
| **A ZIP, `.tar.gz` or folder of logs** | Whatever is in it. Logs in another log format, such as the old scripts' format 2, are refused, saying which. |

Without a file, it asks for one. **Open another file…** in the Overview's banner opens one in a new Viewer.

**Periods** (Today, 24h, 7 days...) count back from the end of the logs, not from now. Every time shown, on the page and in the exports, is in the time zone the logs were written in, named at the top of the page.

From the **Export** tab you can make every export again from what you're viewing: the PDF fault report, the evidence ZIP, the CSV tables, the summary, the logs, and another Viewer export (which keeps the original computer's name).

### Where it shows

On **Windows** the dashboard opens in its own WebView2 window (or your browser, where WebView2 is missing), and so does the **Flatpak** (a WebKitGTK window). Everywhere else on **Linux** (and with `--browser`) it opens in your browser, served on `127.0.0.1` only, on a random port, behind a one-time key, and stops a few minutes after you close the page; `--no-open` just prints the address. Files are unpacked into a private temporary folder that's deleted when the Viewer closes; [in your browser](#in-your-browser) they're unpacked in the page's memory instead ([how](https://github.com/PaulTizzone/droptrace/wiki/Viewer#where-it-shows)).

## Limits

- The Overview's path and checks show the connection as the logs end, not now. There's no Settings, speed test or Re-measure.
- An export made by a newer DropTrace may not open in an older Viewer: it says so and asks for the newer one.
