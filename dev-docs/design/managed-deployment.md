# Managed deployment and security baselines

## Target environment

DropTrace should be deployable across managed fleets run by IT teams and managed service providers. Commonly used tools in that setting include:
- RMM tools such as NinjaOne, running scripts as SYSTEM in Windows PowerShell 5.1.
- EDR and antivirus such as Huntress and Microsoft Defender (including Attack Surface Reduction rules).
- Application control such as WDAC, often under the Essential Eight at Maturity Level 2 or above.

The requirements below came from external reviews (2026-12-05 and 2026-12-06) and Paul's decisions on them.

## What's in place

- System32 tools and non-KnownDLLs by full path; links and junctions never followed; secrets never on a command line; the Windows app's admin payloads through the pending folder.
- Web login required unless WEB_NO_LOGIN=yes; HTTPS by default; sign-ins logged (ISM-1683).
- `LOGS_READABLE_BY` (users | admins, default users); protected custom LOG_DIR.
- Own service accounts (Windows virtual account, Linux `droptrace` user and the `droptrace-logs` group); the Docker image as root by default, or as another user (editions.md).
- DNS_SERVERS keeps its default (system, 1.1.1.1, 8.8.8.8); managed installs set `system`.
- Every locked-down option documented in docs/hardening.md (including WEB_FIREWALL=off for centrally managed firewalls).
- Defender advice: hash "Allow" indicators, never path exclusions.
- CI analysis: govulncheck, staticcheck (blocking), gosec (blocking), PSScriptAnalyzer, CodeQL, fuzzing; provenance, SBOM and signed SHA256SUMS for every release.

## Still needed (money, other people, or Paul)

- Code signing with a stable publisher and timestamps: #17. Unblocks the scripts under WDAC / Constrained Language Mode (now part of #20), `releasePublisher` (the updater's publisher check, automatic updates' too: #148).
- A person (not an AI) reviews the elevated code: #19.
- Wider real-system testing (Windows 10 22H2, Server 2019, ARM64, alongside Defender for Endpoint and Huntress, 30 days' disk use at defaults) is for an organisation's own lab, ideally with a signed pre-release.
- The RMM scripts' requirements (Paul) and their rewrite: #20. Known problems from the reviews, for that rewrite: setting keys and ServiceAccount passed to msiexec unchecked (MSI property injection); -MsiSource unverified and used in place; the MSI log at a fixed C:\Windows\Temp name, never deleted; HealthCheck aborting under 5.1 when the exe writes stderr with ErrorActionPreference Stop; a WebView2 download failure aborting the install; "service is " when missing; every pinned install calling the GitHub API (rate limit behind NAT); generic variable names (Action, Purge); Set-NinjaField not checking for failure; non-ASCII symbols garbled in RMM output; collect-logs.sh's /var/tmp/droptrace default; check's exit code mapped to "settings have problems" for runtime failures; defaults not RMM-friendly (NoTray, LOGS_READABLE_BY=admins). The old MSI RMM script (`packaging/windows/DropTrace-RMM.ps1`, removed with its `pin-rmm.sh` after fd60e25) pinned each release's copy to its MSIs' SHA-256 when released; unpinned needed -AllowUnpinned. Keep that at the rewrite.

## Security baselines page (docs/security-baselines.md)

- Linked from the README's "Cybersecurity baseline notice" box (Paul's wording, keep it), SECURITY.md and hardening.md. **A separate page, not merged into SECURITY.md**, which is GitHub's short security policy.
- Marks: 🟢 Met; 🟡 Not met, workaround in the notes; 🔴 Not met, no workaround; N/A. Every 🟡 and 🔴 also goes in the summary table at the end.
- Layout: a table per baseline, one row per requirement with an ID (AC1, PA3, MF2…). Per-edition baselines have columns Scripts Win, Scripts Linux, CLI Win, CLI Linux, Server Win, Server Linux, Docker, GUI Win (MSI), GUI Linux; marks only in cells, notes per row ID. Project-wide baselines (ISM extras, SSDF, supply chain) use one "All editions" column; ASVS covers the servers and Docker; CIS Docker only Docker. The portable Viewer has its own section (VW1–VW7, columns Viewer Win / Viewer Linux). RMM scripts, macOS scripts and the Configurator aren't assessed. A top note says marks come from code, CI and docs, not real-hardware testing.
- Essential Eight: all eight strategies, each requirement with its lowest ML and ISM IDs (ASD's November 2023 model, October 2024 mapping), read as "deployed as documented, does this edition let you meet it, get in the way, or not touch it"; purely organisational requirements listed per strategy as "your organisation's". Linux judged against its equivalent (e.g. fapolicyd).
- Judgements: no human review, audit or pen test = 🟡 (the organisation can do one), not 🔴. 🔴 only where an edition has no workaround (Docker's host networking, DB2). SLSA Build L3 (SC2b) is 🟢 since #163, a row apart from L1–L2. Other baselines use topic names where numbering isn't certain (ASVS v5, CIS Docker Benchmark), CIS Controls v8 safeguard numbers, SSDF practice IDs, Scorecard check names.
- Keep it consistent with hardening.md and known-limitations.md; update it when signing, a human review, provenance, testing, the web login, GitHub settings or a default changes a row. Pending: #24. The Scripts columns describe the scripts as last released, until the rewrite.
