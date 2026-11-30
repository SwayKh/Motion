#!/usr/bin/env bash
# Starts an isolated Motion instance for the Playwright suite.
# Everything lives under /tmp/opencode/motion-e2e (override with MOTION_E2E_DIR).
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
BASE="${MOTION_E2E_DIR:-/tmp/opencode/motion-e2e}"
TMP_ROOT="${TMPDIR:-/tmp}"
TMP_ROOT="${TMP_ROOT%/}"
case "$BASE" in
  /tmp/*|/var/tmp/*|"$TMP_ROOT"/*) ;;
  *)
    echo "server.sh: refusing to use MOTION_E2E_DIR=$BASE outside a temporary directory" >&2
    exit 2
    ;;
esac
mkdir -p "$BASE"
BASE="$(cd "$BASE" && pwd -P)"
case "$BASE" in
  /tmp/*|/var/tmp/*|"$TMP_ROOT"/*) ;;
  *)
    echo "server.sh: refusing to use MOTION_E2E_DIR=$BASE outside a temporary directory" >&2
    exit 2
    ;;
esac
DATA="$BASE/data"
FIX="$BASE/fixtures"
BIN="$BASE/motion"
PORT="${MOTION_E2E_PORT:-18084}"

rm -rf "$DATA" "$FIX"
mkdir -p "$DATA" "$FIX"

ff() { ffmpeg -hide_banner -loglevel error -y "$@"; }

# 6 s 640x360@24 clip with audio and visibly changing frames.
ff -f lavfi -i "testsrc2=size=640x360:rate=24:duration=6" \
   -f lavfi -i "sine=frequency=440:sample_rate=44100:duration=6" -shortest \
   -c:v libx264 -preset ultrafast -pix_fmt yuv420p -c:a aac "$FIX/clip.mp4"

# 4 s 480x480@24 second clip for overlays / multi-clip tests.
ff -f lavfi -i "testsrc=size=480x480:rate=24:duration=4" \
   -f lavfi -i "sine=frequency=660:sample_rate=44100:duration=4" -shortest \
   -c:v libx264 -preset ultrafast -pix_fmt yuv420p -c:a aac "$FIX/overlay.mp4"

# Black base with audio: reliable pixel assertions for overlay renders.
ff -f lavfi -i "color=c=black:s=640x360:r=24:d=6" \
   -f lavfi -i "sine=frequency=330:sample_rate=44100:duration=6" -shortest \
   -c:v libx264 -preset ultrafast -pix_fmt yuv420p -c:a aac "$FIX/black.mp4"

# Video without audio (for the missing-audio error path).
ff -f lavfi -i "testsrc2=size=640x360:rate=24:duration=4" \
   -c:v libx264 -preset ultrafast -pix_fmt yuv420p "$FIX/noaudio.mp4"

# Still images.
ff -f lavfi -i "color=c=red:s=200x200" -frames:v 1 "$FIX/still.png"
ff -f lavfi -i "color=c=blue:s=200x200" -frames:v 1 "$FIX/still2.png"

# Invalid uploads.
printf 'this is definitely not a video' > "$FIX/invalid.mp4"
printf 'plain text notes' > "$FIX/notes.txt"

(cd "$ROOT" && go build -o "$BIN" .)

env \
  APP_ENV=development \
  PORT="$PORT" \
  BASE_URL="http://127.0.0.1:$PORT" \
  MOTION_DATA_DIR="$DATA" \
  MOTION_UPLOAD_DIR="$DATA/uploads" \
  MOTION_OUTPUT_DIR="$DATA/outputs" \
  MOTION_TEMP_DIR="$DATA/tmp" \
  MOTION_PREVIEW_DIR="$DATA/previews" \
  REQUIRE_EMAIL_VERIFICATION=false \
  DEV_EMAIL_OUTBOX=true \
  SECURE_COOKIES=false \
  JOB_TIMEOUT=10m \
  RATE_LIMIT_LOGIN=1000 \
  RATE_LIMIT_REGISTER=1000 \
  RATE_LIMIT_RESET=1000 \
  RATE_LIMIT_VERIFY=1000 \
  RATE_LIMIT_UPLOAD=1000 \
  "$BIN" &
SERVER_PID=$!
echo "$SERVER_PID" > "$BASE/server.pid"

cleanup() {
  kill "$SERVER_PID" 2>/dev/null || true
  wait "$SERVER_PID" 2>/dev/null || true
  # Only ever remove the isolated test directories.
  rm -rf "$DATA" "$FIX" "$BIN"
}
trap cleanup EXIT INT TERM

wait "$SERVER_PID" || true
