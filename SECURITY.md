# Security policy

## Reporting a vulnerability

Please report security problems privately, not in a public issue: use GitHub's **Report a vulnerability** button on the [Security tab](https://github.com/PaulTizzone/droptrace/security/advisories/new). Include what you found, how to reproduce it, and the version or commit.

Fixes are released as soon as they're ready, and the advisory is published with credit to you unless you'd rather not be named.

## Supported versions

Only the latest release is supported. DropTrace is in beta: releases before v1.0 are for testing.

## What to know first

- **DropTrace is 100% AI-written** and so far reviewed only by AI (see the README's AI disclosure). No person has reviewed the code, including the parts that run elevated: the Windows service and MSI custom actions, `install-update`, [automatic updates](docs/automatic-updates.md) (off unless you turn them on), the pkexec helper on Linux and the install scripts. Review them before deploying it anywhere that matters.
- Releases aren't code-signed yet. Check downloads against their signed build provenance ([how](docs/SIGNING.md#build-provenance)) or the release's `SHA256SUMS`, which is signed with DropTrace's release key ([docs/SIGNING.md](docs/SIGNING.md#signed-checksums)).
- How DropTrace measures up against the Essential Eight and other baselines, edition by edition, is in [docs/security-baselines.md](docs/security-baselines.md).
- For locked-down and managed deployments, see [docs/hardening.md](docs/hardening.md). Deliberate limitations, and ones not fixed yet (the scripts and RMM scripts are on hold for a rewrite), are in [docs/known-limitations.md](docs/known-limitations.md): please check there before reporting one.
