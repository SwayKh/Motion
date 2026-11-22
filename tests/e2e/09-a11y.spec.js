const { test, expect } = require("@playwright/test");
const {
  fixture,
  register,
  uploadFile,
  openEditorWithSelectedVideo,
  clips,
} = require("./helpers");

test.describe("accessibility and browser quality", () => {
  test("login form is labelled and keyboard-submittable", async ({ page }) => {
    await register(page);
    // Register navigates to the app; go back to the login page in a fresh
    // unauthenticated context via logout.
    await page.click("#logoutBtnTop");
    await page.waitForURL("**/landing.html");
    await page.goto("/login.html");

    await expect(page.getByLabel("Email")).toBeVisible();
    await expect(page.getByLabel("Password")).toBeVisible();
    await page.getByLabel("Email").fill("someone@example.com");
    await page.getByLabel("Password").fill("Sup3rSecret1");
    await page.getByLabel("Password").press("Enter");
    await expect(page.locator("#error")).toContainText(/invalid email or password/i);
  });

  test("upload and preview dialogs expose roles, focus and Escape behaviour", async ({ page }) => {
    await register(page);

    await page.click("#uploadQuickBtn");
    const upload = page.locator("#uploadModal");
    await expect(upload).toHaveAttribute("role", "dialog");
    await expect(upload).toHaveAttribute("aria-modal", "true");
    await expect(page.locator("#browseBtn")).toBeFocused();
    await expect(page.locator("#uploadProgressBar")).toHaveAttribute("role", "progressbar");

    // Tab is trapped inside the dialog.
    await page.keyboard.press("Tab");
    await expect(page.locator("#closeUploadModal")).toBeFocused();
    await page.keyboard.press("Shift+Tab");
    await expect(page.locator("#browseBtn")).toBeFocused();

    await page.keyboard.press("Escape");
    await expect(upload).toBeHidden();
    await expect(page.locator("#uploadQuickBtn")).toBeFocused();

    await page.click("#expandPreviewBtn");
    const preview = page.locator("#previewModal");
    await expect(preview).toBeVisible();
    await expect(preview).toHaveAttribute("role", "dialog");
    await expect(page.locator("#closePreviewModal")).toBeFocused();
    await page.keyboard.press("Escape");
    await expect(preview).toBeHidden();
    await expect(page.locator("#expandPreviewBtn")).toBeFocused();

    await page.click("#videoSelectBtn");
    await expect(page.locator("#videoSelectMenu")).toBeVisible();
    await page.keyboard.press("Escape");
    await expect(page.locator("#videoSelectMenu")).toBeHidden();
    await expect(page.locator("#videoSelectBtn")).toHaveAttribute("aria-expanded", "false");
  });

  test("video selector supports arrow-key navigation", async ({ page }) => {
    await register(page);
    await uploadFile(page, fixture("clip.mp4"));
    await uploadFile(page, fixture("overlay.mp4"));
    await page.click("#videoSelectBtn");
    await expect(page.locator("#videoSelectMenu")).toBeVisible();
    await page.keyboard.press("ArrowDown");
    await expect(page.locator(".video-select-item").first()).toBeFocused();
    await page.keyboard.press("ArrowDown");
    await expect(page.locator(".video-select-item").nth(1)).toBeFocused();
    await page.keyboard.press("Enter");
    await expect(page.locator("#videoSelectMenu")).toBeHidden();
    await expect(page.locator("#videoSelectLabel")).toHaveText("clip.mp4");
  });

  test("editor inspector fields have accessible names", async ({ page }) => {
    await register(page);
    await uploadFile(page, fixture("clip.mp4"));
    await openEditorWithSelectedVideo(page);
    await clips(page).first().click();

    await expect(page.getByLabel(/Volume/)).toBeVisible();
    await expect(page.getByLabel(/Opacity/)).toBeVisible();
    // The background clip is fitted to the canvas, so geometry is intentionally
    // hidden for it.
    await expect(page.getByLabel("X (px)", { exact: true })).toBeHidden();
    await expect(page.getByLabel("Scale", { exact: true })).toBeHidden();

    page.once("dialog", (dialog) => dialog.accept("A11y text"));
    await page.click("#addTextClipBtn");
    await expect(page.getByLabel("Text", { exact: true })).toBeVisible();
    await expect(page.getByLabel("X (px)", { exact: true })).toBeVisible();
    await expect(page.getByLabel("Y (px)", { exact: true })).toBeVisible();
    await expect(page.getByLabel("Scale", { exact: true })).toBeVisible();
  });

  test("timeline clips are keyboard selectable and toggles expose pressed state", async ({ page }) => {
    await register(page);
    await uploadFile(page, fixture("clip.mp4"));
    await openEditorWithSelectedVideo(page);
    const clip = clips(page).first();
    await expect(clip).toHaveAttribute("role", "button");
    await expect(clip).toHaveAttribute("aria-label", /clip\.mp4/);

    // Click empty space to deselect, then focus and select via keyboard.
    await page.locator("#timelineRoot").click({ position: { x: 600, y: 60 } });
    await expect(page.locator("#inspectorEmpty")).toBeVisible();
    await clip.focus();
    await page.keyboard.press("Enter");
    await expect(page.locator(".tl-clip.selected")).toHaveCount(1);
    await expect(page.locator("#inspectorEmpty")).toBeHidden();

    const mute = page.locator('.tl-track-toggle[aria-pressed]').last();
    const before = await mute.getAttribute("aria-pressed");
    await mute.click();
    await expect(mute).not.toHaveAttribute("aria-pressed", before);
  });

  test("Ctrl+S saves while focus is in the project name input", async ({ page }) => {
    await register(page);
    await uploadFile(page, fixture("clip.mp4"));
    await openEditorWithSelectedVideo(page);
    await page.fill("#projectNameInput", "Keyboard saved");
    await page.locator("#projectNameInput").press("Control+s");
    await expect(page.locator("#saveStatus")).toContainText(/Saved/, { timeout: 20_000 });
    await page.reload();
    await expect(page.locator(".project-item", { hasText: "Keyboard saved" })).toBeVisible();
  });

  test("normal flows produce no uncaught page or server errors", async ({ page }) => {
    const errors = [];
    page.on("pageerror", (err) => errors.push("pageerror: " + err.message));
    page.on("response", (response) => {
      if (response.status() >= 500) errors.push(`http ${response.status()} ${response.url()}`);
    });

    await page.goto("/landing.html");
    await register(page);
    await uploadFile(page, fixture("clip.mp4"));
    await openEditorWithSelectedVideo(page);
    await expect(clips(page)).toHaveCount(1);
    await page.click("#playBtn");
    await page.waitForTimeout(400);
    await page.click("#playBtn");
    await page.click("#splitBtn");
    expect(errors).toEqual([]);
  });
});
