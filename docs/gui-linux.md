# Desktop app (Linux)

> [!WARNING]
> The Linux desktop app is new. GitHub Actions builds it, but it hasn't been run on a real desktop yet. Please report how it goes, especially on GNOME.

The desktop app is the [Windows desktop app](windows.md) for Linux: the `droptrace` **service** monitors from boot (the same one the [CLI](commands.md) and [server](server.md) install), a **tray icon** shows the state and opens the **dashboard window** (the server's page in its own window), and a **Settings page** edits `/etc/droptrace/`, asking for an administrator's password through polkit when you save. No ports are open unless you turn on the [web page](server.md).

> **More detail:** the [Desktop app (Linux) page in the Wiki](https://github.com/PaulTizzone/droptrace/wiki/Desktop-App-Linux) lists every file the installer adds, the saving and polkit details, and user mode.

## Install

```bash
curl -fsSL https://raw.githubusercontent.com/PaulTizzone/droptrace/main/install.sh | sudo sh -s -- --gui
```

This installs the service and the app (`/usr/local/bin/droptrace-gui`), adds you to the `droptrace-logs` group (so the dashboard can read the logs: log out and back in once), and adds an applications menu entry, tray autostart, the polkit prompt and icons. Prebuilt for x86-64 and ARM64; on other CPUs, [build it yourself](building.md). Other people on the computer press **Give access** in the app (an administrator types their password), or run `sudo droptrace logs-access` from their own account; then they log out and back in once.

**Libraries:** GTK 3, WebKitGTK 4.1 and Ayatana AppIndicator, plus `pkexec` for saving. If any are missing the installer stops and says so.

| Distro | Command |
|---|---|
| Debian, Ubuntu, Mint, Pop!_OS | `sudo apt install libgtk-3-0 libwebkit2gtk-4.1-0 libayatana-appindicator3-1` |
| Fedora | `sudo dnf install gtk3 webkit2gtk4.1 libayatana-appindicator-gtk3` |
| Arch, Manjaro, EndeavourOS, CachyOS | `sudo pacman -S gtk3 webkit2gtk-4.1 libayatana-appindicator` |
| openSUSE | `sudo zypper install libgtk-3-0 libwebkit2gtk-4_1-0 libayatana-appindicator3-1` |

## Desktop environments

The window works everywhere GTK does (X11 and Wayland). The **tray icon** depends on the desktop:

| Desktop | Tray icon |
|---|---|
| KDE Plasma, Cinnamon, MATE, Budgie, LXQt, Ubuntu | Works as it is. |
| XFCE | Needs the **Status Tray Plugin** on the panel (most distros have it). |
| GNOME (Fedora, Arch, Debian, CachyOS...) | No tray by default: install the **AppIndicator and KStatusNotifierItem Support** extension (`gnome-shell-extension-appindicator`), then log out and in. |
| Sway, Hyprland and others | Needs a bar with a tray, e.g. Waybar's `tray` module. |

Without a tray the app still works: it opens the dashboard window, and closing the window quits it. The service keeps monitoring either way.

## Using it

Click the tray icon (or open **DropTrace** from the applications menu) to open the dashboard and Settings, save a PDF or evidence ZIP, open the logs folder, switch [profiles](configuration.md#profiles), start/stop/restart the service (administrator prompt), check for updates ([updating](updating.md)) or quit (only the app; the service keeps monitoring). The icon's shape and colour show the state, as on [Windows](windows.md#the-tray-icon-and-dashboard). Events at `NOTIFY_SEVERITY` or worse show as notifications if `notify-send` is installed ([Alerts](dashboard.md#alerts)). `droptrace-gui --settings` opens on Settings; `--background` starts in the tray only.

**Saving settings:** anyone can look and try changes; saving needs an administrator. After the polkit password, `droptrace-gui` runs once as root through `pkexec` to write only the lines you changed and restart the service. The app itself never runs as root. Without the app: `sudo droptrace set KEY=value`.

## User mode (for the Flatpak)

The Flatpak (planned after v1.0) runs the app in **user mode**, as you rather than as a system service; try it now with `DT_USER_MODE=1 droptrace-gui`. Settings live under `~/.config/droptrace/` and logs under `~/.local/state/droptrace/`, with no admin prompts. It pings and traces through the kernel's ping sockets, which the system must allow your group to use (`sysctl net.ipv4.ping_group_range`; most distros allow every group). If a system service is running, the app shows that instead of monitoring twice. More: [Wiki](https://github.com/PaulTizzone/droptrace/wiki/Desktop-App-Linux#user-mode-for-the-flatpak).

## Removing it

`sudo droptrace desktop-uninstall` removes the app and leaves the service. `sudo droptrace uninstall` removes everything; add `--purge` to delete the config and logs.
