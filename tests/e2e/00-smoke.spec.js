const { test, expect } = require("@playwright/test");
const {
  fixture,
  register,
  uploadFile,
  openEditorWithSelectedVideo,
  clips,
} = require("./helpers");

test("smoke: register, upload a video and open the editor", async ({ page }) => {
  const pageErrors = [];
  page.on("pageerror", (err) => pageErrors.push(err.message));

  await page.goto("/landing.html");
  await expect(page.getByRole("heading", { name: /Edit and process video/i })).toBeVisible();

  await register(page);
  await uploadFile(page, fixture("clip.mp4"));
  await openEditorWithSelectedVideo(page);

  await expect(clips(page)).toHaveCount(1);
  await expect(page.locator(".tl-clip.video")).toBeVisible();
  expect(pageErrors).toEqual([]);
});
