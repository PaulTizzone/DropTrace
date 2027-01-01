# Automatic updates

DropTrace can install its own updates: security fixes only, or every release, at a time you choose. It's **off** until you turn it on, and works for two kinds of install. Every other kind is updated by what installed it, which can also be put on a timer ([below](#everything-else)).

> **More detail:** the [Automatic updates page in the Wiki](https://github.com/PaulTizzone/droptrace/wiki/Automatic-Updates) has every step for each system, what the updater checks, and the system log's lines.

| Install | DropTrace updates itself | Otherwise |
|---|---|---|
| **Linux, with `install.sh`** or `droptrace install`, on systemd (server, desktop app, LXC containers) | **Yes** | |
| **Windows, with the MSI** or `install.ps1` | **Yes** | |
| Linux without systemd (OpenRC, runit, SysV) | No | [A cron job](#linux-without-systemd) |
| Windows, `droptrace.exe install` from the bare program or ZIP | No | [The MSI over it](windows.md#install), or [a scheduled task](#windows-without-the-msi) |
| Docker | No | [A timer on the host](#docker) |
| A package manager, Flatpak | No | That tool's own updates |
| A portable copy, the Viewer | No | Download the new one |

Settings → Updates shows which yours is, and why when it can't. An install from v0.12.0-beta or earlier can once it's been updated by hand to a later version.

**Before you turn it on:** an update is installed by root or SYSTEM with nobody watching. What makes that safe is DropTrace's release key and its owner's approval of each release. Releases [aren't code signed yet](known-limitations.md#the-desktop-apps-update-isnt-checked-for-a-publisher), and [no person has reviewed the code that runs elevated](../SECURITY.md). If you'd rather look first, leave this off and turn on [update checks](updating.md#update-checks), which only tell you.

## Turning it on

- **Desktop app:** Settings → Updates → **Automatic updates**, then **Save** (an administrator's OK).
- **Command line:** `sudo droptrace set UPDATE_AUTO=security` (Windows: an administrator prompt, without `sudo`).
- **While installing** a new one: `install.sh … UPDATE_AUTO=security`, or `msiexec /i DropTrace-….msi /qn UPDATE_AUTO=security`. The [Configurator](configurator.md) has them too.

It can only be changed on the computer itself: the web page shows these settings but can't save them, and an imported profile never brings them along.

| Setting | Default | |
|---|---|---|
| `UPDATE_AUTO` | `off` | `security`: only releases that fix a security issue on your platform. `all`: every release. |
| `UPDATE_WHEN` | `daily 03:00` | When to install: `now` (once found), `daily 03:00` or `weekly sun 03:00`, in the [logs' time zone](configuration.md#time-zone). It happens within the hour after. If the computer was off, soon after it's back. |
| `UPDATE_SECURITY_NOW` | `on` | Install a security update once it's found, not at `UPDATE_WHEN`. |
| `UPDATE_DELAY` | `3d` | How long a release must have been out (`0`, no wait, to `30d`), so a bad one can be noticed and replaced: the newest release that old is installed. Never delays a security update. |

It works whether or not `UPDATE_CHECK` is on. The settings used are the monitored profile's.

## What it does

A timer of its own (not the monitor, which has no right to install anything) wakes every hour and asks GitHub for releases at most every six hours. An update is the same as `droptrace update`: the download is checked against the release's signed `SHA256SUMS`. It also:

- **never interrupts anything.** It waits for an open incident, a speed test or a baseline measurement to end, however long that takes. A line that always has an incident open may never be updated: do it by hand.
- **never starts a monitor you've stopped.**
- **holds back a release it can't upgrade to safely**: one that changes a [file format](updating.md#what-an-update-changes) this version's files can't be read in, or whose `release.json` can't be checked. You get one alert, and install it by hand after reading its notes.
- **sees that the monitor is recording again** on the new version. If not, it starts it once more, then alerts you. A release that failed isn't tried again; the next one is.

The monitor stops for a few seconds (up to about 10 on Windows), which the logs show as a gap. On Windows the desktop app closes and isn't opened again; on Linux its window stays on the old version until you quit it and open it again.

## Seeing what it's doing

- **Settings → Updates** and `droptrace status` say what's next, when, and how the last one went.
- **The system log** has `UPDATE STARTED`, `UPDATED`, `UPDATE FAILED`, `UPDATE WAITING` and `UPDATE HELD` lines marked "automatically" ([all of them](logs.md#the-log-files)).
- **Events:** `EVENT_UPDATE_INSTALLED` (info), `EVENT_UPDATE_FAILED` (high) and `EVENT_UPDATE_HELD` (medium) go to your [alert channels](dashboard.md#alerts) as your rules say. If the monitor isn't running after an update, the updater sends the alert itself.

To run it now rather than within the hour: `sudo systemctl start droptrace-update`, or **Run** on **DropTrace automatic updates** in Windows' Task Scheduler.

**Turning it off:** `sudo droptrace set UPDATE_AUTO=off`, or **Off** in Settings. The timer is removed straight away; uninstalling removes it too.

**If one fails**, run `sudo droptrace update` yourself and read what it says ([Troubleshooting](troubleshooting.md#an-automatic-update-failed)).

## Everything else

These run an ordinary update on a timer you make. They don't know about `UPDATE_DELAY`, security-only or file formats, and don't wait for an incident to end. Before v1.0 a release can need settings or logs started again, so read the [changelog](../CHANGELOG.md) before automating one.

### Docker

The host updates a container, from outside it. Never give a container the Docker socket for this: that's root on the host. With systemd, in the folder your `docker-compose.yml` is in (here `/srv/droptrace`), as root:

```bash
cat > /etc/systemd/system/droptrace-docker-update.service <<'UNIT'
[Unit]
Description=Update the DropTrace container
After=network-online.target docker.service
Wants=network-online.target

[Service]
Type=oneshot
WorkingDirectory=/srv/droptrace
ExecStart=/usr/bin/docker compose pull --quiet
ExecStart=/usr/bin/docker compose up --detach
UNIT
cat > /etc/systemd/system/droptrace-docker-update.timer <<'UNIT'
[Unit]
Description=Update the DropTrace container every week

[Timer]
OnCalendar=Sun 03:00
RandomizedDelaySec=30min
Persistent=true

[Install]
WantedBy=timers.target
UNIT
systemctl daemon-reload && systemctl enable --now droptrace-docker-update.timer
```

Or with cron, one line in `/etc/cron.d/droptrace-update`:

```
0 3 * * 0 root cd /srv/droptrace && docker compose pull --quiet && docker compose up --detach
```

### Linux without systemd

As root, `crontab -e` and add (Sundays at 03:00):

```
0 3 * * 0 /usr/local/bin/droptrace update --yes
```

### Windows without the MSI

In an administrator PowerShell:

```powershell
$a = New-ScheduledTaskAction -Execute 'C:\Program Files\DropTrace\droptrace.exe' -Argument 'update --yes'
$t = New-ScheduledTaskTrigger -Weekly -DaysOfWeek Sunday -At 3am
$s = New-ScheduledTaskSettingsSet -StartWhenAvailable
Register-ScheduledTask 'Update DropTrace' -Action $a -Trigger $t -Settings $s -User SYSTEM -RunLevel Highest
```

### Many computers

From an RMM, either set `UPDATE_AUTO` (an MSI property on new installs, or `droptrace set` run as administrator), or leave it off and run `droptrace update --yes` on your own schedule, or deploy the new MSI. Use one of them, not two. Run as SYSTEM, `droptrace update` opens no window.
