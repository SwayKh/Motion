#!/usr/bin/env bash
# Motion (Go) backup — creates a restorable snapshot of the database, media
# directories and the environment file (which holds MOTION_ENCRYPTION_KEY).
#
# A backup WITHOUT the encryption key is not complete: media encrypted with that
# key is permanently unreadable without it.
#
# Modes:
#   docker (default when Docker is available): stops the `motion` container,
#     copies /app/data, /app/uploads and /app/outputs out of it, then starts it.
#   host (--host-dir DIR): archives data/, uploads/, outputs/ and .env from DIR.
#     Stop the application first unless you pass --online.
#
# Usage:
#   ./scripts/backup.sh [--online] [-o OUTPUT_DIR] [--host-dir DIR]
#
# Environment:
#   MOTION_CONTAINER   docker container name (default: motion)
#   MOTION_HOME        host-mode application directory (default: current dir)
set -euo pipefail
umask 077

ONLINE=0
OUT=""
HOST_DIR=""
while [[ $# -gt 0 ]]; do
  case "$1" in
    --online) ONLINE=1; shift ;;
    -o|--output) OUT="$2"; shift 2 ;;
    --host-dir) HOST_DIR="$2"; shift 2 ;;
    -h|--help) sed -n '2,23p' "$0"; exit 0 ;;
    *) echo "unknown option: $1" >&2; exit 2 ;;
  esac
done

STAMP="$(date -u +%Y%m%dT%H%M%SZ)"
OUT="${OUT:-./motion-backup-$STAMP}"
mkdir -p "$OUT"
OUT="$(cd "$OUT" && pwd -P)"

MODE="host"
CONTAINER="${MOTION_CONTAINER:-motion}"
if [[ -z "$HOST_DIR" ]] && command -v docker >/dev/null 2>&1 && docker info >/dev/null 2>&1; then
  MODE="docker"
fi
HOST_DIR="${HOST_DIR:-${MOTION_HOME:-$PWD}}"
[[ -d "$HOST_DIR" ]] || { echo "backup: $HOST_DIR does not exist" >&2; exit 1; }
HOST_DIR="$(cd "$HOST_DIR" && pwd -P)"
[[ "$HOST_DIR" != "/" ]] || { echo "backup: refusing to use / as the application directory" >&2; exit 2; }

# Never let a mistyped -o delete live data. The destination must be empty or a
# previous Motion backup (identified by its marker file), and must not be the
# application directory or one of its live media directories.
case "$OUT" in
  "/"|"$HOST_DIR"|"$HOST_DIR/data"|"$HOST_DIR/uploads"|"$HOST_DIR/outputs")
    echo "backup: refusing to use $OUT as the backup directory" >&2
    exit 2
    ;;
esac
case "$HOST_DIR" in
  "$OUT"/*)
    echo "backup: refusing to use an ancestor of the application directory ($OUT)" >&2
    exit 2
    ;;
esac
# Copying a live media directory into a backup nested inside that same
# directory can recurse or silently omit files. Refuse all managed subpaths.
for live in data uploads outputs; do
  case "$OUT" in
    "$HOST_DIR/$live"|"$HOST_DIR/$live"/*)
      echo "backup: refusing to put the backup inside $HOST_DIR/$live" >&2
      exit 2
      ;;
  esac
done
if [[ -n "$(ls -A "$OUT" 2>/dev/null)" && ! -f "$OUT/.motion-backup" ]]; then
  echo "backup: $OUT is not empty and is not a previous Motion backup" >&2
  echo "backup: choose a new or empty output directory" >&2
  exit 2
fi
touch "$OUT/.motion-backup"

echo "Motion backup -> $OUT (mode: $MODE)"
if [[ "$ONLINE" -eq 1 ]]; then
  echo "WARNING: --online uses SQLite's online backup for the database, but media files may still be captured mid-write." >&2
  echo "WARNING: prefer stopping the service for a fully consistent snapshot." >&2
fi

IMAGE=""
if [[ "$MODE" == "docker" ]]; then
  if ! docker inspect "$CONTAINER" >/dev/null 2>&1; then
    echo "backup: container '$CONTAINER' not found (set MOTION_CONTAINER)" >&2
    exit 1
  fi
  IMAGE="$(docker inspect -f '{{.Config.Image}}' "$CONTAINER")"
  WAS_RUNNING="$(docker inspect -f '{{.State.Running}}' "$CONTAINER")"
  cleanup() {
    if [[ "$ONLINE" -eq 0 && "$WAS_RUNNING" == "true" ]]; then
      echo "starting $CONTAINER..."
      docker start "$CONTAINER" >/dev/null
    fi
  }
  trap cleanup EXIT
  if [[ "$ONLINE" -eq 0 && "$WAS_RUNNING" == "true" ]]; then
    echo "stopping $CONTAINER for a consistent snapshot..."
    docker stop --time 30 "$CONTAINER" >/dev/null
  fi
  rm -rf "$OUT/data" "$OUT/uploads" "$OUT/outputs"
  if [[ "$ONLINE" -eq 1 ]]; then
    echo "copying a consistent database snapshot with sqlite3..."
    docker exec "$CONTAINER" sh -c 'rm -f /tmp/motion-backup.db && sqlite3 /app/data/app.db ".backup /tmp/motion-backup.db"' >/dev/null
    mkdir -p "$OUT/data"
    docker cp "$CONTAINER:/tmp/motion-backup.db" "$OUT/data/app.db" >/dev/null
    docker exec "$CONTAINER" rm -f /tmp/motion-backup.db >/dev/null || true
    docker cp "$CONTAINER:/app/uploads" "$OUT/uploads" >/dev/null
    docker cp "$CONTAINER:/app/outputs" "$OUT/outputs" >/dev/null
  else
    docker cp "$CONTAINER:/app/data" "$OUT/data" >/dev/null
    docker cp "$CONTAINER:/app/uploads" "$OUT/uploads" >/dev/null
    docker cp "$CONTAINER:/app/outputs" "$OUT/outputs" >/dev/null
  fi
  # The environment file lives on the host next to the compose file.
  if [[ -f "$HOST_DIR/.env" ]]; then
    rm -f "$OUT/env"
    cp "$HOST_DIR/.env" "$OUT/env"
  else
    echo "WARNING: no .env found; if encryption is enabled, back up MOTION_ENCRYPTION_KEY separately." >&2
  fi
else
  if [[ "$ONLINE" -eq 0 ]] && command -v pgrep >/dev/null 2>&1 && pgrep -x motion >/dev/null 2>&1; then
    echo "backup: a 'motion' process is running; stop it first or use --online" >&2
    exit 1
  fi
  rm -rf "$OUT/data" "$OUT/uploads" "$OUT/outputs"
  if [[ "$ONLINE" -eq 1 ]]; then
    command -v sqlite3 >/dev/null 2>&1 || {
      echo "backup: --online requires the sqlite3 command; install it or stop the application and retry without --online" >&2
      exit 1
    }
    mkdir -p "$OUT/data"
    sqlite3 "$HOST_DIR/data/app.db" ".backup '$OUT/data/app.db'"
    for dir in uploads outputs; do
      if [[ -d "$HOST_DIR/$dir" ]]; then
        cp -a "$HOST_DIR/$dir" "$OUT/$dir"
      fi
    done
  else
    for dir in data uploads outputs; do
      if [[ -d "$HOST_DIR/$dir" ]]; then
        cp -a "$HOST_DIR/$dir" "$OUT/$dir"
      fi
    done
  fi
  if [[ -f "$HOST_DIR/.env" ]]; then
    rm -f "$OUT/env"
    cp "$HOST_DIR/.env" "$OUT/env"
  else
    echo "WARNING: no .env found; if encryption is enabled, back up MOTION_ENCRYPTION_KEY separately." >&2
  fi
fi

# A backup without a database is not restorable.
if [[ ! -s "$OUT/data/app.db" ]]; then
  echo "backup: $OUT/data/app.db is missing or empty; refusing to report success" >&2
  exit 1
fi

# Scratch, regenerable caches and interrupted migration temporaries do not
# need to be kept. In particular, never put a decrypted .dec scratch file in a
# backup.
rm -rf "$OUT/data/tmp" "$OUT/data/previews" "$OUT/data/outbox.log"
find "$OUT/uploads" "$OUT/outputs" -type f \( -name '*.dec' -o -name '*.enc' -o -name 'motion-ready-*' -o -name '.*.part.*' \) -delete 2>/dev/null || true

# Verify that every media path referenced by the database snapshot exists in
# the backup. This catches the common online-backup race where a file was
# created or deleted between the database snapshot and the media copy. It also
# catches custom storage paths that the script does not know how to copy.
query_backup_db() {
  if command -v sqlite3 >/dev/null 2>&1; then
    sqlite3 "$OUT/data/app.db" "$1"
    return
  fi
  if [[ "$MODE" == "docker" && -n "$IMAGE" ]]; then
    docker run --rm --user "$(id -u):$(id -g)" --entrypoint sqlite3 -v "$OUT/data:/backup" "$IMAGE" /backup/app.db "$1"
    return
  fi
  return 1
}

if command -v sqlite3 >/dev/null 2>&1 || [[ "$MODE" == "docker" && -n "$IMAGE" ]]; then
  if ! referenced="$(query_backup_db "
    SELECT original_path FROM videos WHERE COALESCE(original_path, '') <> ''
    UNION SELECT output_path FROM videos WHERE COALESCE(output_path, '') <> ''
    UNION SELECT output_path FROM jobs WHERE COALESCE(output_path, '') <> ''
    UNION SELECT source_path FROM jobs WHERE COALESCE(source_path, '') <> '';
  ")"; then
    echo "backup: failed to query the database for media references" >&2
    exit 1
  fi
  missing=0
  while IFS= read -r path; do
    [[ -n "$path" ]] || continue
    case "$path" in
      /app/uploads/*) rel="uploads/${path#/app/uploads/}" ;;
      /app/outputs/*) rel="outputs/${path#/app/outputs/}" ;;
      "$HOST_DIR"/*) rel="${path#"$HOST_DIR"/}" ;;
      /*) rel="" ;;
      *) rel="${path#./}" ;;
    esac
    if [[ -z "$rel" || "$rel" == .. || "$rel" == ../* || "$rel" == */../* ]]; then
      echo "backup: database references $path, which is outside the copied storage directories" >&2
      missing=1
    elif [[ ! -f "$OUT/$rel" ]]; then
      echo "backup: database references $path but the file is missing from the snapshot" >&2
      missing=1
    fi
  done <<< "$referenced"
  if [[ "$missing" -ne 0 ]]; then
    echo "backup: refusing to report success; use a stopped-service backup or retry --online" >&2
    exit 1
  fi
else
  echo "WARNING: sqlite3 is unavailable; database/media consistency was not verified." >&2
fi

if [[ -f "$OUT/env" ]]; then
  chmod 600 "$OUT/env"
fi
chmod -R go-rwx "$OUT"

( cd "$OUT" && find . -type f ! -name SHA256SUMS -print0 | sort -z | xargs -0 sha256sum > SHA256SUMS )

SIZE="$(du -sh "$OUT" | cut -f1)"
echo "backup complete: $OUT ($SIZE)"
echo "IMPORTANT: keep this directory private; env contains MOTION_ENCRYPTION_KEY."
