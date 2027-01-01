# Code signing

Releases are **not code-signed yet**. Windows shows a SmartScreen warning
("Windows protected your PC") for an unsigned program downloaded in a browser:
choose **More info → Run anyway**. Installs pushed by an RMM agent (NinjaOne and
others) aren't affected, because SmartScreen only checks files downloaded in a
browser. Check any download against the release's signed `SHA256SUMS`
([below](#signed-checksums)), or against its signed build provenance, which proves it was built by this
repository's build workflow from the tagged source ([below](#build-provenance)).
Releases are also immutable, so their files can't be swapped after publishing,
and `gh release verify-asset vX.Y.Z FILE --repo PaulTizzone/droptrace` checks a
download against GitHub's signed list of the release's files.
That's not the same as code signing: Windows and application control don't
read it.

## Build provenance

Every release file and the Docker image carry provenance signed with Sigstore:
which workflow built them, from which commit. They're built, and the
provenance signed, in workflows used for nothing else (`build-release.yml` and
`build-image.yml`), and the signing runs in a job of its own that the build
steps can't reach (SLSA Build L3). With the [GitHub CLI](https://cli.github.com):

```bash
gh attestation verify FILE --repo PaulTizzone/DropTrace \
  --signer-workflow PaulTizzone/DropTrace/.github/workflows/build-release.yml
gh attestation verify oci://ghcr.io/paultizzone/droptrace:<version> --repo PaulTizzone/DropTrace \
  --signer-workflow PaulTizzone/DropTrace/.github/workflows/build-image.yml
```

Type `PaulTizzone/DropTrace` exactly so: `--signer-workflow` minds the capitals.
Releases up to v0.10.0-beta were built before this (Build L2): leave
`--signer-workflow` out for those. `SHA256SUMS.sig` has no provenance: it's
made after the build, and is a signature itself.

## Signed checksums

Each release's `SHA256SUMS` is signed with DropTrace's release key (ECDSA
P-256), as `SHA256SUMS.sig`. `install.sh`, `install.ps1` and the Windows app's
**Install update** check the signature before they trust the checksums, and
stop if it's missing or wrong (`install.sh` needs `openssl` for this). It covers
`release.json` too, which tells an installed version which releases fixed a
security issue ([update checks](updating.md#update-checks)). To check a
download by hand:

```bash
curl -fsSLO https://raw.githubusercontent.com/PaulTizzone/droptrace/main/cmd/droptrace/release-key.pem
openssl dgst -sha256 -verify release-key.pem -signature SHA256SUMS.sig SHA256SUMS
sha256sum -c --ignore-missing SHA256SUMS
```

The public key is `cmd/droptrace/release-key.pem`, built into the program and
copied into both installers (a test checks they match). The private key is the
secret `RELEASE_SIGNING_KEY` of the repository's `release` environment, which
only the publish job in `release.yml` uses, and only after Paul approves the
run. So a stolen GitHub token can't publish a release the updater or the
installers will accept.

**Setting it up** (done once; Settings → Environments):

1. Make the key pair (the private key never goes in the repository):
   `openssl genpkey -algorithm EC -pkeyopt ec_paramgen_curve:P-256 -out droptrace-release.key`,
   then `openssl pkey -in droptrace-release.key -pubout -out cmd/droptrace/release-key.pem`.
2. **New environment** named `release`. Tick **Required reviewers** and add
   yourself; leave **Prevent self-review** off. Under **Deployment branches
   and tags**, choose **Selected branches and tags** and add the branch `main`
   and the tag pattern `v*`.
3. Add the private key as the environment's secret:
   `gh secret set RELEASE_SIGNING_KEY --env release --repo PaulTizzone/droptrace < droptrace-release.key`.
4. Keep a copy offline (a password manager or a USB stick in a drawer) and
   delete the file from the computer.

**Changing the key.** Planned: in one release, add the new public key to
`release-key.pem` after the current one (the program then trusts either);
in the next, make it the only key there and in both installers, and replace
the secret. If the key is lost or leaked, make a new one at once: Windows apps
from before the change can't check the new releases, so they need the next
MSI installed by hand. Say so in the release notes.

## What signing would and wouldn't do

- It shows a named publisher instead of "Unknown publisher" in the UAC prompt,
  and fewer EDR/antivirus tools look twice at a new service that sends pings.
- It does **not** make SmartScreen go quiet straight away. Since 2024 even EV
  certificates start with no reputation; it builds up as more people download
  the signed files.

## The plan

1. **SignPath Foundation** (free for open-source projects). The GPLv3 is
   OSI-approved, and the builds already happen in GitHub Actions from the public
   source, which SignPath requires. Their other conditions: a manual approval
   for every release, MFA on the GitHub and SignPath accounts, a code signing
   policy section on the README, and an existing release to apply with.
   Apply at https://signpath.org once v1.0.0 is out.
2. When approved, add the signing step in `.github/workflows/build-release.yml` (the
   placeholder step marks the spot) and set the repository variable
   `SIGNING_ENABLED=true`. Sign the two `.exe` files before `wix build` (`WebView2Loader.dll`
   is already signed by Microsoft), then sign the MSIs.
   Then set `releasePublisher` in `cmd/droptrace/authenticode_windows.go` to the
   certificate's publisher name: the desktop app's updater (`install-update`)
   then refuses an MSI that isn't signed by it.
3. Alternatives if SignPath isn't a fit: Microsoft Artifact Signing (formerly
   Trusted Signing, about US$10/month; open to Australian organisations since
   July 2026, individuals not confirmed), or a traditional certificate on a
   hardware token or cloud HSM.
