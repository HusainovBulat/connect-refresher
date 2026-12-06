#!/bin/bash
# Installs / updates the connect-refresher scripts on the Note9. Run as root inside the Ubuntu chroot
# from the directory with these files (deploy/note9, copied to the phone):
#   bash install.sh [path/to/config.json]
# Idempotent: replaces scripts, keeps releases, logs and updater.env; config.json is replaced only
# when its path is given.
set -euo pipefail
cd "$(dirname "$0")"
P=/opt/services/connect-refresher

if ! id connref >/dev/null 2>&1; then
  useradd -r -M -d "$P" -s /usr/sbin/nologin connref
  echo "user connref created (uid $(id -u connref))"
fi

mkdir -p "$P/bin" "$P/lib" "$P/releases" /var/log/connect-refresher
install -m 755 bin/connect-refresher-update bin/set-github-token "$P/bin/"
install -m 755 lib/run-log.sh "$P/lib/"
install -m 755 startup.sh "$P/"
for svc in refresher updater; do
  install -D -m 755 "services/$svc/run" "$P/services/$svc/run"
  install -D -m 755 "services/$svc/log/run" "$P/services/$svc/log/run"
done
ln -sfn "$P/bin/connect-refresher-update" /usr/local/sbin/connect-refresher-update

if [ -n "${1:-}" ]; then
  install -m 640 -o root -g connref "$1" "$P/config.json"
  echo "config.json installed"
fi
[ -f "$P/config.json" ] || echo "WARNING: $P/config.json is missing"

echo "installed into $P"
echo "start (Android root): sh /data/local/ubuntu$P/startup.sh"
