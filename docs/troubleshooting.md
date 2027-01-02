# Troubleshooting

Short fixes for problems seen on installed systems. Each section says what you'll see and what to do. The [Wiki's Troubleshooting page](https://github.com/PaulTizzone/droptrace/wiki/Troubleshooting) has the causes and more detail. Problems specific to one edition are in its guide: [Server](server.md#troubleshooting), [Windows](windows.md), [Viewer](viewer.md).

## Docker: the container stops with "permission denied" on `/data`

**You see** (in `docker logs droptrace`, and the container stops straight away):

```
droptrace: error: can't use LOG_DIR /data/default: mkdir /data/default: permission denied
```

**Cause:** a `./data` folder (or `./data/<profile>/`) that you made yourself, or log files you copied in, belong to your user. The container's root has no right to write to another user's files.

**Fix:** make the folder owned by root, then start again:

```bash
docker compose down
sudo chown -R root:root ./data
docker compose up -d
```

On TrueNAS, set the dataset's owner to `root` instead ([guide](truenas.md#open-it)).

Or delete the empty folder and let Docker make it (`rmdir ./data`). Make profile folders and copy log files in with `sudo` (`sudo mkdir -p data/work`, `sudo cp ...`) so they're root's from the start. Why the container runs as root: [Known limitations](known-limitations.md#docker-needs-host-networking-and-runs-as-root-inside-by-default). Running it [as another user](docker.md#running-as-another-user) instead, the folder belongs to that user: `sudo chown -R 1000:1000 ./data`.

## Docker: the container restarts, or an export stops, on a long report

**You see:** the page stops answering while a long period opens and `docker ps` shows the container has just started, or `docker exec droptrace droptrace export …` ends with nothing made (exit code 137).

**Why:** the report needed more memory than the container may use, so the system stopped it. `docker inspect -f '{{.State.OOMKilled}}' droptrace` says `true`. Nothing is recorded until it starts again.

**Fix:** raise `mem_limit` in `docker-compose.yml` to `1g`, then `docker compose up -d`. 256 MB is enough for a month on a connection with hundreds of dropouts a day, and `1g` for three. Versions before v0.10.0-beta need more than that, so update first.

## Docker: "can't open an ICMP socket" as another user

**You see** (in `docker logs droptrace`, with `user:` set in `docker-compose.yml`): `can't open an ICMP socket: ... let this user's group use ping sockets`.

**Fix:** the host doesn't let that group use ping sockets. Allow it (1000 being the group in `user:`), then start again:

```bash
echo 'net.ipv4.ping_group_range = 1000 1000' | sudo tee /etc/sysctl.d/90-droptrace.conf
sudo sysctl --system
docker compose up -d
```

Or run it as root (comment `user:` out again). More: [Wiki](https://github.com/PaulTizzone/droptrace/wiki/Troubleshooting#docker-cant-open-an-icmp-socket-as-another-user).

## Every TLS check fails with "certificate not trusted"

**You see** `TLS` lines in the raw log with `handshake failed (certificate not trusted)` for every address, and **TLS failing** events, while the TCP checks work.

**Cause:** something between this computer and the internet presents its own certificate (a firewall or proxy that inspects HTTPS, common on work networks), and this computer doesn't trust its issuer. `certificate expired or not yet valid` on every check usually means the computer's clock is wrong (the `CLOCK` line says whether it's synchronised).

**Fix:** if the inspection is meant to be there, add its certificate to the system's trusted certificates (DropTrace uses the system's), or set `TLS_CHECKS` to addresses it leaves alone, or turn the checks off (`TLS_EVERY=0`). More: [Wiki](https://github.com/PaulTizzone/droptrace/wiki/Troubleshooting#every-tls-check-fails-with-certificate-not-trusted).

## "Your usual DNS server failing" stays on with a network adapter picked

**You see** the warning all the time in v0.8.0-beta and earlier, though websites open, with `INTERFACE` (Settings → Network adapter) set, and `cat /etc/resolv.conf` showing a `nameserver` that starts with `127.`.

**Fix:** set Network adapter to Automatic, or update to a later version. DropTrace was sending the lookup out through the adapter, which can't reach a DNS server on the computer itself. More: [Wiki](https://github.com/PaulTizzone/droptrace/wiki/Troubleshooting#your-usual-dns-server-failing-stays-on-with-a-network-adapter-picked).

## OpenRC (Alpine): the service runs, but nothing is recorded

**You see:** `droptrace status` says `Service: running` but `Monitor: not recording right now`, in v0.12.0-beta and earlier, on Alpine, Gentoo or Artix with OpenRC.

**Cause:** the service couldn't make its own output log in `/var/log`.

**Fix:** update to a later version (run `install.sh` again). To repair an older one without updating: [Wiki](https://github.com/PaulTizzone/droptrace/wiki/Troubleshooting#openrc-alpine-the-service-runs-but-nothing-is-recorded).

## Linux desktop app: "This account can't read DropTrace's logs yet"

**You see** a grey tray icon and an empty dashboard with "can't read DropTrace's logs yet" or "Log out and back in to see DropTrace's logs".

**Cause:** the app reads the logs through the `droptrace-logs` group. The install adds only the account that ran it, and a group added to an account only takes effect when it next logs in.

**Fix:** press **Give access** in the app (an administrator's password), or run `sudo droptrace logs-access` from that account. Then log out and back in once (or restart). Details: [Wiki](https://github.com/PaulTizzone/droptrace/wiki/Troubleshooting#linux-desktop-app-this-account-cant-read-droptraces-logs-yet).

## Linux desktop app: "no password prompt could be shown"

**You see** it when saving, starting or stopping the service, or updating. In v0.12.0-beta and earlier it says "the administrator prompt was cancelled" at once, though no prompt appeared.

**Cause:** polkit asks for the password through an agent, a small program the desktop starts when you log in. Some minimal desktops and window managers don't start one, and an app started over SSH or from another account's terminal can't use yours.

**Fix:** open DropTrace from the application menu. If it still says so, set up a polkit agent, or run the command in the message in a terminal. Details: [Wiki](https://github.com/PaulTizzone/droptrace/wiki/Troubleshooting#linux-desktop-app-no-password-prompt-could-be-shown).

## Linux desktop app: Install update says "the downloaded program won't run on this machine"

**You see** it after typing the administrator's password, and DropTrace stays on the old version.

**Cause:** in v0.5.1-beta and earlier, the desktop app's updater refused its own download when started through the password prompt. Nothing is changed.

**Fix:** update once in a terminal: `sudo droptrace update`. Later versions update from the app again. Details: [Wiki](https://github.com/PaulTizzone/droptrace/wiki/Troubleshooting#linux-desktop-app-install-update-says-the-downloaded-program-wont-run-on-this-machine).

## An automatic update failed

**What you see:** the alert or system log line `UPDATE FAILED … (automatically)`, and Settings → Updates says a version "failed to install".

**Cause:** the line says: the download failed three times in a row, it didn't pass its check against the signed `SHA256SUMS`, the installer stopped, or the monitor wasn't recording afterwards.

**Fix:** run `sudo droptrace update` (Windows: as administrator) and read what it says, then `droptrace status`. That release isn't tried again by itself, except after a failed download; the next one is. If it failed its check, don't install it by hand from anywhere else: wait for the next release. Where to look for each cause: [Wiki](https://github.com/PaulTizzone/droptrace/wiki/Troubleshooting#an-automatic-update-failed).

## An automatic update never installs

**Cause:** it's waiting, and `droptrace status` says for what. Most often an incident is open: an update never interrupts one, however long it lasts. Or the release is held back, is younger than `UPDATE_DELAY`, or the monitor is stopped.

**Fix:** run `sudo droptrace update` yourself. If Settings says automatic updates aren't available, it says why and what to use instead ([Automatic updates](automatic-updates.md)).

## 0% uptime, or a dropout hours long, on a computer that sleeps

**You see** a very low uptime over a day or more, while the last hours are near 100%, and one dropout about as long as the computer slept.

**Cause:** in v0.8.0-beta and earlier, a dropout still going when the computer went to sleep carried on until it woke up.

**Fix:** update. The logs were right, so reports on those days are corrected as well. Details: [Wiki](https://github.com/PaulTizzone/droptrace/wiki/Troubleshooting#0-uptime-or-a-dropout-hours-long-on-a-computer-that-sleeps).

## A LAN address never answers

**You see** `droptrace check` say a LAN address "didn't answer 3 pings", or its box on the dashboard's path stays red, for an address in `LAN_ADDRESSES`.

**Cause:** not every router passes traffic to a modem's own address. A modem's management address is usually on a network of its own, which the router may not route to; some routers reach it, some need a setting or a route, and some can't. A bridged modem may not answer pings at all.

**Fix:** from the same computer, open the address in a browser (`http://` and the address): if that doesn't load either, the router doesn't pass the traffic. Look in the router's settings for access to the modem's address; otherwise take it out of `LAN_ADDRESSES`. An address that wasn't answering reliably before a dropout plays no part in its verdict. Details: [Wiki](https://github.com/PaulTizzone/droptrace/wiki/Troubleshooting#a-lan-address-never-answers).

## Ookla: Settings or `droptrace check` says it can't use Ookla's Speedtest CLI

**You see** "from winget isn't used", "can be changed by …", "isn't Ookla's Speedtest CLI", or "isn't installed" just after you installed it.

**Cause:** DropTrace runs the CLI only from fixed places that only administrators can change. winget's copy gives the installing account full control (and each `winget upgrade` does it again); Fedora's own `speedtest` package is another program; Settings keeps its answer for up to a minute.

**Fix:** install it as the Wiki's [Installing Ookla Speedtest CLI](https://github.com/PaulTizzone/droptrace/wiki/Installing-Ookla-Speedtest-CLI) shows for your system (on Windows, the zip, not winget; on Fedora, the download, after `sudo dnf remove speedtest`). Just installed: press **Check again** in Settings, Speed test. Details: [Wiki](https://github.com/PaulTizzone/droptrace/wiki/Troubleshooting#ookla-settings-or-droptrace-check-says-it-cant-use-ooklas-speedtest-cli).

## Windows: Clock says "unknown (Windows Time only runs while it syncs)"

**You see** it beside Clock in Details, or in `droptrace status`.

**Cause:** on most Windows desktops, Windows Time starts only to sync the clock and then stops. While it's stopped it can't say whether the clock is synchronised, so DropTrace says it doesn't know rather than guess. "Windows Time hadn't synchronised yet" is the same: it was checked just as Windows Time started, and is checked again 10 minutes later before DropTrace says the clock isn't synchronised.

**Fix:** nothing is wrong. To see it synchronised, sync once (Settings > Time & language > Date & time > **Sync now**); a clock that really isn't synchronised is shown in red and raises the "clock not synced" event. Details: [Wiki](https://github.com/PaulTizzone/droptrace/wiki/Troubleshooting#windows-clock-says-unknown-windows-time-only-runs-while-it-syncs).

## Email alerts: "the mail server refused the sign-in"

**You see** it from **Send a test**, `droptrace test-alert`, or an `ALERT failed` line in the events log.

**Cause:** most mail providers no longer take your normal password from another program. Gmail needs an app password; Outlook.com and Hotmail take no password at all (only OAuth, which DropTrace doesn't do), and Microsoft 365 turns it off by default from late December 2026.

**Fix:** Gmail: turn on 2-Step Verification, make an [app password](https://myaccount.google.com/apppasswords) and type it as the channel's password, with your full address as the user name. Outlook.com or Hotmail: send through another provider, a mail relay service or your own mail server instead, or use an ntfy channel. Each provider: [Wiki](https://github.com/PaulTizzone/droptrace/wiki/Troubleshooting#email-alerts-the-mail-server-refused-the-sign-in).

## Web page: two-step sign-in says "Wrong code"

The codes depend on the time: the machine running DropTrace and the phone must both be within about 30 seconds of the right time. `droptrace status` shows whether the machine's clock is synchronised; turn on automatic time on the phone. A code works once, so wait for the next one after a "was already used". Lost the phone? Sign in with a recovery code, or turn two-step sign-in off on the machine with `sudo droptrace web-mfa off` (an administrator's PowerShell on Windows; in Docker, take the `DT_WEB_TOTP_SECRET` and `DT_WEB_RECOVERY_CODES` lines out of `docker-compose.yml` and `docker compose up -d`), then set it up again. [Wiki](https://github.com/PaulTizzone/droptrace/wiki/Troubleshooting#web-page-two-step-sign-in-says-wrong-code).
