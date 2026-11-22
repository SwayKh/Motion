// Shared helpers for the Motion browser suite.
const path = require("path");
const { expect } = require("@playwright/test");

const E2E_DIR = process.env.MOTION_E2E_DIR || "/tmp/opencode/motion-e2e";
const PASSWORD = "Sup3rSecret1";

function fixture(name) {
  return path.join(E2E_DIR, "fixtures", name);
}

function uniqueEmail(prefix = "e2e") {
  return `${prefix}-${Date.now()}-${Math.floor(Math.random() * 1e6)}@example.com`;
}

async function waitForToast(page, pattern, timeout = 20_000) {
  const toast = page.locator("#toastContainer .toast", { hasText: pattern });
  await expect(toast.first()).toBeVisible({ timeout });
  return toast.first();
}

async function register(page, options = {}) {
  const email = options.email || uniqueEmail("register");
  const password = options.password || PASSWORD;
  await page.goto("/register.html");
  await expect(page.locator("#registerForm")).toBeVisible();
  await page.fill("#email", email);
  await page.fill("#password", password);
  await page.fill("#passwordConfirm", password);
  await Promise.all([
    page.waitForURL("**/app.html"),
    page.click('#registerForm button[type="submit"]'),
  ]);
  await expect(page.locator("#userInfo")).toHaveText(email);
  return { email, password };
}

async function login(page, email, password = PASSWORD) {
  await page.goto("/login.html");
  await expect(page.locator("#loginForm")).toBeVisible();
  await page.fill("#email", email);
  await page.fill("#password", password);
  await Promise.all([
    page.waitForURL("**/app.html"),
    page.click('#loginForm button[type="submit"]'),
  ]);
  await expect(page.locator("#userInfo")).toHaveText(email);
}

async function logout(page) {
  await page.click("#logoutBtnTop");
  await page.waitForURL("**/landing.html");
}

async function openUploadModal(page) {
  await page.click("#uploadQuickBtn");
  await expect(page.locator("#uploadModal")).toBeVisible();
}

// uploadFile drives the real file input and waits for the application's own
// upload result (toast + selected library item on success).
async function uploadFile(page, filePath, options = {}) {
  const name = path.basename(filePath);
  await openUploadModal(page);
  await page.setInputFiles("#fileInput", filePath);
  if (options.expectSuccess === false) {
    await waitForToast(page, /upload|unsupported|too large|failed/i, options.timeout);
    return null;
  }
  await expect(page.locator("#uploadModal")).toBeHidden({ timeout: 60_000 });
  await expect(page.locator("#videoSelectLabel")).toHaveText(name, { timeout: 60_000 });
  return name;
}

async function selectVideo(page, name) {
  await page.click("#videoSelectBtn");
  await expect(page.locator("#videoSelectMenu")).toBeVisible();
  const item = page.locator(".video-select-item", { hasText: name }).first();
  await item.click();
  await expect(page.locator("#videoSelectLabel")).toHaveText(name);
}

async function addOperation(page, toolName, configure) {
  await page.locator(".tool-card", { hasText: toolName }).first().click();
  await expect(page.locator("#toolConfig")).toBeVisible();
  if (configure) await configure(page);
  await page.click("#addToolBtn");
  await expect(page.locator("#toolConfig")).toBeHidden();
}

// processAndWait clicks Process video and waits for the real job result.
async function processAndWait(page, options = {}) {
  await page.click("#processBtn");
  const jobBody = page.locator("#jobBody");
  await expect(jobBody).toContainText(/Ready|Failed/, { timeout: options.timeout || 120_000 });
  return (await jobBody.textContent()) || "";
}

async function openEditorWithSelectedVideo(page) {
  await expect(page.locator("#openEditorWithVideoBtn")).toBeEnabled();
  await page.click("#openEditorWithVideoBtn");
  await page.waitForURL("**/editor.html?video=*");
  await expect(page.locator("#timelineRoot")).toBeVisible();
}

async function openEditor(page) {
  await page.goto("/editor.html");
  await expect(page.locator("#timelineRoot")).toBeVisible();
}

function trackRows(page) {
  return page.locator(".tl-track-row");
}

function clips(page) {
  return page.locator(".tl-clip");
}

async function selectedClip(page) {
  return page.locator(".tl-clip.selected");
}

async function timelinePps(page) {
  const text = await page.locator("#zoomLabel").textContent();
  const match = /([\d.]+)\s*px\/s/.exec(text || "");
  return match ? Number(match[1]) : 60;
}

// seekOnRuler performs a real pointer click on the ruler at the given time.
async function seekOnRuler(page, seconds) {
  const pps = await timelinePps(page);
  const ruler = page.locator(".tl-ruler");
  const box = await boundingBoxStable(ruler);
  await page.mouse.click(box.x + seconds * pps, box.y + box.height / 2);
}

// boundingBoxStable retries a measurement: the timeline redraws when a
// thumbnail or waveform finishes loading, which can detach the element between
// locator resolution and measurement.
async function boundingBoxStable(locator, attempts = 30) {
  for (let i = 0; i < attempts; i++) {
    const box = await locator.boundingBox();
    if (box && box.width > 0 && box.height > 0) return box;
    await locator.page().waitForTimeout(100);
  }
  throw new Error("element has no stable bounding box");
}

async function dragLocator(page, locator, dx, dy = 0, steps = 12) {
  const box = await boundingBoxStable(locator);
  const x = box.x + box.width / 2;
  const y = box.y + box.height / 2;
  await page.mouse.move(x, y);
  await page.mouse.down();
  await page.mouse.move(x + dx, y + dy, { steps });
  await page.mouse.up();
}

async function trimClip(page, clipLocator, side, dx, steps = 12) {
  const handle = clipLocator.locator(`.tl-clip-handle.${side}`);
  const box = await boundingBoxStable(handle);
  const x = box.x + box.width / 2;
  const y = box.y + box.height / 2;
  await page.mouse.move(x, y);
  await page.mouse.down();
  await page.mouse.move(x + dx, y, { steps });
  await page.mouse.up();
}

async function saveProject(page) {
  await page.click("#saveBtn");
  await expect(page.locator("#saveStatus")).toContainText(/Saved/, { timeout: 20_000 });
}

async function setRangeValue(page, selector, value) {
  await page.locator(selector).evaluate((el, v) => {
    el.value = String(v);
    el.dispatchEvent(new Event("input", { bubbles: true }));
  }, value);
}

// trackErrors collects uncaught page errors, unexpected console errors and
// server errors. Deliberate 4xx responses are not treated as failures.
function trackErrors(page) {
  const errors = [];
  page.on("pageerror", (err) => errors.push("pageerror: " + err.message));
  page.on("console", (msg) => {
    if (msg.type() !== "error") return;
    const text = msg.text();
    if (/Failed to load resource/i.test(text)) return;
    errors.push("console: " + text);
  });
  page.on("response", (response) => {
    if (response.status() >= 500) {
      errors.push(`http ${response.status()} ${response.url()}`);
    }
  });
  return errors;
}

async function expectNoHorizontalOverflow(page) {
  const overflow = await page.evaluate(() => {
    const root = document.documentElement;
    return Math.max(root.scrollWidth, document.body ? document.body.scrollWidth : 0) - window.innerWidth;
  });
  expect(overflow).toBeLessThanOrEqual(1);
}

module.exports = {
  E2E_DIR,
  PASSWORD,
  fixture,
  uniqueEmail,
  waitForToast,
  register,
  login,
  logout,
  openUploadModal,
  uploadFile,
  selectVideo,
  addOperation,
  processAndWait,
  openEditor,
  openEditorWithSelectedVideo,
  trackRows,
  clips,
  selectedClip,
  timelinePps,
  boundingBoxStable,
  seekOnRuler,
  dragLocator,
  trimClip,
  saveProject,
  setRangeValue,
  trackErrors,
  expectNoHorizontalOverflow,
};
