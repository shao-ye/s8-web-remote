#!/usr/bin/env bash
# ADB wrapper for Farm / scrcpy-server:
# 1. Strips 6 redundant scrcpy default flags so /proc/self/cmdline stays under
#    Samsung Android 9's ~256B stack buffer in ACodec::setupVideoEncoder (prevents SIGABRT 134).
# 2. Clamps resolution / bitrate / fps for low-latency WAN remote control.
# Configurable via /opt/s8-remote/stream.env or environment variables.

[ -f /opt/s8-remote/stream.env ] && . /opt/s8-remote/stream.env

REAL_ADB="${S8_REAL_ADB:-/opt/s8-remote/platform-tools/adb}"
MAX_SIZE="${S8_MAX_SIZE:-720}"
MAX_BITRATE="${S8_MAX_BITRATE:-700000}"
MAX_FPS="${S8_MAX_FPS:-20}"

is_scrcpy=0
for arg in "$@"; do
  if [ "$arg" = "com.genymobile.scrcpy.Server" ]; then
    is_scrcpy=1
    break
  fi
done

if [ "$is_scrcpy" -eq 0 ]; then
  exec "$REAL_ADB" "$@"
fi

filtered=()
for arg in "$@"; do
  case "$arg" in
    video=true|control=true|video_codec=h264|send_dummy_byte=true|send_stream_meta=true|send_frame_meta=true)
      continue
      ;;
    max_size=*)
      val="${arg#max_size=}"
      if [ "$MAX_SIZE" -gt 0 ] 2>/dev/null; then
        if [ "$val" -eq 0 ] 2>/dev/null || [ "$val" -gt "$MAX_SIZE" ] 2>/dev/null; then
          arg="max_size=${MAX_SIZE}"
        fi
      fi
      ;;
    video_bit_rate=*)
      val="${arg#video_bit_rate=}"
      if [ "$MAX_BITRATE" -gt 0 ] 2>/dev/null && [ "$val" -gt "$MAX_BITRATE" ] 2>/dev/null; then
        arg="video_bit_rate=${MAX_BITRATE}"
      fi
      ;;
    max_fps=*)
      val="${arg#max_fps=}"
      if [ "$MAX_FPS" -gt 0 ] 2>/dev/null; then
        if [ "$val" -eq 0 ] 2>/dev/null || [ "$val" -gt "$MAX_FPS" ] 2>/dev/null; then
          arg="max_fps=${MAX_FPS}"
        fi
      fi
      ;;
  esac
  filtered+=("$arg")
done

exec "$REAL_ADB" "${filtered[@]}"
