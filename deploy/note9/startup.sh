#!/system/bin/sh
# connect-refresher startup on the Note9. Runs on the Android side (Magisk root), not inside the chroot.
# /data/adb/service.d/30-services.sh calls it after boot (once Wi-Fi is up and the chroot is mounted),
# together with the startup.sh of every other project under /opt/services.
#   sh startup.sh          start runsvdir (runit) and restart it if it dies; returns at once
#   sh startup.sh start    start runsvdir now, without the keep-alive loop
#   sh startup.sh stop     stop the keep-alive loop, all services and runsvdir (until the next start or
#                          reboot; to stop single services use sv stop)
#   sh startup.sh status
# runsvdir starts every service in /opt/services/connect-refresher/services and restarts the ones that exit.
BB=/data/adb/magisk/busybox
CH=/data/local/ubuntu
LOG=$CH/var/log/connect-refresher/startup.log
PATHV=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin
PATTERN="runsvdir -P /opt/services/connect-refresher/services"
SELF=$CH/opt/services/connect-refresher/startup.sh

log() { echo "$(date '+%Y-%m-%d %H:%M:%S') $*" >> $LOG; }
pid() { $BB pgrep -f "$PATTERN"; }

start() {
  pid >/dev/null && return 0
  sh /data/local/chroot.sh mount >> $LOG 2>&1
  # oom_score_adj is inherited: runsvdir and every service get -800, so Android's low-memory
  # killer takes apps first.
  $BB setsid $BB sh -c "echo -800 > /proc/self/oom_score_adj; exec $BB chroot $CH /usr/bin/env -i \
    PATH=$PATHV HOME=/root LANG=C.UTF-8 $PATTERN 'log: ..........................................'" \
    </dev/null >/dev/null 2>&1 &
  sleep 2
  if pid >/dev/null; then log "runsvdir started (pid $(pid))"; else log "runsvdir FAILED to start"; fi
}

mkdir -p $CH/var/log/connect-refresher
case "${1:-boot}" in
  boot)
    # keep-alive loop in the background: the startup runner goes on with the next project
    $BB pgrep -f "connect-refresher/startup.sh keepalive" >/dev/null && exit 0
    $BB setsid sh $SELF keepalive </dev/null >/dev/null 2>&1 &
    ;;
  keepalive)
    log "startup"
    # sleep in the background + wait: TERM (startup.sh stop) ends the loop at once, not after the sleep
    trap 'kill $! 2>/dev/null; exit 0' TERM INT
    while true; do
      pid >/dev/null || { log "runsvdir not running, starting"; start; }
      sleep 30 &
      wait $!
    done
    ;;
  start)
    start
    pid >/dev/null && echo "running (pid $(pid))" || { echo "FAILED, see $LOG"; exit 1; }
    ;;
  stop)
    # the keep-alive loop first, or it starts runsvdir again
    for p in $($BB pgrep -f "connect-refresher/startup.sh keepalive"); do kill $p; done
    # HUP: runsvdir sends TERM to every runsv, which stops its service and log, then exits.
    p=$(pid) && kill -HUP $p && log "runsvdir stopped (HUP)"
    echo "stopped (until the next reboot or: sh $SELF)"
    ;;
  status)
    p=$(pid) && echo "runsvdir running (pid $p)" || echo "runsvdir not running"
    ;;
  *) echo "usage: sh $0 [boot|start|stop|status]"; exit 2 ;;
esac
