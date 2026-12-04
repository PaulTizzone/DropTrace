# Updating and uninstalling

Every edition is released together, from one tag, with one version number. Updating never touches your config or logs.

## Updating

| Edition | How |
|---|---|
| **Linux CLI, server, desktop app** | Run the installer again with the same option: `curl -fsSL https://raw.githubusercontent.com/PaulTizzone/droptrace/main/install.sh \| sudo sh -s -- --server` (or `--gui`, or nothing for the CLI). It downloads the latest release, checks it, replaces the program and restarts the service. |
| **Docker** | `docker compose pull && docker compose up -d`. To update automatically, run [Watchtower](https://containrrr.dev/watchtower/) or similar, or pin a minor version tag (`:1.0`) to take only bug fixes. |
| **Windows desktop app** | Run the newer MSI, or the RMM script's `Upgrade` action, or turn on **update checks** (Settings → Updates): once a day the tray app asks GitHub for the latest release and, when there's one, offers **Install update** in its menu. That downloads the MSI and checks it against `SHA256SUMS`; then, through UAC, the MSI is copied into a folder only administrators can change, checked again there, and run. |
| **Linux desktop app** | Re-run `install.sh --gui`. With update checks on, the tray menu shows **Update available** and links to the release. |
| **Windows CLI** | Download the new `droptrace-windows-*.exe` and run its `install` again as administrator. |
| **Scripts** | Run the setup or the RMM install script again: it updates in place and keeps the config. |
| **Many Windows machines** | Paste the new release's `DropTrace-RMM.ps1` into your RMM and run its `Upgrade` action. Each copy installs only its own release (it's pinned to its MSIs' SHA-256). |

Update checks are **off by default** (`UPDATE_CHECK`), and only the desktop apps ever check. The service never goes online for updates.

To check what's installed: `droptrace version` shows the version, edition and platform.

## Uninstalling

| Edition | How |
|---|---|
| **Linux** (any program edition) | `sudo droptrace uninstall` keeps the config and logs; `--purge` deletes them too. Or `curl -fsSL .../install.sh \| sudo sh -s -- --uninstall --purge`. |
| **Linux desktop app only** | `sudo droptrace desktop-uninstall` removes the app and leaves the service. |
| **Docker** | `docker compose down`, then delete the folder (the logs are in `./data`). |
| **Windows** | **Settings → Apps → Installed apps → DropTrace → Uninstall**. The config and logs in `C:\ProgramData\DropTrace` are kept, unless you uninstall with `msiexec /x <msi> PURGE=1` or the RMM script's `Uninstall -Purge`. Everything else (the service, programs, shortcuts, PATH entry, event log source) is removed. |
| **Scripts** | `droptrace uninstall` (add `--purge` / `-Purge` to delete the config and logs), or the RMM `uninstall` script. |
