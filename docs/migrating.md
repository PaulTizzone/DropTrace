# Moving from network-trace

DropTrace replaces three earlier repositories:

| Was | Is now |
|---|---|
| `network-trace` (bash / PowerShell scripts) | The [scripts edition](scripts.md) |
| `network-trace-linuxserver` (server, web page, Docker) | The [server edition](server.md) and [Docker image](docker.md) |
| `network-trace-windows` (service, tray app, MSI) | The [Windows desktop app](windows.md) |

The settings, log format and data files are the same, so your history carries over. What changed is the **names**:

| | Before | Now |
|---|---|---|
| Command and service | `network-trace`, `network-trace-linuxserver`, `network-trace-windows` | `droptrace` everywhere (`droptrace-gui` for the desktop app) |
| Config | `/etc/network-trace.conf`, `/etc/network-trace-linuxserver.conf`, `C:\ProgramData\network-trace-windows\network-trace-windows.conf` | `/etc/droptrace/droptrace.conf`, `C:\ProgramData\DropTrace\droptrace.conf` |
| Logs | `network-trace-YYYY-MM-DD.log` in `/var/log/network-trace...` or `C:\ProgramData\network-trace-windows\logs` | `droptrace-YYYY-MM-DD.log` in `/var/log/droptrace` or `C:\ProgramData\DropTrace\logs` |
| Environment variables | `NT_TARGETS`, `NT_CONFIG`... | `DT_TARGETS`, `DT_CONFIG`... |
| Docker image | `ghcr.io/paultizzone/network-trace-linuxserver` | `ghcr.io/paultizzone/droptrace` |
| Scripts' config | `/etc/network-trace.conf` and so on | `droptrace-scripts.conf`, its own small file (`TARGETS`, one address, labelled as in `droptrace.conf`) |
| `LOG_DIR` default | A fixed path per program | Empty, meaning the standard place for each system |

## From network-trace-linuxserver

```bash
sudo network-trace-linuxserver uninstall            # keeps the config and logs
sudo mkdir -p /var/log/droptrace
cd /var/log/network-trace-linuxserver
for f in network-trace-*; do sudo mv "$f" "/var/log/droptrace/droptrace-${f#network-trace-}"; done
sudo mv .state.json /var/log/droptrace/ 2>/dev/null
sudo mkdir -p /etc/droptrace && sudo cp /etc/network-trace-linuxserver.conf /etc/droptrace/droptrace.conf
sudo sed -i 's#^LOG_DIR=.*#LOG_DIR=""#' /etc/droptrace/droptrace.conf   # use the standard place
curl -fsSL https://raw.githubusercontent.com/PaulTizzone/droptrace/main/install.sh | sudo sh -s -- --server
```

Check the history is there in the web page, then delete `/var/log/network-trace-linuxserver` and `/etc/network-trace-linuxserver.conf`.

**Docker:** in `docker-compose.yml`, change the image to `ghcr.io/paultizzone/droptrace:latest`, rename every `NT_` variable to `DT_`, and (if you mount a config) mount it at `/config/droptrace.conf`. The data folder's files need the same rename:

```bash
cd data && for f in network-trace-*; do mv "$f" "droptrace-${f#network-trace-}"; done
docker compose up -d
```

## From network-trace-windows

The MSI is a new product, so uninstall the old one first: **Settings → Apps → Network Trace → Uninstall** (this keeps the config and logs). Then, in an administrator PowerShell:

```powershell
$old = 'C:\ProgramData\network-trace-windows'; $new = 'C:\ProgramData\DropTrace'
New-Item -ItemType Directory -Force "$new\logs" | Out-Null
Copy-Item "$old\network-trace-windows.conf" "$new\droptrace.conf"
Get-ChildItem "$old\logs" -Filter 'network-trace-*' | ForEach-Object { Move-Item $_.FullName ("$new\logs\droptrace-" + $_.Name.Substring(14)) }
Move-Item "$old\logs\.state.json" "$new\logs\" -ErrorAction SilentlyContinue
(Get-Content "$new\droptrace.conf") -replace '^LOG_DIR=.*', 'LOG_DIR=""' | Set-Content "$new\droptrace.conf"
```

Then install the DropTrace MSI. It keeps the config it finds. RMM: replace `NetworkTrace-RMM.ps1` with `DropTrace-RMM.ps1` (same actions).

## From network-trace (the scripts)

Uninstall the old scripts (`network-trace uninstall`, which keeps the config and logs), then install DropTrace: the [scripts](scripts.md) if you want to stay with scripts, or any program edition. Move the logs as above (`network-trace-*` → `droptrace-*`, from `/var/log/network-trace`, `/Library/Logs/network-trace` or `C:\ProgramData\network-trace\logs`). The scripts' `droptrace-scripts.conf` uses the programs' setting names (`TARGETS`, `TRACE_EVERY`, `KEEP_DAYS` ...), so copy your values across (the old `TARGET` is now `TARGETS`); `DROP_AFTER` is gone (a dropout in the scripts is 3 missed pings in a row).

RMM: replace the `rmm/` scripts with DropTrace's (`Install-NetworkTrace.ps1` is now `Install-DropTrace.ps1`, and so on). Script variables named `Target` still work.
