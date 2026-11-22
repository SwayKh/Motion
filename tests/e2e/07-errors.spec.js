const { test, expect } = require("@playwright/test");
const {
  fixture,
  register,
  uploadFile,
  selectVideo,
  openEditorWithSelectedVideo,
  openEditor,
  clips,
  waitForToast,
  addOperation,
  saveProject,
  trackErrors,
} = require("./helpers");

async function openEditorWithClip(page) {
  await register(page);
  await uploadFile(page, fixture("clip.mp4"));
  await openEditorWithSelectedVideo(page);
  await expect(clips(page)).toHaveCount(1);
  await expect(page.locator(".tl-clip.has-media")).toHaveCount(1, { timeout: 20_000 });
}

test.describe("error and edge cases", () => {
  test("library load failure shows a useful error", async ({ page }) => {
    await register(page);
    await page.route("**/videos", (route) => route.abort("failed"));
    await page.reload();
    await waitForToast(page, /could not load the video library/i);
    await page.unroute("**/videos");
    await page.reload();
    await expect(page.locator("#toolsHeading")).toBeVisible();
  });

  test("a job survives a page reload and completes in the history", async ({ page }) => {
    await register(page);
    await uploadFile(page, fixture("clip.mp4"));
    await addOperation(page, "Speed", async (p) => {
      await p.selectOption("#speedFactor", "0.5");
    });
    await page.click("#processBtn");
    await expect(page.locator("#jobBody")).toContainText(/Queued|Processing/);

    await page.reload();
    await expect(page.locator("#toolsHeading")).toBeVisible();
    await selectVideo(page, "clip.mp4");
    await expect(page.locator("#jobBody")).toContainText("Ready", { timeout: 180_000 });
    await expect(page.locator("#historyBody")).toContainText(/Completed/);
  });

  test("invalid timeline values are rejected with validation messages", async ({ page }) => {
    await openEditorWithClip(page);
    page.once("dialog", (dialog) => dialog.accept("Scale test"));
    await page.click("#addTextClipBtn");
    await expect(page.locator(".tl-clip.text")).toHaveCount(1);

    await page.fill("#clipScale", "9999");
    await page.click("#renderBtn");
    await expect(page.locator("#renderErrors")).toBeVisible();
    await expect(page.locator("#renderErrors")).toContainText(/scale must be between 0 and 10/i);
    await expect(page.locator("#renderBtn")).toBeEnabled();

    await page.fill("#clipScale", "1");
    await page.fill("#clipText", "x".repeat(2100));
    await page.click("#renderBtn");
    await expect(page.locator("#renderErrors")).toContainText(/longer than 2000 characters/i);
  });

  test("deleting an asset used by a saved project makes rendering fail clearly", async ({ page }) => {
    await openEditorWithClip(page);
    await page.fill("#projectNameInput", "Orphan project");
    await saveProject(page);

    await page.goto("/app.html");
    await selectVideo(page, "clip.mp4");
    page.once("dialog", (dialog) => dialog.accept());
    await page.click("#deleteVideoBtn");
    await waitForToast(page, /video deleted/i);

    await page.goto("/editor.html");
    await expect(page.locator(".project-item", { hasText: "Orphan project" })).toBeVisible();
    await page.locator(".project-item", { hasText: "Orphan project" }).click();
    await expect(clips(page)).toHaveCount(1);
    await page.click("#renderBtn");
    await expect(page.locator("#renderErrors")).toBeVisible();
    await expect(page.locator("#renderErrors")).toContainText(/missing or not accessible/i);
  });

  test("autosave persists changes without pressing Save", async ({ page }) => {
    await openEditorWithClip(page);
    await page.fill("#projectNameInput", "Autosaved project");
    await expect(page.locator("#saveStatus")).toContainText(/Saved/, { timeout: 20_000 });
    await page.reload();
    await expect(page.locator(".project-item", { hasText: "Autosaved project" })).toBeVisible();
    await page.locator(".project-item", { hasText: "Autosaved project" }).click();
    await expect(page.locator("#projectNameInput")).toHaveValue("Autosaved project");
    await expect(clips(page)).toHaveCount(1);
  });

  test("render request failure is reported and the button recovers", async ({ page }) => {
    await openEditorWithClip(page);
    await page.route("**/api/timeline/render", (route) => route.abort("failed"));
    await page.click("#renderBtn");
    await expect(page.locator("#renderStatus")).toHaveText(/Render failed/i);
    await expect(page.locator("#renderBtn")).toBeEnabled();
    await page.unroute("**/api/timeline/render");
  });

  test("an invalid upload is rejected with an error and no library entry", async ({ page }) => {
    await register(page);
    await page.click("#uploadQuickBtn");
    await page.setInputFiles("#fileInput", fixture("invalid.mp4"));
    await waitForToast(page, /unable to read video metadata|upload failed/i, 30_000);
    await expect(page.locator("#videoSelectLabel")).toHaveText("Choose or upload a video");
    await page.click("#closeUploadModal");
    await page.click("#videoSelectBtn");
    await expect(page.locator("#videoSelectEmpty")).toBeVisible();
  });
});
