#!/usr/bin/env bash
# Keeps ADB connected to the local frps forwarded loopback port whenever the tunnel is up.
export HOME="${HOME:-/root}"
ADB="${S8_REAL_ADB:-/opt/s8-remote/platform-tools/adb}"
ADB_PORT="${S8_ADB_PORT:-15555}"
TARGET="127.0.0.1:${ADB_PORT}"

"$ADB" start-server >/dev/null 2>&1 || true

while true; do
  if ss -tln | grep -q "127\.0\.0\.1:${ADB_PORT} "; then
    st=$("$ADB" devices 2>/dev/null | awk -v t="$TARGET" '$1==t{print $2}')
    if [ "$st" != "device" ]; then
      [ -n "$st" ] && "$ADB" disconnect "$TARGET" >/dev/null 2>&1 || true
      "$ADB" connect "$TARGET" >/dev/null 2>&1 || true
    fi
  fi
  sleep 10
done
