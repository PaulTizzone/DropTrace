// SPDX-License-Identifier: GPL-3.0-or-later

package main

const platformUsage = `  install [KEY=value ...] [--server | --http] [--no-dynamic-setup] [--firewall] [--no-tray]
                      Install as a Windows service that starts at boot, without
                      the MSI (run as administrator). Settings given here are
                      saved to a new config, e.g. install "TARGETS=1.1.1.1 Cloudflare".
                      --server turns on the web page (HTTPS on 443; --http for
                      plain HTTP on 80 instead);
                      --no-dynamic-setup skips measuring the connection;
                      --firewall adds a firewall rule for the web page
                      (WEB_FIREWALL=on; off unless given).
                      The MSI installer is the recommended way to install.
  uninstall [--purge] Remove what install did. --purge also deletes the config
                      and logs. (Installed with the MSI? Use Apps & features.)
  start | stop | restart
                      Control the service (as administrator).
  set KEY=value [KEY=value ...]
                      Change settings (as administrator) and restart the service.
                      Only those lines of the config change.
  set --clear-removed [--yes]
                      Take the lines of settings DropTrace no longer has out of
                      the config files (as administrator). Any with your own
                      dates or notes are shown first; --yes doesn't ask.
  tray                Open the desktop app (droptrace-gui.exe does this by itself).
` + updateUsage

func runWarning() string { return "" }
