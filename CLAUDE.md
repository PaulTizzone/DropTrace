# DropTrace: notes for Claude

DropTrace logs internet dropouts as evidence an ISP will accept (the fault report and evidence ZIP are the end product). Owner: Paul Tizzone. GPL-3.0-or-later (LICENSE, with NOTICE). 100% AI-written: keep the README's AI Disclosure, Caution and Cybersecurity baseline notice boxes as Paul wrote them.

## At the start of every task

1. **Model and effort check.** Before starting, work out which model and effort level suit the task, using the table below, and name them in one line. If they match what you're running, carry on. Stop only on a mismatch: when the model you're running differs from the suggestion, or when Paul has told you the effort setting and it differs. Then don't read files, run commands or make changes until Paul replies that he's switched (`/model`, `/effort`, or the model picker in the editor) or wants to stay as he is. You know your own model name; you can't see the effort setting, so unless Paul has said what it is, name the effort you'd suggest and carry on. Skip the check for follow-ups within the same task.

   | Task | Model | Effort |
   |---|---|---|
   | Typo, docs wording, a one-line fix, issue triage | Sonnet | low |
   | A clear bug or feature in one area | Sonnet or Opus | medium |
   | Elevated or security code (service, installers, ACLs, secrets, pkexec, MSI), a bug that can't be reproduced, cross-platform changes | Opus | high |
   | Design decisions, reviews, a release's worth of changes | Opus | high or xhigh |

2. **Read only what the task needs.** `dev-docs/status.md` (one page) says where things are. Read the one design file for the area you're changing in `dev-docs/design/` before changing it. Don't read every file up front; use grep. Open work is in GitHub issues (`gh issue list`, `gh issue view N`).
3. **Ask every question first, then work through.** Once you've read what the task needs, ask Paul all its questions in one go (AskUserQuestion, recommended option first), design walk-throughs included, then carry the work through without stopping. If a question only Paul can answer comes up partway, take the option closest to the agreed design, note it and carry on; list each such choice in the end-of-task report so he can reverse it. Still stop and ask before anything hard to undo: a format, the evidence, security, the standalone scripts, a release, or departing from dev-docs.

## Hard rules

- One Go codebase in `cmd/droptrace`, standard library only (no outside Go packages), built as one binary. One web page (`cmd/droptrace/web`) for every front end.
- From v0.4.0-beta (#31) the code is split into packages: the engine (measures, writes the raw log), the analyser (reads only log records, live or from files) and the front ends (CLI, web page, window). Editions build on each other: CLI, then Server, then GUI; the Viewer is the analyser and window without the engine (dev-docs/design/architecture.md).
- Platform code stays behind seams (service, ping, tray/window, paths, firewall). OS-bound code goes behind `!js` too, or the Configurator's WebAssembly build breaks.
- Secrets (WEBHOOK_URL, WEB_PASSWORD_HASH) live only in secrets.conf: never on a command line, in an export, a log, an error message or the Configurator.
- Nothing listens unless asked. The service runs with least privilege. Every locked-down option is documented (docs/hardening.md).
- Logs are never rewritten (they're evidence). The raw log holds only what was measured and the engine's triggers (docs/log-format.md). Its lines are made in `logstore/raw.go` and read back in `logstore/rawread.go`: change both together, with the doc, `raw_test.go` and its fuzz seeds.
- Formats (config, state, log, Viewer export, install layout): **before v1.0** they change freely, with no upgrade steps, no readers for old formats and no docs/updating.md rows; each file keeps its format version so another version is refused with a clear message. **From v1.0** every change needs a version bump, an upgrade step, a sample in testdata, a test and a row in docs/updating.md, and every reader keeps reading every earlier format (dev-docs/design/releases.md, "Versions and upgrades"). **One exception, from now on:** Diagnostics entries (Paul, 2026-12-29). Each entry stores its layout version (none means the oldest), and every release keeps reading every earlier layout and keeps the wizard that upgrades old entries to the current one.
- Everything the program says about the connection states what was measured, never a guessed cause ("most likely", "usually the NBN").
- Generated files: don't hand-edit. `droptrace.conf`, `events.conf`, `report.conf`, `secrets.conf`: `go run ./cmd/droptrace default-config [events|report|secrets] --out FILE`. `docker-compose.yml`: `default-config compose`. The AI export's copies of the log docs: `cp docs/log-format.md docs/logs.md cmd/droptrace/analyser/aidocs/`. Tests check they match.
- The **install scripts** (`install.sh`, `packaging/windows/install.ps1`) install the programs: change them freely. The **standalone scripts** (bash/PowerShell engines that monitor without the programs, their installers and the RMM scripts) were removed until their rewrite from scratch near v1.0 (#20; the last commit with them is in dev-docs/design/editions.md). The RMM scripts will be lite versions for network stability monitoring only (no speed tests), written last; their feature set is decided with Paul when that work starts, so don't plan program features around them.
- SECURITY.md makes no promise of a reply time. Don't add one.

## Branches

Agreed with Paul on 2026-12-29. main only ever holds finished work, so it can be released at any time.

- Every feature, fix or other change to the program, its docs, packaging or workflows gets its own branch, made from the latest main before the first edit: `git fetch origin && git switch -c <issue>-<short-name> origin/main` (say `128-event-rule-switch`). One issue, one branch: don't mix issues. Never commit unfinished work to main.
- Paul runs a separate session for each issue. If the checkout is on another issue's branch or has changes that aren't yours, leave it alone and work in a git worktree of your own.
- Push the branch as you go. CI doesn't run on a branch alone, only on pull requests and main.
- When it's complete (code, tests, docs, CHANGELOG line) and tested on the branch, open a pull request to main: what changed, how it was tested, and `Refs #N` (never `Fixes` or `Closes`: merging would close the issue). Claude looks after it: fix what CI finds, and merge it with a merge commit once CI passes. Don't merge with a check failing or still running, or anything unfinished; Paul doesn't need to be asked again for work he's agreed.
- If main has moved on, merge main into the branch, sort out the conflicts (CHANGELOG.md's `## Unreleased` is the usual one: keep both lines) and test again before merging.
- If an issue needs another that isn't merged yet, wait for it or say so; don't copy its changes across.
- Straight to main, with no branch: only notes that aren't part of a change (this file, `dev-docs/status.md`) and the CHANGELOG heading for a release. The Wiki is its own repo with no branches: push its changes when the pull request is merged.

## Working with Paul

- Australian spelling.
- Walk him through design decisions before big changes; small fixes just go ahead. Every decision in dev-docs was agreed with him: ask before deviating.
- Inside an agreed design, restructure code freely (layout, packages, renames, refactors) and report what was done. Changes to what the program does or writes (formats, evidence, behaviour) still get walked through first.
- Testing and use are on VMs, LXC and Docker (dev-docs/testing-machines.md). Never say "real hardware" or "bare metal": say "the test machines" in dev-docs and issues, "installed systems" in user docs.
- Commit as you go on the issue's branch (above), one logical change per commit, with docs in the same commit: README, the affected docs/ pages, the config help text (in `config/config.go`, then regenerate), and a line under `## Unreleased` in CHANGELOG.md for anything a user would notice (with its issue number). Keep docs short and current: replace outdated text, don't append history. Docs live in two places and both are kept up to date in the same change: the guides in `docs/` hold a brief summary and the few details that matter, and the Wiki (a separate repo, `https://github.com/PaulTizzone/droptrace.wiki.git`, branch master; clone it into the scratchpad) holds the deeper detail and specifics. A fix people may meet goes in `docs/troubleshooting.md` (short) and the Wiki's Troubleshooting page (causes, detail).
- Track work in GitHub issues: new bugs and requests become issues (labels bug, enhancement, task, security, documentation). Commits say `Refs #N`, never `Fixes #N` or `Closes #N`: a fixed issue stays open until it's tested.
- Testing labels. When an issue's pull request is merged, add `claude to test` and comment with what to check. Claude tests every `claude to test` issue in bulk test sessions before a release, removes the label when each one passes (or comments what failed), and the issues are closed before the release. `paul to test` is Paul's: add it only when he asks; he checks those on the test machines.
- Paul tests on five systems (docs/testing.md, dev-docs/testing-machines.md) and does the releases. He's new to Git and editors: explain any step he has to do himself. Before he runs a release, rename CHANGELOG.md's `## Unreleased` to `## vX.Y.Z - YYYY-MM-DD` with a new empty `## Unreleased` above, and push it: release.yml refuses a tag without its section (docs/building.md, Releasing).

## Build and test

```bash
go test ./... && go test -tags web ./...            # every change
gofmt -l cmd/                                        # every Go change: must print nothing (CI fails on it; tests and vet don't notice)
GOOS=windows go vet ./cmd/droptrace                  # Windows code touched
GOOS=js GOARCH=wasm go vet ./cmd/droptrace           # shared or settings code touched
GOOS=js GOARCH=wasm go vet -tags webviewer ./cmd/droptrace  # the Viewer in the browser: analyser or web code touched
website/build.sh && website/test.sh                  # the website (Configurator, Viewer in the browser) touched
go run -tags preview ./cmd/droptrace preview         # dashboard with simulated data, http://127.0.0.1:8765
CGO_ENABLED=1 go vet -tags gui ./cmd/droptrace/...   # Linux desktop app (GTK) touched
```

Before pushing a change that adds or removes Go code, run staticcheck as CI does (every build, results merged; it fails on unused code). It runs on Go 1.26.12, as in CI (2026.1 can't read Go 1.27's files):

```bash
export GOTOOLCHAIN=go1.26.12; sc=$(mktemp -d)
staticcheck -f binary ./... > $sc/cli; CGO_ENABLED=1 staticcheck -f binary -tags gui ./... > $sc/gui
staticcheck -f binary -tags preview ./... > $sc/preview; GOOS=windows staticcheck -f binary ./... > $sc/windows
staticcheck -merge $sc/*                             # must print nothing
```

gosec blocks CI too (#101), over the same four builds and Go version (keep `GOTOOLCHAIN` set: newer Go makes it fail with "package without types") with the rules `ci.yml` leaves out; a by-design finding gets `// #nosec Gxxx -- why` on its line:

```bash
x=G103,G104,G304,G703,G301,G302,G306,G704
gosec -quiet -exclude=$x ./...; CGO_ENABLED=1 gosec -quiet -tags gui -exclude=$x ./...
gosec -quiet -tags preview -exclude=$x ./...; GOOS=windows gosec -quiet -exclude=$x ./...
```

Run the tests that cover the change, not every check every time. Builds and the repository layout: docs/building.md.

In the development container (dev-docs/testing-machines.md) there's also: GTK, WebKitGTK and AppIndicator for the desktop app; Xvfb (`xvfb-run -a dbus-run-session -- …`, screenshots with ImageMagick's `import -window root`); Chromium with Playwright (`NODE_PATH=/usr/local/lib/node_modules`, `chromium.launch({ executablePath: '/usr/bin/chromium' })`) to click through the dashboard; gosec and govulncheck at CI's versions; shellcheck; PowerShell 7 with PSScriptAnalyzer (`pwsh`); Docker with Compose (build the image and run it under `docker-compose.yml` with a test override); passwordless sudo. Use them to check page and window changes before asking Paul to.

For Windows code, the MSI, the tray and window, and updates, use the Windows development VM (`ssh windev`, dev-docs/testing-machines.md) before pushing: `packaging/windows/devvm/sync.sh`, then `ssh windev 'cd C:\dev\droptrace; go test ./...'`; programs with a window through `C:\dev\desktop\desktop.ps1 'command'` (`-Screenshot PATH` for a PNG, copied back with `scp`). Snapshot it first for installs, ACL or service changes (below). Keep its address and Windows edition out of GitHub. Release testing stays on the test machines.

Snapshots, on the test machines and the Windows development VM, are Claude's to take (the `proxmox-control` tools; `vm_type` is `lxc` for the containers). Every test run that changes a machine goes:

1. Take a snapshot named `claude-<what>` just before testing, once its earlier `claude-` snapshots are gone.
2. Test, and copy off any logs or screenshots worth keeping: the rollback loses them.
3. Roll back, start the machine if it's off (a rollback leaves containers stopped), and check over SSH that it's up and the changes are gone.
4. Check its clock against this container's (and NTP), and resync it if it's out: Windows `~/lab-tools/win-clock.ps1` (copy it to `C:\Windows\Temp`, run it with `-ExecutionPolicy Bypass -File`, delete it; `w32tm /resync` alone leaves a gap of under a second); Linux VMs `sudo systemctl restart systemd-timesyncd`, or `sudo chronyc makestep` on RHEL; the containers use the host's clock.
5. Delete the snapshot, and check it's gone.

Claude's snapshots never outlast the session: do steps 3 to 5 before ending it, even when a test fails or is cut short, and take a new snapshot for the next run rather than reusing one. If one can't be rolled back or deleted, tell Paul which machine and why. Paul's own snapshots (`base`, `vlan`, `<release>` and the like) are never deleted or rolled back to without asking him. Never snapshot or roll back the development container: the session runs in it.

## Finishing a task

- Open the pull request and merge it once CI passes (Branches, above). Don't poll CI in a loop: wait on it once in the background, and if the session ends first, say the pull request is still open; the next session finishes it.
- Delete the merged branch locally (GitHub deletes its own copy), and any worktree made for it.
- Edit, don't rewrite: change only the lines of `dev-docs/status.md` that are now wrong (where we are, next), and the design file if a design decision changed. History lives in git and issues, not in dev-docs.
- Comment on or close the issues the work touched.

## CodeQL alerts

CodeQL (default setup) tracks dismissals by file and line, so moving code re-raises alerts already dismissed (the #31 split re-raised 31, dismissed again on 2026-12-09). Check each site against the current code, especially root writes into folders the service's user owns (#30's class), then ask Paul before dismissing with the earlier reason. Don't turn rules off or reshape working code to satisfy it. The standing reasons: `go/path-injection` false positive (profile names via ValidProfileName/FindProfile, the owner's own config, the OpenableFolder allow-list); `go/weak-sensitive-data-hashing` in web/login.go false positive (SHA-256 only for constant-time comparison and an in-memory cache; stored passwords use the slow hash); `go/request-forgery` won't fix (the owner's own WEBHOOK_URL / PUBLIC_IP_URLS, https only); `go/cookie-secure-not-set` in web/viewer.go won't fix (the Viewer is plain http on 127.0.0.1).

## Environment notes

- Local sessions (Paul's machine): full git, `gh` and network.
- Cloud sessions (claude.ai): no tag pushes or releases; GitHub GraphQL blocked (use `gh api` REST, e.g. `gh api repos/PaulTizzone/droptrace/issues`); github.io and speed.cloudflare.com unreachable; package installs may be refused.

## Where things are

- `dev-docs/status.md`: where we are and what's next.
- `dev-docs/design/`: the design, one file per area (index in `dev-docs/README.md`).
- `dev-docs/testing-machines.md`: Paul's test machines.
- `docs/`: user documentation. `docs/building.md`: builds, releases, repository layout.
