const { test, expect } = require("@playwright/test");
const fs = require("fs");
const {
  fixture,
  register,
  uploadFile,
  selectVideo,
  waitForToast,
  trackErrors,
} = require("./helpers");

test.describe("upload and media library", () => {
  test("uploads a video, shows it in the library and previews it", async ({ page }) => {
    const errors = trackErrors(page);
    await register(page);
    await uploadFile(page, fixture("clip.mp4"));

    await expect(page.locator("#videoSelectLabel")).toHaveText("clip.mp4");
    await page.click("#videoSelectBtn");
    await expect(page.locator(".video-select-item", { hasText: "clip.mp4" })).toBeVisible();
    await page.keyboard.press("Escape").catch(() => {});
    await page.click("#videoSelectBtn");

    const preview = page.locator("#previewBody video");
    await expect(preview).toBeVisible();
    await expect(preview).toHaveAttribute("src", /\/videos\/.+\/original$/);
    expect(errors).toEqual([]);
  });

  test("observes real upload progress on a throttled connection", async ({ page, context, browserName }) => {
    test.skip(browserName !== "chromium", "CDP network throttling is Chromium-only");
    await register(page);
    const cdp = await context.newCDPSession(page);
    await cdp.send("Network.enable");
    await cdp.send("Network.emulateNetworkConditions", {
      offline: false,
      latency: 20,
      downloadThroughput: -1,
      uploadThroughput: 200 * 1024,
    });
    try {
      await page.click("#uploadQuickBtn");
      await expect(page.locator("#uploadModal")).toBeVisible();
      await page.setInputFiles("#fileInput", fixture("clip.mp4"));
      await expect(page.locator("#uploadProgress")).toBeVisible();
      await expect(page.locator("#uploadPercent")).not.toHaveText("0%", { timeout: 15_000 });
      await expect(page.locator("#uploadModal")).toBeHidden({ timeout: 90_000 });
      await expect(page.locator("#videoSelectLabel")).toHaveText("clip.mp4");
    } finally {
      await cdp.send("Network.emulateNetworkConditions", {
        offline: false,
        latency: 0,
        downloadThroughput: -1,
        uploadThroughput: -1,
      });
    }
  });

  test("uploads a video dropped onto the dropzone", async ({ page }) => {
    await register(page);
    await page.click("#uploadQuickBtn");
    const base64 = fs.readFileSync(fixture("clip.mp4")).toString("base64");
    const dataTransfer = await page.evaluateHandle(
      ({ b64, name }) => {
        const binary = atob(b64);
        const bytes = new Uint8Array(binary.length);
        for (let i = 0; i < binary.length; i++) bytes[i] = binary.charCodeAt(i);
        const dt = new DataTransfer();
        dt.items.add(new File([bytes], name, { type: "video/mp4" }));
        return dt;
      },
      { b64: base64, name: "clip.mp4" }
    );
    await page.dispatchEvent("#dropzone", "dragover", { dataTransfer });
    await page.dispatchEvent("#dropzone", "drop", { dataTransfer });
    await expect(page.locator("#uploadModal")).toBeHidden({ timeout: 60_000 });
    await expect(page.locator("#videoSelectLabel")).toHaveText("clip.mp4");
  });

  test("uploads an image and identifies it as an image asset", async ({ page }) => {
    await register(page);
    await uploadFile(page, fixture("still.png"));

    await expect(page.locator("#videoSelectLabel")).toHaveText("still.png");
    await page.click("#videoSelectBtn");
    await expect(page.locator(".video-select-item", { hasText: "still.png" })).toContainText("image");
    await page.keyboard.press("Escape").catch(() => {});
    await page.click("#videoSelectBtn");

    await expect(page.locator("#previewBody img")).toBeVisible();
    await expect(page.locator("#processBtn")).toBeDisabled();
    await expect(page.locator("#processHint")).toContainText(/multitrack editor/i);
  });

  test("rejects unsupported extensions before uploading", async ({ page }) => {
    await register(page);
    await page.click("#uploadQuickBtn");
    await page.setInputFiles("#fileInput", fixture("notes.txt"));
    await waitForToast(page, /unsupported file type/i);
    await expect(page.locator("#uploadModal")).toBeVisible();
    await page.click("#closeUploadModal");
    await expect(page.locator("#uploadModal")).toBeHidden();
  });

  test("shows the server error for corrupt media", async ({ page }) => {
    await register(page);
    await page.click("#uploadQuickBtn");
    await page.setInputFiles("#fileInput", fixture("invalid.mp4"));
    await waitForToast(page, /unable to read video metadata|upload failed/i, 30_000);
    await expect(page.locator("#videoSelectLabel")).toHaveText("Choose or upload a video");
    await page.click("#closeUploadModal");
  });

  test("switches between uploaded assets in the selector", async ({ page }) => {
    await register(page);
    await uploadFile(page, fixture("clip.mp4"));
    await uploadFile(page, fixture("overlay.mp4"));

    await selectVideo(page, "clip.mp4");
    await expect(page.locator("#previewBody video")).toHaveAttribute("src", /\/videos\/.+\/original$/);
    await selectVideo(page, "overlay.mp4");
    await expect(page.locator("#videoSelectLabel")).toHaveText("overlay.mp4");
  });

  test("deletes an uploaded video and clears the preview", async ({ page }) => {
    await register(page);
    await uploadFile(page, fixture("clip.mp4"));

    page.once("dialog", (dialog) => dialog.accept());
    await page.click("#deleteVideoBtn");
    await waitForToast(page, /video deleted/i);
    await expect(page.locator("#videoSelectLabel")).toHaveText("Choose or upload a video");
    await expect(page.locator("#previewBody .preview-empty")).toBeVisible();
    await page.click("#videoSelectBtn");
    await expect(page.locator("#videoSelectEmpty")).toBeVisible();
  });
});
