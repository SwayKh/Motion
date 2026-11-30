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
  dragLocator,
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


function expectedOverlayGeometry(frameW, frameH, renderW, renderH, x, y, scale, assetW, assetH) {
  const s = Math.min(frameW / renderW, frameH / renderH);
  return {
    left: (frameW - renderW * s) / 2 + x * s,
    top: (frameH - renderH * s) / 2 + y * s,
    width: assetW * scale * s,
    height: assetH * scale * s,
    scale: s,
  };
}

async function previewOverlayGeometry(page, selector) {
  return page.evaluate((sel) => {
    const frame = document.getElementById("previewFrame");
    const overlay = document.querySelector(sel);
    return {
      frameW: frame.clientWidth,
      frameH: frame.clientHeight,
      left: parseFloat(overlay.style.left),
      top: parseFloat(overlay.style.top),
      width: parseFloat(overlay.style.width),
      height: parseFloat(overlay.style.height),
    };
  }, selector);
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

    const beforeFont = await page.locator(".preview-overlay.text").evaluate(
      (el) => parseFloat(getComputedStyle(el).fontSize)
    );
    await page.fill("#clipX", "100");
    await page.fill("#clipY", "60");
    await page.fill("#clipScale", "1.5");
    const style = await page.locator(".preview-overlay.text").evaluate((el) => ({
      left: el.style.left,
      top: el.style.top,
      fontSize: parseFloat(getComputedStyle(el).fontSize),
    }));
    expect(style.left).not.toBe("0px");
    expect(style.top).not.toBe("0px");
    expect(style.fontSize).toBeGreaterThan(beforeFont);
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


  test("preview geometry follows the effective render canvas", async ({ page }) => {
    await register(page);
    await uploadFile(page, fixture("black.mp4"));
    await uploadFile(page, fixture("still.png"));
    await selectVideo(page, "black.mp4");
    await openEditorWithSelectedVideo(page);
    await expect(clips(page)).toHaveCount(1);

    const imageValue = await page
      .locator("#assetSelect option", { hasText: "still.png" })
      .getAttribute("value");
    await page.selectOption("#assetSelect", imageValue);
    await page.click("#addImageClipBtn");
    await expect(page.locator(".preview-overlay.image")).toBeVisible();
    await page.fill("#clipX", "120");
    await page.fill("#clipY", "60");
    await page.fill("#clipScale", "0.5");

    let geometry = await previewOverlayGeometry(page, ".preview-overlay.image");
    let expected = expectedOverlayGeometry(geometry.frameW, geometry.frameH, 640, 360, 120, 60, 0.5, 200, 200);
    expect(geometry.left).toBeCloseTo(expected.left, 1);
    expect(geometry.top).toBeCloseTo(expected.top, 1);
    expect(geometry.width).toBeCloseTo(expected.width, 1);
    expect(geometry.height).toBeCloseTo(expected.height, 1);

    await page.selectOption("#renderResolution", "1280x720");
    await page.waitForTimeout(150);
    geometry = await previewOverlayGeometry(page, ".preview-overlay.image");
    expected = expectedOverlayGeometry(geometry.frameW, geometry.frameH, 1280, 720, 120, 60, 0.5, 200, 200);
    expect(geometry.left).toBeCloseTo(expected.left, 1);
    expect(geometry.top).toBeCloseTo(expected.top, 1);
    expect(geometry.width).toBeCloseTo(expected.width, 1);
    expect(geometry.height).toBeCloseTo(expected.height, 1);
  });

  test("preview letterboxes a square render canvas", async ({ page }) => {
    await register(page);
    await uploadFile(page, fixture("overlay.mp4"));
    await uploadFile(page, fixture("still.png"));
    await selectVideo(page, "overlay.mp4");
    await openEditorWithSelectedVideo(page);
    await expect(clips(page)).toHaveCount(1);

    const imageValue = await page
      .locator("#assetSelect option", { hasText: "still.png" })
      .getAttribute("value");
    await page.selectOption("#assetSelect", imageValue);
    await page.click("#addImageClipBtn");
    await expect(page.locator(".preview-overlay.image")).toBeVisible();
    await page.fill("#clipX", "60");
    await page.fill("#clipY", "60");
    await page.fill("#clipScale", "0.5");

    const geometry = await previewOverlayGeometry(page, ".preview-overlay.image");
    const expected = expectedOverlayGeometry(geometry.frameW, geometry.frameH, 480, 480, 60, 60, 0.5, 200, 200);
    expect(geometry.left).toBeCloseTo(expected.left, 1);
    expect(geometry.top).toBeCloseTo(expected.top, 1);
    expect(geometry.width).toBeCloseTo(expected.width, 1);
    expect(geometry.height).toBeCloseTo(expected.height, 1);
    expect(expected.scale).toBeLessThan(geometry.frameW / 480);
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

    await setRangeValue(page, "#clipVolume", 0);
    await expect(pip).toHaveJSProperty("muted", true);
  });

  test("volume and opacity controls update the clip and preview", async ({ page }) => {
    const errors = trackErrors(page);
    await openEditorWithClip(page);
    await clips(page).first().click();
    await setRangeValue(page, "#clipVolume", 0.5);
    await expect(page.locator("#volumeValue")).toHaveText("50%");
    await setRangeValue(page, "#clipOpacity", 0.7);
    await expect(page.locator("#opacityValue")).toHaveText("70%");
    await expect(page.locator("#previewVideo")).toHaveCSS("opacity", "0.7");
    await setRangeValue(page, "#clipVolume", 1.5);
    await expect(page.locator("#volumeValue")).toHaveText("150%");
    await page.click("#playBtn");
    await page.waitForTimeout(300);
    await page.click("#playBtn");
    expect(errors).toEqual([]);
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



  test("opening another project waits for an in-flight save", async ({ page }) => {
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

    await page.route("**/api/timeline-projects/*", async (route) => {
      if (route.request().method() === "PUT") {
        await new Promise((resolve) => setTimeout(resolve, 600));
      }
      await route.continue();
    });
    await page.fill("#projectNameInput", "Alpha delayed");
    await page.locator(".project-item", { hasText: "Beta" }).click();
    await expect(page.locator("#projectNameInput")).toHaveValue("Beta");
    await page.unroute("**/api/timeline-projects/*");
    await page.locator(".project-item", { hasText: "Alpha delayed" }).click();
    await expect(page.locator("#projectNameInput")).toHaveValue("Alpha delayed");
  });


  test("edits made during a save are persisted before switching", async ({ page }) => {
    await openEditorWithClip(page);
    await page.fill("#projectNameInput", "Alpha");
    await saveProject(page);
    page.once("dialog", (dialog) => dialog.accept());
    await page.click("#newProjectBtn");
    await page.fill("#projectNameInput", "Beta");
    await saveProject(page);
    await page.locator(".project-item", { hasText: "Alpha" }).click();
    await expect(page.locator("#projectNameInput")).toHaveValue("Alpha");

    await page.route("**/api/timeline-projects/*", async (route) => {
      if (route.request().method() === "PUT") {
        await new Promise((resolve) => setTimeout(resolve, 600));
      }
      await route.continue();
    });
    await page.fill("#projectNameInput", "Alpha during save");
    await page.click("#saveBtn");
    await expect(page.locator("#saveStatus")).toContainText(/Saving/i);
    await page.fill("#projectNameInput", "Alpha after edit");
    await page.locator(".project-item", { hasText: "Beta" }).click();
    await expect(page.locator("#projectNameInput")).toHaveValue("Beta");
    await page.unroute("**/api/timeline-projects/*");
    await page.locator(".project-item", { hasText: "Alpha after edit" }).click();
    await expect(page.locator("#projectNameInput")).toHaveValue("Alpha after edit");
  });


  test("a failed save blocks switching to another project", async ({ page }) => {
    await openEditorWithClip(page);
    await page.fill("#projectNameInput", "Alpha");
    await saveProject(page);
    page.once("dialog", (dialog) => dialog.accept());
    await page.click("#newProjectBtn");
    await page.fill("#projectNameInput", "Beta");
    await saveProject(page);
    await page.locator(".project-item", { hasText: "Alpha" }).click();
    await expect(page.locator("#projectNameInput")).toHaveValue("Alpha");

    await page.route("**/api/timeline-projects/*", (route) => route.abort("failed"));
    await page.fill("#projectNameInput", "Unsaved Alpha");
    await page.locator(".project-item", { hasText: "Beta" }).click();
    await expect(page.locator("#toastContainer")).toContainText(/save failed; staying/i);
    await expect(page.locator("#projectNameInput")).toHaveValue("Unsaved Alpha");
    await page.unroute("**/api/timeline-projects/*");
  });

  test("a failed save can be retried without losing the name", async ({ page }) => {
    await openEditorWithClip(page);
    await page.fill("#projectNameInput", "Retry project");
    await page.route("**/api/timeline-projects", (route) => route.abort("failed"));
    await page.click("#saveBtn");
    await expect(page.locator("#saveStatus")).toHaveText(/Save failed/i);
    await page.unroute("**/api/timeline-projects");
    await page.click("#saveBtn");
    await expect(page.locator("#saveStatus")).toContainText(/Saved/, { timeout: 20_000 });
    await page.reload();
    await expect(page.locator(".project-item", { hasText: "Retry project" })).toBeVisible();
  });

  test("track visibility and mute state survives save and reopen", async ({ page }) => {
    await openEditorWithClip(page);
    const videoRow = trackRows(page).filter({ hasText: "Video 1" });
    const audioRow = trackRows(page).filter({ hasText: "Audio 1" });
    await videoRow.locator(".tl-track-toggle").click();
    await audioRow.locator(".tl-track-toggle").click();
    await expect(videoRow.locator(".tl-track-toggle")).toHaveText("Hidden");
    await expect(audioRow.locator(".tl-track-toggle")).toHaveText("Muted");

    await page.fill("#projectNameInput", "Track state");
    await saveProject(page);
    await page.reload();
    await page.locator(".project-item", { hasText: "Track state" }).click();
    const reopenedVideo = trackRows(page).filter({ hasText: "Video 1" });
    const reopenedAudio = trackRows(page).filter({ hasText: "Audio 1" });
    await expect(reopenedVideo.locator(".tl-track-toggle")).toHaveText("Hidden");
    await expect(reopenedAudio.locator(".tl-track-toggle")).toHaveText("Muted");
  });


  test("clip position and overlay properties survive save and reopen", async ({ page }) => {
    await openEditorWithClip(page);
    await dragLocator(page, clips(page).first(), 60, 0);
    page.once("dialog", (dialog) => dialog.accept("Persisted title"));
    await page.click("#addTextClipBtn");
    await expect(page.locator(".tl-clip.text")).toHaveCount(1);
    await page.fill("#clipX", "100");
    await page.fill("#clipY", "50");
    await page.fill("#clipScale", "1.4");
    await page.fill("#projectNameInput", "Property state");
    await saveProject(page);

    await page.reload();
    await page.locator(".project-item", { hasText: "Property state" }).click();
    await expect(page.locator("#projectNameInput")).toHaveValue("Property state");
    await expect(clips(page)).toHaveCount(2);
    const movedLeft = await clips(page).first().evaluate((el) => parseFloat(el.style.left));
    expect(movedLeft).toBeGreaterThan(50);
    await page.locator(".tl-clip.text").click();
    await expect(page.locator("#clipText")).toHaveValue("Persisted title");
    await expect(page.locator("#clipX")).toHaveValue("100");
    await expect(page.locator("#clipY")).toHaveValue("50");
    await expect(page.locator("#clipScale")).toHaveValue("1.4");
    await expect(page.locator(".preview-overlay.text")).toHaveText("Persisted title");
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
