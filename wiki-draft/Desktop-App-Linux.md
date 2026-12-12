> [!WARNING]
> The Linux desktop app is new. GitHub Actions builds it, but it hasn't been run on a real desktop yet. Please report how it goes, especially on GNOME.

The desktop app is the [Windows desktop app](Windows) for Linux:

- **The `droptrace` service** does the monitoring, all the time, from boot, whether anyone's signed in or not. It's the same service the [CLI](https://github.com/PaulTizzone/droptrace/blob/main/docs/commands.md) and [server](Server) editions install.
- **A tray icon** shows how the connection is doing at a glance, and opens the **dashboard**: graphs, every dropout with a verdict on where the pings stopped, the logs, and exports. It's the server's web page, in its own window.
- **A Settings page** changes everything in `/etc/droptrace/`, and [profiles](Configuration#profiles) keep a laptop's networks apart. Saving asks for an administrator's password through your desktop's usual prompt (polkit).
- **No web server, no open ports** unless you turn the [web page](Server) on: Settings → **Web page**, or `install.sh --gui --server`, or `WEB_PORT`. The window reads the logs on this computer directly.

## Install

```bash
curl -fsSL https://raw.githubusercontent.com/PaulTizzone/droptrace/main/install.sh | sudo sh -s -- --gui
```

This installs the service (`/usr/local/bin/droptrace`, running as the `droptrace` user: see [server: supported systems](Server#supported-systems)) and the desktop app (`/usr/local/bin/droptrace-gui`), then runs `droptrace desktop-install`, which adds you (the user who ran sudo) to the `droptrace-logs` group, so the dashboard can read the logs and ask for speed tests (log out and back in once; not with `LOGS_READABLE_BY=admins`, where only root can), and adds:

| What | Where |
|---|---|
| Applications menu entry ("DropTrace", with a **Settings** action) | `/usr/share/applications/io.github.paultizzone.DropTrace.desktop` |
| Tray icon at sign-in, for everyone | `/etc/xdg/autostart/io.github.paultizzone.DropTrace.desktop` |
| The admin prompt for saving settings and controlling the service | `/usr/share/polkit-1/actions/io.github.paultizzone.droptrace.policy` |
| Icons | `/usr/share/icons/hicolor/{scalable,48x48,128x128}/apps/io.github.paultizzone.DropTrace.*` |

Prebuilt for x86-64 and ARM64. On other CPUs, [build it yourself](https://github.com/PaulTizzone/droptrace/blob/main/docs/building.md).

**Other people on the same computer** need to join the `droptrace-logs` group to see the dashboard: `sudo usermod -aG droptrace-logs <their user name>`, then they log out and in. Without it the window opens but shows no data.

### Libraries it needs

GTK 3, WebKitGTK 4.1 and Ayatana AppIndicator. Most desktops have the first two already. If any are missing, the installer stops and says so; install them, then run it again:

| Distro | Command |
|---|---|
| Debian, Ubuntu, Mint, Pop!_OS | `sudo apt install libgtk-3-0 libwebkit2gtk-4.1-0 libayatana-appindicator3-1` |
| Fedora | `sudo dnf install gtk3 webkit2gtk4.1 libayatana-appindicator-gtk3` |
| Arch, Manjaro, EndeavourOS, CachyOS | `sudo pacman -S gtk3 webkit2gtk-4.1 libayatana-appindicator` |
| openSUSE | `sudo zypper install libgtk-3-0 libwebkit2gtk-4_1-0 libayatana-appindicator3-1` |

Saving settings also needs `pkexec`, which comes with polkit (installed on practically every desktop).

## Desktop environments

The window works everywhere GTK does, on X11 and Wayland. The **tray icon** uses the standard StatusNotifierItem / AppIndicator protocol, which desktops support differently:

| Desktop | Tray icon |
|---|---|
| **KDE Plasma** | Works as it is. |
| **Cinnamon**, **MATE**, **Budgie**, **LXQt** | Works as it is. |
| **XFCE** | Works with the **Status Tray Plugin** on the panel (Panel → Add New Items → Status Tray Plugin). Most distros' XFCE has it already. |
| **GNOME** (Fedora, Arch, Debian, CachyOS GNOME...) | GNOME has no tray by default. Install the **AppIndicator and KStatusNotifierItem Support** extension: `gnome-shell-extension-appindicator` from your distro, or from extensions.gnome.org, then log out and in. |
| **Ubuntu** (GNOME) | Works as it is: Ubuntu ships the AppIndicator extension. |
| **Sway, Hyprland** and other compositors | Needs a bar with a tray, e.g. Waybar with its `tray` module. |

**Without a tray**, the app still works: it opens the dashboard window when you start it, and closing the window quits it (with a tray, closing the window keeps the icon). The service keeps monitoring either way.

## Using it

**Click** the tray icon (or open **DropTrace** from the applications menu) for the menu:

- **Open dashboard** and **Settings**
- **Save PDF report, last 24 hours** and **Save evidence ZIP, last 7 days**, saved wherever you choose
- **Open logs folder**
- **Profiles**: tick the one to monitor ([profiles](Configuration#profiles); asks for an administrator)
- The **service** state, with **Start**, **Stop** or **Restart** (these ask for an administrator)
- **Check for updates now**, or **Update available** once there's a new release: it installs it after an administrator's password, then opens again ([updating](Updating-and-Uninstalling))
- **Quit**: closes only the app; the service keeps monitoring

The icon's shape and colour show the state: green pulse for connected, amber jagged pulse for degraded, red flat line for down, grey dots for stopped or no data. The top line of the menu says it in words. Events at `NOTIFY_SEVERITY` or worse (medium unless changed) show as desktop notifications, if `notify-send` is installed: see [Alerts](Dashboard-and-Exports#alerts).

Only one copy runs per person: starting it again just brings up the dashboard. `droptrace-gui --settings` opens straight on Settings; `--background` starts in the tray only (the autostart entry uses this).

The dashboard and the Settings page are the same as on Windows: see [Dashboard, exports and alerts](Dashboard-and-Exports) and [Windows: Settings](Windows#settings).

## Saving settings

**Anyone can look and try changes; saving needs an administrator.** Save shows your desktop's password prompt (polkit). After an administrator's password, `droptrace-gui` runs once as root (through `pkexec`) to write only the lines you changed in `/etc/droptrace/` and restart the service. The app itself never runs as root. The same goes for starting and stopping the service, running a cleanup, saving a baseline, changing profiles, and installing an update (`droptrace update`, which downloads and checks the release itself). The speed test needs no password: the app asks the service, which runs it and saves it (see [Speed test](Dashboard-and-Exports#speed-test)). The password is asked for every time, and run through `pkexec` the program does only those things, on a profile in `/etc/droptrace/profiles/`.

The prompt is the policy `io.github.paultizzone.droptrace.admin`. Like any polkit action, an administrator can change who's allowed (e.g. no password for one user) with a rule in `/etc/polkit-1/rules.d/`.

Without the app, the same change from a terminal is `sudo droptrace set KEY=value`.

## User mode (for the Flatpak)

The Flatpak (coming after v1.0) runs the desktop app in **user mode**, as you rather than as a system service. You can try it now with `DT_USER_MODE=1 droptrace-gui`:

- Settings live in `~/.config/droptrace/profiles/<profile>/` and logs in `~/.local/state/droptrace/<profile>/` (in a Flatpak, the app's own folders). Profiles work the same, without admin prompts.
- The app runs the monitor itself while it's open, and saves settings without an admin prompt. The tray menu's Start, Stop and Restart act on it.
- It pings without special rights through the kernel's "ping sockets" (`net.ipv4.ping_group_range`, on by default on Fedora, Ubuntu and Arch). Those can't see traceroute replies, so there are no traceroutes or hop monitoring in user mode: targets and your router are still pinged, and verdicts are less precise.
- If a system service is running and the app can see its live status, the app shows that instead of monitoring twice (its settings then need `sudo droptrace set`).
- In a Flatpak it asks once to start with your desktop (the Background portal); your desktop's settings can change that later.
- [Ookla's Speedtest CLI](Dashboard-and-Exports#ookla-speedtest), if you've installed it, runs as you, with the acceptance you gave by running `speedtest` once. Not in a Flatpak, which can't include it.

## Removing it

`sudo droptrace desktop-uninstall` removes the desktop app and leaves the service running. `sudo droptrace uninstall` removes everything (the desktop app too); add `--purge` to delete the config and logs.


---
_The short version is in the repository: [docs/gui-linux.md](https://github.com/PaulTizzone/droptrace/blob/main/docs/gui-linux.md)._
