#!/bin/sh
# Log service of every service (services/<service>/log/run, cwd = services/<service>/log).
# Writes /var/log/connect-refresher/<service>/current; svlogd rotates it: 5 files of up to 1 MB.
svc=$(basename "$(dirname "$PWD")")
dir=/var/log/connect-refresher/$svc
mkdir -p "$dir"
[ -f "$dir/config" ] || printf 's1000000\nn5\n' > "$dir/config"
exec svlogd "$dir"
