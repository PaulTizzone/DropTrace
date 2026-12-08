# Status

Where things are now. Edit the lines that change; don't append history (that's git and the issues).

## Where we are

- **Released:** v0.3.0-alpha (latest, immutable; the first with signed SHA256SUMS). v0.2.0-alpha is the last release with the scripts and RMM script. v0.1.0-alpha is marked pre-release by mistake (install it by file name).
- **In main, not released:** Linux `uninstall --purge` leaves nothing behind (#27).
- **Focus:** the programs (CLI, server, desktop app). The scripts and RMM scripts are on hold for a rewrite (#20).
- **Testing:** v0.2.0-alpha upgrades passed on four machines; Server 2022 broke during the update (not pursued: pre-1.0 upgrades aren't supported, #13).

## Next

1. #14: test v0.3.0-alpha on the VMs (the checklist in the issue).
2. Then: #15 wrong-network warning, #28 and #29 (the web login at install and in the desktop Settings), #17 code signing, #10 (retest Full from a stable connection; postponed by Paul), v1.0.0, #20 the scripts' rewrite.

All open work: `gh issue list`.

## Open questions for Paul

- None.

## Untested on real hardware (try first)

- Windows 11 Pro: Check for updates now (tray menu, and Check now in Settings → Updates; with UPDATE_CHECK off and on).
- Arch laptop: the same on the Linux desktop app.
- Debian container: `web-password --user` after `set WEB_USER=` alone (#9).
- Server 2022: the silent MSI upgrade (broke during the v0.2.0-alpha update; not pursued before 1.0); the Viewer falling back to the browser without WebView2.
- Any machine, stable connection: `droptrace speedtest` (Full) after v0.3.0-alpha (#10).
- Windows 11 Pro: Install update from v0.3.0-alpha to the release after it (the first update through the new elevated signature check, #16).
