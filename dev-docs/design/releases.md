# Releases, versions, upgrades and the build

## Releases

- Tags are semantic versions: `vX.Y.Z`, pre-releases named as one (`v0.2.0-alpha`, `v0.2.0-alpha.1`). Releases are never marked "pre-release" on GitHub: the installers download "latest", which GitHub never gives for a pre-release. (v0.1.0-alpha, first published as ALPHA-v0.1.0, is marked pre-release by mistake; install it by file name. The code treats ALPHA-v0.1.0 as v0.1.0-alpha.)
- **release.yml makes and publishes the release**, so releases are immutable (immutability is on). Started by a pushed `v*` tag or by Actions → Release → Run workflow with a new tag. The publish job runs in the `release` environment, so it waits for Paul's approval. A `prepare` job checks the tag (semver; new when started by hand; not already published); builds check out that commit; the publish job removes leftover drafts, makes a draft with every file, then publishes it (`draft=false`, `prerelease=false`, `make_latest=true`). Started by hand, it starts docker.yml and pages.yml on the tag (a tag made by GITHUB_TOKEN doesn't trigger them). Never publish from the website. A broken file means a new tag.
- From the next release, no scripts ZIP, script engines or DropTrace-RMM.ps1 (on hold, #20); install.ps1 stays.
- Assets: droptrace-linux-<cpu>, droptrace-windows-<cpu>.exe, droptrace-gui-linux-<cpu>, MSIs, portable ZIPs, install.sh, install.ps1, the Viewer exe and AppImages, SHA256SUMS, SHA256SUMS.sig, an SPDX SBOM and a Sigstore bundle (`droptrace-<tag>.sigstore.json`; `gh attestation verify FILE --repo PaulTizzone/droptrace`). The Docker image carries the same.
- **Signed SHA256SUMS** (#18): ECDSA P-256 over SHA-256, DER (`openssl dgst -sha256 -sign`). Private key: secret RELEASE_SIGNING_KEY of the `release` environment (required reviewer Paul; `main` and `v*`). Public key: `cmd/droptrace/release-key.pem`, embedded; install.sh and install.ps1 hold its first key (tested), and a second key there is the next one during a change (docs/SIGNING.md). install.sh (openssl, stops without it), install.ps1 (CngKey, 5.1 and 7) and the Windows updater refuse a missing or bad signature; install.sh resolves the latest tag and downloads from it, and checks v0.2.0-alpha (unsigned) by checksum only. The RMM script gets it in the rewrite (#20).
- Update checks order pre-releases as semver does; a pre-release build looks at every release. The MSI allows same-version upgrades.
- Paul does releases; cloud sessions can't push tags.

## Versions and upgrades

**Before v1.0** formats change freely: no upgrade steps, no readers for old formats, no docs/updating.md rows. Every file keeps its format version, and a DropTrace that meets another version refuses it with a clear message. #31 removes the upgrade code below and keeps the version numbers. **From v1.0** updates must install seamlessly (any manual step goes in docs/updating.md), every format change needs a bump, an upgrade step, a testdata sample and a test, and every reader keeps reading every earlier format.
- **Config files:** a `CONFIG_VERSION` line (`configVersion`, now 1; none = 0, the v0.1.0-alpha format) after each file's opening comments. Old files are always readable. Rewritten in the current format (only what must change) by install, the MSI (msi-configure), `set` / apply-config, the Settings page, profile commands, the monitor's start where it may write (Docker, a foreground root run) and the Configurator. Each old file kept as `<file>.v<N>.bak` (not secrets.conf: a backup never keeps a plain password). A newer file is read but never written. Steps: `configSteps` per file plus cross-file moves in `upgradeConfigSet` (migrate.go). An added setting with a default needs no bump.
  - 0 → 1: CONFIG_VERSION added; a plain WEB_PASSWORD becomes WEB_PASSWORD_HASH in secrets.conf (a v0 secrets.conf is rewritten from the defaults, keeping WEBHOOK_URL).
- **State files** (baseline.json, speedtests.json, .state.json): a `"format"` field (`stateFormat`, 1). A newer baseline.json isn't used; a newer speedtests.json isn't overwritten. Added optional fields need no bump.
- **Logs** are never rewritten. Each raw file's DROPTRACE line and each START line say `log format N` (`config.LogFormat`, 3). docs/log-format.md has a format table. The scripts write format 2 until #20.
- **Viewer export:** `viewerExportFormat` (1) in manifest.json; bump when an older Viewer couldn't read the layout.
- **Install layout:** `<config root>/layout` (`layoutVersion`, 1). `upgradeLayout` runs idempotent `layoutStep(n)` per platform in install, msi-configure and desktop-install. 0 → 1: Linux moves people from `droptrace` to `droptrace-logs` (they log out and in once); Windows: nothing in the step (the MSI or install sets the account and permissions).
- **Tests:** testdata/v0.1.0-alpha holds the alpha's real config files; migrate_test.go upgrades them. Every format change adds a sample, a test, a docs/updating.md row and a bump.
- Downgrades aren't supported once upgraded (the .bak files allow it by hand).

## Build and supply chain

- Go version pinned in release.yml, pages.yml, the Dockerfile (also by digest), ci.yml's and scheduled.yml's govulncheck, and install.sh's warning: bump all together. WebView2 SDK pinned. staticcheck (blocking) and gosec (reported, not blocking); PSScriptAnalyzer (any warning fails). Actions pinned to SHAs (Dependabot; Paul merges).
- release.yml: contents read; only the publish job gets contents/id-token/attestations/actions write. pages.yml: the deploy job gets pages/id-token write. scheduled.yml: daily govulncheck on main and the latest release's binaries, weekly fuzzing. CodeQL default setup.
- Still to do: code signing (#17), then `releasePublisher`. SLSA Build L3 is in #25.

## GitHub repository settings

- Private vulnerability reporting on. Dependabot alerts and security updates, secret scanning and push protection on. Wiki and Projects off; head branches deleted on merge. Paul's account uses hardware-key 2FA. Pages on (source: GitHub Actions). Release immutability on.
- Rulesets: **main: no deletion or force push** (no bypass); **main: CI must pass** (required checks: Go (tests, vet, every CLI build), Go 1.22, govulncheck, Static analysis, Linux desktop app (GTK), Scripts (Linux and macOS), Windows (tests, PowerShell scripts, MSI), Analyze (go); admin bypass, so direct pushes to main work); **release tags** `refs/tags/v*` (no update, deletion or force push; admin bypass; creation allowed so release.yml can make the tag).
- A renamed or removed ci.yml job blocks PRs until the ruleset is updated; a new job isn't required until added.
- Actions: default token read-only; Actions can't create or approve PRs; approval for external contributors' fork PRs.
- Issues track bugs, requests and tasks (labels bug, enhancement, task, security, documentation).
