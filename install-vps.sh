#!/usr/bin/env bash
# One-command VPS installer for s8-web-remote
# Usage:
#   curl -fsSL https://raw.githubusercontent.com/shao-ye/s8-web-remote/main/install-vps.sh | bash
# Optional env overrides:
#   DOMAIN=rc.example.com AUTH_USER=admin AUTH_PASS=xxx FRP_PORT=7443 FRP_TOKEN=xxx
#   PROXY_IP=1.2.3.4 PROXY_LABEL=NTT MAX_SIZE=720 MAX_BITRATE=700000 MAX_FPS=20
#   NGINX_PORT=18080 FARM_PORT=18081 AUTH_PORT=18082 ADB_PORT=15555

set -euo pipefail

REPO="${REPO:-shao-ye/s8-web-remote}"
BRANCH="${BRANCH:-main}"
RAW_BASE="https://raw.githubusercontent.com/${REPO}/${BRANCH}"
INSTALL_DIR="/opt/s8-remote"

FRP_VER="${FRP_VER:-0.72.0}"
FARM_VER="${FARM_VER:-v2026.12.4}"
AUTH_VER="${AUTH_VER:-latest}"

DOMAIN="${DOMAIN:-_}"
AUTH_USER="${AUTH_USER:-admin}"
AUTH_PASS="${AUTH_PASS:-}"
AUTH_SECRET="${AUTH_SECRET:-}"
AUTH_TITLE="${AUTH_TITLE:-Android 远程控制}"
FRP_PORT="${FRP_PORT:-7443}"
FRP_TOKEN="${FRP_TOKEN:-}"
ADB_PORT="${ADB_PORT:-15555}"
NGINX_PORT="${NGINX_PORT:-18080}"
FARM_PORT="${FARM_PORT:-18081}"
AUTH_PORT="${AUTH_PORT:-18082}"
PROXY_IP="${PROXY_IP:-}"
PROXY_LABEL="${PROXY_LABEL:-代理}"
MAX_SIZE="${MAX_SIZE:-720}"
MAX_BITRATE="${MAX_BITRATE:-700000}"
MAX_FPS="${MAX_FPS:-20}"

if [ "$(id -u)" -ne 0 ]; then
  echo "[ERROR] Please run as root (sudo bash)." >&2
  exit 1
fi

ARCH_RAW="$(uname -m)"
case "$ARCH_RAW" in
  x86_64|amd64) ARCH="amd64"; FARM_ARCH="linux-amd64" ;;
  aarch64|arm64) ARCH="arm64"; FARM_ARCH="linux-arm64" ;;
  *) echo "[ERROR] Unsupported architecture: $ARCH_RAW" >&2; exit 1 ;;
esac

log() { echo -e "\033[1;34m[s8-web-remote]\033[0m $*"; }

# Preserve existing secrets on upgrade if not explicitly overridden
if [ -f "$INSTALL_DIR/auth/auth.env" ]; then
  log "Existing auth.env detected; preserving credentials unless overridden via env."
  # shellcheck disable=SC1090
  . "$INSTALL_DIR/auth/auth.env"
  AUTH_USER="${AUTH_USER:-${S8AUTH_USER:-admin}}"
  [ -z "${AUTH_PASS}" ] && AUTH_PASS="${S8AUTH_PASS:-}"
  [ -z "${AUTH_SECRET}" ] && AUTH_SECRET="${S8AUTH_SECRET:-}"
  [ -z "${PROXY_IP}" ] && PROXY_IP="${S8AUTH_PROXY_IP:-${S8AUTH_NTT_IP:-}}"
  [ "${PROXY_LABEL}" = "代理" ] && [ -n "${S8AUTH_PROXY_LABEL:-}" ] && PROXY_LABEL="${S8AUTH_PROXY_LABEL}"
fi
if [ -z "$FRP_TOKEN" ] && [ -f "$INSTALL_DIR/frp/frps.toml" ]; then
  FRP_TOKEN=$(awk -F'"' '/^auth\.token/{print $2; exit}' "$INSTALL_DIR/frp/frps.toml" 2>/dev/null || true)
fi

[ -z "$AUTH_PASS" ] && AUTH_PASS="$(openssl rand -base64 18 | tr -dc 'A-Za-z0-9' | head -c 16)"
[ -z "$AUTH_SECRET" ] && AUTH_SECRET="$(openssl rand -hex 32)"
[ -z "$FRP_TOKEN" ] && FRP_TOKEN="$(openssl rand -hex 24)"

log "Step 1/7: Installing base packages (curl, unzip, tar, openssl, nginx, iproute2)..."
if command -v apt-get >/dev/null 2>&1; then
  export DEBIAN_FRONTEND=noninteractive
  apt-get update -qq
  apt-get install -y -qq curl unzip tar openssl nginx iproute2 ca-certificates >/dev/null
elif command -v dnf >/dev/null 2>&1; then
  dnf install -y -q curl unzip tar openssl nginx iproute ca-certificates >/dev/null
elif command -v yum >/dev/null 2>&1; then
  yum install -y -q curl unzip tar openssl nginx iproute ca-certificates >/dev/null
else
  echo "[WARN] Unknown package manager; assuming curl/unzip/tar/openssl/nginx/ss are installed."
fi

mkdir -p "$INSTALL_DIR"/{bin,frp,farm/data,auth}

log "Step 2/7: Installing Android platform-tools (adb)..."
if [ ! -x "$INSTALL_DIR/platform-tools/adb" ]; then
  if [ "$ARCH" = "amd64" ]; then
    curl -fsSL "https://dl.google.com/android/repository/platform-tools-latest-linux.zip" -o /tmp/platform-tools.zip
    unzip -oq /tmp/platform-tools.zip -d "$INSTALL_DIR"
    rm -f /tmp/platform-tools.zip
  else
    # Fallback to distro adb on arm64 Linux
    if command -v apt-get >/dev/null 2>&1; then
      apt-get install -y -qq android-tools-adb >/dev/null || apt-get install -y -qq adb >/dev/null
    fi
    mkdir -p "$INSTALL_DIR/platform-tools"
    ln -sf "$(command -v adb)" "$INSTALL_DIR/platform-tools/adb"
  fi
fi
export HOME=/root
"$INSTALL_DIR/platform-tools/adb" start-server >/dev/null 2>&1 || true
if [ ! -f /root/.android/adbkey.pub ]; then
  "$INSTALL_DIR/platform-tools/adb" keygen /root/.android/adbkey >/dev/null 2>&1 || true
fi

log "Step 3/7: Installing frps v${FRP_VER} (${ARCH})..."
if [ ! -x "$INSTALL_DIR/frp/frps" ]; then
  FRP_TGZ="frp_${FRP_VER}_linux_${ARCH}.tar.gz"
  curl -fsSL "https://github.com/fatedier/frp/releases/download/v${FRP_VER}/${FRP_TGZ}" -o "/tmp/${FRP_TGZ}"
  tar -xzf "/tmp/${FRP_TGZ}" -C /tmp
  cp "/tmp/frp_${FRP_VER}_linux_${ARCH}/frps" "$INSTALL_DIR/frp/frps"
  chmod 755 "$INSTALL_DIR/frp/frps"
  rm -rf "/tmp/${FRP_TGZ}" "/tmp/frp_${FRP_VER}_linux_${ARCH}"
fi

cat << EOF > "$INSTALL_DIR/frp/frps.toml"
bindAddr = "0.0.0.0"
bindPort = ${FRP_PORT}
proxyBindAddr = "127.0.0.1"

auth.method = "token"
auth.token = "${FRP_TOKEN}"

transport.tls.force = true
allowPorts = [
  { single = ${ADB_PORT} }
]
EOF
chmod 600 "$INSTALL_DIR/frp/frps.toml"

log "Step 4/7: Installing Farm ${FARM_VER} (${FARM_ARCH})..."
if [ ! -x "$INSTALL_DIR/farm/farm" ]; then
  FARM_ASSET="farm-${FARM_ARCH}"
  curl -fsSL "https://github.com/liuzhuogood/Farm/releases/download/${FARM_VER}/${FARM_ASSET}" -o "$INSTALL_DIR/farm/farm"
  chmod 755 "$INSTALL_DIR/farm/farm"
fi

log "Step 5/7: Installing s8-auth login gateway & helper scripts..."
if [ "$AUTH_VER" = "latest" ]; then
  AUTH_URL="https://github.com/${REPO}/releases/latest/download/s8-auth-linux-${ARCH}"
else
  AUTH_URL="https://github.com/${REPO}/releases/download/${AUTH_VER}/s8-auth-linux-${ARCH}"
fi
systemctl stop s8-auth 2>/dev/null || true
if ! curl -fsSL "$AUTH_URL" -o "$INSTALL_DIR/auth/s8-auth"; then
  if command -v go >/dev/null 2>&1; then
    log "Prebuilt s8-auth not found; building from source with Go..."
    rm -rf /tmp/s8-web-remote-src
    curl -fsSL "https://github.com/${REPO}/archive/refs/heads/${BRANCH}.tar.gz" | tar -xz -C /tmp
    (cd "/tmp/s8-web-remote-${BRANCH}" && CGO_ENABLED=0 go build -ldflags="-s -w" -o "$INSTALL_DIR/auth/s8-auth" ./cmd/s8-auth)
    rm -rf "/tmp/s8-web-remote-${BRANCH}"
  else
    echo "[ERROR] Failed to download $AUTH_URL and Go is not installed." >&2
    exit 1
  fi
fi
chmod 755 "$INSTALL_DIR/auth/s8-auth"

cat << EOF > "$INSTALL_DIR/auth/auth.env"
S8AUTH_LISTEN=127.0.0.1:${AUTH_PORT}
S8AUTH_USER=${AUTH_USER}
S8AUTH_PASS=${AUTH_PASS}
S8AUTH_SECRET=${AUTH_SECRET}
S8AUTH_TITLE=${AUTH_TITLE}
S8AUTH_FRP_PORT=${FRP_PORT}
S8AUTH_ADB_SERIAL=127.0.0.1:${ADB_PORT}
S8AUTH_PROXY_IP=${PROXY_IP}
S8AUTH_PROXY_LABEL=${PROXY_LABEL}
EOF
chmod 600 "$INSTALL_DIR/auth/auth.env"

cat << EOF > "$INSTALL_DIR/stream.env"
S8_REAL_ADB=${INSTALL_DIR}/platform-tools/adb
S8_ADB_PORT=${ADB_PORT}
S8_MAX_SIZE=${MAX_SIZE}
S8_MAX_BITRATE=${MAX_BITRATE}
S8_MAX_FPS=${MAX_FPS}
EOF

curl -fsSL "${RAW_BASE}/scripts/adb-wrapper.sh" -o "$INSTALL_DIR/bin/adb"
curl -fsSL "${RAW_BASE}/scripts/adb-keepalive.sh" -o "$INSTALL_DIR/adb-keepalive.sh"
chmod 755 "$INSTALL_DIR/bin/adb" "$INSTALL_DIR/adb-keepalive.sh"

log "Step 6/7: Configuring BBR, firewall, systemd services, and Nginx..."
cat << 'EOF' > /etc/sysctl.d/99-s8-bbr.conf
net.core.default_qdisc = fq
net.ipv4.tcp_congestion_control = bbr
EOF
modprobe tcp_bbr 2>/dev/null || true
sysctl --system >/dev/null 2>&1 || true

if command -v firewall-cmd >/dev/null 2>&1 && systemctl is-active --quiet firewalld; then
  firewall-cmd --permanent --add-port="${FRP_PORT}/tcp" >/dev/null
  firewall-cmd --permanent --add-port="50000-50099/udp" >/dev/null
  firewall-cmd --reload >/dev/null
elif command -v ufw >/dev/null 2>&1 && ufw status | grep -q "Status: active"; then
  ufw allow "${FRP_PORT}/tcp" >/dev/null
  ufw allow 50000:50099/udp >/dev/null
fi

cat << EOF > /etc/systemd/system/s8-frps.service
[Unit]
Description=S8 Encrypted Reverse Tunnel Server (frps)
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
ExecStart=${INSTALL_DIR}/frp/frps -c ${INSTALL_DIR}/frp/frps.toml
Restart=always
RestartSec=3
Nice=-5

[Install]
WantedBy=multi-user.target
EOF

cat << EOF > /etc/systemd/system/s8-farm.service
[Unit]
Description=S8 Web-scrcpy Remote Control (Farm)
After=network-online.target s8-frps.service

[Service]
Type=simple
WorkingDirectory=${INSTALL_DIR}/farm
Environment=HOME=/root
Environment=PATH=${INSTALL_DIR}/bin:${INSTALL_DIR}/platform-tools:/usr/local/bin:/usr/bin:/bin
ExecStart=${INSTALL_DIR}/farm/farm -no-gui -listen 127.0.0.1:${FARM_PORT} -data-dir ${INSTALL_DIR}/farm/data
Restart=always
RestartSec=3
Nice=-5

[Install]
WantedBy=multi-user.target
EOF

cat << EOF > /etc/systemd/system/s8-auth.service
[Unit]
Description=S8 Remote Control Form Login Gateway
After=network-online.target

[Service]
Type=simple
EnvironmentFile=${INSTALL_DIR}/auth/auth.env
ExecStart=${INSTALL_DIR}/auth/s8-auth
Restart=always
RestartSec=2

[Install]
WantedBy=multi-user.target
EOF

cat << EOF > /etc/systemd/system/s8-adb-keepalive.service
[Unit]
Description=S8 ADB Tunnel Keepalive
After=network-online.target s8-frps.service

[Service]
Type=simple
EnvironmentFile=${INSTALL_DIR}/stream.env
ExecStart=${INSTALL_DIR}/adb-keepalive.sh
Restart=always
RestartSec=5

[Install]
WantedBy=multi-user.target
EOF

NGINX_CONF="/etc/nginx/conf.d/s8-remote-${NGINX_PORT}.conf"
cat << EOF > "$NGINX_CONF"
server {
    listen 127.0.0.1:${NGINX_PORT};
    server_name ${DOMAIN};

    absolute_redirect off;
    client_max_body_size 256m;

    location = /_s8auth/verify {
        internal;
        proxy_pass http://127.0.0.1:${AUTH_PORT}/_s8auth/verify;
        proxy_pass_request_body off;
        proxy_set_header Content-Length "";
        proxy_set_header X-Original-URI \$request_uri;
        proxy_set_header Host \$host;
        proxy_set_header Cookie \$http_cookie;
    }

    location ^~ /_s8auth/ {
        proxy_pass http://127.0.0.1:${AUTH_PORT};
        proxy_http_version 1.1;
        proxy_set_header Host \$host;
        proxy_set_header X-Real-IP \$remote_addr;
        proxy_set_header X-Forwarded-For \$proxy_add_x_forwarded_for;
        proxy_set_header CF-Connecting-IP \$http_cf_connecting_ip;
        proxy_set_header X-Forwarded-Proto https;
    }

    location ~ ^/(api/|ws$) {
        auth_request /_s8auth/verify;
        error_page 401 = @s8auth_api_401;

        proxy_pass http://127.0.0.1:${FARM_PORT};
        proxy_http_version 1.1;
        proxy_set_header Upgrade \$http_upgrade;
        proxy_set_header Connection "upgrade";
        proxy_set_header Host \$host;
        proxy_set_header X-Real-IP \$remote_addr;
        proxy_set_header X-Forwarded-For \$proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto https;
        proxy_buffering off;
        proxy_read_timeout 3600s;
        proxy_send_timeout 3600s;
    }

    location / {
        auth_request /_s8auth/verify;
        error_page 401 = @s8auth_login;

        proxy_pass http://127.0.0.1:${FARM_PORT};
        proxy_http_version 1.1;
        proxy_set_header Upgrade \$http_upgrade;
        proxy_set_header Connection "upgrade";
        proxy_set_header Host \$host;
        proxy_set_header X-Real-IP \$remote_addr;
        proxy_set_header X-Forwarded-For \$proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto https;
        proxy_set_header Accept-Encoding "";
        proxy_buffering off;
        proxy_read_timeout 3600s;
        proxy_send_timeout 3600s;

        sub_filter '</body>' '<script src="/_s8auth/mobile-helper.js?v=5" defer></script></body>';
        sub_filter_once on;
    }

    location @s8auth_login {
        return 302 /_s8auth/login?next=\$request_uri;
    }

    location @s8auth_api_401 {
        default_type application/json;
        return 401 '{"error":"unauthorized","login_url":"/_s8auth/login"}';
    }
}
EOF

log "Step 7/7: Starting services..."
systemctl daemon-reload
systemctl enable --now s8-frps s8-farm s8-auth s8-adb-keepalive nginx
nginx -t
systemctl reload nginx

VPS_PUB_IP=$(curl -fsS --max-time 4 https://api.ipify.org 2>/dev/null || hostname -I | awk '{print $1}')
ADB_PUB_KEY=""
[ -f /root/.android/adbkey.pub ] && ADB_PUB_KEY="$(cat /root/.android/adbkey.pub)"

echo ""
echo "================================================================"
echo "  s8-web-remote VPS deployment complete!"
echo "================================================================"
echo "  Local Nginx Upstream : http://127.0.0.1:${NGINX_PORT}"
echo "  Web Login User       : ${AUTH_USER}"
echo "  Web Login Password   : ${AUTH_PASS}"
echo "  FRP Tunnel Endpoint  : ${VPS_PUB_IP}:${FRP_PORT} (TLS required)"
echo "  FRP Auth Token       : ${FRP_TOKEN}"
echo "  Stream Profile       : max_size=${MAX_SIZE} bitrate=${MAX_BITRATE} fps=${MAX_FPS}"
echo "  Credentials File     : ${INSTALL_DIR}/auth/auth.env (chmod 600)"
echo "----------------------------------------------------------------"
echo "  Expose http://127.0.0.1:${NGINX_PORT} via Cloudflare Tunnel or HTTPS Nginx."
echo "----------------------------------------------------------------"
if [ -n "$ADB_PUB_KEY" ]; then
  echo "  VPS ADB Public Key (/root/.android/adbkey.pub):"
  echo "  ${ADB_PUB_KEY}"
  echo "----------------------------------------------------------------"
  echo "  Run on rooted Android device (via adb shell su -c ...):"
  echo "  VPS_IP=${VPS_PUB_IP} VPS_PORT=${FRP_PORT} FRP_TOKEN=${FRP_TOKEN} ADB_PORT=${ADB_PORT} \\"
  echo "  ADB_PUB_KEY='${ADB_PUB_KEY}' \\"
  echo "  sh -c \"\$(curl -fsSL ${RAW_BASE}/install-android.sh)\""
fi
echo "================================================================"
