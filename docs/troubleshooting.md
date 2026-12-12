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

Or delete the empty folder and let Docker make it (`rmdir ./data`). Make profile folders and copy log files in with `sudo` (`sudo mkdir -p data/work`, `sudo cp ...`) so they're root's from the start. Why the container runs as root: [Known limitations](known-limitations.md#docker-needs-host-networking-and-runs-as-root-inside).
