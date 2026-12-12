The Viewer shows DropTrace logs from another computer in the same dashboard as the desktop app: **Overview**, **Details**, **Logs** and **Export**, read-only. Use it when the logs were recorded somewhere without a dashboard (the CLI, a server with its web page off, Docker) or when you want to look at them on another machine, or hand them to someone who doesn't have DropTrace installed.

Nothing is installed, nothing is sent anywhere, and the files you open are never changed.

## Get it

Download it from the [latest release](https://github.com/PaulTizzone/droptrace/releases/latest). It's portable: one file, nothing to install, and nothing left behind.

| System | File | To open a file |
|---|---|---|
| Windows 10/11, Server 2016+ | `droptrace-viewer-windows-amd64.exe` (or `-arm64`) | Double-click it and pick the file, or drag the file onto it |
| Linux | `DropTrace-Viewer-<version>-amd64.AppImage` (or `-arm64`) | Make it executable (`chmod +x`, or Properties → Allow executing), then double-click it and pick the file, or run `./DropTrace-Viewer-*.AppImage FILE` |

Releases list each file's SHA-256 in `SHA256SUMS`, with [signed build provenance](https://github.com/PaulTizzone/droptrace/blob/main/docs/SIGNING.md). The Viewer isn't code-signed yet, so Windows SmartScreen may warn the first time (More info → Run anyway); see [Known limitations](https://github.com/PaulTizzone/droptrace/blob/main/docs/known-limitations.md#releases-arent-code-signed).

Every other edition has the Viewer built in too: `droptrace viewer FILE`.

If the AppImage won't start (an error about FUSE), run it with `--appimage-extract-and-run`, or install your distribution's `fuse3` (or `fuse`) package. Picking a file needs `kdialog` (KDE) or `zenity` (GNOME and most others); without either, give the file on the command line.

## Make a Viewer export

On the computer that recorded the logs, make a **DropTrace Viewer export**: a ZIP holding exactly what the Viewer needs.

- **Dashboard** (desktop app or web page): **Export → DropTrace Viewer export (ZIP)**, for the period picked.
- **Command line**: `droptrace export viewer` (the last 7 days), or with a period: `droptrace export viewer --days 30` or `--from 2026-11-01 --to 2026-11-30`. Add `--out FILE` to name it.
- **Scripts**: `droptrace collect --viewer` (Linux and macOS: a `.tar.gz`) or `droptrace collect -Viewer` (Windows: a `.zip`), with `--days N` / `-Days N` as usual. The scripts write the earlier log format (2) until they're rewritten, and the Viewer reads format 3 only, so it refuses their exports until then.

What's in it:

| In the ZIP | What it is |
|---|---|
| `manifest.json` | What made it, the computer's name, the period, the time zone, and every file's size and SHA-256 |
| `config/` | The settings in use (`droptrace.conf`, `events.conf`) and your [service details](Configuration#service-details) (`report.conf`). Never the web page's password or login, the webhook address, or where the logs were kept |
| `logs/` | The raw and events logs for each day in the period, exactly as stored (finished days stay `.gz`), with the connection's [baseline](Configuration#baseline) and saved speed tests |
| `README.txt` | A note for whoever opens it |

From the web page with no login, the service details are left out, as they are from its other exports.

A Viewer export also moves a profile to another computer: `droptrace import` makes a profile from it, with its settings and logs ([Moving to another computer](Configuration#moving-to-another-computer)).

## Open a file

```bash
droptrace viewer droptrace-viewer-2026-11-01-to-2026-11-30.zip
```

The Viewer opens:

| File | What you see |
|---|---|
| **A Viewer export** | Everything: the same dashboard as the app, with the export's own settings. The Viewer checks every file against the manifest's SHA-256 and says if anything was changed, added or is missing since the export was made. |
| **An evidence ZIP** (Export → Evidence pack) | Everything the logs hold. The settings aren't in an evidence ZIP, so only what the logs record (targets, ping timing, traceroutes, when a dropout counts) is shown, and the rest of the report's "How it was tested" says "not recorded"; the computer's name and your service details come from its summary. |
| **A ZIP, `.tar.gz` or folder of logs** | Whatever is in it. Logs in another log format, such as the [scripts](Scripts)' format 2, are refused, saying which. |

Without a file, it asks for one. **Open another file…** in the Overview's banner opens one in a new Viewer.

**Periods** (Today, 24h, 7 days...) count back from the end of the logs, not from now. Days, the PDF and the other exports use the time zone the logs were written in.

From the **Export** tab you can make every export again from what you're viewing: the PDF fault report, the evidence ZIP, the CSV tables, the summary, the logs, and another Viewer export (which keeps the original computer's name).

### Where it shows

On **Windows** the dashboard opens in its own window (Microsoft Edge WebView2, part of Windows 11 and up-to-date Windows 10). Without WebView2 (Windows Server out of the box), it uses your browser instead, like Linux.

On **Linux** (and with `--browser` anywhere) it opens in your web browser, served on `127.0.0.1` only (this computer), on a random port, behind a one-time key in the address: other computers can't reach it, and other people on this computer can't open it without that address. It stops a few minutes after you close the page, or with Ctrl+C. `--no-open` just prints the address, e.g. to open it through an SSH tunnel.

The files are unpacked into a private temporary folder (only DropTrace's own files, by name; links are never followed, and there are size limits so a broken file can't fill the disk), which is deleted when the Viewer closes, or the next time it starts if it couldn't be.

## Limits

- The Overview's path and checks show the connection as the logs end, not now. There's no Settings, speed test or Re-measure.
- The page's clock times use the time zone of the computer you're viewing on; the PDF and other exports use the logs' time zone.
- An export made by a newer DropTrace may not open in an older Viewer: it says so and asks for the newer one.


---
_The short version is in the repository: [docs/viewer.md](https://github.com/PaulTizzone/droptrace/blob/main/docs/viewer.md)._
