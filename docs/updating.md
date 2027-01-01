# Updating and uninstalling

Every edition is released together, from one tag, with one version number. Updating keeps your settings and never touches your logs. Before v1.0, a new version may store things differently and doesn't convert older files (see [What an update changes](#what-an-update-changes)).

> **More detail:** the [Updating and uninstalling page in the Wiki](https://github.com/PaulTizzone/droptrace/wiki/Updating-and-Uninstalling) has the full update steps for each edition, the system log lines an update writes and the uninstall details.

## Updating

**From a test release before v0.4.0-beta** (they were withdrawn), install fresh. Almost every format changed in v0.4.0-beta, and updating an earlier install isn't supported. First copy the log folder somewhere safe if you want to keep the old logs (log format 2, which no release reads), then [uninstall with purge](#uninstalling) and install the latest the usual way.

| Edition | How |
|---|---|
| **Linux CLI, server, desktop app** | `sudo droptrace update`: downloads the latest release, checks it against the signed `SHA256SUMS`, replaces the program and restarts the service. `--check` only reports; `--yes` doesn't ask; `--reinstall` repairs. Or run the installer again with the same option. |
| **Docker** | `docker compose pull && docker compose up -d`. To do that by itself, [put it on a timer on the host](automatic-updates.md#docker). Pin a minor version tag (`:1.0`) to take only bug fixes. |
| **TrueNAS SCALE** | Select the app, then **⋮ → Update** on its **Application Info** card ([more](truenas.md#changing-updating-and-removing-it)). |
| **Windows desktop app** | `droptrace update` as administrator (same options as Linux), or run the newer MSI, or turn on **update checks** (Settings → Updates): the tray menu then offers **Install update**, which checks the MSI against the signed `SHA256SUMS` and runs it through UAC. |
| **Linux desktop app** | `sudo droptrace update`, or the tray menu's **Update available** / **Install update** (administrator's password), which then reopens DropTrace on the new version. After `sudo droptrace update` or `install.sh`, quit it from the tray menu and open it again: until then its window is still the old version. |
| **Windows CLI** | `droptrace update` as administrator, as above: it checks and installs the new `droptrace-windows-*.exe` (with the tray app, the portable ZIP's files). Or download the new `.exe` and run its `install` again as administrator. |
| **[Viewer](viewer.md)** (portable) | Download the new `droptrace-viewer-windows-*.exe` or AppImage in place of the old one. A newer Viewer opens every older export. |
| **[Viewer](viewer.md)** (installed) | Install the new release's MSI or package over it (Windows: the same way, just for you or `ALLUSERS=1`; `sudo apt install ./…deb`, `sudo dnf install ./…rpm`, `sudo pacman -U …pkg.tar.zst`, `flatpak install --user ….flatpak`). It never checks for updates itself. |
| **Many Windows machines** | Run `droptrace update --yes` from your RMM, or deploy the new MSI with its software deployment (`msiexec /i DropTrace-...-x64.msi /qn TRAY=0`), or turn on [automatic updates](automatic-updates.md#many-computers). Each upgrades in place and keeps the settings. |

`droptrace update` doesn't update Docker or the Flatpak: it says how to. `droptrace version` shows what's installed.

### Automatic updates

Off unless you turn them on (`UPDATE_AUTO`, or Settings → Updates). DropTrace then installs security updates, or every release, by itself at a time you choose, where it was installed with `install.sh` on systemd or with the Windows MSI. For those, and for putting any other kind of install on a timer: **[Automatic updates](automatic-updates.md)**.

### Update checks

`UPDATE_CHECK` is **off** unless you turn it on; setting up a new install asks (Enter is yes), and a silent one leaves it off (in Docker, `DT_UPDATE_CHECK=on`). When it's on, the service asks GitHub for the latest release every six hours, whether or not its web page is on, and so does the desktop app. Checking installs nothing: that's [automatic updates](automatic-updates.md), a setting of its own.

- **A release that fixes a security issue** raises one alert, `EVENT_SECURITY_UPDATE` (critical): a desktop notification, your [alert channels](dashboard.md#alerts), and a red banner on the dashboard saying what it fixes. It alerts only when the fix is newer than the version you run and is for your platform, and counts the releases you skipped. It's never an incident, and isn't in the fault report.
- **Any other newer release** shows on the [banner](dashboard.md) and in the desktop app's tray menu.
- What a release fixes comes from its `release.json`, which is covered by its signed `SHA256SUMS`. If that can't be downloaded or fails the check, DropTrace says it couldn't tell, never that there's no security fix.

Otherwise DropTrace asks GitHub only when someone asks (**Check for updates now**, or `droptrace update`). Each check and update is noted in the system log ([how](https://github.com/PaulTizzone/droptrace/wiki/Updating-and-Uninstalling#updating)).

### An earlier version

`droptrace update` only moves to the latest release. To install a particular one, give the install script its version: `install.sh --version 0.4.0` on Linux, `install.ps1 -Version 0.4.0` on Windows. Only the X.Y.Z counts, so `0.4.0` finds v0.4.0-beta (give the whole tag if two releases share an X.Y.Z). On Linux an older version is installed over a newer one, with a warning. On Windows it's refused before anything is downloaded, because the MSI won't install over a newer version: uninstall first (the settings and logs are kept), then install. Before v1.0 an older version may refuse files a newer one wrote, and says which ([What an update changes](#what-an-update-changes)).

## What an update changes

Before v1.0, the formats of DropTrace's files can change from one version to the next, and an update doesn't convert them. Each file says which format it's in, so a version that meets a format it doesn't read refuses it and says so, rather than misreading it. The [changelog](../CHANGELOG.md) (each release's notes) says when a format changes.

- **Config files** carry a `CONFIG_VERSION` line. A file in another format isn't read or written: the error names the file and what to do (use the version that wrote it, or start again from `droptrace default-config`).
- **State files** beside the logs carry a format number. A `speedtests.json` in another format isn't read or written over; a `diagnostics.json` from any earlier version is read, and its entries stay in their old layout until you [upgrade them](dashboard.md#diagnostics), but one from a newer version isn't read or written over; a `.settings.json` or `.changes.json` in another format isn't compared with (the system log says so) and is replaced; a `baseline.json` in another format isn't used, and the monitor measures the connection again.
- **The install itself** (service account, groups, folder permissions) has a layout number in the config folder (`layout`). The installers refuse an install laid out by another version. Beside it, `installed-by` says what installed DropTrace, which decides whether it may [update itself](automatic-updates.md).
- **Logs are never rewritten**: they're the evidence. Each log file says which [log format](log-format.md#log-format-versions) it uses, and this version reads only its own: days in an older format stay on disk but aren't shown or reported. The dashboard, reports and `status` say which stretch they left out, from when to when, and its format.

From v1.0, updates will upgrade older files themselves, and every version will read the formats before it.

## Uninstalling

| Edition | How |
|---|---|
| **Linux** (any program edition) | `sudo droptrace uninstall` keeps the config and logs; `--purge` deletes them too (all of `/var/log/droptrace`, deleted profiles' logs included; from a custom `LOG_DIR`, only DropTrace's files). Or `curl -fsSL .../install.sh \| sudo sh -s -- --uninstall --purge`. |
| **Linux desktop app only** | `sudo droptrace desktop-uninstall` removes the app and leaves the service. |
| **Docker** | `docker compose down`, then delete the folder (the logs are in `./data`). |
| **TrueNAS SCALE** | **Stop** the app, then **Delete**. The logs stay in their dataset until you delete it. |
| **Windows** | **Settings → Apps → Installed apps → DropTrace → Uninstall**. The config and logs in `C:\ProgramData\DropTrace` are kept, unless you uninstall with `msiexec /x <msi> PURGE=1`. Each person's dashboard window cache (`%LOCALAPPDATA%\droptrace`) and Welcome Wizard marker are left for them to delete ([why](known-limitations.md#uninstalling-leaves-whats-in-each-persons-own-folders)). Everything else (the service, programs, shortcuts, PATH entry, event log source) is removed. |
| **[Viewer](viewer.md)** (portable) | Delete the file. It keeps nothing else. |
| **[Viewer](viewer.md)** (installed) | Windows: **Settings → Apps → Installed apps → DropTrace Viewer → Uninstall**. Linux: `sudo apt remove droptrace-viewer`, `sudo dnf remove droptrace-viewer`, `sudo pacman -R droptrace-viewer`, or `flatpak uninstall --delete-data io.github.paultizzone.DropTrace.Viewer`. It keeps no settings or logs. |
