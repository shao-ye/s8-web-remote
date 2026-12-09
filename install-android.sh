#!/system/bin/sh
# One-command Android (rooted / Magisk) installer for s8-web-remote
# Required env:
#   VPS_IP=<vps-ip> FRP_TOKEN=<token>
# Optional env:
#   VPS_PORT=7443 ADB_PORT=15555 PROXY_URL=socks5://127.0.0.1:20015
#   ADB_PUB_KEY="QAAA..." MODDIR=/data/adb/modules/s8_gateway FRP_VER=0.72.0

set -e

REPO="${REPO:-shao-ye/s8-web-remote}"
BRANCH="${BRANCH:-main}"
RAW_BASE="https://raw.githubusercontent.com/${REPO}/${BRANCH}"

VPS_IP="${VPS_IP:-}"
VPS_PORT="${VPS_PORT:-7443}"
FRP_TOKEN="${FRP_TOKEN:-}"
ADB_PORT="${ADB_PORT:-15555}"
PROXY_URL="${PROXY_URL:-}"
ADB_PUB_KEY="${ADB_PUB_KEY:-}"
MODDIR="${MODDIR:-/data/adb/modules/s8_gateway}"
FRP_VER="${FRP_VER:-0.72.0}"
FRPCBIN="/data/local/tmp/s8-frpc"

if [ "$(id -u)" -ne 0 ]; then
  echo "[ERROR] Please run as root (su)." >&2
  exit 1
fi
if [ -z "$VPS_IP" ] || [ -z "$FRP_TOKEN" ]; then
  echo "[ERROR] VPS_IP and FRP_TOKEN are required." >&2
  exit 1
fi

mkdir -p "$MODDIR"

# 1. Install arm64 frpc
if [ ! -x "$MODDIR/frpc" ]; then
  echo "[s8-web-remote] Downloading frpc v${FRP_VER} (linux_arm64)..."
  TGZ="/data/local/tmp/frp_${FRP_VER}_linux_arm64.tar.gz"
  curl -fsSL "https://github.com/fatedier/frp/releases/download/v${FRP_VER}/frp_${FRP_VER}_linux_arm64.tar.gz" -o "$TGZ"
  tar -xzf "$TGZ" -C /data/local/tmp
  cp "/data/local/tmp/frp_${FRP_VER}_linux_arm64/frpc" "$MODDIR/frpc"
  chmod 755 "$MODDIR/frpc"
  rm -rf "$TGZ" "/data/local/tmp/frp_${FRP_VER}_linux_arm64"
fi
cp "$MODDIR/frpc" "$FRPCBIN"
chmod 755 "$FRPCBIN"

# 2. Write direct & optional proxy frpc configs
cat << EOF > "$MODDIR/frpc-direct.toml"
serverAddr = "${VPS_IP}"
serverPort = ${VPS_PORT}

auth.method = "token"
auth.token = "${FRP_TOKEN}"

loginFailExit = false
transport.tls.enable = true
transport.heartbeatInterval = 20
transport.heartbeatTimeout = 60

[[proxies]]
name = "s8-adb"
type = "tcp"
localIP = "127.0.0.1"
localPort = 5555
remotePort = ${ADB_PORT}
EOF
chmod 600 "$MODDIR/frpc-direct.toml"

if [ -n "$PROXY_URL" ]; then
  cat << EOF > "$MODDIR/frpc-proxy.toml"
serverAddr = "${VPS_IP}"
serverPort = ${VPS_PORT}

auth.method = "token"
auth.token = "${FRP_TOKEN}"

loginFailExit = false
transport.proxyURL = "${PROXY_URL}"
transport.tls.enable = true
transport.heartbeatInterval = 20
transport.heartbeatTimeout = 60

[[proxies]]
name = "s8-adb"
type = "tcp"
localIP = "127.0.0.1"
localPort = 5555
remotePort = ${ADB_PORT}
EOF
  chmod 600 "$MODDIR/frpc-proxy.toml"
  cp "$MODDIR/frpc-proxy.toml" "$MODDIR/frpc.toml"

  cat << EOF > "$MODDIR/frpc-guard.conf"
MODDIR="${MODDIR}"
VPS_IP="${VPS_IP}"
VPS_PORT="${VPS_PORT}"
PROXY_URL="${PROXY_URL}"
EOF
  chmod 600 "$MODDIR/frpc-guard.conf"
  curl -fsSL "${RAW_BASE}/android/frpc-guard.sh" -o "$MODDIR/frpc-guard.sh"
  chmod 755 "$MODDIR/frpc-guard.sh"
else
  cp "$MODDIR/frpc-direct.toml" "$MODDIR/frpc.toml"
fi
chmod 600 "$MODDIR/frpc.toml"

# 3. Pre-authorize VPS ADB public key
if [ -n "$ADB_PUB_KEY" ]; then
  mkdir -p /data/misc/adb
  touch /data/misc/adb/adb_keys
  if ! grep -Fq "$ADB_PUB_KEY" /data/misc/adb/adb_keys; then
    echo "$ADB_PUB_KEY" >> /data/misc/adb/adb_keys
  fi
  chown system:shell /data/misc/adb/adb_keys 2>/dev/null || true
  chmod 640 /data/misc/adb/adb_keys
fi

# 4. Enable loopback-only ADB TCP 5555 (drop non-loopback)
iptables -C INPUT ! -i lo -p tcp --dport 5555 -j DROP 2>/dev/null || iptables -I INPUT 1 ! -i lo -p tcp --dport 5555 -j DROP
ip6tables -C INPUT ! -i lo -p tcp --dport 5555 -j DROP 2>/dev/null || ip6tables -I INPUT 1 ! -i lo -p tcp --dport 5555 -j DROP
if [ "$(getprop service.adb.tcp.port 2>/dev/null)" != "5555" ]; then
  setprop service.adb.tcp.port 5555
  stop adbd
  start adbd
fi

# 5. Start frpc (+ frpc-guard if proxy configured)
pkill -f "$FRPCBIN" 2>/dev/null || true
sleep 1
nohup "$FRPCBIN" -c "$MODDIR/frpc.toml" </dev/null >/data/local/tmp/s8-frpc.log 2>&1 &
echo $! > /data/local/tmp/s8-frpc.pid
if [ -x "$MODDIR/frpc-guard.sh" ]; then
  nohup "$MODDIR/frpc-guard.sh" </dev/null >/dev/null 2>&1 &
fi

sleep 2
echo "[s8-web-remote] Android client started:"
tail -n 5 /data/local/tmp/s8-frpc.log 2>/dev/null || true
