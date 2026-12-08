# Status

Where things are now. Edit the lines that change; don't append history (that's git and the issues).

## Where we are

- **Released:** v0.3.0-alpha (latest, immutable; the first with signed SHA256SUMS). v0.2.0-alpha is the last release with the scripts and RMM script. v0.1.0-alpha is marked pre-release by mistake (install it by file name).
- **In main, not released:** Linux `uninstall --purge` leaves nothing behind (#27).
- **Focus:** the programs (CLI, server, desktop app). The scripts and RMM scripts are on hold for a rewrite (#20).
- **Testing:** v0.3.0-alpha passed on the five machines (#14): installers, the MSI and tray updates from v0.2.0-alpha, Docker `latest`, the RHEL firewalld ports. The Full speed test retest (#10) is on hold until Paul says his connection is stable: don't check it or bring it up.

## Next

1. v0.4.0-alpha: #28 (web login at a --server install), #15 (wrong-network warning on the router's MAC address, tray Profiles submenu), #29 (web page and login in the desktop Settings).
2. Then: #17 code signing, v1.0.0, #20 the scripts' rewrite. #10 is on hold (label `on hold`): wait for Paul.

All open work: `gh issue list`.

## Open questions for Paul

- None.

## Untested on real hardware (try first)

- Windows 11 Pro: Check for updates now (tray menu, and Check now in Settings → Updates; with UPDATE_CHECK off and on).
- Arch laptop: the same on the Linux desktop app.
- Debian container: `web-password --user` after `set WEB_USER=` alone (#9).
- Server 2022: the silent MSI upgrade (broke during the v0.2.0-alpha update; not pursued before 1.0); the Viewer falling back to the browser without WebView2.
- Windows 11 Pro: Install update from v0.3.0-alpha to the release after it (the first update through the new elevated signature check, #16).
