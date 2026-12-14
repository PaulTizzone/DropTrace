# Security baselines

How DropTrace measures up against common cybersecurity baselines, edition by edition, and what to do where it falls short.

DropTrace is free and built at no cost (see the notice in the [README](../README.md)), so it doesn't meet every control a baseline expects: some need money (a code-signing certificate, an independent audit, a professional code review) or more people than one maintainer. This page says which controls apply, which editions meet them, which don't, and the workaround where there is one. The [summary](#summary) at the end lists every gap in one table.

> [!IMPORTANT]
> **The marks aren't a lab result or an audit** ([Testing status](testing.md) lists what has run on installed systems). They come from the code, the CI checks and the documentation of the current main branch (ahead of the next release), not from a lab or an audit. Check them yourself before you rely on them, and pilot DropTrace on lab machines first.

## How to read this page

Each requirement gets a row, and each edition a mark:

| Mark | Meaning |
|---|---|
| 🟢 Met | The edition meets it as it ships, or with a documented setting. |
| 🟡 Not met, workaround | The edition doesn't meet it, but there's a workaround (for example, your organisation signs the release itself). The notes under the table give it. |
| 🔴 Not met, no workaround | The edition doesn't meet it and nothing short of changing DropTrace would. The notes say "No workaround". |
| N/A | Not applicable: the requirement doesn't apply to that edition. |

The editions:

| Column | What it means |
|---|---|
| **Scripts** | The [scripts edition](scripts.md) (PowerShell on Windows, bash on Linux), installed as a service unless the notes say otherwise. |
| **CLI** | The `droptrace` program installed as a service with no web page and no window (Windows: `droptrace.exe install`; Linux: `install.sh`). |
| **Server** | The same program with its web page turned on (`install --server`, or the MSI with `WEB_PORT`). |
| **Docker** | The container image run with the supplied `docker-compose.yml`. |
| **GUI** | The desktop app: on Windows the MSI (service, tray app and dashboard window), on Linux `install.sh --gui`. |

The [DropTrace Viewer](viewer.md) isn't a service and keeps nothing, so it has [its own short section](#the-droptrace-viewer) rather than columns in every table.

Not assessed: the RMM scripts (`DropTrace-RMM.ps1`, `scripts/rmm/`), which are [suspended](known-limitations.md#the-rmm-scripts-are-suspended), and the scripts on macOS. The Scripts columns describe the scripts as they were last released, which are [on hold for a rewrite](known-limitations.md#the-scripts-and-rmm-scripts-are-on-hold-for-a-rewrite); they'll be reassessed then.

## Baselines

Every requirement is a row with a mark per edition; the full tables and the notes under each row are in the Wiki. Each links to its section there:

| Baseline | What it covers | Full table |
|---|---|---|
| **ASD Essential Eight** (November 2023 maturity model, with ASD's ISM mapping) | The eight strategies for an organisation's own Windows networks. No software is "compliant" by itself, so each row asks whether an edition lets you meet it, gets in the way, or doesn't touch it. Linux editions are assessed against the same wording. | [Wiki](https://github.com/PaulTizzone/droptrace/wiki/Security-Baselines#asd-essential-eight) |
| **ASD ISM** | The guidelines on software development and third-party software: how DropTrace is made and shipped. The same for every edition. | [Wiki](https://github.com/PaulTizzone/droptrace/wiki/Security-Baselines#asd-information-security-manual-ism) |
| **CIS Critical Controls v8** | The safeguards that touch installed software. | [Wiki](https://github.com/PaulTizzone/droptrace/wiki/Security-Baselines#cis-critical-security-controls) |
| **NIST SSDF (SP 800-218)** | How DropTrace is developed. | [Wiki](https://github.com/PaulTizzone/droptrace/wiki/Security-Baselines#nist-secure-software-development-framework-sp-800-218) |
| **OWASP ASVS** | The server edition's web page (Server and Docker). | [Wiki](https://github.com/PaulTizzone/droptrace/wiki/Security-Baselines#owasp-asvs-the-web-page) |
| **CIS Docker Benchmark** | The Docker image and `docker-compose.yml`. | [Wiki](https://github.com/PaulTizzone/droptrace/wiki/Security-Baselines#cis-docker-benchmark-the-docker-image) |
| **SLSA and OpenSSF Scorecard** | How releases are built and published. | [Wiki](https://github.com/PaulTizzone/droptrace/wiki/Security-Baselines#supply-chain-slsa-openssf-scorecard) |

## The DropTrace Viewer

The portable Viewer (`droptrace-viewer-windows-*.exe`, the Linux AppImage), assessed against the rows above that apply to an application someone runs by hand. The same Viewer built into the other editions (`droptrace viewer`) follows those editions' marks.

| | Requirement | Viewer Win | Viewer Linux |
|---|---|---|---|
| VW1 | Can be allowed by application control (AC1, CS2) | 🟡 | 🟡 |
| VW2 | Runs from a folder standard users can't write to (AC2) | 🟡 | 🟡 |
| VW3 | Needs no administrator rights, and adds no sign-in (RA2, MF1) | 🟢 | 🟢 |
| VW4 | Nothing listens on the network, and nothing is sent anywhere (IS1) | 🟢 | 🟢 |
| VW5 | Opens untrusted files safely | 🟢 | 🟢 |
| VW6 | Leaves nothing behind | 🟢 | 🟢 |
| VW7 | Code reviewed by people (IS5) | 🟡 | 🟡 |

- **VW1:** not code-signed (AC1). Allow it by hash; the release's `SHA256SUMS` and signed provenance give the hash to trust.
- **VW2:** a portable program runs from wherever it's saved, usually Downloads, which application control blocks. Workaround: an administrator copies it to a protected folder (e.g. `C:\Program Files\DropTrace Viewer\`, `/opt/droptrace-viewer/`), or use `droptrace viewer` from an installed edition, which already runs from Program Files or `/usr/local/bin`.
- **VW4:** on Windows the dashboard is a window with no network server. On Linux (and Windows without WebView2) it's served to the browser on `127.0.0.1` only, on a random port, behind a one-time key passed as an HttpOnly, SameSite=Strict cookie, answering only its own address (so a web page can't reach it by DNS rebinding), and only GET and HEAD plus one JSON POST that opens a file dialog. It stops a few minutes after the page closes. It makes no outbound connections.
- **VW5:** only DropTrace's own files are taken from a ZIP, `.tar.gz` or folder, by name alone (never the archive's paths), into a fresh private temporary folder; links are never followed; there are limits on file count and on bytes actually written (2 GB a file, 8 GB in all). A Viewer export's files are checked against its manifest's SHA-256. The log reader is fuzz tested.
- **VW6:** the temporary folder (and on Windows the WebView2 cache inside it) is deleted when the Viewer closes, or the next time it starts if it couldn't be. Nothing is written to the registry or settings.
- **VW7:** see IS5.

## Summary

Every control that isn't met, with its workaround. Details are in the notes under each row.

| Control | Editions | Mark | Workaround |
|---|---|---|---|
| AC1, CS2, VW1 Allowed by application control | All | 🟡 | Allow by hash (Docker: by digest), or sign it yourself. Windows scripts: sign them yourself, or use the MSI |
| VW2 Viewer runs from a protected folder | Viewer | 🟡 | Copy it to a protected folder, or use `droptrace viewer` from an installed edition |
| PA1, CS1 Found by scanners | Scripts, Linux programs | 🟡 | Scan the Go binary (Trivy, Grype, govulncheck), or collect `droptrace version` with your RMM |
| PA3 Fixes within patch timeframes | All | 🟡 | Watch releases and advisories; build a fix yourself, turn off what's affected, or remove it |
| MF2, MF3, WA6 MFA on the web page | Server, Docker | 🟡 | Keep it off, or behind a reverse proxy with phishing-resistant MFA |
| RA1 Service least privilege | Scripts, Docker | 🟡 | Scripts: install per user, or use the program. Docker: a dedicated host, or the server edition on the host |
| RA3 Administrator prompt shows what changes | GUI | 🟡 | `TRAY=0` and `droptrace set` as an administrator; approve only prompts you started |
| UA2, WA2 Trusted certificate, HSTS | Server, Docker | 🟡 | Your own certificate, or a reverse proxy |
| UA5, CS3 Constrained Language Mode, script allowlisting | Scripts (Windows) | 🟡 | Sign them yourself, or use the MSI |
| IS5, SD7, CS9, VW7 Human review, independent testing | All | 🟡 | Review it yourselves, or commission a review or penetration test |
| SD1 Separation of duties in development | All | 🟡 | Weigh it with IS5 |
| SD2, SC7 Second reviewer | All | 🟡 | Pin the release or commit you reviewed |
| SD8 Tested on installed systems | All | 🟡 | Pilot on your own lab machines |
| SC2b SLSA Build L3 | All | 🟡 | Build from the tagged source yourself |
| WA7 Sessions and logout | Server, Docker | 🟡 | A reverse proxy with its own sessions |
| DB1 Container runs as non-root | Docker | 🔴 | No workaround in Docker; the server edition on the host runs as its own user |
| DB2 Host network namespace not shared | Docker | 🔴 | No workaround in Docker; the server edition on the host avoids it |
