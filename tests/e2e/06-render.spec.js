const { test, expect } = require("@playwright/test");
const { execFileSync } = require("child_process");
const fs = require("fs");
const os = require("os");
const path = require("path");
const {
  fixture,
  register,
  uploadFile,
  selectVideo,
  openEditorWithSelectedVideo,
  clips,
  trackRows,
  saveProject,
  setRangeValue,
  seekOnRuler,
  dragLocator,
} = require("./helpers");

function probe(filePath) {
  const output = execFileSync("ffprobe", [
    "-v", "error",
    "-show_entries", "format=duration:stream=codec_type,codec_name,width,height,r_frame_rate",
    "-of", "json",
    filePath,
  ]);
  return JSON.parse(output.toString());
}

function pixelAt(filePath, seconds, x, y) {
  const output = execFileSync("ffmpeg", [
    "-hide_banner", "-loglevel", "error",
    "-ss", String(seconds), "-i", filePath,
    "-vf", `crop=1:1:${x}:${y},format=rgb24`,
    "-frames:v", "1", "-f", "rawvideo", "-",
  ]);
  return [output[0], output[1], output[2]];
}

async function openComposeProject(page) {
  await register(page);
  await uploadFile(page, fixture("black.mp4"));
  await uploadFile(page, fixture("still.png"));
  await selectVideo(page, "black.mp4");
  await openEditorWithSelectedVideo(page);
  await expect(clips(page)).toHaveCount(1);
  await expect(page.locator(".tl-clip.has-media")).toHaveCount(1, { timeout: 20_000 });

  const imageValue = await page
    .locator("#assetSelect option", { hasText: "still.png" })
    .getAttribute("value");
  await page.selectOption("#assetSelect", imageValue);
  await page.click("#addImageClipBtn");
  await expect(page.locator(".tl-clip.image")).toHaveCount(1);
  await page.fill("#clipX", "120");
  await page.fill("#clipY", "60");
  await page.fill("#clipScale", "0.5");

  page.once("dialog", (dialog) => dialog.accept("Render title"));
  await page.click("#addTextClipBtn");
  await expect(page.locator(".tl-clip.text")).toHaveCount(1);

  const videoValue = await page
    .locator("#assetSelect option", { hasText: "black.mp4" })
    .getAttribute("value");
  await page.selectOption("#assetSelect", videoValue);
  await page.click("#addAudioClipBtn");
  await expect(page.locator(".tl-clip.audio")).toHaveCount(1);
  await expect(trackRows(page)).toHaveCount(4);

  await page.selectOption("#renderResolution", "854x480");
  await page.selectOption("#renderFps", "24");
}

async function waitForRender(page, status, timeout = 180_000) {
  await expect(page.locator("#renderStatus")).toHaveText(status, { timeout });
}

async function downloadRender(page) {
  const [download] = await Promise.all([
    page.waitForEvent("download"),
    page.click("#renderDownload"),
  ]);
  const target = path.join(os.tmpdir(), `motion-render-${Date.now()}-${download.suggestedFilename()}`);
  await download.saveAs(target);
  return target;
}


async function openSimpleProject(page) {
  await register(page);
  await uploadFile(page, fixture("black.mp4"));
  await selectVideo(page, "black.mp4");
  await openEditorWithSelectedVideo(page);
  await expect(clips(page)).toHaveCount(1);
  await expect(page.locator(".tl-clip.has-media")).toHaveCount(1, { timeout: 20_000 });
}

test.describe("simple timeline rendering settings", () => {
  test("single-clip render honors resolution and frame rate", async ({ page }) => {
    await openSimpleProject(page);
    await page.selectOption("#renderResolution", "1280x720");
    await page.selectOption("#renderFps", "30");
    await page.click("#renderBtn");
    await waitForRender(page, "Render complete.");
    const file = await downloadRender(page);
    const info = probe(file);
    const video = info.streams.find((s) => s.codec_type === "video");
    expect(video).toMatchObject({ codec_name: "h264", width: 1280, height: 720, r_frame_rate: "30/1" });
    fs.rmSync(file, { force: true });
  });


  test("leading gap renders with a black canvas", async ({ page }) => {
    await openSimpleProject(page);
    await dragLocator(page, clips(page).first(), 60, 0);
    await page.click("#renderBtn");
    await waitForRender(page, "Render complete.");
    const file = await downloadRender(page);
    const info = probe(file);
    expect(Number(info.format.duration)).toBeGreaterThan(6.5);
    expect(Number(info.format.duration)).toBeLessThan(8.5);
    const video = info.streams.find((s) => s.codec_type === "video");
    expect(video).toMatchObject({ codec_name: "h264", width: 640, height: 360, r_frame_rate: "24/1" });
    expect(info.streams.some((s) => s.codec_type === "audio")).toBeTruthy();
    fs.rmSync(file, { force: true });
  });

  test("internal gap renders with a black canvas", async ({ page }) => {
    await openSimpleProject(page);
    await seekOnRuler(page, 3);
    await page.click("#splitBtn");
    await expect(clips(page)).toHaveCount(2);
    await dragLocator(page, clips(page).nth(1), 60, 0);
    await page.click("#renderBtn");
    await waitForRender(page, "Render complete.");
    const file = await downloadRender(page);
    const info = probe(file);
    expect(Number(info.format.duration)).toBeGreaterThan(6.5);
    expect(Number(info.format.duration)).toBeLessThan(8.5);
    const video = info.streams.find((s) => s.codec_type === "video");
    expect(video).toMatchObject({ codec_name: "h264", width: 640, height: 360, r_frame_rate: "24/1" });
    fs.rmSync(file, { force: true });
  });

  test("multi-clip render honors selected resolution and frame rate", async ({ page }) => {
    await openSimpleProject(page);
    await seekOnRuler(page, 3);
    await page.click("#splitBtn");
    await expect(clips(page)).toHaveCount(2);
    await page.selectOption("#renderResolution", "854x480");
    await page.selectOption("#renderFps", "24");
    await page.click("#renderBtn");
    await waitForRender(page, "Render complete.");
    const file = await downloadRender(page);
    const info = probe(file);
    const video = info.streams.find((s) => s.codec_type === "video");
    expect(video).toMatchObject({ codec_name: "h264", width: 854, height: 480, r_frame_rate: "24/1" });
    fs.rmSync(file, { force: true });
  });

  test("multi-clip source-fps render does not fall back to 30 fps", async ({ page }) => {
    await openSimpleProject(page);
    await seekOnRuler(page, 3);
    await page.click("#splitBtn");
    await expect(clips(page)).toHaveCount(2);
    await page.click("#renderBtn");
    await waitForRender(page, "Render complete.");
    const file = await downloadRender(page);
    const info = probe(file);
    const video = info.streams.find((s) => s.codec_type === "video");
    expect(video).toMatchObject({ codec_name: "h264", width: 640, height: 360, r_frame_rate: "24/1" });
    fs.rmSync(file, { force: true });
  });
});

test.describe("timeline rendering", () => {
  test("compose render with video, image, text and audio completes and downloads", async ({ page }) => {
    await openComposeProject(page);

    await page.click("#renderBtn");
    await expect(page.locator("#renderCancelBtn")).toBeVisible();
    await waitForRender(page, "Render complete.");
    await expect(page.locator("#renderOutput")).toBeVisible();
    await expect(page.locator("#renderDownload")).toBeVisible();
    await expect(page.locator("#renderOutputVideo")).toHaveAttribute("src", /\/api\/jobs\/.+\/output$/);

    // The browser can decode the rendered file.
    const dimensions = await page.locator("#renderOutputVideo").evaluate(
      (video) =>
        new Promise((resolve) => {
          const read = () => resolve({ width: video.videoWidth, height: video.videoHeight });
          if (video.readyState >= 1) read();
          else video.addEventListener("loadedmetadata", read, { once: true });
        })
    );
    expect(dimensions).toEqual({ width: 854, height: 480 });

    const file = await downloadRender(page);
    const info = probe(file);
    expect(Number(info.format.duration)).toBeGreaterThan(5.5);
    expect(Number(info.format.duration)).toBeLessThan(6.5);
    const video = info.streams.find((s) => s.codec_type === "video");
    const audio = info.streams.find((s) => s.codec_type === "audio");
    expect(video).toMatchObject({ codec_name: "h264", width: 854, height: 480, r_frame_rate: "24/1" });
    expect(audio).toBeTruthy();

    const inside = pixelAt(file, 1, 170, 110);
    expect(inside[0]).toBeGreaterThan(150);
    expect(inside[1]).toBeLessThan(80);
    expect(inside[2]).toBeLessThan(80);
    const outside = pixelAt(file, 1, 700, 400);
    expect(outside[0]).toBeLessThan(60);
    expect(outside[1]).toBeLessThan(60);
    expect(outside[2]).toBeLessThan(60);
    fs.rmSync(file, { force: true });
  });

  test("a running render can be cancelled", async ({ page }) => {
    await openComposeProject(page);
    await page.selectOption("#renderResolution", "1920x1080");
    await page.selectOption("#renderFps", "60");
    await page.click("#renderBtn");
    await expect(page.locator("#renderCancelBtn")).toBeVisible();
    await page.click("#renderCancelBtn");
    await expect(page.locator("#renderStatus")).toHaveText(/Render cancelled|cancelled/i, {
      timeout: 120_000,
    });
    await expect(page.locator("#renderCancelBtn")).toBeHidden();
    await expect(page.locator("#renderBtn")).toBeEnabled();
    await expect(page.locator("#renderDownload")).toBeHidden();
  });

  test("switching projects clears stale render state", async ({ page }) => {
    await openComposeProject(page);
    await page.selectOption("#renderResolution", "1920x1080");
    await page.selectOption("#renderFps", "60");
    await page.click("#renderBtn");
    await expect(page.locator("#renderCancelBtn")).toBeVisible();

    page.once("dialog", (dialog) => dialog.accept());
    await page.click("#newProjectBtn");
    await expect(page.locator("#renderStatus")).toHaveText("Not rendered yet.");
    await expect(page.locator("#renderOutput")).toBeHidden();
    await page.waitForTimeout(2500);
    await expect(page.locator("#renderStatus")).toHaveText("Not rendered yet.");
    await expect(page.locator("#renderOutput")).toBeHidden();
  });


  test("timeline render is visible in library job history", async ({ page }) => {
    await openSimpleProject(page);
    await page.click("#renderBtn");
    await waitForRender(page, "Render complete.");
    await page.goto("/app.html");
    await selectVideo(page, "black.mp4");
    await page.locator(".history-details summary").click();
    await expect(page.locator("#historyBody")).toContainText(/Completed/);
  });

  test("reloading a saved project preserves its clips", async ({ page }) => {
    await openComposeProject(page);
    await page.fill("#projectNameInput", "Render project");
    await saveProject(page);
    await page.reload();
    await page.locator(".project-item", { hasText: "Render project" }).click();
    await expect(page.locator("#projectNameInput")).toHaveValue("Render project");
    await expect(clips(page)).toHaveCount(4);
    await expect(page.locator(".tl-clip.video")).toHaveCount(1);
    await expect(page.locator(".tl-clip.image")).toHaveCount(1);
    await expect(page.locator(".tl-clip.text")).toHaveCount(1);
    await expect(page.locator(".tl-clip.audio")).toHaveCount(1);
    await expect(page.locator("#renderResolution")).toHaveValue("854x480");
    await expect(page.locator("#renderFps")).toHaveValue("24");
  });
});
