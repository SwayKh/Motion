const { test, expect } = require("@playwright/test");
const {
  fixture,
  register,
  uploadFile,
  openEditorWithSelectedVideo,
  expectNoHorizontalOverflow,
  uniqueEmail,
} = require("./helpers");

const VIEWPORTS = [
  { name: "desktop", width: 1440, height: 900 },
  { name: "tablet", width: 768, height: 1024 },
  { name: "mobile", width: 390, height: 844 },
];

async function newPage(browser, viewport) {
  const context = await browser.newContext({ viewport });
  const page = await context.newPage();
  return { context, page };
}

test.describe("responsive layout", () => {
  test("public pages have no horizontal overflow at all viewports", async ({ browser }) => {
    for (const viewport of VIEWPORTS) {
      const { context, page } = await newPage(browser, viewport);
      await page.goto("/landing.html");
      await expect(page.getByRole("heading", { name: /Edit and process video/i })).toBeVisible();
      await expectNoHorizontalOverflow(page);

      await page.goto("/login.html");
      await expect(page.locator("#loginForm")).toBeVisible();
      await expectNoHorizontalOverflow(page);

      const loginButton = page.getByRole("button", { name: "Log in" });
      await expect(loginButton).toBeVisible();
      const box = await loginButton.boundingBox();
      expect(box.x).toBeGreaterThanOrEqual(0);
      expect(box.x + box.width).toBeLessThanOrEqual(viewport.width + 1);
      await context.close();
    }
  });

  test("app page and upload modal fit at all viewports", async ({ browser }) => {
    for (const viewport of VIEWPORTS) {
      const { context, page } = await newPage(browser, viewport);
      await register(page, { email: uniqueEmail(`responsive-${viewport.name}`) });
      await expect(page.locator("#toolsHeading")).toBeVisible();
      await expectNoHorizontalOverflow(page);

      await expect(page.locator("#uploadQuickBtn")).toBeVisible();
      await page.click("#uploadQuickBtn");
      const modal = await page.locator("#uploadModal .modal-content").boundingBox();
      expect(modal.width).toBeLessThanOrEqual(viewport.width);
      expect(modal.height).toBeLessThanOrEqual(viewport.height);
      await expect(page.locator("#browseBtn")).toBeVisible();
      await page.click("#closeUploadModal");

      await expect(page.locator("#themeToggle")).toBeVisible();
      await context.close();
    }
  });

  test("editor timeline controls remain usable at all viewports", async ({ browser }) => {
    for (const viewport of VIEWPORTS) {
      const { context, page } = await newPage(browser, viewport);
      await register(page, { email: uniqueEmail(`editor-responsive-${viewport.name}`) });
      await uploadFile(page, fixture("clip.mp4"));
      await openEditorWithSelectedVideo(page);
      await expectNoHorizontalOverflow(page);

      await expect(page.locator("#timelineRoot")).toBeVisible();
      await page.locator("#timelineRoot").scrollIntoViewIfNeeded();
      await expect(page.locator("#zoomInBtn")).toBeVisible();
      const before = await page.locator("#zoomLabel").textContent();
      await page.click("#zoomInBtn");
      await expect(page.locator("#zoomLabel")).not.toHaveText(before);

      // Key editor controls are on-screen horizontally and have a real size.
      for (const selector of ["#playBtn", "#seekBar", "#addVideoClipBtn", "#renderBtn"]) {
        const control = page.locator(selector);
        await control.scrollIntoViewIfNeeded();
        const box = await control.boundingBox();
        expect(box.width).toBeGreaterThan(0);
        expect(box.height).toBeGreaterThan(0);
        expect(box.x).toBeGreaterThanOrEqual(0);
        expect(box.x + box.width).toBeLessThanOrEqual(viewport.width + 1);
      }
      await context.close();
    }
  });
});
