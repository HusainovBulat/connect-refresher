# connect-refresher on the Note9

Project directory `/opt/services/connect-refresher` (Ubuntu chroot), own runsvdir, autostart via
`startup.sh` (called by `/data/adb/service.d/30-services.sh` after boot).

| Path | What |
|---|---|
| `config.json` | settings (root:connref, 640), **not in git** |
| `releases/<tag>/connect-refresher`, `releases/current` | binaries from GitHub Releases |
| `services/refresher` | the program, user `connref` + group `inet`, memcg 32M |
| `services/updater` | `bin/connect-refresher-update --loop` (root) |
| `updater.env` | optional: `GITHUB_TOKEN`, `UPDATE_INTERVAL` (300), `HEALTH_WAIT` (30), `KEEP_RELEASES` (3) |
| `/var/log/connect-refresher/<svc>/current` | logs |

## Deploy flow

Push to `prod` -> GitHub Actions builds linux/arm64 -> Release `prod-<N>-<sha>` -> the updater
installs it within 5 minutes, restarts `refresher`, rolls back if it does not stay up for 30 s.

## Control (chroot)

```bash
export SVDIR=/opt/services/connect-refresher/services
sv status refresher updater
sv restart refresher                 # after changing config.json
tail -n 50 /var/log/connect-refresher/refresher/current
connect-refresher-update             # check for a release now
connect-refresher-update versions | rollback | pin | unpin
```

Whole project (Android root): `sh /data/local/ubuntu/opt/services/connect-refresher/startup.sh [start|stop|status]`.

## Install / update scripts

From the PC (repo root):

```bash
tar -c deploy/note9 config.json | ssh agent.note9 'su -c "mkdir -p /data/local/ubuntu/tmp/cr && /data/adb/magisk/busybox tar -x -C /data/local/ubuntu/tmp/cr"'
# chroot, root:
bash /tmp/cr/deploy/note9/install.sh /tmp/cr/config.json && rm -rf /tmp/cr
# Android root:
sh /data/local/ubuntu/opt/services/connect-refresher/startup.sh
```
