# Docker

The [server edition](server.md) as a container: `ghcr.io/paultizzone/droptrace`, for amd64, arm64 and armv7 (about 8 MB).

**It needs a Linux host and host networking.** With Docker's default (bridge) networking the container would see Docker's gateway instead of your router, and the verdicts would be wrong. Docker Desktop (Windows, Mac) doesn't give containers the real network even in host mode, so use a Linux machine or VM.

> **More detail:** the [Docker page in the Wiki](https://github.com/PaulTizzone/droptrace/wiki/Docker) covers plain `docker run`, running a second profile, moving from before profiles, and image tags.

On TrueNAS SCALE, follow [its own guide](truenas.md) instead: it takes the same image as an app.

## Prerequisites

Docker Engine with the Compose plugin, on Linux. Arch and CachyOS: `sudo pacman -S --needed docker docker-compose && sudo systemctl enable --now docker`. Others: [docs.docker.com/engine/install](https://docs.docker.com/engine/install/).

## Quick start

```bash
mkdir droptrace && cd droptrace
curl -fsSLO https://raw.githubusercontent.com/PaulTizzone/droptrace/main/docker-compose.yml
read -rsp 'Password for the web page: ' p && printf "DROPTRACE_PASSWORD='%s'\n" "$p" > .env && chmod 600 .env && unset p
docker compose up -d
```

Then open `https://<host's IP>/` and accept the self-signed certificate once (`docker exec droptrace droptrace cert show` prints its fingerprint). Port 80 sends browsers on to it.

## Docker Compose (recommended)

Download [docker-compose.yml](../docker-compose.yml) (or make one with the [Configurator](configurator.md)), change its `environment:` section if you like, and give the web page a password in `.env` beside it (Compose won't start without one). The user name is `droptrace` (`DT_WEB_USER`). The `read` line above keeps the password out of your command line and shell history. The page is read-only until you turn on [speed tests and Settings](#speed-tests-and-settings-on-the-web-page); settings always change in `docker-compose.yml`.

## Settings and data

| | |
|---|---|
| Settings | `DT_` environment variables, e.g. `DT_TARGETS` (every setting in [Configuration](configuration.md)), or a read-only `/config` folder of the usual config files. Environment variables win. |
| Time zone | `TZ`, e.g. `Australia/Sydney`. Without it the container is UTC and warns ([Time zone](configuration.md#time-zone)). |
| Logs and data | `/data/<profile>/`: mount a folder or volume at `/data` so history survives updates. |
| Web password | `DT_WEB_PASSWORD` (hashed in memory, never saved) or `DT_WEB_PASSWORD_HASH`. |
| Two-step sign-in | `docker exec -it droptrace droptrace web-mfa setup --print` shows the secret for your authenticator app, asks for a code, then prints the recovery codes and two lines for `.env`. Turn on the `DT_WEB_TOTP_SECRET` and `DT_WEB_RECOVERY_CODES` lines in `docker-compose.yml` and `docker compose up -d`. To turn it off (a lost phone), take them out again. |
| Health | `droptrace healthcheck` every 30 seconds; `docker ps` shows `healthy`. |
| Security | Root inside the container by default, but every capability dropped except `NET_RAW` and `NET_BIND_SERVICE`, no-new-privileges, a read-only filesystem apart from `/data`, and memory, CPU and process limits ([why root](known-limitations.md#docker-needs-host-networking-and-runs-as-root-inside-by-default)). Or [as another user](#running-as-another-user), with no capabilities. |

## Speed tests and Settings on the web page

Off until you ask for it: uncomment `DT_WEB_SETTINGS: "on"` in `docker-compose.yml`, then `docker compose up -d`. Anyone signed in to the page can then:

- **run a speed test** from the Overview's card, with Cloudflare or your LibreSpeed server, and **Re-measure** the baseline;
- **see and try out the settings.** Nothing is saved, as a container's settings are its environment variables. Change what you like on the Settings page, use its **Test** buttons, then **Show the lines to copy** lists only what to add, replace or remove: as Compose lines, as names and values (for a form such as TrueNAS's or Portainer's), or as `docker run` options. They're used once the container starts again.

It needs the page's login: with `DT_WEB_NO_LOGIN` the page stays read-only. Secrets are never shown or typed there: the lines have a place for each, and its value goes in `.env`. Only the environment variable turns it on, not a `droptrace.conf` in `/config`.

## Running as another user

The container can run as a user of your own instead of its root, with no capabilities at all. It pings and traces through the kernel's ping sockets, so nothing is lost (#110). In `docker-compose.yml`:

1. Uncomment `user: "1000:1000"`, with the user and group IDs to run as (`id -u` and `id -g` for your own).
2. Give it the data folder: `sudo chown -R 1000:1000 ./data`.
3. Move the page off ports below 1024, which need root: `DT_WEB_PORT: "8443"` and `DT_WEB_REDIRECT_PORT: "8080"`. Open `https://<host's IP>:8443/`.
4. Check that the host lets that group use ping sockets: `sysctl net.ipv4.ping_group_range` must include the group ID. Most systemd distros allow every group (`0 2147483647`). If not, `echo 'net.ipv4.ping_group_range = 1000 1000' | sudo tee /etc/sysctl.d/90-droptrace.conf && sudo sysctl --system`.

Then `docker compose up -d`. Without step 4 the container stops with `can't open an ICMP socket` ([fix](troubleshooting.md#docker-cant-open-an-icmp-socket-as-another-user)).

## Profiles

Each container monitors one [profile](configuration.md#profiles): `default`, unless `DT_PROFILE` names another.

| | In the container | On the host (Compose) |
|---|---|---|
| Settings (optional) | `/config/profiles/<profile>/` | `./config/profiles/<profile>/` |
| Logs and data | `/data/<profile>/` | `./data/<profile>/` |

Profiles aren't made, switched or imported from inside a container (`/config` is read-only): set them up on the host, making folders and copying logs in with `sudo` (the container's root can't write to files your own user owns: [fix](troubleshooting.md#docker-the-container-stops-with-permission-denied-on-data)). A second profile at the same time is a second container using the same folders ([how](https://github.com/PaulTizzone/droptrace/wiki/Docker#profiles)). Ookla's Speedtest CLI isn't in the image (its licence doesn't allow it); Cloudflare and LibreSpeed work.

## Commands

```bash
docker exec droptrace droptrace status        # what it's doing right now
docker exec droptrace droptrace check         # every setting and where it came from
docker exec droptrace droptrace diagnostics add --condition rain --notes "..."   # a Diagnostics entry
docker exec -i droptrace droptrace diagnostics photo 1 - < lights.jpg              # a photo on entry 1
docker logs droptrace                         # its start-up messages
docker compose pull && docker compose up -d   # update to the latest version (DT_UPDATE_CHECK=on says when one is out, and alerts for a security fix)
```

To update by itself, run that last line on [a timer on the host](automatic-updates.md#docker). The container never updates itself, so `UPDATE_AUTO` does nothing here.
