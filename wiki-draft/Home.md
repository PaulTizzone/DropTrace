# DropTrace Wiki

DropTrace logs internet dropouts as evidence your ISP will accept: it watches your connection every second, records **where** the pings stopped, and turns it into a technical fault report. The short guides live in the [repository's `docs/` folder](https://github.com/PaulTizzone/droptrace/tree/main/docs); this Wiki has the longer explanations, every option and the troubleshooting.

> DropTrace is in active development and not ready for release. See the [README](https://github.com/PaulTizzone/droptrace#readme) for the AI disclosure, caution and cybersecurity notices.

## Start here

- **[Features](Features)**: everything it does.
- **[Editions](Editions)**: CLI, Server, Desktop app, Viewer and Scripts, what each includes, and which to pick.

## Install and run

- **[Server](Server)** (Linux service and web page) · **[Docker](Docker)**
- **[Windows](Windows)** (MSI, tray app, installer options) · **[Desktop app (Linux)](Desktop-App-Linux)**
- **[Scripts](Scripts)** (on hold)

## Use it

- **[Dashboard and exports](Dashboard-and-Exports)**: the tabs, the fault report and other downloads, alerts, speed test.
- **[Viewer](Viewer)**: look at logs from another computer, read-only.
- [Commands](https://github.com/PaulTizzone/droptrace/blob/main/docs/commands.md)

## Settings

- **[Configuration](Configuration)**: every setting, event rules, the baseline, profiles, where files go.
- [Configurator](https://github.com/PaulTizzone/droptrace/blob/main/docs/configurator.md): make the config files in your browser.

## Security

- **[Hardened and managed installs](Hardened-and-Managed-Installs)**: locked-down settings, every outbound connection, what it leaves on a machine, application control.
- **[Security baselines](Security-Baselines)**: Essential Eight, ISM, CIS, NIST, OWASP and more.

## Logs, updates and project

- [Logs and evidence](https://github.com/PaulTizzone/droptrace/blob/main/docs/logs.md) · [Log file format](https://github.com/PaulTizzone/droptrace/blob/main/docs/log-format.md)
- **[Updating and uninstalling](Updating-and-Uninstalling)**
- [Known limitations](https://github.com/PaulTizzone/droptrace/blob/main/docs/known-limitations.md) · [Testing status](https://github.com/PaulTizzone/droptrace/blob/main/docs/testing.md) · [Changelog](https://github.com/PaulTizzone/droptrace/blob/main/CHANGELOG.md)
- [Building and releasing](https://github.com/PaulTizzone/droptrace/blob/main/docs/building.md) · [Moving from network-trace](https://github.com/PaulTizzone/droptrace/blob/main/docs/migrating.md)
