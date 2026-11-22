# Motion

Motion is a local, self-hosted video processing web application written in Go. It lets a user upload a video, build a short FFmpeg processing pipeline, run it as a persistent background job, follow progress, cancel work, and preview or download the result.

The project is aimed at developers and hobbyists who want a small, readable example of combining Go, SQLite, FFmpeg, background workers, and a vanilla JavaScript frontend. It supports multi-user authentication with per-user ownership; treat it as a self-hostable tool and review the security notes before exposing beyond trusted networks.

> `ProjectSpec.md` contains early design notes and aspirational ideas. This README documents the current implementation.

## Features

### Backend

- Video and image upload through `multipart/form-data` with extension, size, duration, resolution, and media probing checks.
- Persistent video metadata and job history in SQLite.
- A bounded job queue with configurable workers, claimed atomically from the database.
- Ten processing operations: trim, speed, volume, flip, extract audio, keep/remove a time segment, join clips, and add/replace/mix audio tracks.
- Chained operations executed as one FFmpeg pipeline (join is a standalone operation).
- Job statuses persisted through `queued`, `processing`, `cancel_requested`, `completed`, `failed`, and `cancelled`.
- Progress reporting parsed from FFmpeg's `-progress pipe:1` output.
- Cancellation of queued jobs and interruption of running FFmpeg jobs.
- Recovery of jobs interrupted by a crash or graceful restart.
- Hourly cleanup of terminal videos and their job history once the video and all jobs are at least 24 hours old (retention configurable).
- Manual deletion of individual videos (and their jobs/outputs) and of individual jobs.
- Optional application-level encryption at rest (AES-256-GCM, per-file data keys wrapped by a master key) with an in-place migration CLI.
- Per-user upload and resource quotas (active uploads, source files, outputs, stored bytes, concurrent jobs) plus a global job limit and a free-disk guard.
- Optional email verification with a resend endpoint and a development outbox.
- Reusable saved edit projects persisted in SQLite with CRUD endpoints.
- Trusted-proxy-aware rate limiting, CORS middleware, and an optional static frontend served from `./web`.

### Frontend

- Drag-and-drop and file-picker upload with browser-side type and size checks.
- Library/video selector with status and metadata.
- Video/audio preview with switches between the original and processed output.
- Tool-based editor to add/reorder/remove operations with inline configuration and validation.
- Dedicated editor page (`/editor.html`) with a multitrack timeline: ruler and playhead, video thumbnail filmstrips and audio waveform strips, draggable clips with trim handles, split/join/duplicate/delete, range marking with remove/extract/keep (ripple), zoom and scroll, text and image overlays, add/remove tracks (including a second video track for picture-in-picture), a preview seek bar, source-frame-rate stepping, keyboard shortcuts, and a render button wired to the normal job queue.
- Saved edit projects: the reusable pipeline API (`/api/edit-projects`) is retained for compatibility; the multitrack editor supersedes it in the UI.
- Saved timelines: multitrack projects saved to `timeline_projects` with debounced autosave and revision-checked saves.
- Process/Export panel with progress, error details, cancellation, output preview, and download.
- Job history with preview/download/cancel/delete actions and a per-video delete (danger zone).
- Email-verification banner shown only when the server requires verification.
- Polling while a job is active.
- Theme toggle (light/dark/system) with persistence.

### Upload limits and formats

| Constraint | Default | Env var | Enforced by |
| --- | --- | --- | --- |
| Maximum upload size | 150 MiB | `MAX_UPLOAD_BYTES` | HTTP body limit and `FileHeader.Size` check |
| Maximum duration | 300 seconds | `MAX_DURATION_SECONDS` | FFprobe metadata after upload |
| Maximum resolution | width ≤ 1920 and height ≤ 1080 | `MAX_WIDTH`, `MAX_HEIGHT` | FFprobe metadata after upload |
| Required stream | A video stream must be present | — | FFprobe metadata after upload |
| Supported video extensions | `.mp4`, `.m4v`, `.mov`, `.mkv`, `.webm`, `.avi`, `.mpeg`, `.mpg`, `.3gp` | — | Extension allowlist |
| Supported image extensions | `.png`, `.jpg`, `.jpeg`, `.webp` | — | Extension allowlist |

The extension check is not a codec guarantee. Files are also probed with FFprobe, and corrupt or non-media files are rejected. Because the size limit applies to the whole multipart request, a file very close to the limit can fail due to multipart overhead. Audio-only uploads are currently rejected by the video-stream check. Video-only uploads are accepted; `trim`, `speed`, `flip`, `slice`, `remove_section`, and `concat` work without audio, while `volume`, `to_audio`, `add_audio`, and `replace_audio` require audio and fail with an explicit missing-audio job error. Images (PNG/JPEG/WebP) are stored as still assets, reported with `kind: "image"`, and can be placed on image tracks in the timeline editor; quick processing operations reject them. Invalid media and other client mistakes return `400`; quota and rate-limit rejections return `429`; storage, probing-infrastructure, and database failures return `500`.

Per-user quotas are enforced in addition to the per-file limits: at most `MAX_ACTIVE_UPLOADS_PER_USER` concurrent uploads, `MAX_SOURCE_FILES_PER_USER` stored sources, `MAX_OUTPUTS_PER_USER` stored outputs, `MAX_STORED_BYTES_PER_USER` total bytes, and `MAX_CONCURRENT_JOBS_PER_USER` active jobs. Output-count, byte and disk limits are checked again before a job is queued, and active jobs count as future outputs so repeated processing cannot bypass them. A global cap (`MAX_GLOBAL_CONCURRENT_JOBS`) and a free-disk guard (`MIN_FREE_DISK_BYTES`) apply too; the disk check fails open if the filesystem cannot be queried.

### Implemented security & ops features

- User registration/login, password hashing (bcrypt), session-based auth with idle/absolute TTLs, session rotation/revocation.
- Optional email verification (single-use, hashed, expiring tokens; resend endpoint; development outbox).
- Per-user ownership enforced on videos/jobs/edit-projects with CSRF protection for cookie-authenticated state changes.
- Rate limiting on login/register/password-reset/verification endpoints; trusted-origin CORS with credentials only for trusted origins; optional trusted-proxy client IP resolution.
- Application-level encryption at rest (opt-in) for uploads and outputs, with an in-place migration CLI.
- Per-user upload/storage/job quotas and a global concurrency cap; free-disk guard before accepting uploads.
- Manual deletion of videos and jobs, plus retention-based cleanup.
- Environment-based configuration via `internal/config` (see Configuration).
- Dockerfile, docker-compose, and healthchecks included.

### Not implemented

The current code does **not** include API keys, cloud/object storage, signed upload URLs, GIF export, rotation, crop, resize, general format conversion (beyond MP4/MP3), subtitle import, transitions, or WebSocket/SSE progress (polling is used). Encryption is opt-in and does not cover the SQLite database file itself.

## Screenshots

No screenshots are committed to this repository yet. To add them, create image files under `docs/screenshots/` and replace this paragraph with Markdown image links such as:

```markdown
![Motion workspace](docs/screenshots/<screenshot-file>.png)
```

Suggested captures are the library and upload area, an active pipeline with progress, and a completed output. Do not use generated or mocked screenshots as documentation of real behavior.

## Tech stack

| Layer | Technology | Role |
| --- | --- | --- |
| Language | Go 1.26.2 (declared in `go.mod`) | HTTP server, services, workers, database access |
| HTTP | Standard library `net/http` with Go 1.22+ method/path patterns | Routing, multipart uploads, file serving |
| Database | SQLite via `modernc.org/sqlite` v1.50.0 | Persistent videos, jobs, and migrations; pure Go driver, no CGO |
| Media | FFmpeg and FFprobe executables, wrapped by `github.com/u2takey/ffmpeg-go` v0.5.0 | Probing and processing |
| IDs | `github.com/google/uuid` v1.6.0 | Video and job identifiers |
| Frontend | HTML, CSS, vanilla JavaScript | Static UI served by the Go server; no Node.js build step |

FFmpeg and FFprobe are external runtime dependencies. They are not embedded in the application.

## Architecture

The application starts one HTTP server and one job manager. The request path is:

1. The browser uploads a file to `POST /upload`.
2. The server enforces the request-size limit, validates the extension, saves the file under `uploads/`, runs FFprobe, and applies duration/resolution/stream checks.
3. A `videos` row is created with status `uploaded`.
4. The user submits operations to `POST /videos/{id}/process`.
5. The server validates the operations and creates a persistent `jobs` row with status `queued`; the video is also marked `queued`.
6. A worker atomically claims the oldest queued job and marks it `processing`.
7. The worker executes the operations with FFmpeg, writing to a temporary file under `outputs/`.
8. FFmpeg progress is parsed and written to both the job and video rows.
9. On success, the temporary file is renamed to `outputs/<job-id>.mp4` (or `.mp3`), and job/video status becomes `completed`.
10. The output can be previewed or downloaded through video-level or job-level routes.
11. Cleanup and restart recovery handle terminal and interrupted jobs as described below.

```mermaid
flowchart LR
    Browser["Browser UI"] -->|multipart upload| API["Go HTTP API"]
    API -->|save file| Uploads["uploads/"]
    API -->|probe| FFprobe["ffprobe"]
    Uploads -->|metadata| API
    API -->|videos + jobs rows| DB[("SQLite data/app.db")]
    DB -->|claim queued job| Workers["Job manager: 3 workers"]
    Workers -->|run pipeline| FFmpeg["ffmpeg"]
    FFmpeg -->|temporary output| Outputs["outputs/"]
    FFmpeg -->|progress| Workers
    Workers -->|status + progress| DB
    Outputs -->|rename on success| API
    API -->|preview/download| Browser
    Cleaner["Periodic cleaner"] -->|delete eligible videos and jobs after RETENTION| DB
```

For package-level details, concurrency behavior, and lifecycle transitions, see [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md).

## Project structure

```text
.
├── main.go                     # startup, directories, server, workers, shutdown
├── go.mod / go.sum             # Go module dependencies
├── README.md                   # this document
├── ProjectSpec.md              # historical/aspirational design notes
├── internal/
│   ├── api/                    # router, handlers, middleware, JSON responses, API tests
│   ├── auth/                   # token generation/hashing helpers
│   ├── config/                 # environment configuration
│   ├── db/                     # SQLite setup, migrations, stores
│   ├── email/                  # SMTP sender and development outbox
│   ├── ffmpeg/                 # FFmpeg pipeline builder and progress parser
│   ├── job/                    # manager, workers, recovery, cleanup
│   ├── logger/                 # stdout/stderr loggers
│   ├── media/                  # FFprobe JSON metadata extraction
│   ├── mediacrypt/             # AES-256-GCM chunked streaming and key manager
│   ├── models/                 # Video, Job, Operation, EditProject, statuses
│   ├── quota/                  # upload/storage/disk quota manager
│   ├── rate/                   # rate limiters and trusted-proxy client IP
│   ├── service/                # upload service and processing pipeline
│   ├── storage/                # storage directories + encryption facade
│   ├── timeline/               # multitrack timeline model, validation, render translation
│   └── validation/             # operation validation rules
├── web/                        # static frontend (app.html, app.js, editor.html, timeline.js, editor-page.js, styles.css, timeline.css)
├── docs/
│   ├── API.md                  # complete endpoint reference
│   ├── ARCHITECTURE.md         # package responsibilities and job lifecycle
│   ├── DEVELOPMENT.md          # setup, testing, troubleshooting
│   └── screenshots/            # screenshot placeholder (no images yet)
├── uploads/                    # runtime uploads (created automatically)
├── outputs/                    # runtime outputs (created automatically)
└── data/                       # SQLite database (created automatically)
```

`uploads/`, `outputs/`, and `data/` are created on startup if missing. `.gitignore` covers `*.db*`, `*.mp4`, and `*.mp3`, but not every accepted upload format (for example `.mov`, `.mkv`, or `.webm`). Do not commit runtime media or databases.

## Prerequisites

- **Go 1.26.2 or a compatible newer toolchain** as declared in `go.mod`.
- **FFmpeg and FFprobe** available on `PATH`. Both commands are required for upload probing and processing.
- A browser for the frontend.
- Enough disk space for uploads, outputs, and the SQLite database.

No Node.js, npm, external SQLite server, or C compiler is required to run the application. Node/npm are only needed for the optional Playwright browser tests (see below).

Verify the tools:

```bash
go version
ffmpeg -version
ffprobe -version
```

## Installation and local development

Clone the repository (replace `<repository-url>` with your remote):

```bash
git clone <repository-url> Motion
cd Motion
```

Install Go dependencies:

```bash
go mod download
```

Install FFmpeg if needed:

```bash
# Debian / Ubuntu
sudo apt update && sudo apt install ffmpeg

# Fedora
sudo dnf install ffmpeg

# Arch Linux
sudo pacman -S ffmpeg

# macOS (Homebrew)
brew install ffmpeg

# Windows (PowerShell; ensure the installed binary is on PATH)
winget install Gyan.FFmpeg
```

Start the application from the repository root:

```bash
go run .
```

The server creates `uploads/`, `outputs/`, and `data/`, opens `data/app.db`, starts the configured number of workers, and listens on port `8080`. Open:

```text
http://localhost:8080
```

Optional standalone build:

```bash
go build -o motion .
./motion
```

Run the test suite:

```bash
go test ./...
```

Some API integration tests generate videos with FFmpeg and are skipped when `ffmpeg` or `ffprobe` is unavailable. See [docs/DEVELOPMENT.md](docs/DEVELOPMENT.md) for test details, manual smoke tests, and troubleshooting.

## Configuration

Configuration is via environment variables (loaded by `internal/config`). See `.env.example` for a complete, commented template. Values can also be passed in Docker via `environment` or `.env`.

| Setting | Default | Env var | Notes |
| --- | --- | --- | --- |
| Environment | `development` | `APP_ENV` | `production` changes several secure defaults. |
| HTTP listen address/port | `:8080` | `PORT` | `main.go` normalizes `PORT` (adds `:` if missing). Binds to all interfaces. |
| Base URL | `http://localhost:8080` | `BASE_URL` | Used in reset/verification email links. |
| Static frontend directory | `./web` | — | Set via `api.NewRouterWithConfig`. |
| Database path | `<MOTION_DATA_DIR>/app.db` | — | |
| Data directory | `data` | `MOTION_DATA_DIR` | Created on startup. |
| Upload directory | `uploads` | `MOTION_UPLOAD_DIR` | Created on startup. |
| Output directory | `outputs` | `MOTION_OUTPUT_DIR` | Created on startup. |
| Temp directory | `<MOTION_DATA_DIR>/tmp` | `MOTION_TEMP_DIR` | Scratch space for probing and concat. Created on startup. |
| Preview directory | `<MOTION_DATA_DIR>/previews` | `MOTION_PREVIEW_DIR` | Cached thumbnail filmstrips and waveform peaks. Created on startup; purged at startup when encryption is enabled. |
| Worker count | `3` | `MAX_GLOBAL_CONCURRENT_JOBS` | Number of concurrent processing workers. |
| Session TTL | `24h` | `SESSION_TTL` | |
| Session idle TTL | `2h` | `SESSION_IDLE_TTL` | Must not exceed `SESSION_TTL`. |
| Secure cookies | auto (true if `APP_ENV=production`) | `SECURE_COOKIES` | Force with `true`/`false`. |
| Trusted origins (CORS) | empty (same-origin/non-browser allowed; untrusted origins restricted) | `TRUSTED_ORIGINS` | Comma-separated origins. |
| Trusted proxies | empty | `TRUSTED_PROXIES` | Comma-separated IPs/CIDRs whose `X-Forwarded-For` is trusted for rate limiting. |
| Rate limits | login 10/min, register 5/min, reset 3/hour, verify 5/hour, upload 30/min | `RATE_LIMIT_LOGIN`, `RATE_LIMIT_REGISTER`, `RATE_LIMIT_RESET`, `RATE_LIMIT_VERIFY`, `RATE_LIMIT_UPLOAD` | |
| SMTP | disabled | `SMTP_HOST`, `SMTP_PORT`, `SMTP_USER`, `SMTP_PASS`, `SMTP_FROM` | When unset, reset/verification emails are not sent. |
| Require email verification | `false` | `REQUIRE_EMAIL_VERIFICATION` | When true, unverified accounts cannot upload or process. Requires `SMTP_HOST` or `DEV_EMAIL_OUTBOX=true`; startup fails otherwise. |
| Verification token TTL | `24h` | `EMAIL_VERIFICATION_TTL` | |
| Development outbox | `false` | `DEV_EMAIL_OUTBOX` | Set `true` in development to write outgoing mail to `<MOTION_DATA_DIR>/outbox.log`. Never enable in production. |
| Encryption master key | empty (disabled) | `MOTION_ENCRYPTION_KEY` | Base64 32 bytes (`openssl rand -base64 32`). Invalid keys fail startup. |
| Retention age | `24h` | `RETENTION` | Minimum age before cleanup and temp sweep. |
| Cleanup interval | `1h` | `CLEANUP_INTERVAL` | Also used for session/token sweeping. |
| Job timeout | `30m` | `JOB_TIMEOUT` | A single FFmpeg job is killed after this long and marked failed. |
| Maximum upload size | 150 MiB | `MAX_UPLOAD_BYTES` | |
| Maximum duration | 300 seconds | `MAX_DURATION_SECONDS` | |
| Maximum width/height | 1920 / 1080 | `MAX_WIDTH`, `MAX_HEIGHT` | |
| Active uploads per user | `3` | `MAX_ACTIVE_UPLOADS_PER_USER` | |
| Source files per user | `50` | `MAX_SOURCE_FILES_PER_USER` | |
| Outputs per user | `200` | `MAX_OUTPUTS_PER_USER` | |
| Stored bytes per user | 5 GiB | `MAX_STORED_BYTES_PER_USER` | |
| Concurrent jobs per user | `2` | `MAX_CONCURRENT_JOBS_PER_USER` | |
| Global concurrent jobs | `3` | `MAX_GLOBAL_CONCURRENT_JOBS` | Also the worker count. |
| Total storage bytes | 50 GiB | `MAX_TOTAL_STORAGE_BYTES` | |
| Minimum free disk | 1 GiB | `MIN_FREE_DISK_BYTES` | Uploads and new jobs are refused below this; fails open if the disk cannot be queried. |
| Maximum operations | 20 | — | `internal/validation/validate.go` |
| Speed range | 0.5–2.0 inclusive | — | `internal/validation/validate.go` |
| CORS policy | Restricted by trusted origins (credentials allowed only for trusted origins) | — | `internal/api/middleware.go` |

The listen address binds to all network interfaces, not only loopback. Authentication is enabled by default with session-based auth, CSRF protection, and per-user ownership; see [Security and limitations](#security-and-limitations).

### Encryption at rest

Set `MOTION_ENCRYPTION_KEY` to a base64-encoded 32-byte key to encrypt uploads and outputs:

```bash
export MOTION_ENCRYPTION_KEY="$(openssl rand -base64 32)"
```

New media is encrypted as it is stored; the database keeps a wrapped per-file key. An invalid key aborts startup rather than silently storing plaintext. To encrypt media that was uploaded before encryption was enabled, or to reverse it, stop the server and run the idempotent migration command:

```bash
./motion encrypt-media   # encrypt all existing files in place
./motion decrypt-media   # decrypt all existing files in place
```

Both commands require `MOTION_ENCRYPTION_KEY` and are safe to re-run; files already in the target state are skipped. A file can be referenced by both a video row and a job row, so the migration processes each path once. A wrapped-key sidecar is written before a plaintext file is replaced; if the process is interrupted, the next run recovers the key instead of leaving the file unreadable. The command exits non-zero if any file or database update fails. When encryption is enabled at startup, any old plaintext preview cache is deleted (previews are regenerated on demand and are not cached in encrypted mode). **Back up the key separately from the media** — without it, encrypted files cannot be recovered.

## Usage guide

1. Open `http://localhost:8080`. The top bar shows backend status and a **Refresh library** button.
2. Upload a file by dragging it onto the left drop zone or using **Browse files**. The browser checks the extension and 150 MiB limit before uploading; the server repeats validation.
3. Select the uploaded video in the **Library**. The workspace shows metadata and the original video.
4. In **Edit video**, choose an operation, fill in its fields, and click **Add operation**. The pipeline runs top to bottom.
5. Use the up/down buttons to reorder operations or the remove button to delete one. The UI validates the pipeline and explains errors.
6. Click **Process video** (or **Process again** after a completed attempt). The job is queued and the pipeline is locked while it is active.
7. Follow progress in the library item and the **Process** panel. The frontend polls while the status is `queued`, `processing`, or `cancel_requested`.
8. While a job is queued or processing, click **Cancel job** (or the cancel action in job history). The worker discards partial output.
9. When the job completes, use **Preview output** or **Download MP4/MP3**. The **Original** switch remains available.
10. Job history lists earlier attempts for the selected video. Completed attempts can still be previewed or downloaded individually, and terminal jobs can be deleted.
11. For timeline work, open the dedicated editor at `/editor.html` (or **Library → Editor**, or **Open with selected video**): add video/audio/text/image clips, drag clips to move and drag their edges to trim, split at the playhead, mark a range and remove/extract/keep it, add text or image overlays, add extra video/audio/image tracks (a second video track gives you picture-in-picture — position it with X/Y/Scale), adjust volume/opacity/scale, then **Render timeline**. Use the seek bar under the preview or the arrow keys (one source frame) to navigate. Timelines autosave to **Saved timelines**; the preview is approximate and the rendered file is authoritative.
12. Use **Delete this video** to remove the selected video and all of its outputs.

The UI labels the `uploaded` status as **Ready**. Completed outputs are `.mp4` unless the pipeline ends in **Extract audio**, in which case the output is `.mp3`. Joining clips produces a `.mp4`.

## Supported processing operations

Operations are applied in the order submitted, as one FFmpeg pipeline. A request may contain at most 20 operations. `concat` and `compose` are exceptions: because each rewrites the whole timeline, it must be the only operation in a request.

| Operation | What it does | Parameters | Validation and defaults | FFmpeg behavior |
| --- | --- | --- | --- | --- |
| `trim` | Keeps a time range and resets timestamps | `start`, `end` strings | Both required. Accepts seconds (`12`), `MM:SS`, or `HH:MM:SS`, with fractional seconds. `start < end`; `end ≤ duration + 0.001` when duration is known. | `trim`/`atrim` plus `setpts=PTS-STARTPTS` / `asetpts=PTS-STARTPTS` |
| `slice` | Same as `trim`: keeps a time range | `start`, `end` strings | Same rules as `trim`. | Same as `trim`. |
| `remove_section` | Deletes a time range, keeping the rest | `start`, `end` strings | Same rules as `trim`. | `select`/`aselect` with `between` negation, then `setpts`/`asetpts` |
| `speed` | Changes playback speed | `factor` number | Required; 0.5 ≤ factor ≤ 2.0; NaN/Inf rejected. UI defaults to `1`. | Video `setpts=(1/factor)*PTS`, audio `atempo=factor`, `fps_mode=passthrough` |
| `volume` | Changes the audio volume inside the file | `factor` number | Required; must be > 0; NaN/Inf rejected. No upper bound in backend validation. UI defaults to `1`. | Audio `volume=factor` |
| `flip` | Mirrors the image | `orientation` number | Required in practice: `0` = vertical (upside down), `1` = horizontal (left/right mirror). UI defaults to `0`. | `vflip` for `0`, `hflip` for `1` |
| `to_audio` | Extracts audio as MP3 | none | Allowed once and must be the last operation. Requires an audio track. | Disables video, uses `libmp3lame`, `q:a=2`, output `.mp3` |
| `add_audio` | Mixes another owned video's audio into the output | `audioSourceId`, `audioVolume` (0–10), `offset`, `audioStart`, `audioEnd` | `audioSourceId` required and must be owned by the same user; volume 0–10; optional timestamps must be valid and `audioStart < audioEnd`. | Adds the source as a secondary input and mixes with `amix` |
| `replace_audio` | Replaces the audio track with another owned video's audio | same as `add_audio` | Same as `add_audio`. | Maps the secondary audio instead of the original |
| `concat` | Joins two or more clips into one video | `clips[]` (2–20) with `videoId`, `start`, `end` | Must be the only operation; 2–20 clips; each clip's timestamps valid and `start < end`. Empty `videoId` uses the job's own source; other IDs must be owned by the same user. | Normalizes each clip to MPEG-TS (`scale`/`pad`/`setsar`/`fps`, silent audio when absent) and joins with the concat demuxer, then remuxes with `aac_adtstoasc` |
| `compose` | Composites a whole multitrack timeline (multiple video tracks, text overlays, gaps, audio mix) | `compose` object with `width`/`height`/`fps`/`duration`, ordered `layers[]` (`kind`, `videoId`, `text`, source/timeline ranges, `x`/`y`/`scale`/`opacity`, `base`) and `audio[]` | Must be the only operation. Built server-side by `timeline.BuildRenderPlan`; never authored by the frontend. | One `filter_complex` graph: black canvas + `overlay` per layer (`drawtext` for text) + `adelay`/`amix` audio |

Additional behavior and constraints:

- `trim` and `slice` use the current stream state. Multiple trims/slices are not explicitly forbidden.
- `remove_section` cuts the requested range out of the timeline; timestamps are reset with `setpts`/`asetpts`.
- `to_audio` must be last because later video operations would be silently discarded; the validator rejects that ordering.
- `flip` before `to_audio` is accepted but has no effect on the audio-only output; the frontend displays a warning.
- `add_audio`/`replace_audio` require the referenced source to have an audio track and to be owned by the same user; the API enforces ownership before queueing.
- `concat` normalizes every clip to a common resolution/frame rate and pads or scales as needed, so clips with different dimensions can be joined. Clips without audio get silent audio so the join stays consistent.
- The source is probed once before the pipeline. `trim`, `slice`, `remove_section`, `speed`, `flip`, and `concat` work for video-only sources because audio is mapped only when present. `volume`, `to_audio`, `add_audio`, and `replace_audio` require audio and fail early with an explicit job error when it is missing. Volume factors must be finite and greater than zero at both the API and service layers; zero is not treated as mute.
- The output container is `.mp4` for all non-audio pipelines and `.mp3` for `to_audio`. This is not a general format-conversion feature.
- Unmodified video/audio streams may be stream-copied into the `.mp4` output, so compatibility depends on the source codecs. For example, a codec that cannot be placed in MP4 may make the job fail.
- Progress is computed from FFmpeg's `out_time_ms` against the **source** duration. Trimmed or sped-up outputs may therefore show inaccurate intermediate progress; completion is explicitly set to 100.

See the validation code in `internal/validation/validate.go` and the pipeline code in `internal/ffmpeg/ffmpeg.go` and `internal/service/process.go`.

## API reference

All API errors use JSON with this shape:

```json
{"error":"human-readable message"}
```

Routes are method-specific. Unsupported methods return `405 Method Not Allowed` from the Go router (plain text, not JSON). `OPTIONS` requests return `200 OK` because of the CORS middleware. Every video/job/edit-project route is available both unprefixed (`/videos`) and under `/api` (`/api/videos`).

| Method | Path | Purpose |
| --- | --- | --- |
| `GET` | `/health` | Health check |
| `GET` | `/api/config` | Public client configuration (`requireEmailVerification`, limits) |
| `POST` | `/api/auth/register` | Create an account |
| `POST` | `/api/auth/login` | Start a session |
| `POST` | `/api/auth/logout` | End the session |
| `GET` | `/api/auth/me` | Current user |
| `POST` | `/api/auth/password/change` | Change the password (authenticated) |
| `POST` | `/api/auth/password/reset/request` | Request a password reset email |
| `POST` | `/api/auth/password/reset` | Complete a password reset |
| `POST` | `/api/auth/verify` | Verify an email address with a token |
| `POST` | `/api/auth/verify/resend` | Resend the verification email (authenticated) |
| `GET` | `/api/auth/csrf` | Ensure a CSRF cookie is set |
| `POST` | `/upload` | Upload a video (`multipart/form-data`, field `video`) |
| `GET` | `/videos` | List videos, newest first |
| `GET` | `/videos/{id}` | Get one video's public metadata |
| `DELETE` | `/videos/{id}` | Delete a video, its jobs, and its files |
| `GET` | `/videos/{id}/original` | Preview the original file inline |
| `GET` | `/videos/{id}/output` | Preview the latest completed output inline |
| `GET` | `/videos/{id}/download` | Download the latest completed output |
| `POST` | `/videos/{id}/process` | Validate operations and queue a job |
| `GET` | `/jobs` | List recent jobs, or one video's jobs with `?videoId=` |
| `GET` | `/jobs/{id}` | Get one job |
| `DELETE` | `/jobs/{id}` | Delete a job and reset its video to `uploaded` |
| `POST` | `/jobs/{id}/cancel` | Cancel a queued job or request cancellation of a running job |
| `GET` | `/jobs/{id}/output` | Preview a completed job's output inline |
| `GET` | `/jobs/{id}/download` | Download a completed job's output |
| `GET` | `/api/edit-projects` | List saved edit projects |
| `POST` | `/api/edit-projects` | Create a saved edit project |
| `GET` | `/api/edit-projects/{id}` | Get a saved edit project |
| `PUT` | `/api/edit-projects/{id}` | Update a saved edit project |
| `DELETE` | `/api/edit-projects/{id}` | Delete a saved edit project |
| `GET` | `/api/timeline-projects` | List saved timelines |
| `POST` | `/api/timeline-projects` | Create a saved timeline |
| `GET` | `/api/timeline-projects/{id}` | Get a saved timeline |
| `PUT` | `/api/timeline-projects/{id}` | Save a timeline (revision-checked) |
| `DELETE` | `/api/timeline-projects/{id}` | Delete a saved timeline |
| `POST` | `/api/timeline/render` | Validate a timeline and queue a render job |
| `GET` | `/videos/{id}/thumbnails` | Thumbnail filmstrip metadata for the timeline |
| `GET` | `/videos/{id}/thumbnails/sprite` | Cached JPEG filmstrip contact sheet |
| `GET` | `/videos/{id}/waveform` | Cached audio waveform peaks |

Quick examples (Bash):

```bash
# Health
curl -s http://localhost:8080/health

# Upload
curl -sS -F "video=@sample.mp4" http://localhost:8080/upload

# List videos
curl -s http://localhost:8080/videos

# Queue a processing job
curl -sS -X POST \
  -H "Content-Type: application/json" \
  -d '{"operations":[{"type":"trim","start":"00:00:00","end":"00:00:02"},{"type":"speed","factor":1.5}]}' \
  http://localhost:8080/videos/VIDEO_ID/process

# Check a job
curl -s http://localhost:8080/jobs/JOB_ID

# List jobs for one video
curl -s "http://localhost:8080/jobs?videoId=VIDEO_ID"

# Cancel a job
curl -sS -X POST http://localhost:8080/jobs/JOB_ID/cancel

# Preview/download a completed job output
curl -I http://localhost:8080/jobs/JOB_ID/output
curl -L -o edited.mp4 http://localhost:8080/jobs/JOB_ID/download
```

Response fields, status codes, request schemas, and more examples are documented in [docs/API.md](docs/API.md).

## Job lifecycle and persistence

### Statuses

| Status | Meaning |
| --- | --- |
| `uploaded` | Video-only status: the original is stored and ready for a pipeline |
| `queued` | A persistent job exists and is waiting for a worker |
| `processing` | A worker has claimed the job and FFmpeg is running |
| `cancel_requested` | Cancellation was requested for a running job; the worker is stopping it |
| `cancelled` | The job was cancelled; partial output is removed |
| `completed` | FFmpeg produced a non-empty output and the database was updated |
| `failed` | Processing or recovery failed; an error message is stored |

The `videos.status` field mirrors the latest job status; newly uploaded sources use `uploaded` before any job exists.

### Transitions

- Creating a job moves the video from any non-active state to `queued` and creates a job with `queued`.
- A queued job can be cancelled directly, moving to `cancelled`.
- A worker atomically claims the oldest queued job, moving it to `processing` and setting `started_at`.
- A processing job can finish as `completed`, fail as `failed`, move to `cancel_requested`, or be requeued after shutdown.
- `cancel_requested` becomes `cancelled` after the worker stops.
- Terminal states (`completed`, `failed`, `cancelled`) do not block a new attempt. Only queued, processing, and cancel-requested jobs are active, enforced by a partial unique index on `video_id`.
- Starting a new attempt clears the video's latest `output_path`, but earlier completed jobs keep their own outputs and remain available through job-level routes.

### Recovery and cleanup

On startup, before workers begin, the manager repairs jobs left in `processing` or `cancel_requested`:

- `cancel_requested` jobs are marked `cancelled`.
- `processing` jobs with missing source files or invalid saved operations are marked `failed`.
- Other `processing` jobs are requeued and retried.

Already-queued jobs remain queued and are picked up normally. On graceful shutdown, the HTTP server stops first, then the manager cancels its context; running jobs are interrupted and requeued (or cancelled if cancellation was requested).

A cleanup goroutine runs every `CLEANUP_INTERVAL` (default 1 hour) and deletes terminal videos only when the video **and every associated job** are at least `RETENTION` (default 24 hours) old. The video must be `completed`, `failed`, or `cancelled`; every job must be terminal, its creation time must be old enough, and any finish time must also be old enough. Active jobs and recently created or finished jobs protect the whole video from cleanup. Uploaded, queued, processing, and cancel-requested videos are never expired. Users can also delete a video or job explicitly at any time through the API or UI (an active job blocks video deletion with `409`).

Deletion is transactional: the cleanup query revalidates eligibility, deletes the video row and cascades its job rows together, and only then removes the original, latest output, and per-job artifacts. If the database deletion fails, rows and files are left intact for a later attempt. File removal is best effort after the database commit, so a filesystem error can leave an orphaned file but not a database row that points at a missing file. Job history is still retained only as long as its video.

For a deeper treatment, including race handling and shutdown behavior, see [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md).

## Database and data storage

SQLite is opened at `data/app.db` with WAL mode, a 5-second busy timeout, and foreign keys enabled. The connection pool is limited to one connection. Migrations are tracked in `schema_migrations` and applied on startup.

### Tables

**`users`** stores accounts: `id`, `email`, `password_hash`, `email_verified`, `created_at`.

**`videos`** stores one row per uploaded source:

- `id` (UUID primary key), `original_path`, `original_name`, `file_size`
- `output_path`, `status`, `progress`, `operations`
- `duration`, `width`, `height`, `error`, `created_at`
- `encrypted`, `enc_key`, `output_encrypted`, `output_enc_key` (per-file encryption flags and wrapped data keys)
- Index: `status`

**`jobs`** stores each processing attempt:

- `id` (UUID primary key), `video_id` (foreign key to `videos`), `video_name`, `source_path`
- `operations` (JSON snapshot), `status`, `progress`, `output_path`, `error`
- `created_at`, `started_at`, `finished_at`, `cancel_requested_at`
- `encrypted`, `enc_key` (encryption state of the job output)
- Indexes: `status`, `video_id`, `created_at`
- Partial unique index: one active job (`queued`, `processing`, `cancel_requested`) per video
- Deleting a video cascades to its jobs

**`edit_projects`** stores reusable editing sessions: `id`, `user_id`, `video_id`, `name`, `operations` (JSON), `created_at`, `updated_at`.

**`timeline_projects`** stores multitrack timelines for the dedicated editor: `id`, `user_id`, `name`, `project` (JSON document with tracks, clips and render settings), `revision` (bumped on every save and used for optimistic concurrency), `created_at`, `updated_at`.

**`sessions`**, **`password_reset_tokens`**, and **`email_verification_tokens`** store hashed auth tokens with expiry timestamps; expired rows are swept periodically.

### Files

- Original uploads: `uploads/<video-id><lowercase-extension>`
- Completed outputs: `outputs/<job-id>.mp4` or `outputs/<job-id>.mp3`
- Temporary FFmpeg output: `outputs/.<job-id>.part.mp4` or `.part.mp3` (removed on failure/cancel/restart)
- Scratch files: `<MOTION_TEMP_DIR>` (probing copies and concat working files; swept on startup and per cleanup interval)
- Cached previews: `<MOTION_PREVIEW_DIR>` (thumbnail filmstrips and waveform peaks; removed per video on delete)

When `MOTION_ENCRYPTION_KEY` is set, uploads and outputs are stored as AES-256-GCM ciphertext with a per-file header; the wrapped per-file key is kept in the database. Serving decrypts on the fly (with HTTP range support) and never writes the plaintext back to disk. The database file itself is not encrypted.

The database and filesystem are separate stores. Deleting rows does not automatically delete files; the cleanup goroutine, the delete endpoints, and the media-migration CLI perform both operations. Data survives restarts except for files removed by cleanup, deletion, or external removal.

### Backup advice

For a consistent backup, use `scripts/backup.sh`. It stops the service for a snapshot by default, or uses SQLite's online backup with `--online` (which still copies media while the service is running). A raw copy of `data/app.db` plus its WAL/SHM files while the app is writing can produce an inconsistent database:

```bash
sqlite3 data/app.db ".backup '/path/to/app-backup.db'"
```

Back up the media directories together with the database so rows and files stay consistent. The SQLite CLI is included in the Docker image and is useful for inspection and online backups.

## Testing and troubleshooting

At the time of documentation, the following commands were run from the repository root with Go 1.27.3, FFmpeg/FFprobe n9.0.2, and Linux:

```bash
go test ./...   # all packages passed; integration packages that need FFmpeg ran
go vet ./...    # passed
gofmt -l $(git ls-files '*.go')  # no files reported
```

The API tests skip video-processing cases when FFmpeg/FFprobe are not installed. Unit tests for the database, job store, and validation do not need FFmpeg. See [docs/DEVELOPMENT.md](docs/DEVELOPMENT.md) for individual test commands.

### Browser end-to-end tests

The repository includes a Playwright/Chromium suite under `tests/e2e/`. It starts an isolated instance on port 18084 with temporary data directories, generates small FFmpeg fixtures, and removes everything when it finishes. It never touches the normal `data/`, `uploads/` or `outputs/`.

```bash
npm install
npx playwright install chromium
npm run test:e2e
```

The suite covers authentication, uploads (file input, drag-and-drop and throttled progress), quick processing, the timeline editor (pointer drag/trim/split/join/overlays/projects), rendering and downloads, error cases, responsive viewports and basic accessibility. See [PROJECT_BROWSER_TEST_REPORT.md](PROJECT_BROWSER_TEST_REPORT.md) for the latest results and remaining manual checks.

Common issues:

- **FFmpeg/FFprobe not found**: uploads return `500` because probing infrastructure is unavailable, and processing fails. Check `command -v ffmpeg ffprobe` and ensure both are on the `PATH` used to start the server. The app does not validate tools at startup.
- **Upload rejected (400)**: check the extension, file corruption, duration (≤ 300 s), dimensions (width ≤ 1920 and height ≤ 1080), and whether a video stream exists. Inspect with `ffprobe sample.mp4`.
- **Upload rejected (413)**: the request exceeds 150 MiB, including multipart overhead.
- **Upload failed (500)**: the server could not save the file, run the media probe, or persist the database row. Check the server log for the underlying error; the HTTP response intentionally omits filesystem paths and internal details.
- **Processing failed**: read the job's `error` and the server logs. FFmpeg's compiled command and error output go to the server's stderr/stdout. Common causes are `volume` or `to_audio` on a source without audio, incompatible stream copy into MP4, or unsupported input codecs.
- **Job appears stuck**: queued jobs wait for a free worker. Only `processing` and `cancel_requested` jobs are repaired on restart; queued jobs stay queued until a worker claims them. There is no retry endpoint for a failed job; submit a new processing request.
- **SQLite permission or locking errors**: ensure the process can write `data/`, and avoid external writers holding long transactions. The app uses a single connection, WAL, and a 5-second busy timeout.
- **Missing output (404)**: the output may never have completed, may have been removed, or may have been cleaned up. Cleanup requires the video and all of its jobs to be older than `RETENTION` and runs every `CLEANUP_INTERVAL`.
- **Port conflict**: set `PORT` to a free port (default 8080). On Linux, `ss -ltnp | grep 8080` helps identify the process currently using it.
- **Frontend loads but API calls fail**: start the server from the repository root so `./web` and the relative data directories resolve correctly. Check the browser console and the server log.
- **Job history does not load**: the frontend treats job history as supplemental. If `/jobs` fails, the library still renders without history and recovers on the next successful load.

For detailed troubleshooting and manual tests, see [docs/DEVELOPMENT.md](docs/DEVELOPMENT.md).

## Security and limitations

**This application has authentication, session management, CSRF protection, and per-user ownership, but it is not fully hardened for production use by default.**

- **Authentication/Authorization:** User registration/login, password hashing (bcrypt), session cookies (`HttpOnly`, `SameSite=Lax`), idle/absolute session TTLs, password change revokes other sessions, password reset via token (rate-limited), optional email verification with single-use hashed tokens. All video/job/edit-project endpoints require authentication; resources are filtered by ownership, including any other video referenced by an operation.
- **CSRF:** Double-submit CSRF protection is enforced for state-changing requests when using cookie-based auth (CSRF cookie + `X-CSRF-Token` header).
- **Network/CORS:** HTTP server binds to all interfaces by default. CORS is restricted by `TRUSTED_ORIGINS` (comma-separated); credentials are only allowed for trusted origins. Untrusted cross-origin requests without trust are handled strictly.
- **Rate limiting:** In-memory rate limits on login/register/password-reset/verification endpoints. When `TRUSTED_PROXIES` is configured, `X-Forwarded-For` is honoured only for peers inside the trusted ranges; otherwise the direct peer address is always used, so clients cannot spoof their identity.
- **Input validation & media safety:** Upload validation checks extension, size, and FFprobe metadata (duration/resolution/stream), plus per-user and global quotas and a free-disk guard. Processing jobs have a wall-clock `JOB_TIMEOUT` (default 30m) and are killed when it expires. FFmpeg still processes untrusted media at the server privilege level with no sandbox or CPU/memory limit.
- **File handling:** Uploaded files stored with generated UUID names under `uploads/`; original filenames sanitized via `filepath.Base` for display/headers. File-serving routes validate paths are within allowed directories (`uploads/`, `outputs/`), use paths from the database, and enforce ownership. API responses omit internal filesystem paths.
- **Storage:** Media can be encrypted at rest (AES-256-GCM with per-file keys wrapped by `MOTION_ENCRYPTION_KEY`). Encryption is opt-in and does not cover the SQLite database file. When encryption is disabled, media is stored in plaintext.
- **Other:** Manual video/job deletion endpoints exist; limited audit logging; no malware scanning.
- **TLS/Deployment:** No TLS in-app; use a reverse proxy and set `SECURE_COOKIES=true` in production.

**Recommendations before public exposure:** Bind to loopback/private interface or put behind auth proxy, restrict `TRUSTED_ORIGINS`, set `TRUSTED_PROXIES` when behind a proxy, use HTTPS + secure cookies, enable `MOTION_ENCRYPTION_KEY`, tighten quotas/timeouts, isolate FFmpeg (container/non-root with limits), consider malware scanning, and implement backup/retention policies.

No license file is included in this repository; do not assume a license for redistribution.

## Roadmap

These are potential improvements, **not implemented features**:

- FFmpeg sandboxing and CPU/memory limits (a per-job timeout already exists via `JOB_TIMEOUT`).
- More editing operations (rotate, resize, crop, format conversion, GIF, subtitle import, transitions).
- Push-based progress (SSE/WebSocket) instead of polling.
- More accurate progress for trimmed and speed-adjusted outputs.
- Pagination and independent retention/cleanup for job history.
- More cancellation-race tests; the browser suite already covers the main frontend workflows.
- API keys and alternate auth mechanisms.
- Encrypting the SQLite database file itself.

## Documentation

- [API reference](docs/API.md)
- [Architecture and lifecycle](docs/ARCHITECTURE.md)
- [Development, testing, and troubleshooting](docs/DEVELOPMENT.md)
- [Screenshot placeholder](docs/screenshots/README.md)

## Docker Deployment

### Build and run with Docker Compose
```bash
# one-time: the network shared with the reverse proxy
docker network create homelab

cp .env.example .env
# edit .env: set BASE_URL, MOTION_ENCRYPTION_KEY (optional), and
# TRUSTED_ORIGINS / TRUSTED_PROXIES when behind a proxy

docker compose up --build -d
docker compose ps
docker compose logs -f motion
```

The compose file attaches the container to the external `homelab` Docker network and does **not** publish a host port. A reverse proxy (Caddy) on that network reaches Motion at `http://motion:8080` and terminates TLS for the public hostname.

To expose Motion directly instead, add a `ports: ["8080:8080"]` mapping (only if host port 8080 is free).

### Volumes
- `motion_data` persists `data/` (SQLite database and temp scratch)
- `motion_uploads` persists `uploads/` (original files)
- `motion_outputs` persists `outputs/` (processed files)

### Configuration
Configure via environment variables in `docker-compose.yml` or `.env`. See `.env.example` for all options. The container runs as non-root user `motion`, uses `ffmpeg` from the base image, includes DejaVu fonts for `drawtext`, `sqlite3` for online backups, and has a health check on `GET /health`. The build uses the target platform's architecture, so `docker buildx --platform linux/arm64` produces an arm64 binary.

`.env.example` is safe to copy for Docker: `APP_ENV` and `SECURE_COOKIES` are commented out so the image's production defaults apply (`APP_ENV=production`, secure cookies on), and `DEV_EMAIL_OUTBOX=false` keeps one-time email tokens off disk. For plain-HTTP local development, uncomment `APP_ENV=development` and set `DEV_EMAIL_OUTBOX=true` if you want links in `data/outbox.log`.

### Encryption at rest
Set `MOTION_ENCRYPTION_KEY` (base64, 32 bytes; generate with `openssl rand -base64 32`) to encrypt new uploads and outputs. Keep the key safe and backed up: losing it makes encrypted media unrecoverable. To encrypt or decrypt existing media in place, run the CLI inside the container while the service is stopped:

```bash
docker compose run --rm motion encrypt-media
docker compose run --rm motion decrypt-media
```

### Reverse proxy & HTTPS
Run behind a reverse proxy and terminate TLS. Set `SECURE_COOKIES=true` (already the production default) and set `TRUSTED_PROXIES` to the proxy's address/CIDR so rate limiting sees real client IPs.

### Backup and restore
`scripts/backup.sh` and `scripts/restore.sh` create and restore a complete set: the SQLite database and data directory, uploads, outputs, and the `.env` file (which holds `MOTION_ENCRYPTION_KEY`). A backup without the key cannot restore encrypted media.

```bash
# Docker: stops the container for a consistent snapshot, then starts it again.
./scripts/backup.sh                 # writes ./motion-backup-<UTC timestamp>/
./scripts/backup.sh --online        # consistent SQLite backup; media is copied live
./scripts/restore.sh ./motion-backup-20261122T...

# Direct installation (not Docker)
./scripts/backup.sh --host-dir /opt/motion
./scripts/restore.sh ./motion-backup-... --host-dir /opt/motion
```

The scripts verify `SHA256SUMS` before restoring, refuse backups without a non-empty `data/app.db`, and refuse host-mode restores into non-empty data directories unless `--force` is passed. The backup destination must be empty or a previous Motion backup (marker file), so a mistyped `-o .` cannot delete live data. Docker-mode restore clears stale database/WAL/media files, fixes volume ownership, recreates the container so a restored `.env`/encryption key is loaded, and waits for `/health` before reporting success. Host mode removes stale files when `--force` is used. If the backup has no `env` file, the scripts warn: encrypted media cannot be read without the original `MOTION_ENCRYPTION_KEY`. Keep backups private.

Host and Docker modes were both exercised here. The Docker test used an isolated Compose project with the same image and volume layout; the owner should still rehearse once against the real reverse proxy, production `.env`, and DNS/TLS setup.

### Upgrade
Pull new code, rebuild image, restart containers. Migrations run on startup. Media and jobs created before accounts existed have no owner; they are hidden from every account and excluded from retention cleanup. After upgrading, assign them once with:

```bash
# host
./motion claim-legacy you@example.com
# Docker
docker compose run --rm motion claim-legacy you@example.com
```

The command only touches rows whose `user_id` is `NULL`, and the startup log reports how many remain unowned.
