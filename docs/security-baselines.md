# Security baselines

> [!NOTE]
> **Placeholder.** This page hasn't been written yet. It will set out how DropTrace measures up against common cybersecurity baselines. Until then, see [Hardened and managed installs](hardening.md) for the settings and facts a managed deployment needs.

DropTrace is free and built at no cost (see the notice in the [README](../README.md)), so it doesn't meet every control a baseline expects. This page will say, for each baseline: which controls apply to DropTrace, which parts of DropTrace meet them, which it fails, and why.

## How to read this page

Each control will be marked:

| Mark | Meaning |
|---|---|
| 🟢 Met | DropTrace meets the control as it ships, or with a documented setting. |
| 🟡 Not met, workaround | DropTrace doesn't meet it, but there's a workaround (for example, your organisation signs the release itself). The workaround is given. |
| 🔴 Not met, no workaround | DropTrace doesn't meet it and nothing short of changing DropTrace would. Says "No workaround". |
| Not applicable | The control doesn't apply to software like DropTrace. |

Every row will carry a brief explanation of why, and say which editions and parts it covers (the programs, the MSI, the scripts, the RMM script, the web page, Docker).

## Baselines

### ASD Essential Eight

To be written: each of the eight strategies at maturity levels 1 to 3.

### ASD Information Security Manual (ISM)

To be written: the controls that apply to third-party software (application development and hardening).

### CIS Critical Security Controls

To be written: the safeguards that apply to installed software.

### NIST Secure Software Development Framework (SP 800-218)

To be written.

### OWASP ASVS (the web page)

To be written: the server edition's web page.

### Supply chain (SLSA, OpenSSF Scorecard)

To be written.

## Summary

To be written: one table of every 🟡 and 🔴 control, with its workaround or "No workaround".
