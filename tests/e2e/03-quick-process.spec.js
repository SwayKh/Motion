const { test, expect } = require("@playwright/test");
const { execFileSync } = require("child_process");
const fs = require("fs");
const os = require("os");
const path = require("path");
const {
  fixture,
  register,
  uploadFile,
  addOperation,
  processAndWait,
  trackErrors,
} = require("./helpers");

function probe(filePath) {
  const output = execFileSync("ffprobe", [
    "-v", "error",
    "-show_entries", "format=duration:stream=codec_type,codec_name,width,height",
    "-of", "json",
    filePath,
  ]);
  return JSON.parse(output.toString());
}

async function downloadCurrentResult(page) {
  const [download] = await Promise.all([
    page.waitForEvent("download"),
    page.click("#dlBtn"),
  ]);
  const target = path.join(os.tmpdir(), `motion-e2e-${Date.now()}-${download.suggestedFilename()}`);
  await download.saveAs(target);
  return target;
}

test.describe("quick video processing", () => {
  test("trim + speed + volume renders, previews and downloads", async ({ page }) => {
    const errors = trackErrors(page);
    await register(page);
    await uploadFile(page, fixture("clip.mp4"));

    await addOperation(page, "Trim", async (p) => {
      await p.fill("#trimStart", "0.5");
      await p.fill("#trimEnd", "3.5");
    });
    await addOperation(page, "Speed", async (p) => {
      await p.selectOption("#speedFactor", "2");
    });
    await addOperation(page, "Volume", async (p) => {
      await p.selectOption("#volFactor", "0.5");
    });
    await expect(page.locator("#editsCount")).toHaveText("3 / 20");

    const result = await processAndWait(page);
    expect(result).toContain("Ready");
    await expect(page.locator("#historyBody")).toContainText(/Completed/);

    await page.click("#pvBtn");
    await expect(page.locator("#previewModal")).toBeVisible();
    await expect(page.locator("#previewModalBody video")).toHaveAttribute("src", /\/jobs\/.+\/output$/);
    await page.click("#closePreviewModal");
    await expect(page.locator("#previewModal")).toBeHidden();

    const file = await downloadCurrentResult(page);
    const info = probe(file);
    const duration = Number(info.format.duration);
    expect(duration).toBeGreaterThan(1.3);
    expect(duration).toBeLessThan(1.8);
    const video = info.streams.find((s) => s.codec_type === "video");
    const audio = info.streams.find((s) => s.codec_type === "audio");
    expect(video).toMatchObject({ codec_name: "h264", width: 640, height: 360 });
    expect(audio).toBeTruthy();
    fs.rmSync(file, { force: true });
    expect(errors).toEqual([]);
  });


  test("horizontal flip completes and downloads", async ({ page }) => {
    await register(page);
    await uploadFile(page, fixture("clip.mp4"));
    await addOperation(page, "Flip", async (p) => {
      await p.selectOption("#flipDir", "1");
    });
    const result = await processAndWait(page);
    expect(result).toContain("Ready");
    const file = await downloadCurrentResult(page);
    const info = probe(file);
    const video = info.streams.find((s) => s.codec_type === "video");
    expect(video).toMatchObject({ codec_name: "h264", width: 640, height: 360 });
    expect(info.streams.some((s) => s.codec_type === "audio")).toBeTruthy();
    fs.rmSync(file, { force: true });
  });

  test("vertical flip completes and downloads", async ({ page }) => {
    await register(page);
    await uploadFile(page, fixture("clip.mp4"));
    await addOperation(page, "Flip", async (p) => {
      await p.selectOption("#flipDir", "0");
    });
    const result = await processAndWait(page);
    expect(result).toContain("Ready");
    const file = await downloadCurrentResult(page);
    const info = probe(file);
    expect(info.streams.some((s) => s.codec_type === "video")).toBeTruthy();
    fs.rmSync(file, { force: true });
  });

  test("invalid trim values are rejected with a clear error", async ({ page }) => {
    await register(page);
    await uploadFile(page, fixture("clip.mp4"));
    await addOperation(page, "Trim", async (p) => {
      await p.fill("#trimStart", "5");
      await p.fill("#trimEnd", "2");
    });
    await page.click("#processBtn");
    await expect(page.locator("#toastContainer")).toContainText(/start must be before end/i);
    await expect(page.locator("#processBtn")).toBeEnabled();
    await expect(page.locator("#jobBody")).toContainText(/Process your edits/i);
  });

  test("trim beyond the source duration is rejected", async ({ page }) => {
    await register(page);
    await uploadFile(page, fixture("clip.mp4"));
    await addOperation(page, "Trim", async (p) => {
      await p.fill("#trimStart", "0");
      await p.fill("#trimEnd", "99");
    });
    await page.click("#processBtn");
    await expect(page.locator("#toastContainer")).toContainText(/trim end exceeds video duration/i);
    await expect(page.locator("#processBtn")).toBeEnabled();
  });

  test("extract audio produces a downloadable MP3", async ({ page }) => {
    await register(page);
    await uploadFile(page, fixture("clip.mp4"));
    await addOperation(page, "Extract audio");

    const result = await processAndWait(page);
    expect(result).toContain("Ready");
    await page.click("#pvBtn");
    await expect(page.locator("#previewModalBody audio")).toBeVisible();
    await page.click("#closePreviewModal");
    const file = await downloadCurrentResult(page);
    expect(file.endsWith(".mp3")).toBeTruthy();
    const info = probe(file);
    expect(info.streams.some((s) => s.codec_type === "audio")).toBeTruthy();
    expect(info.streams.some((s) => s.codec_type === "video")).toBeFalsy();
    fs.rmSync(file, { force: true });
  });

  test("adjusting volume on a silent video fails with a useful message", async ({ page }) => {
    await register(page);
    await uploadFile(page, fixture("noaudio.mp4"));
    await addOperation(page, "Volume", async (p) => {
      await p.selectOption("#volFactor", "1.5");
    });

    const result = await processAndWait(page);
    expect(result).toContain("Failed");
    expect(result.toLowerCase()).toContain("no audio");
    await expect(page.locator("#processBtn")).toBeEnabled();
  });

  test("deleting a completed job clears its history entry", async ({ page }) => {
    await register(page);
    await uploadFile(page, fixture("clip.mp4"));
    await addOperation(page, "Trim", async (p) => {
      await p.fill("#trimStart", "0");
      await p.fill("#trimEnd", "2");
    });
    await processAndWait(page);
    await page.locator(".history-details summary").click();
    await expect(page.locator("#historyBody")).toContainText(/Completed/);

    page.once("dialog", (dialog) => dialog.accept());
    await page.locator("#historyBody").getByRole("button", { name: "Delete" }).click();
    await expect(page.locator("#historyBody")).toContainText(/No history yet/);
    await expect(page.locator("#jobBody")).toContainText(/Process your edits/);
  });

  test("process button is disabled while a job is active", async ({ page }) => {
    await register(page);
    await uploadFile(page, fixture("clip.mp4"));
    await addOperation(page, "Speed", async (p) => {
      await p.selectOption("#speedFactor", "0.5");
    });
    // Hold the request briefly so the disabled state is observable even when
    // the local FFmpeg job is very fast.
    await page.route("**/videos/*/process", async (route) => {
      await new Promise((resolve) => setTimeout(resolve, 800));
      await route.continue();
    });
    await page.click("#processBtn");
    await expect(page.locator("#processBtn")).toBeDisabled();
    await expect(page.locator("#jobBody")).toContainText("Ready", { timeout: 120_000 });
    await page.unroute("**/videos/*/process");
    await expect(page.locator("#processBtn")).toBeEnabled();
  });
});
