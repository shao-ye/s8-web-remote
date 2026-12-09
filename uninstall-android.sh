#!/system/bin/sh
# One-command Android (rooted / Magisk) uninstaller for s8-web-remote
# Usage (in Android Root Shell):
#   sh -c "$(curl -fsSL https://raw.githubusercontent.com/shao-ye/s8-web-remote/main/uninstall-android.sh)"
# Optional env:
#   MODDIR=/data/adb/modules/s8_gateway
#   KEEP_ADB_TCP=1   (set to 1 if you want to keep wireless ADB TCP 5555 enabled)

set -e

MODDIR="${MODDIR:-/data/adb/modules/s8_gateway}"
KEEP_ADB_TCP="${KEEP_ADB_TCP:-0}"

if [ "$(id -u)" -ne 0 ]; then
  echo "[ERROR] Please run as root (su)." >&2
  exit 1
fi

echo "[s8-web-remote] Stopping frpc-guard and s8-frpc..."
if [ -f /data/local/tmp/s8-frpc-guard.pid ]; then
  kill "$(cat /data/local/tmp/s8-frpc-guard.pid 2>/dev/null)" 2>/dev/null || true
fi
pkill -f frpc-guard.sh 2>/dev/null || true
if [ -f /data/local/tmp/s8-frpc.pid ]; then
  kill "$(cat /data/local/tmp/s8-frpc.pid 2>/dev/null)" 2>/dev/null || true
fi
pkill -f /data/local/tmp/s8-frpc 2>/dev/null || true

echo "[s8-web-remote] Removing tunnel binaries, configs, and temp files..."
rm -f /data/local/tmp/s8-frpc \
      /data/local/tmp/s8-frpc.pid \
      /data/local/tmp/s8-frpc.log \
      /data/local/tmp/s8-frpc.mode \
      /data/local/tmp/s8-frpc-guard.pid \
      /data/local/tmp/s8-frpc-guard.log \
      /data/local/tmp/scrcpy-server.jar

rm -f "$MODDIR/frpc" \
      "$MODDIR/frpc.toml" \
      "$MODDIR/frpc-direct.toml" \
      "$MODDIR/frpc-proxy.toml" \
      "$MODDIR/frpc-guard.sh" \
      "$MODDIR/frpc-guard.conf" \
      /data/adb/service.d/s8-remote.sh

if [ "$KEEP_ADB_TCP" != "1" ]; then
  echo "[s8-web-remote] Disabling ADB TCP 5555 and cleaning firewall rules..."
  setprop service.adb.tcp.port -1 2>/dev/null || true
  stop adbd 2>/dev/null || true
  start adbd 2>/dev/null || true
  while iptables -D INPUT ! -i lo -p tcp --dport 5555 -j DROP 2>/dev/null; do :; done
  while ip6tables -D INPUT ! -i lo -p tcp --dport 5555 -j DROP 2>/dev/null; do :; done
fi

echo "[s8-web-remote] Android client uninstalled cleanly."
echo "Note: /data/misc/adb/adb_keys was kept so your PC USB debugging stays authorized."
