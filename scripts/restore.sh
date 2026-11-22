#!/usr/bin/env bash
# Motion (Go) restore — restores a backup produced by scripts/backup.sh.
#
# Restore order matters: the environment file (MOTION_ENCRYPTION_KEY) is put in
# place before the application starts, otherwise encrypted media cannot be read.
#
# Usage:
#   ./scripts/restore.sh <backup-dir> [--host-dir DIR] [--force]
#
# Environment:
#   MOTION_CONTAINER   docker container name (default: motion)
#   MOTION_HOME        host-mode application directory (default: current dir)
#
# The application is stopped before restoring and started again afterwards.
# In host mode, existing non-empty data/uploads/outputs require --force.
set -euo pipefail

BACKUP_DIR="${1:?usage: restore.sh <backup-dir> [--host-dir DIR] [--force]}"
shift || true
HOST_DIR=""
FORCE=0
while [[ $# -gt 0 ]]; do
  case "$1" in
    --host-dir) HOST_DIR="$2"; shift 2 ;;
    --force) FORCE=1; shift ;;
    -h|--help) sed -n '2,22p' "$0"; exit 0 ;;
    *) echo "unknown option: $1" >&2; exit 2 ;;
  esac
done

[[ -d "$BACKUP_DIR" ]] || { echo "restore: $BACKUP_DIR does not exist" >&2; exit 1; }
[[ -f "$BACKUP_DIR/SHA256SUMS" ]] || { echo "restore: missing SHA256SUMS" >&2; exit 1; }
[[ -s "$BACKUP_DIR/data/app.db" ]] || { echo "restore: backup has no data/app.db" >&2; exit 1; }
( cd "$BACKUP_DIR" && sha256sum -c SHA256SUMS ) >/dev/null || {
  echo "restore: integrity check FAILED — refusing to restore" >&2
  exit 1
}

MODE="host"
CONTAINER="${MOTION_CONTAINER:-motion}"
if [[ -z "$HOST_DIR" ]] && command -v docker >/dev/null 2>&1 && docker info >/dev/null 2>&1; then
  MODE="docker"
fi
HOST_DIR="${HOST_DIR:-${MOTION_HOME:-$PWD}}"

echo "Motion restore <- $BACKUP_DIR (mode: $MODE)"

if [[ "$MODE" == "docker" ]]; then
  if ! docker inspect "$CONTAINER" >/dev/null 2>&1; then
    echo "restore: container '$CONTAINER' not found (set MOTION_CONTAINER)" >&2
    exit 1
  fi
  echo "stopping $CONTAINER..."
  docker stop --time 20 "$CONTAINER" >/dev/null

  if [[ -f "$BACKUP_DIR/env" ]]; then
    cp "$BACKUP_DIR/env" .env
    chmod 600 .env
    echo "restored .env (contains MOTION_ENCRYPTION_KEY)"
  else
    echo "WARNING: backup has no env file; encrypted media will not be readable without the original key." >&2
  fi
  for dir in data uploads outputs; do
    [[ -d "$BACKUP_DIR/$dir" ]] || continue
    docker cp "$BACKUP_DIR/$dir/." "$CONTAINER:/app/$dir" >/dev/null
  done

  # docker cp preserves the host user's ownership. The app runs as `motion`,
  # so fix the volume ownership before starting it, otherwise SQLite/uploads
  # are not writable.
  IMAGE="$(docker inspect -f '{{.Config.Image}}' "$CONTAINER")"
  if [[ -n "$IMAGE" ]]; then
    echo "fixing volume ownership..."
    docker run --rm --volumes-from "$CONTAINER" --user 0:0 --entrypoint /bin/sh "$IMAGE" \
      -c 'chown -R motion:motion /app/data /app/uploads /app/outputs' >/dev/null
  fi

  echo "starting $CONTAINER..."
  docker start "$CONTAINER" >/dev/null
  echo "waiting for $CONTAINER to become healthy..."
  for i in $(seq 1 60); do
    if docker exec "$CONTAINER" wget -qO- http://localhost:8080/health >/dev/null 2>&1; then
      echo "restore complete; $CONTAINER is healthy."
      exit 0
    fi
    sleep 1
  done
  echo "restore: $CONTAINER did not become healthy; check docker logs $CONTAINER" >&2
  exit 1
else
  [[ -d "$HOST_DIR" ]] || { echo "restore: $HOST_DIR does not exist" >&2; exit 1; }
  if command -v pgrep >/dev/null 2>&1 && pgrep -x motion >/dev/null 2>&1; then
    echo "restore: a 'motion' process is running; stop it first" >&2
    exit 1
  fi
  if [[ "$FORCE" -eq 0 ]]; then
    for dir in data uploads outputs; do
      if [[ -d "$HOST_DIR/$dir" ]] && [[ -n "$(ls -A "$HOST_DIR/$dir" 2>/dev/null)" ]]; then
        echo "restore: $HOST_DIR/$dir is not empty; refusing to overwrite (use --force)" >&2
        exit 1
      fi
    done
  fi
  if [[ -f "$BACKUP_DIR/env" ]]; then
    cp "$BACKUP_DIR/env" "$HOST_DIR/.env"
    chmod 600 "$HOST_DIR/.env"
    echo "restored .env (contains MOTION_ENCRYPTION_KEY)"
  else
    echo "WARNING: backup has no env file; encrypted media will not be readable without the original key." >&2
  fi
  for dir in data uploads outputs; do
    [[ -d "$BACKUP_DIR/$dir" ]] || continue
    mkdir -p "$HOST_DIR/$dir"
    cp -a "$BACKUP_DIR/$dir/." "$HOST_DIR/$dir/"
  done
fi

echo "restore complete. Verify the health endpoint and open the app."
