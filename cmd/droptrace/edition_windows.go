package main

// On Windows the desktop app (tray icon, dashboard window, Settings page) is
// plain Go calling Windows directly, so it's part of every build: the MSI
// ships droptrace.exe (CLI and service) and droptrace-gui.exe (the same
// program built as a windowed app that opens the tray). The CLI release is
// droptrace.exe on its own.

const hasGUI = true

const platformUsage = `  install [KEY=value ...] [--server | --http] [--no-dynamic-setup] [--no-firewall] [--no-tray]
                      Install as a Windows service that starts at boot, without
                      the MSI (run as administrator). Settings given here are
                      saved to a new config, e.g. install "TARGETS=1.1.1.1 Cloudflare".
                      --server turns on the web page (HTTPS on 443, with a
                      firewall rule; --http for plain HTTP on 80 instead);
                      --no-dynamic-setup skips measuring the connection;
                      --no-firewall adds no firewall rule (WEB_FIREWALL=off).
                      The MSI installer is the recommended way to install.
  uninstall [--purge] Remove what install did. --purge also deletes the config
                      and logs. (Installed with the MSI? Use Apps & features.)
  start | stop | restart
                      Control the service (as administrator).
  set KEY=value [KEY=value ...]
                      Change settings (as administrator) and restart the service.
                      Only those lines of the config change.
  tray                Open the desktop app (droptrace-gui.exe does this by itself).
`

func runWarning() string { return "" }
