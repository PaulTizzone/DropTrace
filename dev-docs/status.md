# Status

Where things are now. Edit the lines that change; don't append history (that's git and the issues).

## Where we are

- **Released:** v0.2.0-alpha (latest, immutable; the last release with the scripts and RMM script). v0.1.0-alpha is marked pre-release by mistake (install it by file name).
- **In main, not released:** Docker `latest` for every release (900f688), automatic firewall / WEB_FIREWALL (#12, 59050dd), MIT licence (28b38fb), scripts out of releases (656d62d), CLAUDE.md and dev-docs, web login in steps / `web-password --user` (#9), Check for updates now (#11), only our own ZIPs attached (#26), security baselines (#24), signed SHA256SUMS (#18), the updater's elevated step checking the signature (#16), speed test 8 MiB requests and 403/429 kept as capped (#10).
- **Focus:** the programs (CLI, server, desktop app). The scripts and RMM scripts are on hold for a rewrite (#20).
- **Testing:** v0.2.0-alpha upgrades passed on four machines; Server 2022 broke during the update (not pursued: pre-1.0 upgrades aren't supported, #13).

## Next

1. #14: v0.3.0-alpha.
2. Then: #10 (retest Full from a stable connection), #15 wrong-network warning, #17 code signing, v1.0.0, #20 the scripts' rewrite.

All open work: `gh issue list`.

## Open questions for Paul

- Old repos (network-trace, -linuxserver, -windows): delete or archive.

## Untested on real hardware (try first)

- Windows 11 Pro: Check for updates now (tray menu, and Check now in Settings → Updates; with UPDATE_CHECK off and on).
- Arch laptop: the same on the Linux desktop app.
- Debian container: `web-password --user` after `set WEB_USER=` alone (#9).
- Server 2022: the silent MSI upgrade (broke during the v0.2.0-alpha update; not pursued before 1.0); the Viewer falling back to the browser without WebView2.
- RHEL 10: next release: the firewalld ports.
- Any machine, stable connection: `droptrace speedtest` (Full) after v0.3.0-alpha (#10).
- Windows 11 Pro: Install update from v0.3.0-alpha to the release after it (the first update through the new elevated signature check, #16).
