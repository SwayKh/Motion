# Motion browser end-to-end tests

Playwright/Chromium tests that drive the real Motion UI. They start an isolated
application instance (port 18084, temporary data under
`/tmp/opencode/motion-e2e`) and remove it when the run finishes.

## Setup

```bash
npm install
npx playwright install chromium
```

## Run

```bash
npm run test:e2e          # headless Chromium
npm run test:e2e:headed   # watch the browser
npm run test:e2e:ui       # Playwright UI mode
npm run test:e2e:report   # open the last HTML report
```

Failures keep screenshots and traces under `test-results/`. Override the port or
data root with `MOTION_E2E_PORT` and `MOTION_E2E_DIR`.

The tests never touch the normal `data/`, `uploads/` or `outputs/` directories,
never use Docker, and create accounts through the real registration flow.
Fixtures are generated locally with FFmpeg by `server.sh`.

See `PROJECT_BROWSER_TEST_REPORT.md` in the repository root for coverage,
results and remaining manual checks.
