# Status

Where things are now. Edit the lines that change; don't append history (that's git and the issues).

## Where we are

- **Released:** v0.2.0-alpha (latest, immutable; the last release with the scripts and RMM script). v0.1.0-alpha is marked pre-release by mistake (install it by file name).
- **In main, not released:** Docker `latest` for every release (900f688), automatic firewall / WEB_FIREWALL (#12, 59050dd), MIT licence (28b38fb), scripts out of releases (656d62d), CLAUDE.md and dev-docs.
- **Focus:** the programs (CLI, server, desktop app). The scripts and RMM scripts are on hold for a rewrite (#20).
- **Testing:** the five test machines are built; Paul is upgrading them to v0.2.0-alpha and working through docs/testing.md (#13). Nothing ticked yet.

## Next

1. #13: Paul's upgrade tests and findings.
2. #9 (decide the fix with Paul), #10 (curl checks from a real connection), #11.
3. #14: the next release.
4. Then: #15 wrong-network warning, #16 install-update, #17 and #18 signing, v1.0.0, #20 the scripts' rewrite.

All open work: `gh issue list`.

## Open questions for Paul

- #9: which fix (`web-password --user`, and/or WEB_USER without a password becoming a warning).
- #15: a tray submenu for profiles?
- Old repos (network-trace, -linuxserver, -windows): delete or archive.

## Untested on real hardware (try first)

- Arch laptop (Wi-Fi): the upgrade; the CGNAT row; verdicts on real dropouts; Wi-Fi in the baseline and report; leaving Wi-Fi range giving Local network; Past your network colour (light, dark, PDF); the Viewer AppImage on KDE; the Configurator with real files.
- Debian container: the service's sandboxing under nesting=1; raw ICMP; the upgrade's `.v0.bak` files and hash. Docker container: Compose limits; the alpha's /data carried over.
- Windows 11 Pro: the WebView2 window (the QueryInterface allowlist); the alpha's updater after a tray restart; the MSI over the alpha's; the virtual account through WiX; the Viewer exe's window and file boxes. Essential Eight checks: WDAC hash rules, Credential Guard / LSA protection / memory integrity, Constrained Language Mode with the MSI.
- Server 2022: the silent MSI upgrade; the Viewer falling back to the browser without WebView2.
- RHEL 10: SELinux denials for the service's capabilities and port binds; next release: the firewalld ports.
