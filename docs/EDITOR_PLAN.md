# Motion Visual Timeline Editor — Implementation Plan

> Status: M0–M5 largely implemented.
> This document is the design contract for turning Motion's operation-append
> "advanced editor" into a real multitrack timeline editor. It is written from a
> source inspection of the current tree, not from historical reports.

---

## 1. Existing architecture assessment

### What exists and is reusable

| Area | Current state | Reuse decision |
| --- | --- | --- |
| HTTP router | `internal/api/router.go`, Go 1.22 method+wildcard patterns, `/` and `/api/` mirrors | Extend; add timeline routes |
| Auth/ownership | Session cookie, CSRF double-submit, `videoAccessible`, `jobAccessible` | Reuse unchanged; every new asset read must pass `videoAccessible` |
| Media serving | `serveStoredFile` uses `storage.OpenReader` + `http.ServeContent` (Range + transparent decryption) | Reuse for originals, outputs, and future thumbnails |
| Upload | `service.VideoService.Upload`, `videos` table with duration/width/height/encryption | Reuse as the asset store |
| Jobs | `job.Manager`, DB queue, atomic claim, cancel, recovery, cleanup, progress | Reuse for rendering; add a render request type |
| FFmpeg | `internal/ffmpeg.Processor` (u2takey/ffmpeg-go) for single-source ops; `exec.Command` slices for concat/normalize | Reuse the `exec.Command` **argument-slice** style for the new filter graph |
| Concat | `processConcat` already normalizes clips to a common size/fps/audio layout in MPEG-TS | Generalize into the timeline renderer |
| Metadata | `internal/media.ExtractMetaData` (duration, w/h, fps, codecs, HasAudio) | Reuse; extend with rotation/sample-rate if needed |
| Storage/encryption | `internal/storage` dirs + `DecryptToTemp` / `OpenReader` | Reuse; add a previews/cache dir |
| Frontend | Vanilla JS, `apiFetch` (CSRF+credentials), theme bootstrap, `auth-guard.js` | New dedicated page reuses `apiFetch`, `auth-guard.js`, theme bootstrap; the form-based `editor.js` was removed |

### Constraints discovered

- **FFmpeg cannot read ciphertext.** Any render must `DecryptToTemp` first (already the pattern).
- **`Processor` only models one input.** Multi-input graphs (overlay/concat/amix) need either extra `ffmpeg_go.Input` streams or direct `exec.Command` slices. The plan uses direct argument slices for the timeline renderer to keep full control and avoid shell strings.
- **Progress is computed against source duration** and is approximate for trims. A timeline render should compute a target duration and report against it.
- **The `operations` model is flat and order-dependent.** It cannot express parallel tracks, overlays, or timeline placement. A new timeline model is required; the flat `Operation` list stays for the simple editor.
- **No thumbnail/waveform cache exists.** None of the editor's visual timeline can be built from current assets.
- **`edit_projects.request` is a `ProcessRequest`** (flat operations). It is not sufficient for a timeline; either extend it or add a parallel table.
- **Concat is currently "sole operation"** and re-encodes every clip. The timeline renderer must generalize this.

### Explicit non-goals for the near term

- No heavyweight frontend framework (constraint). Vanilla JS modules.
- No frame-accurate browser preview of FFmpeg filters; preview is an approximation (section 7).
- No server-side video compositing for preview (thumbnails/waveforms only).

---

## 2. Proposed timeline data model

A new package `internal/timeline` owns the model, validation, and time math.
It is independent of FFmpeg so it can be unit-tested without media.

### Types

```go
type Project struct {
    ID            string
    UserID        string
    Name          string
    SchemaVersion int          // bumped when the JSON shape changes
    Tracks        []Track      // ordered; index 0 = bottom layer
    Render        RenderSettings
    CreatedAt     time.Time
    UpdatedAt     time.Time
}

type TrackType string // "video" | "audio" | "image" | "text"

type Track struct {
    ID      string
    Type    TrackType
    Name    string
    Order   int    // stacking order; higher = drawn on top (video/image/text)
    Visible bool
    Muted   bool
    Clips   []Clip
}

type Clip struct {
    ID       string
    Kind     string  // "video" | "audio" | "image" | "text"
    AssetID  string  // owned video id (video/audio) or image asset id; empty for text

    // Source time (in the asset). Ignored for text/image (use 0..duration).
    SourceIn  float64
    SourceOut float64

    // Timeline time.
    TimelineStart float64

    // Mixing / compositing.
    Volume  float64 // 1.0 default
    Opacity float64 // 1.0 default (image/video/text overlays)

    // Overlay geometry (fractions of frame where noted).
    X     float64 // pixels from left (or fraction; documented per field)
    Y     float64 // pixels from top
    Scale float64 // 1.0 default

    // Text clips.
    Text string
}

type RenderSettings struct {
    Width  int
    Height int
    FPS    int
    // Audio
    SampleRate int
    Channels   int
}
```

### Source time vs timeline time

- A clip's **duration** = `SourceOut - SourceIn`.
- A clip occupies timeline `[TimelineStart, TimelineStart + duration)`.
- Conversions (in `internal/timeline/time.go`):
  - `SourceToTimeline(c, sourceTime) = c.TimelineStart + (sourceTime - c.SourceIn)`
  - `TimelineToSource(c, timelineTime) = c.SourceIn + (timelineTime - c.TimelineStart)`
  - `ProjectDuration(p) = max over all clips of (c.TimelineStart + duration)`
- Both are pure functions and get table-driven tests.

### Validation rules (`Validate(p, assets)`)

1. `SchemaVersion` supported; `Name` non-empty (≤200 chars).
2. At least one track with at least one clip.
3. Track `Type` is one of the four; `Order` unique per project.
4. Every clip:
   - `SourceOut > SourceIn ≥ 0` for video/audio clips; duration > 0.
   - `TimelineStart ≥ 0`.
   - `Volume ≥ 0`, `Opacity ∈ [0,1]`.
   - `Scale > 0`.
   - text: `Text` non-empty; `AssetID` empty.
   - image: `AssetID` non-empty and points to an owned image asset.
   - video/audio: `AssetID` non-empty and points to an owned video with the
     required stream (video stream for video tracks, audio for audio tracks).
5. **No overlaps** on the same track: clips sorted by `TimelineStart` must not
   intersect (`next.Start ≥ prev.End`).
6. Render settings sane: `1 ≤ FPS ≤ 120`, even `Width/Height` ≥ 16, etc.
7. Asset references resolve against the authenticated user (ownership).
8. Unsupported formats / missing assets produce specific, actionable errors.

Validation returns a typed `[]ValidationError` (code + message + clip/track id)
so the API can return field-level detail and the UI can highlight the clip.

### Persistence

- New table `timeline_projects` (migration 7), storing the project JSON plus
  `id, user_id, name, schema_version, created_at, updated_at, revision`.
- `revision` is an integer incremented on every successful save; clients send the
  revision they loaded and the server rejects a mismatch with `409` (optimistic
  concurrency, section 7).
- The existing `edit_projects` table is left intact for the flat editor.

---

## 3. API changes

All new routes require auth + ownership and are mirrored under `/api`.

| Method | Path | Purpose |
| --- | --- | --- |
| `GET` | `/api/timeline-projects` | List the user's timeline projects |
| `POST` | `/api/timeline-projects` | Create (returns id + revision) |
| `GET` | `/api/timeline-projects/{id}` | Load one project |
| `PUT` | `/api/timeline-projects/{id}` | Save (revision-checked) |
| `DELETE` | `/api/timeline-projects/{id}` | Delete |
| `POST` | `/api/timeline/render` | Validate a project (or projectId) and queue a render job |
| `GET` | `/api/videos/{id}/thumbnail` | Single cached thumbnail (poster frame) |
| `GET` | `/api/videos/{id}/thumbnails` | Sprite strip / interval thumbnails (milestone 5) |
| `GET` | `/api/videos/{id}/waveform` | Downsampled peak array for waveform drawing (milestone 5) |

Render request body:

```json
{ "projectId": "..." }
```

or an inline `{ "project": { ... } }` for unsaved previews. The server validates,
checks ownership of every asset, and translates the timeline into a render
request that the existing job system processes. Errors are `400` with per-clip
detail, `404` for a missing asset, `429` for quota, `409` for a busy video.

---

## 4. Database changes

Migration 7 (`timeline_projects`):

```sql
CREATE TABLE IF NOT EXISTS timeline_projects (
    id             TEXT PRIMARY KEY,
    user_id        TEXT NOT NULL,
    name           TEXT NOT NULL,
    schema_version INTEGER NOT NULL DEFAULT 1,
    revision       INTEGER NOT NULL DEFAULT 1,
    project        TEXT NOT NULL,          -- JSON
    created_at     DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at     DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS idx_timeline_projects_user_id ON timeline_projects(user_id);
```

Migration 8 (preview cache metadata), added in milestone 5:

```sql
CREATE TABLE IF NOT EXISTS preview_assets (
    id          TEXT PRIMARY KEY,
    video_id    TEXT NOT NULL,
    kind        TEXT NOT NULL,            -- 'thumbnail' | 'sprite' | 'waveform'
    source_size INTEGER NOT NULL,         -- invalidation key
    source_mtime DATETIME NOT NULL,       -- invalidation key
    path        TEXT,                     -- file for binary assets
    data        TEXT,                     -- inline JSON for waveform peaks
    created_at  DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    FOREIGN KEY (video_id) REFERENCES videos(id) ON DELETE CASCADE
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_preview_assets_unique
    ON preview_assets(video_id, kind);
```

Both are additive; no existing table is altered destructively.

---

## 5. Frontend architecture

- **New dedicated page** `web/editor.html` (the spec asks for a dedicated
  Editor page), served statically like the rest of `web/`.
- **New scripts**: `web/timeline.js` (model + rendering + interactions) and
  `web/timeline.css`. `web/editor-page.js` boots the page (loads assets,
  wires the preview and render).
- **No framework.** Small modules using the existing `apiFetch`, theme
  bootstrap, and `auth-guard.js`.
- **The dedicated page is independent** and talks to the API directly; the old
  `app.js`↔`editor.js` bridge events were removed with the form-based advanced
  editor, and `app.html` links to the editor page instead.
- **State model in JS mirrors `internal/timeline`**: `{project, selection, zoom,
  scroll, playhead}`. Rendering is diff-light: clips are DOM nodes keyed by id;
  only changed clips re-render.
- **Performance**: virtualize the clip strip — render only clips intersecting
  the visible time window; thumbnails are `<img>` sprites referenced by time,
  not one element per frame. Cap DOM nodes per track.
- **Interactions**: pointer events with `setPointerCapture`; distinguish
  drag-move vs resize (edge hit zones) vs seek (ruler) vs select; prevent page
  scroll with `touch-action: none` on the timeline; ignore drags below a
  threshold to avoid accidental selection changes.
- The existing `app.html` advanced-editor section is kept for the flat
  operation workflow and gains a link to the new editor page.

---

## 6. FFmpeg rendering architecture

The renderer lives in `internal/timeline/render.go` (or
`internal/ffmpeg/timeline.go`) and produces an `exec.CommandContext("ffmpeg",
args...)` **argument slice** — never a shell string.

### Pipeline shape

1. Probe every referenced asset (`ffmpeg.Processor.GetMetadata` /
   `media.ExtractMetaData`), decrypting to temp first.
2. Choose the output canvas from `RenderSettings` (or the primary clip).
3. For each **video/image/text track** (bottom to top):
   - Per clip: `trim`/`setpts`, `scale`+`pad`+`setsar` to the canvas, `fps`
     normalization, `format=yuv420p`.
   - Images: loop the input (`-loop 1 -t <dur>`), same scale/pad.
   - Text: `drawtext` over a transparent source or as an overlay on the canvas.
   - Position clips on the timeline with `tpad`/`setpts` or by padding with
     `color` sources; sequential clips on one track are `concat`-joined.
   - Composite tracks with `overlay` (with `enable='between(t,a,b)'` for
     time-bounded overlays).
4. For each **audio track**: per clip `atrim`/`asetpts`, `adelay` for timeline
   placement, `volume`, then `amix` across tracks (normalize=0). Synthesize
   silence (`anullsrc`) for gaps or clips without audio.
5. Normalize mismatched inputs: `scale`/`pad` (resolution), `fps` (rate),
   `format` (pixel format), `aresample` (rate), `aformat` (channel layout),
   and honor rotation metadata via `-noautorotate` handling / `transpose`.
6. Encode: `libx264 -preset medium -pix_fmt yuv420p` (or `copy` where a single
   unmodified clip allows), AAC audio.

### Integration with the job system

- A new internal render request type is stored on the job (the existing
  `jobs.operations` column holds JSON; it can hold either the flat request or a
  timeline request distinguished by a `kind` field).
- `service.ProcessJob` gains a timeline branch that calls the timeline renderer.
- Progress is reported against the computed project duration.
- Cancellation via the existing context; temp files cleaned on failure.
- Encryption: inputs decrypted to temp; the output is encrypted by
  `storage.EncryptOutput` exactly like current outputs.

### Milestone 1 subset

Single video track, one clip, trim handles only → translate to the existing
`slice`/`trim` pipeline so we ship a working end-to-end render immediately and
de-risk the job integration before building the full graph.

---

## 7. Preview limitations (explicit)

- The browser **cannot** run the FFmpeg filter graph. Preview is an
  **approximation**, and this must be visible in the UI ("Preview approximation —
  final render may differ").
- **Single/sequential video clips**: preview with one `<video>` element per
  visible clip, or by seeking a single `<video>` when the timeline is a simple
  trim of one source.
- **Overlays**: images/text/video layers are composited with absolutely
  positioned DOM elements and CSS `transform`/`opacity` — visually close but not
  pixel-identical to `overlay`/`drawtext` (fonts, filters, blend modes differ).
- **Audio**: multiple tracks are previewed with multiple `<audio>` elements
  and/or WebAudio gain nodes; exact `amix`/`adelay` timing may drift by a frame.
- **Effects not modeled in preview**: filters that only exist server-side.
- The UI must always offer the authoritative path: **render and preview the
  actual output** (`/jobs/{id}/output`).

---

## 8. Security and performance considerations

- **Ownership**: every asset id in a project is validated with `videoAccessible`
  before render and before serving thumbnails/waveforms. Never trust client ids.
- **Path safety**: thumbnails/waveforms are written under a managed previews dir
  and served via `storage.Contains` + `serveStoredFile`. No client paths.
- **No shell strings**: all FFmpeg invocations use argument slices; filtergraph
  strings are built from validated numeric values and escaped text
  (`drawtext` escaping).
- **Resource limits**: render respects existing quotas and the global job cap;
  long projects still bounded by upload duration limits and disk guard.
- **Encryption**: preview assets derived from encrypted sources must not persist
  plaintext frames of sensitive media longer than needed. Thumbnails are small
  and stored in the managed area; they are regenerated on invalidation. The
  option to disable thumbnail caching when encryption is on is documented.
- **Performance**:
  - Thumbnails generated at coarse intervals and cached, invalidated by source
    size+mtime (migration 8). Never regenerated per page load.
  - Waveforms downsampled to a fixed peak count, cached as JSON.
  - Timeline DOM virtualized to the visible window; cap nodes per track.
  - Debounced autosave (section 7 of the brief → milestone 6).
- **Concurrency**: revision-based optimistic locking prevents silent overwrite.

---

## 9. Ordered implementation milestones

| # | Milestone | Deliverable |
| --- | --- | --- |
| M0 | Plan | This document + progress update |
| M1 | **Single-video timeline** ✅ | `internal/timeline` model/validation/time math; migration 7; project CRUD API; render endpoint translated to the existing pipeline; `editor.html` + `timeline.js`/`timeline.css` with preview, seek, playhead, ruler, draggable trim handles; accurate render of the selected range |
| M2 | Multi-clip ✅ | Split at playhead, remove interval, reorder, sequential join; generalized concat plus a compose path for multi-clip joins with audio |
| M3 | Audio tracks ✅ | Multiple audio clips, independent placement/offset, volume, `amix`; waveform preview |
| M4 | Overlays ✅ | Image, text (`drawtext`), and video overlays with position/scale/opacity; `overlay` filter graph |
| M5 | Preview assets ✅ | Thumbnail filmstrip + waveform generation, caching + invalidation, range-safe endpoints (filesystem cache; no migration 8 was needed) |
| M6 | Persistence & reliability ✅ | Autosave with debounce, recovery of interrupted sessions, revision conflict UX, validation before render |
| M7 | Hardening & docs ✅ | Full test sweep, docs/API/architecture updates, final report |

Milestones are sequential; each ends with a green `gofmt`/`vet`/`build`/`test`,
`node --check`, and a progress update.

Known deviations from the plan as written:

- The preview cache is a filesystem cache under `MOTION_PREVIEW_DIR` keyed by
  video id and parameters, not a `preview_assets` database table; a migration was
  unnecessary and invalidation happens on video delete.
- The frontend shares state through the editor page's own model, not the old
  `app.js`↔`editor.js` bridge events (the old advanced editor was removed).
- Overlay video audio is mixed at clip volume; image uploads (PNG/JPEG/WebP) are
  supported and image layers are rendered as looped inputs bounded by their
  timeline duration. Images are still stored in the `videos` table (migration 8
  adds `media_kind` and `fps`).

---

## 10. Tests required per milestone

**M1**
- `internal/timeline`: validation (valid/invalid timestamps, overlaps, missing
  asset, bad track config), source↔timeline conversion, project duration.
- Timeline→render translation: a single clip produces the expected FFmpeg
  arguments / operation.
- API: create/get/update/delete timeline project (ownership, 404 for other
  users), render endpoint (validation errors, ownership, quota, job queued).
- Range/seek: existing `serveStoredFile` range tests still pass; add a
  thumbnail endpoint test in M5.
- FFmpeg-gated: render a single trimmed range and assert the output duration.
- Regression: existing simple processing tests stay green.

**M2** — split/trim math, remove-interval math, sequential placement
(timeline start computation), reorder, filter-graph construction for concat.

**M3** — audio offset/volume config, `amix` graph construction, multi-track
mixing, missing-audio handling.

**M4** — overlay position/scale/opacity validation and graph construction,
`drawtext` escaping.

**M5** — thumbnail/waveform generation, cache hit/miss + invalidation,
range requests against generated assets.

**M6** — autosave debounce, revision conflict (`409`), recovery of a draft.

**M7** — full suite + static checks + docs.

---

## 11. Milestone 1 — concrete scope for the first implementation pass

**Backend**
- `internal/timeline/model.go`, `validate.go`, `time.go`, `render.go`.
- Migration 7 + `internal/db/timelineproject.go` store.
- `internal/api/timeline_handlers.go`: project CRUD + `POST /api/timeline/render`.
- Router wiring; render translates a single-clip timeline to the existing
  `slice` operation (no new FFmpeg graph yet).

**Frontend**
- `web/editor.html`, `web/timeline.js`, `web/timeline.css`, `web/editor-page.js`.
- Preview player (play/pause/seek/time/duration), ruler, playhead, one video
  track with a draggable/resizable clip, zoom, horizontal scroll.
- "Render selection" → `POST /api/timeline/render` → poll job → preview output.

**Docs**
- Update `docs/API.md`, `docs/ARCHITECTURE.md`, `README.md`, and
  `IMPLEMENTATION_PROGRESS.md`.

---

## 12. Risks

- **Preview/render divergence** is inherent; mitigated by clear UI messaging and
  an always-available rendered-output preview.
- **Filter-graph complexity** grows quickly; mitigated by a single-clip M1 that
  reuses the proven pipeline, then incremental graph work.
- **Performance** with many clips; mitigated by virtualization and caching.
- **Encryption** interplay with preview assets; mitigated by keeping previews in
  the managed, access-controlled area and documenting the trade-off.
