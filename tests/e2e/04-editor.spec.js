const { test, expect } = require("@playwright/test");
const {
  fixture,
  register,
  uploadFile,
  selectVideo,
  openEditorWithSelectedVideo,
  trackRows,
  clips,
  seekOnRuler,
  dragLocator,
  boundingBoxStable,
  trimClip,
  setRangeValue,
  trackErrors,
} = require("./helpers");

async function openEditorWithClip(page) {
  await register(page);
  await uploadFile(page, fixture("clip.mp4"));
  await openEditorWithSelectedVideo(page);
  await expect(clips(page)).toHaveCount(1);
  await expect(trackRows(page)).toHaveCount(2);
  // Wait for the filmstrip redraw so the DOM is stable before pointer tests.
  await expect(page.locator(".tl-clip.has-media")).toHaveCount(1, { timeout: 20_000 });
}

test.describe("timeline editor basics", () => {
  test("adds a video clip and selects/deselects it", async ({ page }) => {
    const errors = trackErrors(page);
    await openEditorWithClip(page);

    await expect(page.locator(".tl-clip.video")).toBeVisible();
    await expect(page.locator("#inspectorEmpty")).toBeHidden();
    await expect(page.locator("#fieldVolume")).toBeVisible();

    // Clicking an empty part of the lane clears the selection.
    const lane = page.locator('.tl-lane[data-track-id]').first();
    const box = await lane.boundingBox();
    await page.mouse.click(box.x + box.width - 30, box.y + box.height / 2);
    await expect(page.locator("#inspectorEmpty")).toBeVisible();
    await expect(page.locator(".tl-clip.selected")).toHaveCount(0);

    await clips(page).first().click();
    await expect(page.locator("#inspectorEmpty")).toBeHidden();
    await expect(page.locator(".tl-clip.selected")).toHaveCount(1);
    expect(errors).toEqual([]);
  });

  test("drags a clip along the timeline", async ({ page }) => {
    await openEditorWithClip(page);
    const clip = clips(page).first();
    const before = await clip.boundingBox();
    await dragLocator(page, clip, 120, 0);
    const after = await clip.boundingBox();
    expect(after.x - before.x).toBeGreaterThan(100);
    await expect(page.locator("#inspectorMeta")).toContainText("0:02");
  });

  test("trims the start and end with the range handles", async ({ page }) => {
    await openEditorWithClip(page);
    const clip = clips(page).first();

    // Trim two seconds off the right edge.
    await trimClip(page, clip, "right", -120);
    await expect(page.locator("#inspectorMeta")).toContainText("0:04");
    const trimmed = await clip.boundingBox();
    expect(trimmed.width).toBeLessThan(300);

    // Trim one second off the left edge.
    await trimClip(page, clip, "left", 60);
    await expect(page.locator("#inspectorMeta")).toContainText("0:01");
    await expect(page.locator("#inspectorMeta")).toContainText("0:04");
  });

  test("splits a clip at the playhead", async ({ page }) => {
    await openEditorWithClip(page);
    await seekOnRuler(page, 3);
    await expect(page.locator("#timeReadout")).toContainText("0:03");
    await page.click("#splitBtn");
    await expect(clips(page)).toHaveCount(2);
    await expect(page.locator("#inspectorMeta")).toContainText("0:03");
  });

  test("joins two split halves back into one clip", async ({ page }) => {
    await openEditorWithClip(page);
    await seekOnRuler(page, 3);
    await page.click("#splitBtn");
    await expect(clips(page)).toHaveCount(2);
    await clips(page).first().click();
    await page.click("#joinBtn");
    await expect(clips(page)).toHaveCount(1);
    await expect(page.locator("#toastContainer")).toContainText(/joined/i);
  });

  test("drags and trims an audio clip on the audio track", async ({ page }) => {
    await openEditorWithClip(page);
    await page.click("#addAudioClipBtn");
    const audio = page.locator(".tl-clip.audio");
    await expect(audio).toHaveCount(1);

    await audio.click();
    const before = await boundingBoxStable(audio);
    await dragLocator(page, audio, 60, 0);
    const after = await boundingBoxStable(audio);
    expect(after.x - before.x).toBeGreaterThan(45);
    await expect(page.locator("#inspectorMeta")).toContainText("0:01");

    const widthBefore = (await boundingBoxStable(audio)).width;
    await trimClip(page, audio, "right", -60);
    expect((await boundingBoxStable(audio)).width).toBeLessThan(widthBefore);

    const mute = page.locator('.tl-track-toggle[aria-pressed]').last();
    await mute.click();
    await expect(audio).toHaveClass(/muted/);
  });

  test("duplicates and deletes clips", async ({ page }) => {
    await openEditorWithClip(page);
    await page.click("#duplicateBtn");
    await expect(clips(page)).toHaveCount(2);
    await page.click("#deleteClipBtn");
    await expect(clips(page)).toHaveCount(1);
  });

  test("adds and removes a video track", async ({ page }) => {
    await openEditorWithClip(page);
    await page.click("#addVideoTrackBtn");
    await expect(trackRows(page)).toHaveCount(3);

    // Add a clip to the new track through its per-track + button.
    const newRow = trackRows(page).last();
    await newRow.locator(".tl-track-add").click();
    await expect(clips(page)).toHaveCount(2);

    page.once("dialog", (dialog) => dialog.accept());
    await newRow.locator(".tl-track-remove").click();
    await expect(trackRows(page)).toHaveCount(2);
    await expect(clips(page)).toHaveCount(1);
  });

  test("changes zoom and fits the timeline", async ({ page }) => {
    await openEditorWithClip(page);
    await expect(page.locator("#zoomLabel")).toHaveText("60 px/s");
    await page.click("#zoomInBtn");
    await expect(page.locator("#zoomLabel")).toHaveText("75 px/s");
    await page.click("#zoomOutBtn");
    await expect(page.locator("#zoomLabel")).toHaveText("60 px/s");
    await page.click("#zoomFitBtn");
    await expect(page.locator("#zoomLabel")).not.toHaveText("60 px/s");
  });

  test("playhead, seek bar, playback and frame stepping stay in sync", async ({ page }) => {
    await openEditorWithClip(page);

    await seekOnRuler(page, 2);
    await expect(page.locator("#timeReadout")).toContainText("0:02");
    await expect(page.locator("#seekBar")).toHaveValue(/^2(\.0+)?$/);

    await setRangeValue(page, "#seekBar", 4);
    await expect(page.locator("#timeReadout")).toContainText("0:04");

    await page.click("#playBtn");
    await expect(page.locator("#playBtn")).toHaveText("Pause");
    await page.waitForTimeout(600);
    const playingTime = parseFloat(await page.locator("#seekBar").inputValue());
    expect(playingTime).toBeGreaterThan(4);
    await page.click("#playBtn");
    await expect(page.locator("#playBtn")).toHaveText("Play");
    const paused = await page.locator("#seekBar").inputValue();
    await page.waitForTimeout(300);
    expect(await page.locator("#seekBar").inputValue()).toBe(paused);

    await setRangeValue(page, "#seekBar", 1);
    const before = parseFloat(await page.locator("#seekBar").inputValue());
    await page.click("#stepFwdBtn");
    const after = parseFloat(await page.locator("#seekBar").inputValue());
    expect(after - before).toBeGreaterThan(0.02);
    expect(after - before).toBeLessThan(0.08);
    await page.click("#stepBackBtn");
    expect(parseFloat(await page.locator("#seekBar").inputValue())).toBeCloseTo(before, 1);
  });
});
