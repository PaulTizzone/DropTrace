# TrueNAS SCALE

The [server edition](server.md) as an app on TrueNAS SCALE (also called TrueNAS Community Edition), from the same [Docker image](docker.md) as everywhere else. It isn't in the TrueNAS app catalogue, so it's installed as a **custom app**, in one of two ways:

- [Part 1: the wizard](#part-1-the-wizard): fill in a form.
- [Part 2: YAML](#part-2-yaml): copy, change four things and paste. Quicker, and more locked down.

Both need TrueNAS 24.10 or newer (the first with Docker apps) and the [dataset](#before-you-start) below, and end up with the same thing.

> **Not tried on a TrueNAS system yet.** The screens are as TrueNAS's own documentation for 25.10 has them, and the YAML and its settings were tested with Docker on Linux. If yours differs, please [open an issue](https://github.com/PaulTizzone/droptrace/issues).

> **More detail:** the [TrueNAS page in the Wiki](https://github.com/PaulTizzone/droptrace/wiki/TrueNAS) covers keeping the password out of TrueNAS's settings, alerts, a second profile and running as TrueNAS's `apps` user.

## Before you start

**1. Choose a pool for apps**, if you haven't: open **Apps**, and TrueNAS asks (or **Configuration → Choose Pool**).

**2. Make a dataset for the logs.** They're your evidence, so they get a dataset of their own, which stays when the app is updated or deleted. In **Datasets**, select where it should go and click **Add Dataset**:

| Field | Value |
|---|---|
| **Name** | `droptrace` |
| **Dataset Preset** | **Generic** |

This guide uses `/mnt/tank/apps/droptrace`: a pool called `tank` with a dataset called `apps`. Use your own path wherever you see it. Leave the dataset empty: DropTrace makes its folders inside.

| On TrueNAS | In the container | Holds |
|---|---|---|
| `/mnt/tank/apps/droptrace` | `/data` | The logs and report data (in `default/`), and the web page's certificate |

That's the only one needed. Its owner must be `root` (the owner a new dataset normally has; its **Permissions** card shows it): the container can't write to a folder that belongs to someone else.

**3. Check the port is free.** TrueNAS's own web page uses 80 and 443, so DropTrace's goes on **8443** here. If another app uses that, choose another number from 1024 to 65535, and use it everywhere this guide says 8443.

## Part 1: the wizard

**Apps → Discover Apps → Custom App**. Leave anything not listed here as it is.

**Application Name**

| Field | Value |
|---|---|
| **Application Name** | `droptrace` |

**Image Configuration**

| Field | Value |
|---|---|
| **Repository** | `ghcr.io/paultizzone/droptrace` |
| **Tag** | `latest` |
| **Pull Policy** | **Only pull image if not present on host** |

**Container Configuration**

| Field | Value |
|---|---|
| **Timezone** | Yours, e.g. `Australia/Sydney`. The log's times and the reports use it |
| **Restart Policy** | **Unless Stopped** |
| **Disable Builtin Healthcheck** | Not ticked |

Then **Add** beside **Environment Variables**, once for each of these:

| Name | Value | What it does |
|---|---|---|
| `DT_WEB_PORT` | `8443` | The web page's port (HTTPS) |
| `DT_WEB_REDIRECT_PORT` | `0` | Off: port 80 belongs to TrueNAS |
| `DT_WEB_USER` | `droptrace` | The web page's user name |
| `DT_WEB_PASSWORD` | A password of your own | The web page's password. TrueNAS's administrators can see it here |
| `DT_KEEP_DAYS` | `90` | Deletes days older than this |
| `DT_MAX_LOG_SIZE` | `1024M` | The most space the logs may use |
| `DT_DISK_MIN_FREE` | `1G` | Deletes the oldest days if the pool has less free space than this |
| `DT_UPDATE_CHECK` | `on` | Optional: a banner on the web page when a newer version is out, and an alert when it fixes a security issue. It asks GitHub every six hours, and installs nothing |

[The logs' size](#how-much-space-the-logs-use) explains the three before the last. Any other [setting](configuration.md) works the same way, as `DT_` and its name.

**Security Context Configuration**

| Field | Value |
|---|---|
| **Privileged** | Not ticked |
| **Capabilities** | **Add**, then `NET_RAW` (it sends the pings and traceroutes) |
| **Custom User** | Not ticked. If yours fills in 568, tick it and put `0` in **User ID** and **Group ID** ([why](known-limitations.md#docker-needs-host-networking-and-runs-as-root-inside-by-default)) |

**Network Configuration**

| Field | Value |
|---|---|
| **Host Network** | **Ticked.** Without it DropTrace sees Docker's gateway instead of your router, and its verdicts are wrong |
| **Ports** | None: with host networking there's nothing to map |

**Portal Configuration** (optional: puts a button for the web page on the app). **Add**:

| Field | Value |
|---|---|
| **Name** | `Web UI` |
| **Protocol** | **HTTPS** |
| **Use Node IP** | Ticked |
| **Port** | `8443` |
| **Path** | `/` |

**Storage Configuration**. **Add** twice:

| Field | First | Second |
|---|---|---|
| **Type** | **Host Path (Path that already exists on the system)** | **Tmpfs (Temporary directory created on the RAM)** |
| **Mount Path** | `/data` | `/tmp` |
| **Host Path** | `/mnt/tank/apps/droptrace` | |
| **Tmpfs Size Limit (in Mi)** | | `500` |
| **Read Only**, **Enable ACL** | Not ticked | Not ticked |

**Resources Configuration**

| Field | Value |
|---|---|
| **Enable Resource Limits** | Ticked |
| **CPUs** | `1` |
| **Memory (in MB)** | `1024` (enough for a report of 90 days) |

Click **Install**, then [open it](#open-it).

## Part 2: YAML

**Apps → Discover Apps → ⋮ → Install via YAML**. In **Name**, put `droptrace`. In **Custom Config**, paste this, and change the four lines marked `CHANGE`:

```yaml
services:
  droptrace:
    image: ghcr.io/paultizzone/droptrace:latest
    container_name: droptrace
    restart: unless-stopped

    # Needed: DropTrace must see your real router, not Docker's.
    network_mode: host

    # Locked down: pings and traceroutes only, and a read-only filesystem.
    cap_drop:
      - ALL
    cap_add:
      - NET_RAW
    security_opt:
      - no-new-privileges:true
    read_only: true
    tmpfs:
      - /tmp:mode=1777

    # Limits, so a fault can't starve the NAS. 1g is enough for a report of 90 days.
    mem_limit: 1g
    cpus: 1.0
    pids_limit: 200

    volumes:
      - /mnt/tank/apps/droptrace:/data        # CHANGE: your dataset, before the :

    environment:
      TZ: "Australia/Sydney"                  # CHANGE: your time zone

      # The web page: https://<TrueNAS's IP>:8443/
      DT_WEB_PORT: "8443"                     # CHANGE: only if 8443 is taken
      DT_WEB_REDIRECT_PORT: "0"               # off: port 80 belongs to TrueNAS
      DT_WEB_USER: "droptrace"
      DT_WEB_PASSWORD: "change-this-password" # CHANGE: write any $ in it as $$

      # How much to keep. The oldest days go first; today's is never deleted.
      DT_KEEP_DAYS: "90"                      # days, or 0 for no limit
      DT_MAX_LOG_SIZE: "1024M"                # e.g. 500M or 5G, or 0 for no limit
      DT_DISK_MIN_FREE: "1G"                  # free space to leave on the pool

      # Optional: a banner on the web page when a newer version is out, and an alert when it fixes a security issue. It asks
      # GitHub every six hours, and installs nothing. Take it out to turn it off.
      DT_UPDATE_CHECK: "on"
```

Click **Save**, then [open it](#open-it). An app made from YAML has no button for its web page.

## Open it

Go to `https://<TrueNAS's IP>:8443/`, accept the self-signed certificate once, and sign in as `droptrace` with your password. Pings should appear within a few seconds. The page is read-only, as in any [Docker](docker.md) install: settings change in the app. One more variable lets it run speed tests, and gives it a Settings page that works out the variables to change for you: [Speed tests and Settings on the web page](docker.md#speed-tests-and-settings-on-the-web-page).

If the app doesn't stay running, its log (the log button under **Workloads**) says why:

| The log says | Fix |
|---|---|
| `can't use LOG_DIR /data/default: … permission denied` | The dataset's owner isn't `root`: change it from the dataset's **Permissions** card |
| `can't open an ICMP socket` | `NET_RAW` is missing from **Capabilities**, or **Custom User** isn't `0` |

If it runs but the page doesn't open, another app may have the port: choose another `DT_WEB_PORT`.

## How much space the logs use

About 15 MB for the current day, and 1 MB for each finished one, which is compressed. So 90 days are around 100 MB, and the 1024 MiB limit only matters if you keep far more days, or your connection is bad enough to log a lot more. Three limits work together, and the oldest day always goes first:

| Setting | Here | To change it |
|---|---|---|
| `DT_KEEP_DAYS` | `90` days | `365` keeps a year (about 400 MB). `0` never deletes by age |
| `DT_MAX_LOG_SIZE` | `1024M` (1024 MiB, or 1 GiB) | A size like `500M`, `2048M` or `5G`. `0` is no limit |
| `DT_DISK_MIN_FREE` | `1G` | Elsewhere it's 10% of the disk. A NAS pool is often fuller than that, and DropTrace would delete its logs to make room, so here it's a size |

Today's logs are never deleted, and each deletion is written to the system log ([Cleanup](logs.md#cleanup)). Keep the logs until your ISP has closed the fault.

## Changing, updating and removing it

- **Change a setting:** **Apps**, select `droptrace`, **Edit**, change it and save.
- **Update:** with `DT_UPDATE_CHECK` on, DropTrace's own web page shows a banner when a newer version is out. TrueNAS may show an update on the app too, but not always, or not straight away. If it does, select the app, then **⋮ → Update** on its **Application Info** card. If it doesn't, **Configuration → Manage Container Images → Pull Image**, with `ghcr.io/paultizzone/droptrace` and `latest`, then **Edit** the app and save it (the banner's **More info** gives Docker commands instead: use these steps on TrueNAS). The logs stay. DropTrace can't update itself in a container ([why](automatic-updates.md)).
- **Remove:** **Stop**, then **Delete**. The logs stay in the dataset: delete that too if you don't want them.
