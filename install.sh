#!/bin/sh
# LCG v1.1.0-rc7: offline manager, verified backend, reversible service upgrade.
set -eu
umask 077
[ "$(id -u)" -eq 0 ] || { echo '请以 root 运行 install.sh' >&2; exit 1; }
HERE=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
case "$(uname -m)" in
 x86_64|amd64) BIN="$HERE/dist/lcg-linux-amd64" ;;
 aarch64|arm64) BIN="$HERE/dist/lcg-linux-arm64" ;;
 *) echo '仅支持 amd64 / arm64' >&2; exit 1 ;;
esac
[ -f "$BIN" ] || { echo '静态程序不存在' >&2; exit 1; }
# ZIP extraction does not reliably preserve executable bits.
(cd "$HERE" && sha256sum -c SHA256SUMS)
chmod 755 "$BIN"
for f in /etc/lcg-go/rollback.json /etc/lcg-go/transaction.json; do
 [ ! -f "$f" ] || { echo '检测到未确认启动或未恢复事务；先运行 lcg confirm / recover' >&2; exit 1; }
done
if [ -f /etc/alpine-release ]; then
 OS=alpine
 command -v rc-service >/dev/null
else
 OS=debian
 . /etc/os-release
 case "$ID" in debian|ubuntu) ;; *) echo '仅支持 Debian/Ubuntu 或 Alpine' >&2; exit 1 ;; esac
 command -v systemctl >/dev/null
fi
[ -c /dev/net/tun ] || { echo '缺少 /dev/net/tun，拒绝安装' >&2; exit 1; }
UPGRADE=no
[ ! -f /usr/local/bin/lcg ] || UPGRADE=yes
BACKUP="/var/backups/lcg-go/$(date +%Y%m%d-%H%M%S)-$$"
install -d -m 700 "$BACKUP/files"
if [ "$OS" = debian ]; then
 TARGETS='/usr/local/bin/lcg /etc/lcg-go /etc/systemd/system/lcg-go.service /etc/systemd/system/lcg-go-bot.service /etc/systemd/system/lcg-go-rollback.service /etc/systemd/system/lcg-go-rollback.timer /etc/systemd/system/lcg-go-watchdog.service'
else
 TARGETS='/usr/local/bin/lcg /etc/lcg-go /etc/init.d/lcg-go /etc/init.d/lcg-go-bot /etc/init.d/lcg-go-watchdog'
fi
for p in $TARGETS; do
 if [ -e "$p" ]; then
  mkdir -p "$BACKUP/files$(dirname "$p")"
  cp -a "$p" "$BACKUP/files$p"
 fi
done
is_active() {
 if [ "$OS" = debian ]; then systemctl is-active --quiet "$1"; else rc-service "$1" status >/dev/null 2>&1; fi
}
is_enabled() {
 if [ "$OS" = debian ]; then systemctl is-enabled --quiet "$1"; else rc-update show default | awk -v svc="$1" '$1==svc{found=1} END{exit !found}'; fi
}
svc() { if [ "$OS" = debian ]; then systemctl "$2" "$1"; else rc-service "$1" "$2"; fi; }
boot_service() {
 if [ "$OS" = debian ]; then systemctl "$2" "$1"; else
  op=add; [ "$2" = enable ] || op=del
  # OpenRC del is idempotent only when the service is already in that runlevel.
  if [ "$op" = del ] && ! is_enabled "$1"; then return 0; fi
  rc-update "$op" "$1" default
 fi
}
ACTIVE=no; ENABLED=no; BOT_ACTIVE=no; BOT_ENABLED=no; WD_ACTIVE=no; WD_ENABLED=no
WD_SERVICE=lcg-go-watchdog
[ "$OS" != debian ] || WD_SERVICE=lcg-go-watchdog.service
LEGACY_ACTIVE=no; LEGACY_ENABLED=no
if [ "$OS" = debian ]; then
 is_active lcg-go-rollback.timer && LEGACY_ACTIVE=yes
 is_enabled lcg-go-rollback.timer && LEGACY_ENABLED=yes
fi
is_active "$WD_SERVICE" && WD_ACTIVE=yes
is_enabled "$WD_SERVICE" && WD_ENABLED=yes
is_active lcg-go && ACTIVE=yes
is_enabled lcg-go && ENABLED=yes
is_active lcg-go-bot && BOT_ACTIVE=yes
is_enabled lcg-go-bot && BOT_ENABLED=yes
printf 'upgrade=%s\nactive=%s\nenabled=%s\nbot_active=%s\nbot_enabled=%s\nwatchdog_active=%s\nwatchdog_enabled=%s\n' "$UPGRADE" "$ACTIVE" "$ENABLED" "$BOT_ACTIVE" "$BOT_ENABLED" "$WD_ACTIVE" "$WD_ENABLED" > "$BACKUP/service-state"
printf 'legacy_timer_active=%s\nlegacy_timer_enabled=%s\n' "$LEGACY_ACTIVE" "$LEGACY_ENABLED" >> "$BACKUP/service-state"
CHANGED=no
PROXY_DEFINED=no
rollback_install() {
 code=$?
 trap - EXIT HUP INT TERM
 if [ "$code" -ne 0 ] && [ "$CHANGED" = yes ]; then
  echo "安装失败，恢复旧管理程序/配置/服务。备份: $BACKUP" >&2
  svc lcg-go-bot stop || true
  if is_active lcg-go-bot; then echo '无法停止机器人，保留当前文件与备份' >&2; exit "$code"; fi
  # recover verifies the actual stopped state and preserves failed cleanup metadata.
  if { [ "$UPGRADE" = yes ] || [ "$PROXY_DEFINED" = yes ]; } && ! "$BIN" recover; then
   echo '规则清理未完成，保留当前恢复记录与备份；请通过控制台执行 lcg recover' >&2
   exit "$code"
  fi
  if [ "$OS" = debian ]; then systemctl disable --now "$WD_SERVICE" || true; else
   svc "$WD_SERVICE" stop || true
   boot_service "$WD_SERVICE" disable || true
  fi
  if is_active "$WD_SERVICE"; then echo '无法停止watchdog，保留当前文件与备份' >&2; exit "$code"; fi
  for p in $TARGETS; do
   rm -rf "$p"
   if [ -e "$BACKUP/files$p" ]; then mkdir -p "$(dirname "$p")"; cp -a "$BACKUP/files$p" "$p"; fi
  done
  # Kernel rules were removed; an old service must rebuild them, not see stale metadata.
  rm -f /etc/lcg-go/guard.json
  if [ "$OS" = debian ]; then systemctl daemon-reload; fi
  if [ "$OS" = debian ]; then
   [ "$LEGACY_ENABLED" != yes ] || boot_service lcg-go-rollback.timer enable
   [ "$LEGACY_ACTIVE" != yes ] || svc lcg-go-rollback.timer start
  fi
  if [ "$WD_ENABLED" = yes ]; then boot_service "$WD_SERVICE" enable; fi
  if [ "$WD_ACTIVE" = yes ]; then svc "$WD_SERVICE" start; fi
  if [ "$UPGRADE" = yes ]; then
   if [ "$ENABLED" = yes ]; then boot_service lcg-go enable; else boot_service lcg-go disable; fi
   if [ "$BOT_ENABLED" = yes ]; then boot_service lcg-go-bot enable; else boot_service lcg-go-bot disable; fi
   [ "$ACTIVE" != yes ] || svc lcg-go start
   [ "$BOT_ACTIVE" != yes ] || svc lcg-go-bot start
  fi
 fi
 exit "$code"
}
trap rollback_install EXIT
trap 'exit 130' INT
trap 'exit 143' HUP TERM
CHANGED=yes
if [ "$ACTIVE" = yes ]; then
 boot_service lcg-go disable
 svc lcg-go stop
fi
# v1.0.0 stop hooks could erase metadata even on deletion failure. Recheck from backup.
if [ -f "$BACKUP/files/etc/lcg-go/guard.json" ]; then
 install -d -m 700 /etc/lcg-go
 cp "$BACKUP/files/etc/lcg-go/guard.json" /etc/lcg-go/guard.json
 "$BIN" guard-down
fi
[ "$UPGRADE" != yes ] || "$BIN" recover
[ "$BOT_ACTIVE" != yes ] || svc lcg-go-bot stop
# The rollback trap is armed and the old proxy is stopped/recovered before
# package or repository network requests. First installs bootstrap dependencies here.
if [ "$OS" = alpine ]; then
 apk add --no-cache sing-box iproute2 nftables curl ca-certificates
else
 apt-get update
 DEBIAN_FRONTEND=noninteractive apt-get install -y ca-certificates curl iproute2 nftables
 if ! command -v sing-box >/dev/null 2>&1; then
  install -d -m 755 /etc/apt/keyrings
  curl -fsSL --connect-timeout 10 --max-time 60 https://sing-box.app/gpg.key -o /etc/apt/keyrings/sagernet.asc
  chmod 644 /etc/apt/keyrings/sagernet.asc
  cat > /etc/apt/sources.list.d/sagernet.sources <<'SOURCES'
Types: deb
URIs: https://deb.sagernet.org/
Suites: *
Components: *
Enabled: yes
Signed-By: /etc/apt/keyrings/sagernet.asc
SOURCES
  apt-get update
  DEBIAN_FRONTEND=noninteractive apt-get install -y sing-box
 fi
fi
SBIN=$(command -v sing-box)
install -d -m 700 /etc/lcg-go
# Verify target build capabilities before replacing any service or manager.
"$BIN" doctor
install -m 755 "$BIN" /usr/local/bin/.lcg-new
mv /usr/local/bin/.lcg-new /usr/local/bin/lcg
if [ "$OS" = debian ]; then
 cat > /etc/systemd/system/lcg-go.service <<SERVICE
[Unit]
Description=LCG Go sing-box TUN network proxy
After=network-online.target lcg-go-watchdog.service
Wants=network-online.target lcg-go-watchdog.service
[Service]
Type=simple
ExecStartPre=/usr/local/bin/lcg guard-up
ExecStart=$SBIN run -c /etc/lcg-go/sing-box.json
ExecStopPost=/usr/local/bin/lcg guard-down
Restart=no
TimeoutStartSec=90
TimeoutStopSec=40
LimitNOFILE=65535
[Install]
WantedBy=multi-user.target
SERVICE
 PROXY_DEFINED=yes
 cat > /etc/systemd/system/lcg-go-bot.service <<'BOT'
[Unit]
Description=LCG Go Telegram control bot
After=network-online.target lcg-go-watchdog.service
Wants=network-online.target lcg-go-watchdog.service
[Service]
Type=simple
ExecStart=/usr/local/bin/lcg bot
Restart=always
RestartSec=8
[Install]
WantedBy=multi-user.target
BOT
 # Migrate rc1 timer scheduling to a process that keeps polling after failures.
 if [ "$LEGACY_ACTIVE" = yes ] || [ "$LEGACY_ENABLED" = yes ]; then
  systemctl disable --now lcg-go-rollback.timer
 fi
 rm -f /etc/systemd/system/lcg-go-rollback.timer /etc/systemd/system/lcg-go-rollback.service
 cat > /etc/systemd/system/lcg-go-watchdog.service <<'WATCHDOG'
[Unit]
Description=LCG independent recovery and health watchdog
After=network-online.target
Wants=network-online.target
StartLimitIntervalSec=0
[Service]
Type=simple
ExecStart=/usr/local/bin/lcg watchdog
Restart=always
RestartSec=2
[Install]
WantedBy=multi-user.target
WATCHDOG
 systemctl daemon-reload
 systemctl enable lcg-go-watchdog.service
 if is_active lcg-go-watchdog.service; then svc lcg-go-watchdog.service restart; else svc lcg-go-watchdog.service start; fi
else
 cat > /etc/init.d/lcg-go <<SERVICE
#!/sbin/openrc-run
name="LCG Go network proxy"
command="$SBIN"
command_args="run -c /etc/lcg-go/sing-box.json"
command_background=true
pidfile="/run/lcg-go.pid"
output_log="/var/log/lcg-go.log"
error_log="/var/log/lcg-go-error.log"
depend() { need net lcg-go-watchdog; }
start_pre() { /usr/local/bin/lcg guard-up; }
stop_post() { /usr/local/bin/lcg guard-down; }
SERVICE
 PROXY_DEFINED=yes
 cat > /etc/init.d/lcg-go-bot <<'BOT'
#!/sbin/openrc-run
name="LCG Go Telegram bot"
supervisor="supervise-daemon"
command="/usr/local/bin/lcg"
command_args="bot"
respawn_delay=5
respawn_max=0
output_log="/var/log/lcg-go-bot.log"
error_log="/var/log/lcg-go-bot-error.log"
depend() { need net lcg-go-watchdog; }
BOT
 cat > /etc/init.d/lcg-go-watchdog <<'WATCHDOG'
#!/sbin/openrc-run
name="LCG independent rollback watchdog"
supervisor="supervise-daemon"
command="/usr/local/bin/lcg"
command_args="watchdog"
respawn_delay=2
respawn_max=0
output_log="/var/log/lcg-go-watchdog.log"
error_log="/var/log/lcg-go-watchdog-error.log"
depend() { need localmount; }
WATCHDOG
 chmod 755 /etc/init.d/lcg-go /etc/init.d/lcg-go-bot /etc/init.d/lcg-go-watchdog
 command -v supervise-daemon >/dev/null
 rc-update add lcg-go-watchdog default
 if is_active lcg-go-watchdog; then svc lcg-go-watchdog restart; else svc lcg-go-watchdog start; fi
fi
/usr/local/bin/lcg init
# Active upgrades stay disabled until confirm applies the recorded target policy.
# Inactive upgrades restore their previous flag; first installs stay disabled.
if [ "$ACTIVE" != yes ] && [ "$ENABLED" = yes ]; then boot_service lcg-go enable; else boot_service lcg-go disable; fi
if [ "$BOT_ENABLED" = yes ]; then boot_service lcg-go-bot enable; else boot_service lcg-go-bot disable; fi
if [ "$ACTIVE" = yes ]; then
 /usr/local/bin/lcg upgrade-enable "$ENABLED"
 echo '已恢复原运行状态并启动独立180秒回滚。警告：程序不能验证SSH会话新旧；请独立新建SSH并登录成功后执行 lcg confirm，保留救援控制台。'
fi
[ "$BOT_ACTIVE" != yes ] || svc lcg-go-bot start
CHANGED=no
printf '\nLCG Go v1.1.0-rc7 安装完成。备份: %s\n运行 lcg 配置节点；独立回滚服务已启动。\n' "$BACKUP"
