# Status

Where things are now. Edit the lines that change; don't append history (that's git and the issues).

## Where we are

- **Released:** v0.2.0-alpha (latest, immutable; the last release with the scripts and RMM script). v0.1.0-alpha is marked pre-release by mistake (install it by file name).
- **In main, not released:** Docker `latest` for every release (900f688), automatic firewall / WEB_FIREWALL (#12, 59050dd), MIT licence (28b38fb), scripts out of releases (656d62d), CLAUDE.md and dev-docs, web login in steps / `web-password --user` (#9), Check for updates now (#11).
- **Focus:** the programs (CLI, server, desktop app). The scripts and RMM scripts are on hold for a rewrite (#20).
- **Testing:** v0.2.0-alpha upgrades passed on four machines; Server 2022 broke during the update (not pursued: pre-1.0 upgrades aren't supported, #13).

## Next

1. #14: the next release.
2. Then: #10 (postponed: retest the 403s from a stable connection), #15 wrong-network warning, #16 install-update, #17 and #18 signing, v1.0.0, #20 the scripts' rewrite.

All open work: `gh issue list`.

## Open questions for Paul

- Old repos (network-trace, -linuxserver, -windows): delete or archive.

## Untested on real hardware (try first)

- Windows 11 Pro: Check for updates now (tray menu, and Check now in Settings → Updates; with UPDATE_CHECK off and on).
- Arch laptop: the same on the Linux desktop app.
- Debian container: `web-password --user` after `set WEB_USER=` alone (#9).
- Server 2022: the silent MSI upgrade (broke during the v0.2.0-alpha update; not pursued before 1.0); the Viewer falling back to the browser without WebView2.
- RHEL 10: next release: the firewalld ports.
