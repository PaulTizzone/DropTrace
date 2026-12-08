# Updating and uninstalling

Every edition is released together, from one tag, with one version number. Updating keeps your settings and never touches your logs; when a newer version stores something differently, it upgrades your files itself (see [What an update changes](#what-an-update-changes)).

## Updating

| Edition | How |
|---|---|
| **Linux CLI, server, desktop app** | Run the installer again with the same option: `curl -fsSL https://raw.githubusercontent.com/PaulTizzone/droptrace/main/install.sh \| sudo sh -s -- --server` (or `--gui`, or nothing for the CLI). It downloads the latest release, checks it, replaces the program and restarts the service. |
| **Docker** | `docker compose pull && docker compose up -d`. To update automatically, run [Watchtower](https://containrrr.dev/watchtower/) or similar, or pin a minor version tag (`:1.0`) to take only bug fixes. |
| **Windows desktop app** | Run the newer MSI, or turn on **update checks** (Settings → Updates): the tray app asks GitHub for the latest release when it starts and every six hours, and when there's one, offers **Install update** in its menu. To ask straight away, choose **Check for updates now** in the tray menu or **Check now** in Settings → Updates (turning update checks on also checks straight away). That downloads the MSI and checks it against the release's signed `SHA256SUMS`; then, through UAC, the signature is checked again, the MSI is copied into a folder only administrators can change, checked again there, and run. |
| **Linux desktop app** | Re-run `install.sh --gui`. With update checks on, the tray menu shows **Update available** and links to the release. **Check for updates now** (tray menu) or **Check now** (Settings → Updates) asks straight away. |
| **Windows CLI** | Download the new `droptrace-windows-*.exe` and run its `install` again as administrator. |
| **Scripts** | Nothing to update for now: they're [on hold for a rewrite](known-limitations.md#the-scripts-and-rmm-scripts-are-on-hold-for-a-rewrite) and v0.2.0-alpha is the last release with them. Running the setup again reinstalls that version and keeps the config. |
| **[Viewer](viewer.md)** (portable) | Download the new `droptrace-viewer-windows-*.exe` or AppImage in place of the old one. A newer Viewer opens every older export. |
| **Many Windows machines** | Deploy the new MSI with your RMM's software deployment (`msiexec /i DropTrace-...-x64.msi /qn TRAY=0`). It upgrades in place and keeps the settings. (The RMM script is [suspended](known-limitations.md#the-rmm-scripts-are-suspended) for now.) |

Update checks are **off by default** (`UPDATE_CHECK`), and only the desktop apps ever check: by themselves only when it's on, or when someone chooses **Check for updates now** or **Check now** (which asks GitHub and installs nothing). The service never goes online for updates.

To check what's installed: `droptrace version` shows the version, edition and platform.

## What an update changes

Updates are meant to need nothing from you. Whatever an older version left behind is upgraded by the newer one, at install (the installer, the MSI, `desktop-install`) or, in Docker, when the container starts:

- **Config files** carry a `CONFIG_VERSION` line. An older file is rewritten in the current format, changing only what it must; the old copy is kept beside it as `<file>.v<N>.bak` (not `secrets.conf`, which may have held a password in the clear). Until then it's still read as it is. A file from a *newer* version is read but never written, so a downgrade can't lose settings: install the newer version again instead.
- **State files** beside the logs (`baseline.json`, `speedtests.json`) carry a format number and are upgraded the same way.
- **The install itself** (service account, groups, folder permissions) has a layout number in the config folder (`layout`), upgraded by the installers.
- **Logs are never rewritten**: they're the evidence. Each day's `MONITOR STARTED` line says which [log format](log-format.md#log-format-versions) it uses, and DropTrace reads every format it has written.

### From v0.3.0-alpha

No files change format. What's different after the update:

| What changes | Notes |
|---|---|
| A new event rule, `EVENT_WRONG_NETWORK` (medium), for the [wrong-network warning](configuration.md#profiles) | It works without being in your `events.conf` (the default applies); only with two or more profiles. Each profile learns the network it's on at the first minute after the update, into `networks.json` beside its logs. To turn it off: `sudo droptrace set "EVENT_WRONG_NETWORK=off \| router \| not this profile's network"`. |

### From v0.2.0-alpha

No files change format. What's different after the update:

| What changes | Notes |
|---|---|
| Linux server with the web page on: the update opens the page's ports in firewalld or ufw | Only when firewalld is running or ufw is active. To keep managing the firewall yourself, update with `--no-firewall` (or `sudo droptrace set WEB_FIREWALL=off` first). See [Firewall](server.md#firewall). |
| `install.sh` checks the release's signature, which needs `openssl` | It stops and says how to install it if it's missing (Alpine: `apk add openssl`) |
| The scripts stay at v0.2.0-alpha | They're [on hold for a rewrite](known-limitations.md#the-scripts-and-rmm-scripts-are-on-hold-for-a-rewrite); nothing to do |

### From v0.1.0-alpha (ALPHA-v0.1.0)

Done for you by the update:

| What changes | Notes |
|---|---|
| Each config file gains a `CONFIG_VERSION` line | Backups: `droptrace.conf.v0.bak` and so on, beside each file |
| The web page's password is kept only as a hash, `WEB_PASSWORD_HASH` | It's the same password; nothing to retype. In Docker, `DT_WEB_PASSWORD` keeps working (it's hashed in memory). Set a new one with `droptrace web-password`. |
| Windows: the service runs as its own account, `NT SERVICE\droptrace`, instead of LocalService | The MSI or `droptrace install` changes it, and the folders' permissions follow |
| Linux: a new `droptrace-logs` group reads the logs; people who were in the `droptrace` group are moved to it | **Log out and back in** once afterwards, or the desktop app's dashboard and `droptrace status` can't read the logs until you do |
| Logs start using log format 2 | Old days stay as they are, and are read as before |
| The scripts' `droptrace-scripts.conf` gains a `CONFIG_VERSION` line | When the setup or install is run again |

**Downgrading back to v0.1.0-alpha** isn't supported once you've updated: it ignores `WEB_PASSWORD_HASH` (so its web page wouldn't start) and warns about the `CONFIG_VERSION` lines. If you must, put back the `.v0.bak` files and set the password again.

## Uninstalling

| Edition | How |
|---|---|
| **Linux** (any program edition) | `sudo droptrace uninstall` keeps the config and logs; `--purge` deletes them too. Or `curl -fsSL .../install.sh \| sudo sh -s -- --uninstall --purge`. |
| **Linux desktop app only** | `sudo droptrace desktop-uninstall` removes the app and leaves the service. |
| **Docker** | `docker compose down`, then delete the folder (the logs are in `./data`). |
| **Windows** | **Settings → Apps → Installed apps → DropTrace → Uninstall**. The config and logs in `C:\ProgramData\DropTrace` are kept, unless you uninstall with `msiexec /x <msi> PURGE=1`. Each person's dashboard window cache (`%LOCALAPPDATA%\droptrace`) is left for them to delete ([why](known-limitations.md#uninstalling-leaves-each-persons-window-cache)). Everything else (the service, programs, shortcuts, PATH entry, event log source) is removed. |
| **Scripts** | `droptrace uninstall` (add `--purge` / `-Purge` to delete the config and logs). |
| **[Viewer](viewer.md)** (portable) | Delete the file. It keeps nothing else. |
