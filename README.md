# Motion

Motion is a self-hosted web application for basic video processing and multitrack timeline editing. You upload a video or image, either run a short FFmpeg pipeline or arrange clips on a timeline, and the server renders the result in the background. It is a single Go binary with a SQLite database and a vanilla JavaScript frontend.

I built it as a practical way to run FFmpeg jobs on a home server without a desktop editor or a cloud service. Accounts and per-user ownership are included so one instance can be shared by a small number of users.

## Screenshots

![Dashboard](docs/screenshots/dashboard.png)

*Dashboard*

![Video editor](docs/screenshots/editor.png)

*Video editor*

## Features

- Upload videos (`.mp4`, `.m4v`, `.mov`, `.mkv`, `.webm`, `.avi`, `.mpeg`, `.mpg`, `.3gp`) and images (`.png`, `.jpg`, `.jpeg`, `.webp`). Uploads are checked with FFprobe for duration, resolution and stream type.
- Quick processing UI: trim, speed, volume, flip, and extract audio. The API also supports slice, remove-section, add/replace audio, and concat; those are not exposed in the quick UI.
- Timeline editor with video, audio, image and text tracks. Clips can be dragged, trimmed, split, joined, duplicated and deleted. It also supports range removal/extraction, text and image overlays, picture-in-picture, volume/opacity/scale controls, zooming and saved timelines.
- Persistent job queue with progress, cancellation, job history, restart recovery and configurable cleanup.
- User accounts, sessions, CSRF protection, password reset, optional email verification and per-user storage/job quotas.
- Optional AES-256-GCM encryption at rest for uploads and outputs, with commands to encrypt or decrypt existing media.
- Docker Compose deployment and host/Docker backup scripts.

## Tech stack

- Go 1.26.2 and the standard `net/http` server
- SQLite through `modernc.org/sqlite` (no CGO)
- FFmpeg and FFprobe for probing and rendering
- HTML, CSS and vanilla JavaScript
- Docker and Docker Compose
- Playwright for the browser tests

## How it works

An upload is written to a temporary file, probed with FFprobe, and moved into `uploads/`. A `videos` row stores the metadata and ownership. Processing requests become persistent `jobs` rows, and a worker atomically claims the oldest queued job.

The worker runs the requested operations with FFmpeg and writes to a temporary file under `outputs/`. Progress is parsed from FFmpeg and stored on the job. On success, the output is stored as `outputs/<job-id>.mp4` or `.mp3`, and the job and video are marked completed. The browser polls the job endpoint while work is active.

Timeline renders use the same job queue. The timeline is translated into a `compose` operation with a filter graph for video layers, text/image overlays and mixed audio.

Runtime data lives in these locations by default:

- `data/app.db` - SQLite database (WAL mode)
- `uploads/` - original media
- `outputs/` - completed renders
- `data/tmp/` - temporary probing/concat files
- `data/previews/` - cached thumbnail filmstrips and waveform data

When `MOTION_ENCRYPTION_KEY` is set, uploads and outputs are stored as ciphertext. The database keeps a wrapped per-file key. The database itself is not encrypted.

Cleanup runs every `CLEANUP_INTERVAL` (1 hour by default) and removes terminal videos and their jobs after `RETENTION` (24 hours by default). Active jobs and recent jobs keep the whole video from being cleaned up. Users can also delete videos and jobs manually.

## Running locally

Prerequisites:

- Go 1.26.2 or newer
- FFmpeg and FFprobe on `PATH`
- A writable checkout directory for the runtime data

Check the tools:

```bash
go version
ffmpeg -version
ffprobe -version
```

Install dependencies and start the server from the repository root:

```bash
go mod download
go run .
```

Open <http://localhost:8080>.

The application reads environment variables directly. It does not load `.env` automatically. For local development, either export variables in your shell or source the example file:

```bash
cp .env.example .env
set -a
. ./.env
set +a
go run .
```

Defaults work without any environment file: port `8080`, data in `data/`, uploads in `uploads/`, and outputs in `outputs/`.

To build a standalone binary:

```bash
go build -o motion .
./motion
```

The binary still expects `web/` relative to the working directory.

### Configuration

The main settings are:

- `PORT`, `BASE_URL`, `APP_ENV`, `SECURE_COOKIES`
- `MOTION_DATA_DIR`, `MOTION_UPLOAD_DIR`, `MOTION_OUTPUT_DIR`, `MOTION_TEMP_DIR`, `MOTION_PREVIEW_DIR`
- `MOTION_ENCRYPTION_KEY`
- `MAX_UPLOAD_BYTES`, `MAX_DURATION_SECONDS`, `MAX_WIDTH`, `MAX_HEIGHT`
- `MAX_ACTIVE_UPLOADS_PER_USER`, `MAX_SOURCE_FILES_PER_USER`, `MAX_OUTPUTS_PER_USER`, `MAX_STORED_BYTES_PER_USER`, `MAX_CONCURRENT_JOBS_PER_USER`
- `MAX_GLOBAL_CONCURRENT_JOBS`, `MAX_TOTAL_STORAGE_BYTES`, `MIN_FREE_DISK_BYTES`
- `JOB_TIMEOUT`, `RETENTION`, `CLEANUP_INTERVAL`
- `SMTP_HOST`, `SMTP_PORT`, `SMTP_USER`, `SMTP_PASS`, `SMTP_FROM`, `SMTP_REQUIRE_TLS`
- `REQUIRE_EMAIL_VERIFICATION`, `DEV_EMAIL_OUTBOX`

See [.env.example](.env.example) for all options and defaults. Values are parsed strictly: an invalid non-empty number, duration, boolean, port, trusted proxy or trusted origin stops startup with an error instead of silently falling back. `APP_ENV=production` enables secure cookies by default. `REQUIRE_EMAIL_VERIFICATION=true` needs either SMTP or `DEV_EMAIL_OUTBOX=true`; `SMTP_FROM` is required whenever `SMTP_HOST` is set. `DEV_EMAIL_OUTBOX` is rejected in production because it writes one-time tokens to disk. SMTP requires STARTTLS by default; set `SMTP_REQUIRE_TLS=false` only for a trusted local relay that cannot offer it. A rate limit of `0` disables that limiter.

### Encryption

Generate a key and set it before starting the server:

```bash
export MOTION_ENCRYPTION_KEY="$(openssl rand -base64 32)"
```

New media is encrypted as it is stored. To migrate media that was uploaded while encryption was disabled, stop the server and run:

```bash
./motion encrypt-media
./motion decrypt-media
```

Both commands are idempotent. Keep the key with your backups; without it, encrypted files cannot be recovered. If encrypted rows exist and the key is missing, the app still starts for recovery work but `/ready` reports the instance unhealthy and encrypted media cannot be served. Preview scratch files are treated as disposable and cleared at startup so decrypted copies do not linger after a crash.

### Health checks

`GET /health` is a liveness check and returns `200 {"status":"ok"}` while the process is running. `GET /ready` also checks the database, writable upload/output/temp directories, and whether encrypted media is readable with the configured key; it returns `503` when the instance should not receive traffic. The Docker healthcheck uses `/ready`.

### Tests

```bash
gofmt -l .
go vet ./...
go build ./...
go test -count=1 ./...
go test -race ./...
```

Some API integration tests need FFmpeg/FFprobe and are skipped when they are missing. The backup/restore tests use `bash`, `sha256sum`, and `sqlite3` when available; the SQLite integrity and media-reference checks are skipped when `sqlite3` is unavailable.

The browser tests are optional and need Node.js:

```bash
npm install
npx playwright install chromium firefox
npm run test:e2e
```

They start an isolated instance on port `18084`, use temporary data under `/tmp/opencode/motion-e2e`, and do not touch the normal runtime directories. See [tests/e2e/README.md](tests/e2e/README.md) for details.

## Docker deployment

The Compose file expects an external Docker network named `homelab` and does not publish a host port. A reverse proxy on that network can reach the container at `http://motion:8080`.

```bash
docker network create homelab
cp .env.example .env
chmod 600 .env
# edit .env: set BASE_URL and any production settings
docker compose up --build -d
docker compose ps
docker compose logs -f motion
```

If you want to expose Motion directly, add a port mapping to the `motion` service, for example `ports: ["8080:8080"]`. The image defaults to production cookies, so a direct plain-HTTP deployment also needs `SECURE_COOKIES=false` (or `APP_ENV=development`) for login to work; use HTTPS in production.

The image runs as the non-root `motion` user and includes FFmpeg, `sqlite3`, `wget` and DejaVu fonts. The Compose file uses three named volumes:

- `motion_data` for `data/`
- `motion_uploads` for `uploads/`
- `motion_outputs` for `outputs/`

For production, terminate TLS at the reverse proxy, set `BASE_URL` to the public HTTPS origin, set `TRUSTED_ORIGINS` to that same origin, and set `TRUSTED_PROXIES` to the proxy address or CIDR. `APP_ENV=production` is the image default, so secure cookies are enabled unless overridden. The app does not terminate TLS or redirect HTTP itself: configure the proxy to redirect HTTP to HTTPS, set HSTS, preserve the public `Host` header, and forward `X-Forwarded-For`. Only configure `TRUSTED_PROXIES` for addresses that are actually under your control. Allow at least `MAX_UPLOAD_BYTES` through the proxy and set its upload/read timeout above your slowest expected upload.

### Encryption migration in Docker

Stop the service before migrating media:

```bash
docker compose stop motion
docker compose run --rm motion encrypt-media
docker compose up -d
```

Use `decrypt-media` to reverse it.

### Backup and restore

The scripts in `scripts/` handle the database, media and `.env` together:

```bash
./scripts/backup.sh
./scripts/restore.sh ./motion-backup-<timestamp>
```

Docker mode stops the container for a consistent snapshot by default. `--online` uses SQLite's online backup and copies media while the service is running; it then verifies that every database-referenced file is present in the snapshot and fails rather than reporting success on a mismatched copy. For a host installation:

```bash
./scripts/backup.sh --host-dir /path/to/motion
./scripts/restore.sh ./motion-backup-<timestamp> --host-dir /path/to/motion
```

Host restore does not start the process; start Motion from the restored directory with the restored environment afterward.

The scripts assume the default sibling `data/`, `uploads/` and `outputs/` layout. If you changed the storage directories, back up those custom paths separately or adapt the scripts. A backup contains `data/app.db`, `uploads/`, `outputs/`, the `.env` file and a `SHA256SUMS` manifest. It intentionally omits scratch files, regenerable previews and the development outbox. The `.env` file contains the encryption key and mail credentials, so keep the backup private and store it separately from the server. A backup without the original `MOTION_ENCRYPTION_KEY` cannot restore encrypted media. `SHA256SUMS` detects corruption but is not a signature; protect the backup directory from unauthorized writes.

Restore verifies checksums, the SQLite integrity check, and that every database-referenced media file is present before it touches live data. It refuses to overwrite non-empty host data without `--force`, and refuses to restore from inside a live data directory. Docker restore recreates the container so a restored encryption key is loaded. Host restore keeps the media paths stored in the database; if you used absolute custom paths, restore to the same path or migrate those paths first.

For an active instance, a daily backup is a reasonable starting cadence, plus one before every upgrade. Stop the service for the most reliable snapshot; use `--online` only when you accept its extra verification step.

### Updating

Back up first, then pull the new code or image and restart the service. Migrations run automatically at startup inside transactions; an interrupted migration rolls back and is retried on the next start. Do not delete `data/app.db`, `uploads/` or `outputs/` during an upgrade.

If you are upgrading from a version that predates accounts, existing media has no owner. Stop the service, assign it once, and start it again:

```bash
docker compose stop motion
docker compose run --rm motion claim-legacy you@example.com
docker compose up -d
```

## Project structure

```text
main.go                  startup, CLI commands, HTTP server and shutdown
internal/
  api/                   routes, handlers, middleware, JSON responses
  auth/                  password and token helpers
  config/                environment configuration
  db/                    SQLite setup, migrations and stores
  email/                 SMTP sender and development outbox
  ffmpeg/                FFmpeg command construction and progress parsing
  job/                   queue manager, workers, recovery and cleanup
  media/                 FFprobe metadata, thumbnails and waveforms
  mediacrypt/            chunked AES-256-GCM file encryption
  models/                video, job, operation and project types
  preview/               preview cache
  quota/                 upload, storage and disk quotas
  rate/                  rate limiters
  service/               upload and processing pipeline
  storage/               storage directories and encryption facade
  timeline/              timeline model, validation and render planning
  validation/            operation validation
web/                     static frontend
tests/e2e/               Playwright browser tests
docs/                    API, architecture and development notes
scripts/                 backup and restore scripts
Dockerfile
docker-compose.yml
.env.example
```

More detail:

- [API reference](docs/API.md)
- [Architecture and job lifecycle](docs/ARCHITECTURE.md)
- [Development and troubleshooting](docs/DEVELOPMENT.md)

## Notes and limitations

- Motion is not hardened for direct exposure to the public internet. Use a reverse proxy with TLS, set `TRUSTED_ORIGINS`/`TRUSTED_PROXIES`, and keep secure cookies enabled.
- FFmpeg runs as the application user without CPU or memory isolation. A per-job timeout (`JOB_TIMEOUT`, 30 minutes by default) stops hung jobs, but it is not a resource sandbox.
- Progress for trim and speed operations is approximate because it is calculated against the source duration.
- The SQLite database is not encrypted. Only uploaded media and rendered outputs are covered by `MOTION_ENCRYPTION_KEY`.
- Multipart uploads larger than 32 MiB may use the operating system temp directory while the request is parsed. The process umask keeps those files private and they are removed when the request finishes, but set `TMPDIR` to a private directory if transient plaintext outside the application data directory is a concern.
- Host-mode restore keeps the media paths stored in the database. Relative paths work when the restored directory is the application working directory; absolute custom paths require restoring to the same path or migrating the paths first. The restore script now fails instead of silently accepting paths outside its target.
- FFmpeg is the main CPU, memory and temporary-disk consumer. Concurrent renders multiply that load; size `MAX_GLOBAL_CONCURRENT_JOBS`, `JOB_TIMEOUT` and the storage quotas for the host. There is no FFmpeg sandbox or per-process memory limit.
- There is no license file in this repository. Do not assume redistribution rights; the owner must choose and add a license before publishing a release.
