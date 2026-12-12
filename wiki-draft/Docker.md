The [server edition](Server) as a container: `ghcr.io/paultizzone/droptrace`, for amd64, arm64 and armv7. It's about 8 MB: just the program and the CA certificates it needs for HTTPS.

**It needs a Linux host and host networking.** With Docker's default (bridge) networking, the container would see Docker's internal gateway instead of your router, and every traceroute would start with an extra hop, so the verdicts would be wrong. Host networking lets it see your real network, exactly as it would running directly on the machine. If it notices it's on Docker's bridge network, it writes a warning to the log. (Docker Desktop on Windows and Mac doesn't give containers the real network even in host mode, so use a Linux machine or VM.)

## Prerequisites

Docker Engine with the Compose plugin, on Linux:

| Distro | Command |
|---|---|
| Arch, CachyOS | `sudo pacman -S --needed docker docker-compose && sudo systemctl enable --now docker` |
| Fedora, Debian, Ubuntu and others | Docker's own packages: [docs.docker.com/engine/install](https://docs.docker.com/engine/install/) (they include `docker compose`) |

## Quick start

```bash
mkdir droptrace && cd droptrace
curl -fsSLO https://raw.githubusercontent.com/PaulTizzone/droptrace/main/docker-compose.yml
read -rsp 'Password for the web page: ' p && printf "DROPTRACE_PASSWORD='%s'\n" "$p" > .env && chmod 600 .env && unset p
docker compose up -d
```

## Docker Compose (recommended)

Download [docker-compose.yml](https://github.com/PaulTizzone/droptrace/blob/main/docker-compose.yml) into an empty folder (or make one with your settings in the [Configurator](https://github.com/PaulTizzone/droptrace/blob/main/docs/configurator.md)), change anything you want in its `environment:` section, and give the web page a password (Compose won't start without one) in a file named `.env` beside it: the `read` line above asks for it without showing it and saves it there, readable only by you, so it never appears on a command line or in your shell history (avoid a `'` in it). The user name is `droptrace` (`DT_WEB_USER`). To keep even that file free of the password, put its hash there instead: `DT_WEB_PASSWORD_HASH`, below.

Then open `https://<host's IP>/` and accept the self-signed certificate once (its fingerprint: `docker exec droptrace droptrace cert show`). It's made on first start and kept in `./data`. Port 80 sends browsers on to it.

## Or plain `docker run`

```bash
read -rsp 'Password for the web page: ' DT_WEB_PASSWORD && export DT_WEB_PASSWORD
docker run -d --name droptrace --restart unless-stopped \
  --network host --cap-drop ALL --cap-add NET_RAW --cap-add NET_BIND_SERVICE \
  --security-opt no-new-privileges --read-only --tmpfs /tmp \
  --memory 256m --cpus 1 --pids-limit 200 \
  -v "$PWD/data:/data" \
  -e TZ=Australia/Sydney -e DT_WEB_PORT=443 \
  -e DT_WEB_USER=droptrace -e DT_WEB_PASSWORD \
  ghcr.io/paultizzone/droptrace:latest
```

Then open `https://<host's IP>/`. With host networking the page is on the host's ports directly (there's no `-p` mapping). If something on the host already uses 443 or 80, set `DT_WEB_PORT` or `DT_WEB_REDIRECT_PORT` to another port. For plain HTTP: `-e DT_WEB_TLS=off -e DT_WEB_PORT=80`. More: [HTTPS](Server#https), [lockout](Server#security).

## Settings and data

| | |
|---|---|
| Settings | Environment variables named `DT_` plus the setting, e.g. `DT_TARGETS`, `DT_WEBHOOK_URL` (every setting in [Configuration](Configuration)). Or mount a folder read-only at `/config` (`-v "$PWD/config:/config:ro"`) holding each profile's `droptrace.conf`, `events.conf`, `report.conf` and `secrets.conf`, the same files every edition uses, in `config/profiles/<profile>/`. Environment variables win over the files. |
| Time zone | `TZ`, e.g. `TZ=Australia/Sydney`. The image has the time zone data built in. Without `TZ` (or `DT_TIMEZONE`) the container is UTC, and it warns at start ([Time zone](Configuration#time-zone)). |
| Logs and data | `/data/<profile>/`, e.g. `./data/default/`. Mount a folder or volume at `/data` so the history survives updates. They're the same files every edition writes, so you can copy a profile's folder to or from a server or desktop install. |
| Web password | `DT_WEB_PASSWORD` may be the password itself: it's hashed in memory when the container starts and never written down. Or give only its hash, as `DT_WEB_PASSWORD_HASH`, made with `docker run --rm -it ghcr.io/paultizzone/droptrace web-password --print` (it asks for the password and prints the hash), or put it in a mounted `secrets.conf`. |
| Health | Docker's health check runs `droptrace healthcheck` every 30 seconds; `docker ps` shows `healthy`. |
| Security | The container's root, but with every capability dropped except `NET_RAW` and `NET_BIND_SERVICE`, no way to gain more, a read-only filesystem apart from `/data`, and limits on memory (256 MB), CPU (one core) and processes (all set in `docker-compose.yml`). Why not another user: [Known limitations](https://github.com/PaulTizzone/droptrace/blob/main/docs/known-limitations.md#docker-needs-host-networking-and-runs-as-root-inside). |

## Profiles

Each container monitors one [profile](Configuration#profiles): `default`, unless `DT_PROFILE` names another. The folders are the same as on every other install, under `/config` and `/data`:

| | In the container | On the host (Compose) |
|---|---|---|
| Settings (optional) | `/config/profiles/<profile>/` | `./config/profiles/<profile>/` |
| Logs and data | `/data/<profile>/` | `./data/<profile>/` |
| Web page certificate (one for every profile) | `/data/web-cert.pem`, `web-key.pem` | `./data/` |

A profile needs no settings files: `DT_PROFILE` alone is enough. Profiles aren't made or switched from inside a container, as `/config` is read-only: make a profile's folder on the host instead. `droptrace import` doesn't work in a container either: to bring in a [Viewer export](Viewer#make-a-viewer-export) from another computer, unzip it on the host, its `config/` files into `./config/profiles/<profile>/` and its `logs/` files into `./data/<profile>/`, then start a container with that `DT_PROFILE`. `docker exec droptrace droptrace profile list` lists them. There's no [wrong-network warning](Configuration#profiles) in Docker.

The speed test uses Cloudflare or LibreSpeed: [Ookla's Speedtest CLI](Dashboard-and-Exports#ookla-speedtest) isn't in the image, as its licence doesn't let DropTrace include it.

**Another profile at the same time** (for example a second connection on another network card, with `DT_INTERFACE`) is another container using the same two folders. In `docker-compose.yml`, copy the whole `droptrace:` service below itself and rename the copy (`droptrace-work:`, with `container_name: droptrace-work`). In the copy's `environment:`, add `DT_PROFILE: "work"` and give its page other ports (`DT_WEB_PORT: "8443"` and `DT_WEB_REDIRECT_PORT: "0"`), or none (`DT_WEB_PORT: "0"`).

**From before profiles** (the withdrawn test releases before v0.4.0-beta), the logs were at the top of `./data`, and a mounted config at `/config/droptrace.conf`. They aren't moved or read; the log says so when the container starts. To keep them with the `default` profile:

```bash
docker compose down
sudo mkdir -p data/default && sudo mv data/droptrace-* data/*.json data/default/
mkdir -p config/profiles/default && mv droptrace.conf config/profiles/default/   # only if you mounted one
```

Then change a config mount in `docker-compose.yml` to `- ./config:/config:ro`, and `docker compose up -d`.

## Commands

```bash
docker exec droptrace droptrace status     # what it's doing right now
docker exec droptrace droptrace check      # every setting and where it came from
docker logs droptrace                      # its start-up messages
docker compose pull && docker compose up -d   # update to the latest version
```

Image tags: `latest` (the newest release), the exact version (e.g. `1.0.0`), and the minor version (e.g. `1.0`, which follows bug-fix releases; not made for pre-release versions like `0.5.0-beta`).

The first time the image is published, GitHub makes the package private. Make it public once so anyone can pull it without logging in: on GitHub, **Packages → droptrace → Package settings → Change visibility → Public**.


---
_The short version is in the repository: [docs/docker.md](https://github.com/PaulTizzone/droptrace/blob/main/docs/docker.md)._
