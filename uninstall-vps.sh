#!/usr/bin/env bash
# Clean uninstaller for s8-web-remote on VPS
set -euo pipefail

if [ "$(id -u)" -ne 0 ]; then
  echo "[ERROR] Please run as root." >&2
  exit 1
fi

NGINX_PORT="${NGINX_PORT:-18080}"
FRP_PORT="${FRP_PORT:-7443}"

echo "[s8-web-remote] Stopping and disabling services..."
for svc in s8-farm s8-auth s8-adb-keepalive s8-frps; do
  systemctl disable --now "$svc" 2>/dev/null || true
  rm -f "/etc/systemd/system/${svc}.service"
  rm -rf "/etc/systemd/system/${svc}.service.d"
done
systemctl daemon-reload

rm -f "/etc/nginx/conf.d/s8-remote-${NGINX_PORT}.conf"
nginx -t >/dev/null 2>&1 && systemctl reload nginx 2>/dev/null || true

if command -v firewall-cmd >/dev/null 2>&1 && systemctl is-active --quiet firewalld; then
  firewall-cmd --permanent --remove-port="${FRP_PORT}/tcp" >/dev/null 2>&1 || true
  firewall-cmd --permanent --remove-port="50000-50099/udp" >/dev/null 2>&1 || true
  firewall-cmd --reload >/dev/null 2>&1 || true
fi

rm -rf /opt/s8-remote
echo "[s8-web-remote] Uninstalled cleanly. (Left /etc/sysctl.d/99-s8-bbr.conf & /root/.android untouched.)"
