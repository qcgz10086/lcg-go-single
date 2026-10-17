#!/bin/sh
# Opt-in real service-level test. Requires an installed rc7 on a disposable VM.
set -eu
umask 077
[ "${LCG_VM_TEST_ACK:-}" = disposable-vm ] || { echo 'Set LCG_VM_TEST_ACK=disposable-vm on a disposable VM only' >&2; exit 1; }
[ "$(id -u)" -eq 0 ] || { echo 'root required' >&2; exit 1; }
[ -c /dev/net/tun ] || { echo 'real TUN required' >&2; exit 1; }
lcg version | grep -q 'v1.1.0-rc7'
for f in /etc/lcg-go/rollback.json /etc/lcg-go/transaction.json /etc/lcg-go/guard.json; do
 [ ! -e "$f" ] || { echo "Existing recovery record: $f" >&2; exit 1; }
done
OUT=${LCG_VM_EVIDENCE:-/var/tmp/lcg-vm-evidence}
mkdir -p "$OUT"
ALPINE=no; [ ! -f /etc/alpine-release ] || ALPINE=yes
if [ "$ALPINE" = yes ]; then
 if rc-service lcg-go status >/dev/null 2>&1; then echo 'disable proxy first' >&2; exit 1; fi
 rc-service lcg-go-watchdog status
else
 if systemctl is-active --quiet lcg-go; then echo 'disable proxy first' >&2; exit 1; fi
 systemctl is-active --quiet lcg-go-watchdog.service
fi
capture() {
 ip -4 rule show > "$OUT/$1-ip4-rules"
 ip -6 rule show > "$OUT/$1-ip6-rules"
 ip -4 route show table all > "$OUT/$1-ip4-routes"
 ip -6 route show table all > "$OUT/$1-ip6-routes"
 ip -j link show > "$OUT/$1-links.json"
 nft list ruleset > "$OUT/$1-nft"
 lcg status > "$OUT/$1-status"
}
DROP=/etc/systemd/system/lcg-go-watchdog.service.d/lcg-vm-test.conf
cleanup() {
 rm -f /etc/lcg-go/guard.json
 if [ "$ALPINE" = no ] && [ -e "$DROP" ]; then
  rm -f "$DROP"; systemctl daemon-reload; systemctl restart lcg-go-watchdog.service
 fi
 # Keep rollback.json if verified recovery is unsuccessful.
 lcg recover > "$OUT/cleanup.log" 2>&1 || true
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' HUP TERM
capture before
watchdog_pid() {
 if [ "$ALPINE" = no ]; then systemctl show lcg-go-watchdog.service -p MainPID --value; return; fi
 found=0
 for f in /proc/[0-9]*/cmdline; do
  [ -r "$f" ] || continue
  args=$(tr '\000' ' ' < "$f" 2>/dev/null || true)
  if [ "$args" = '/usr/local/bin/lcg watchdog ' ]; then
   [ "$found" = 0 ] || { echo 'Multiple watchdog processes' >&2; return 1; }
   found=${f#/proc/}; found=${found%/cmdline}
  fi
 done
 echo "$found"
}
# Kill the actual watchdog process: real init must revive it.
if [ "$ALPINE" = no ]; then
 prior=$(watchdog_pid)
 systemctl kill -s KILL --kill-whom=main lcg-go-watchdog.service
else
 prior=$(watchdog_pid)
 [ "$prior" -gt 0 ] || { echo 'watchdog child not found' >&2; exit 1; }
 kill -KILL "$prior"
fi
n=0
while :; do
 n=$((n+1)); [ "$n" -le 30 ] || { echo 'watchdog did not respawn' >&2; exit 1; }
 sleep 1
 current=$(watchdog_pid)
 if [ "$current" -gt 0 ] && [ "$current" != "$prior" ] && kill -0 "$current" 2>/dev/null; then break; fi
 done
printf 'before_pid=%s after_pid=%s\n' "$prior" "$current" > "$OUT/respawn.log"
# Force watchdog process failure and require the first start plus at least 3 retries.
if [ "$ALPINE" = no ]; then
 started=$(date '+%Y-%m-%d %H:%M:%S')
 mkdir -p "$(dirname "$DROP")"
 cat > "$DROP" <<'UNIT'
[Service]
ExecStart=
ExecStart=/bin/sh -c 'echo LCG_VM_RESTART_FAULT; exit 1'
UNIT
 systemctl daemon-reload; systemctl restart lcg-go-watchdog.service || true
 n=0
 while :; do
  journalctl -u lcg-go-watchdog.service --since "$started" --no-pager > "$OUT/restart-failures.log"
  count=$(grep -c LCG_VM_RESTART_FAULT "$OUT/restart-failures.log" || true)
  [ "$count" -lt 4 ] || break
  n=$((n+1)); [ "$n" -le 40 ] || { echo 'less than 3 restart retries' >&2; exit 1; }; sleep 1
 done
 systemctl show lcg-go-watchdog.service -p ActiveState -p Result -p NRestarts > "$OUT/restart-state.log"
 rm -f "$DROP"; systemctl daemon-reload; systemctl restart lcg-go-watchdog.service
fi
# Real watchdog loop must keep retrying a failing cleanup, independently of proxy/Bot.
if [ "$ALPINE" = no ]; then
 started=$(date '+%Y-%m-%d %H:%M:%S')
else
 logfile=/var/log/lcg-go-watchdog-error.log
 lines=$(wc -l < "$logfile")
fi
printf 'LCG_VM_CLEANUP_FAULT\n' > /etc/lcg-go/guard.json
printf '{"token":"vm-test","deadline":1}\n' > /etc/lcg-go/rollback.json
n=0
while :; do
 if [ "$ALPINE" = no ]; then journalctl -u lcg-go-watchdog.service --since "$started" --no-pager > "$OUT/cleanup-failures.log"; else tail -n +"$((lines+1))" "$logfile" > "$OUT/cleanup-failures.log"; fi
 count=$(grep -c "watchdog:.*invalid character 'L'" "$OUT/cleanup-failures.log" || true)
 [ "$count" -lt 4 ] || break
 n=$((n+1)); [ "$n" -le 40 ] || { echo 'less than 3 cleanup retries' >&2; exit 1; }; sleep 1
 done
rm -f /etc/lcg-go/guard.json
n=0
while [ -e /etc/lcg-go/rollback.json ]; do
 n=$((n+1)); [ "$n" -le 45 ] || { echo 'verified recovery did not finish' >&2; exit 1; }; sleep 1
 done
capture after
cp /etc/lcg-go/recovery-check.json "$OUT/verified-recovery.json"
printf 'PASS: process respawn, >=3 failed cleanup retries, verified recovery\n' > "$OUT/result.txt"
# This does not perform SSH handshakes, proxy disconnects, upgrades or 180-second tests.
