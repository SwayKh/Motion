const { test, expect } = require("@playwright/test");
const {
  fixture,
  register,
  uploadFile,
  selectVideo,
  openEditorWithSelectedVideo,
  trackRows,
  clips,
  boundingBoxStable,
  timelinePps,
  setRangeValue,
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

async function shiftDragRuler(page, fromSeconds, toSeconds) {
  const pps = await timelinePps(page);
  const ruler = page.locator(".tl-ruler");
  const box = await boundingBoxStable(ruler);
  const y = box.y + box.height / 2;
  const x1 = box.x + fromSeconds * pps;
  const x2 = box.x + toSeconds * pps;
  await page.keyboard.down("Shift");
  await page.mouse.move(x1, y);
  await page.mouse.down();
  await page.mouse.move(x2, y, { steps: 10 });
  await page.mouse.up();
  await page.keyboard.up("Shift");
}

test.describe("editor overlays, properties and projects", () => {
  test("adds a text overlay and edits its text, position and scale", async ({ page }) => {
    await openEditorWithClip(page);
    page.once("dialog", (dialog) => dialog.accept("Hello E2E"));
    await page.click("#addTextClipBtn");

    await expect(page.locator(".tl-clip.text")).toHaveCount(1);
    await expect(trackRows(page)).toHaveCount(3);
    await expect(page.locator("#fieldText")).toBeVisible();
    await expect(page.locator("#clipText")).toHaveValue("Hello E2E");
    await expect(page.locator(".preview-overlay.text")).toHaveText("Hello E2E");

    await page.fill("#clipText", "Updated title");
    await expect(page.locator(".tl-clip.text .tl-clip-label")).toHaveText("Updated title");
    await expect(page.locator(".preview-overlay.text")).toHaveText("Updated title");

    await page.fill("#clipX", "100");
    await page.fill("#clipY", "60");
    await page.fill("#clipScale", "1.5");
    const style = await page.locator(".preview-overlay.text").evaluate((el) => ({
      left: el.style.left,
      top: el.style.top,
      transform: el.style.transform,
    }));
    expect(style.left).not.toBe("0px");
    expect(style.top).not.toBe("0px");
    expect(style.transform).toContain("1.5");
  });

  test("adds an image overlay and changes position, scale and opacity", async ({ page }) => {
    await register(page);
    await uploadFile(page, fixture("clip.mp4"));
    await uploadFile(page, fixture("still.png"));
    await selectVideo(page, "clip.mp4");
    await openEditorWithSelectedVideo(page);
    await expect(clips(page)).toHaveCount(1);

    const imageValue = await page
      .locator("#assetSelect option", { hasText: "still.png" })
      .getAttribute("value");
    expect(imageValue).toBeTruthy();
    await page.selectOption("#assetSelect", imageValue);
    await page.click("#addImageClipBtn");

    await expect(page.locator(".tl-clip.image")).toHaveCount(1);
    await expect(trackRows(page)).toHaveCount(3);
    const overlay = page.locator(".preview-overlay.image");
    await expect(overlay).toBeVisible();

    await page.fill("#clipX", "120");
    await page.fill("#clipY", "60");
    await page.fill("#clipScale", "0.5");
    await setRangeValue(page, "#clipOpacity", 0.6);

    const style = await overlay.evaluate((el) => ({
      left: el.style.left,
      top: el.style.top,
      width: el.style.width,
      opacity: el.style.opacity,
    }));
    expect(style.left).not.toBe("0px");
    expect(style.top).not.toBe("0px");
    expect(parseFloat(style.width)).toBeGreaterThan(10);
    expect(parseFloat(style.width)).toBeLessThan(200);
    expect(parseFloat(style.opacity)).toBeCloseTo(0.6, 1);
    await expect(page.locator("#opacityValue")).toHaveText("60%");
  });

  test("adds a picture-in-picture video overlay on a second video track", async ({ page }) => {
    await register(page);
    await uploadFile(page, fixture("clip.mp4"));
    await uploadFile(page, fixture("overlay.mp4"));
    await selectVideo(page, "clip.mp4");
    await openEditorWithSelectedVideo(page);
    await expect(clips(page)).toHaveCount(1);

    const overlayValue = await page
      .locator("#assetSelect option", { hasText: "overlay.mp4" })
      .getAttribute("value");
    await page.selectOption("#assetSelect", overlayValue);
    await page.click("#addVideoTrackBtn");
    await expect(trackRows(page)).toHaveCount(3);
    await trackRows(page).last().locator(".tl-track-add").click();

    await expect(clips(page)).toHaveCount(2);
    const pip = page.locator(".preview-overlay.media").first();
    await expect(pip).toBeVisible();
    const before = await pip.evaluate((el) => el.style.width);
    await page.fill("#clipScale", "0.5");
    const after = await pip.evaluate((el) => el.style.width);
    expect(parseFloat(after)).toBeLessThan(parseFloat(before));
    expect(parseFloat(after)).toBeGreaterThan(0);
  });

  test("volume and opacity controls update the clip and preview", async ({ page }) => {
    await openEditorWithClip(page);
    await clips(page).first().click();
    await setRangeValue(page, "#clipVolume", 0.5);
    await expect(page.locator("#volumeValue")).toHaveText("50%");
    await setRangeValue(page, "#clipOpacity", 0.7);
    await expect(page.locator("#opacityValue")).toHaveText("70%");
    await expect(page.locator("#previewVideo")).toHaveCSS("opacity", "0.7");
  });

  test("saves a project, reloads and reopens it", async ({ page }) => {
    await openEditorWithClip(page);
    await page.fill("#projectNameInput", "E2E Project");
    page.once("dialog", (dialog) => dialog.accept("Saved text"));
    await page.click("#addTextClipBtn");
    await saveProject(page);
    await expect(page.locator(".project-item", { hasText: "E2E Project" })).toBeVisible();

    await page.reload();
    await expect(page.locator("#timelineRoot")).toBeVisible();
    await expect(page.locator(".project-item", { hasText: "E2E Project" })).toBeVisible();
    await page.locator(".project-item", { hasText: "E2E Project" }).click();
    await expect(page.locator("#projectNameInput")).toHaveValue("E2E Project");
    await expect(clips(page)).toHaveCount(2);
    await expect(page.locator(".tl-clip.text .tl-clip-label")).toHaveText("Saved text");
  });

  test("switches projects and saves pending changes before switching", async ({ page }) => {
    await openEditorWithClip(page);
    await page.fill("#projectNameInput", "Alpha");
    await saveProject(page);

    page.once("dialog", (dialog) => dialog.accept());
    await page.click("#newProjectBtn");
    await page.fill("#projectNameInput", "Beta");
    page.once("dialog", (dialog) => dialog.accept("Beta text"));
    await page.click("#addTextClipBtn");
    await saveProject(page);

    await page.locator(".project-item", { hasText: "Alpha" }).click();
    await expect(page.locator("#projectNameInput")).toHaveValue("Alpha");
    await expect(clips(page)).toHaveCount(1);

    await page.locator(".project-item", { hasText: "Beta" }).click();
    await expect(page.locator("#projectNameInput")).toHaveValue("Beta");
    await expect(page.locator(".tl-clip.text")).toHaveCount(1);

    // Rename Alpha and switch immediately: the editor must flush the pending
    // save before loading the other project.
    await page.locator(".project-item", { hasText: "Alpha" }).click();
    await expect(page.locator("#projectNameInput")).toHaveValue("Alpha");
    await page.fill("#projectNameInput", "Alpha updated");
    await page.locator(".project-item", { hasText: "Beta" }).click();
    await expect(page.locator("#projectNameInput")).toHaveValue("Beta");
    await page.locator(".project-item", { hasText: "Alpha updated" }).click();
    await expect(page.locator("#projectNameInput")).toHaveValue("Alpha updated");
  });

  test("deletes a saved project", async ({ page }) => {
    await openEditorWithClip(page);
    await page.fill("#projectNameInput", "Delete me");
    await saveProject(page);
    const row = page.locator(".project-row", { hasText: "Delete me" });
    await expect(row).toBeVisible();
    page.once("dialog", (dialog) => dialog.accept());
    await row.locator(".project-delete").click();
    await expect(page.locator("#toastContainer")).toContainText(/timeline deleted/i);
    await expect(page.locator(".project-item", { hasText: "Delete me" })).toHaveCount(0);
  });

  test("marks a range, adjusts it with the handles, and keeps only the range", async ({ page }) => {
    await openEditorWithClip(page);
    await shiftDragRuler(page, 1, 3);
    await expect(page.locator("#rangeReadout")).toContainText("0:01.0");
    await expect(page.locator("#rangeReadout")).toContainText("0:03.0");

    // Drag the end range handle one second to the right.
    const endHandle = page.locator(".tl-range-handle.end");
    const box = await boundingBoxStable(endHandle);
    await page.mouse.move(box.x + box.width / 2, box.y + box.height / 2);
    await page.mouse.down();
    await page.mouse.move(box.x + box.width / 2 + 60, box.y + box.height / 2, { steps: 10 });
    await page.mouse.up();
    await expect(page.locator("#rangeReadout")).toContainText("0:04.0");

    await page.click("#keepBtn");
    await expect(clips(page)).toHaveCount(1);
    await expect(page.locator("#timeReadout")).toContainText("0:03.0");
  });

  test("removing a marked range splits the clip and leaves a gap", async ({ page }) => {
    await openEditorWithClip(page);
    await shiftDragRuler(page, 1, 3);
    await page.click("#removeBtn");
    await expect(clips(page)).toHaveCount(2);
    await expect(page.locator("#timeReadout")).toContainText("0:06.0");
  });

  test("ripple remove closes the gap and shifts later clips", async ({ page }) => {
    await openEditorWithClip(page);
    await shiftDragRuler(page, 1, 3);
    await page.check("#rippleToggle");
    await page.click("#removeBtn");
    await expect(page.locator("#timeReadout")).toContainText("0:04.0");
    await expect(clips(page)).toHaveCount(2);
    await clips(page).nth(1).click();
    await expect(page.locator("#inspectorMeta")).toContainText("0:01");
  });

  test("keyboard shortcuts split, duplicate and delete", async ({ page }) => {
    await openEditorWithClip(page);
    const ruler = page.locator(".tl-ruler");
    const box = await boundingBoxStable(ruler);
    const pps = await timelinePps(page);
    await page.mouse.click(box.x + 3 * pps, box.y + box.height / 2);
    await page.keyboard.press("s");
    await expect(clips(page)).toHaveCount(2);
    await page.keyboard.press("d");
    await expect(clips(page)).toHaveCount(3);
    await page.keyboard.press("Delete");
    await expect(clips(page)).toHaveCount(2);
  });
});
