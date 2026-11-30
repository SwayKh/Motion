# Motion browser end-to-end tests

Playwright tests that drive the real Motion UI in Chromium and Firefox. They
start an isolated application instance (port 18084, temporary data under
`/tmp/opencode/motion-e2e`), wait for `/ready`, and remove it when the run
finishes.

## Setup

```bash
npm install
npx playwright install chromium firefox
```

## Run

```bash
npm run test:e2e          # headless Chromium and Firefox
npm run test:e2e:headed   # watch the browser
npm run test:e2e:ui       # Playwright UI mode
npm run test:e2e:report   # open the last HTML report
```

Failures keep screenshots and traces under `test-results/`. Override the port or
data root with `MOTION_E2E_PORT` and `MOTION_E2E_DIR`. The data root must be
inside a temporary directory; the harness refuses to clean any other path.

The tests never touch the normal `data/`, `uploads/` or `outputs/` directories,
never use Docker, and create accounts through the real registration flow.
Fixtures are generated locally with FFmpeg by `server.sh`.
