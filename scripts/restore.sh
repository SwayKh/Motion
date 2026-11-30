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
#   MOTION_CONTAINER      docker container name (default: motion)
#   MOTION_COMPOSE_DIR    directory containing docker-compose.yml (default: current dir)
#   MOTION_COMPOSE_SERVICE compose service name (default: motion)
#   MOTION_HOME           host-mode application directory (default: current dir)
#
# The application is stopped before restoring and started again afterwards.
# In host mode, existing non-empty data/uploads/outputs require --force.
set -euo pipefail
umask 077

BACKUP_DIR="${1:?usage: restore.sh <backup-dir> [--host-dir DIR] [--force]}"
shift || true
HOST_DIR=""
FORCE=0
while [[ $# -gt 0 ]]; do
  case "$1" in
    --host-dir) HOST_DIR="$2"; shift 2 ;;
    --force) FORCE=1; shift ;;
    -h|--help) sed -n '2,23p' "$0"; exit 0 ;;
    *) echo "unknown option: $1" >&2; exit 2 ;;
  esac
done

[[ -d "$BACKUP_DIR" ]] || { echo "restore: $BACKUP_DIR does not exist" >&2; exit 1; }
BACKUP_DIR="$(cd "$BACKUP_DIR" && pwd -P)"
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
[[ -d "$HOST_DIR" ]] || { echo "restore: $HOST_DIR does not exist" >&2; exit 1; }
HOST_DIR="$(cd "$HOST_DIR" && pwd -P)"
[[ "$HOST_DIR" != "/" ]] || { echo "restore: refusing to use / as the application directory" >&2; exit 2; }

# A backup stored inside a live data directory would be deleted by a forced
# host restore, and restoring the application directory into itself is never
# meaningful. Refuse before touching anything.
case "$BACKUP_DIR" in
  "$HOST_DIR"|"$HOST_DIR/data"|"$HOST_DIR/uploads"|"$HOST_DIR/outputs")
    echo "restore: refusing to restore from a live application directory" >&2
    exit 2
    ;;
esac
case "$HOST_DIR" in
  "$BACKUP_DIR"/*)
    echo "restore: refusing to use an ancestor of the restore target as the backup directory" >&2
    exit 2
    ;;
esac
for live in data uploads outputs; do
  case "$BACKUP_DIR" in
    "$HOST_DIR/$live"/*)
      echo "restore: refusing to restore from inside $HOST_DIR/$live" >&2
      exit 2
      ;;
  esac
done

query_backup_db() {
  if command -v sqlite3 >/dev/null 2>&1; then
    sqlite3 "$BACKUP_DIR/data/app.db" "$1"
    return
  fi
  if [[ "$MODE" == "docker" && -n "${IMAGE:-}" ]]; then
    docker run --rm --user "$(id -u):$(id -g)" --entrypoint sqlite3 -v "$BACKUP_DIR/data:/backup" "$IMAGE" /backup/app.db "$1"
    return
  fi
  return 1
}

verify_backup_db() {
  local result
  if ! result="$(query_backup_db "PRAGMA integrity_check;")"; then
    if command -v sqlite3 >/dev/null 2>&1 || [[ "$MODE" == "docker" && -n "${IMAGE:-}" ]]; then
      echo "restore: SQLite integrity check failed" >&2
      return 1
    fi
    echo "WARNING: sqlite3 is unavailable; the backup database was not integrity-checked." >&2
    return 0
  fi
  if [[ "$result" != "ok" ]]; then
    echo "restore: backup database is corrupt: $result" >&2
    return 1
  fi
}

verify_backup_media() {
  local referenced path rel missing=0
  if command -v sqlite3 >/dev/null 2>&1 || [[ "$MODE" == "docker" && -n "${IMAGE:-}" ]]; then
    if ! referenced="$(query_backup_db "
      SELECT original_path FROM videos WHERE COALESCE(original_path, '') <> ''
      UNION SELECT output_path FROM videos WHERE COALESCE(output_path, '') <> ''
      UNION SELECT output_path FROM jobs WHERE COALESCE(output_path, '') <> ''
      UNION SELECT source_path FROM jobs WHERE COALESCE(source_path, '') <> '';
    ")"; then
      echo "restore: failed to query the backup database for media references" >&2
      return 1
    fi
  else
    echo "WARNING: sqlite3 is unavailable; backup media references were not checked." >&2
    return 0
  fi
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
      echo "restore: backup references $path, which is outside the restore target; restore to the original path or migrate the paths first" >&2
      missing=1
    elif [[ ! -f "$BACKUP_DIR/$rel" ]]; then
      echo "restore: backup is missing referenced media $path" >&2
      missing=1
    fi
  done <<< "$referenced"
  if [[ "$missing" -ne 0 ]]; then
    return 1
  fi
}

echo "Motion restore <- $BACKUP_DIR (mode: $MODE)"

if [[ "$MODE" == "docker" ]]; then
  if ! docker inspect "$CONTAINER" >/dev/null 2>&1; then
    echo "restore: container '$CONTAINER' not found (set MOTION_CONTAINER)" >&2
    exit 1
  fi
  IMAGE="$(docker inspect -f '{{.Config.Image}}' "$CONTAINER")"
  verify_backup_db || exit 1
  verify_backup_media || exit 1
  COMPOSE_DIR="${MOTION_COMPOSE_DIR:-$PWD}"
  [[ "$COMPOSE_DIR" != "/" ]] || { echo "restore: refusing to use / as the compose directory" >&2; exit 2; }
  COMPOSE_FILE=""
  for name in docker-compose.yml compose.yaml compose.yml; do
    if [[ -f "$COMPOSE_DIR/$name" ]]; then
      COMPOSE_FILE="$COMPOSE_DIR/$name"
      break
    fi
  done
  SERVICE="${MOTION_COMPOSE_SERVICE:-motion}"

  start_container() {
    if [[ -n "$COMPOSE_FILE" ]]; then
      ( cd "$COMPOSE_DIR" && docker compose -f "$COMPOSE_FILE" up -d "$SERVICE" ) >/dev/null 2>&1 && return 0
    fi
    docker start "$CONTAINER" >/dev/null 2>&1 || true
  }

  RESTORED=0
  cleanup() {
    if [[ "$RESTORED" -eq 0 ]]; then
      echo "restore failed; starting the application again..." >&2
      start_container
    fi
  }
  trap cleanup EXIT

  echo "stopping $CONTAINER..."
  docker stop --time 30 "$CONTAINER" >/dev/null

  if [[ -f "$BACKUP_DIR/env" ]]; then
    rm -f "$COMPOSE_DIR/.env"
    cp "$BACKUP_DIR/env" "$COMPOSE_DIR/.env"
    chmod 600 "$COMPOSE_DIR/.env"
    echo "restored .env (contains MOTION_ENCRYPTION_KEY)"
  else
    echo "WARNING: backup has no env file; encrypted media will not be readable without the original key." >&2
  fi

  # Clear the volumes before copying. docker cp alone leaves stale app.db-wal,
  # app.db-shm and media files from the previous installation behind.
  if [[ -n "$IMAGE" ]]; then
    echo "clearing restored volumes..."
    docker run --rm --volumes-from "$CONTAINER" --user 0:0 --entrypoint /bin/sh "$IMAGE" \
      -c 'find /app/data /app/uploads /app/outputs -mindepth 1 -maxdepth 1 -exec rm -rf {} +' >/dev/null
  else
    echo "WARNING: could not determine the container image; stale files may remain." >&2
  fi

  for dir in data uploads outputs; do
    [[ -d "$BACKUP_DIR/$dir" ]] || continue
    docker cp "$BACKUP_DIR/$dir/." "$CONTAINER:/app/$dir" >/dev/null
  done

  # docker cp preserves the host user's ownership. The app runs as `motion`,
  # so fix the volume ownership before starting it, otherwise SQLite/uploads
  # are not writable.
  if [[ -n "$IMAGE" ]]; then
    echo "fixing volume ownership..."
    docker run --rm --volumes-from "$CONTAINER" --user 0:0 --entrypoint /bin/sh "$IMAGE" \
      -c 'chown -R motion:motion /app/data /app/uploads /app/outputs' >/dev/null
  fi

  if [[ -n "$COMPOSE_FILE" ]]; then
    echo "recreating $SERVICE so the restored environment is loaded..."
    ( cd "$COMPOSE_DIR" && docker compose -f "$COMPOSE_FILE" up -d --force-recreate "$SERVICE" ) >/dev/null
  else
    echo "WARNING: no compose file found in $COMPOSE_DIR; docker start does not reload .env." >&2
    echo "WARNING: recreate the container manually if MOTION_ENCRYPTION_KEY changed." >&2
    docker start "$CONTAINER" >/dev/null
  fi

  echo "waiting for $CONTAINER to become healthy..."
  for _ in $(seq 1 60); do
    if docker exec "$CONTAINER" wget -qO- http://localhost:8080/health >/dev/null 2>&1; then
      RESTORED=1
      echo "restore complete; $CONTAINER is healthy."
      exit 0
    fi
    sleep 1
  done
  echo "restore: $CONTAINER did not become healthy; check docker logs $CONTAINER" >&2
  exit 1
else
  if command -v pgrep >/dev/null 2>&1 && pgrep -x motion >/dev/null 2>&1; then
    echo "restore: a 'motion' process is running; stop it first" >&2
    exit 1
  fi
  verify_backup_db || exit 1
  verify_backup_media || exit 1
  if [[ "$FORCE" -eq 0 ]]; then
    for dir in data uploads outputs; do
      if [[ -d "$HOST_DIR/$dir" ]] && [[ -n "$(ls -A "$HOST_DIR/$dir" 2>/dev/null)" ]]; then
        echo "restore: $HOST_DIR/$dir is not empty; refusing to overwrite (use --force)" >&2
        exit 1
      fi
    done
  else
    # Remove stale WAL/SHM and media so the restored snapshot is complete.
    rm -rf "$HOST_DIR/data" "$HOST_DIR/uploads" "$HOST_DIR/outputs"
  fi
  if [[ -f "$BACKUP_DIR/env" ]]; then
    rm -f "$HOST_DIR/.env"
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
  chmod -R go-rwx "$HOST_DIR/data" "$HOST_DIR/uploads" "$HOST_DIR/outputs" 2>/dev/null || true
fi

echo "restore complete. Verify the health endpoint and open the app."
