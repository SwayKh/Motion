const { test, expect } = require("@playwright/test");
const {
  fixture,
  register,
  uploadFile,
  openEditorWithSelectedVideo,
  expectNoHorizontalOverflow,
  uniqueEmail,
} = require("./helpers");

test.describe("themes", () => {
  for (const scheme of ["dark", "light"]) {
    test(`renders the ${scheme} theme consistently`, async ({ browser }) => {
      const context = await browser.newContext({
        colorScheme: scheme,
        viewport: { width: 1440, height: 900 },
      });
      const page = await context.newPage();
      const errors = [];
      page.on("pageerror", (err) => errors.push(err.message));

      await page.goto("/landing.html");
      await expect(page.locator("html")).toHaveAttribute("data-theme", scheme);
      await expectNoHorizontalOverflow(page);
      const landingBackground = await page.evaluate(() => getComputedStyle(document.body).backgroundColor);
      expect(landingBackground).toBeTruthy();

      await register(page, { email: uniqueEmail(`theme-${scheme}`) });
      await expect(page.locator("html")).toHaveAttribute("data-theme", scheme);
      await uploadFile(page, fixture("clip.mp4"));
      await openEditorWithSelectedVideo(page);
      await expect(page.locator("#timelineRoot")).toBeVisible();
      await expectNoHorizontalOverflow(page);

      const editorBackground = await page.evaluate(() => getComputedStyle(document.body).backgroundColor);
      expect(editorBackground).toBeTruthy();
      expect(errors).toEqual([]);
      await context.close();
    });
  }

  test("dark and light backgrounds are actually different", async ({ browser }) => {
    const colors = {};
    for (const scheme of ["dark", "light"]) {
      const context = await browser.newContext({ colorScheme: scheme });
      const page = await context.newPage();
      await page.goto("/login.html");
      colors[scheme] = await page.evaluate(() => getComputedStyle(document.body).backgroundColor);
      await context.close();
    }
    expect(colors.dark).not.toBe(colors.light);
  });
});
