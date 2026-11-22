function getCsrfToken() {
  const match = document.cookie.match(/(?:^|; )motion_csrf=([^;]+)/);
  return match ? decodeURIComponent(match[1]) : "";
}

function apiFetch(url, options = {}) {
  options.credentials = options.credentials || "include";
  options.headers = options.headers || {};
  const method = (options.method || "GET").toUpperCase();
  if (method !== "GET" && method !== "HEAD" && method !== "OPTIONS") {
    const csrf = getCsrfToken();
    if (csrf) {
      options.headers["X-CSRF-Token"] = csrf;
    }
  }
  if (options.body && typeof options.body === "object" && !(options.body instanceof FormData)) {
    options.headers["Content-Type"] = options.headers["Content-Type"] || "application/json";
    options.body = JSON.stringify(options.body);
  }
  return fetch(url, options);
}

(() => {
  "use strict";

  const MAX_OPERATIONS = 20;
  const ALLOWED_EXTENSIONS = [".mp4", ".m4v", ".mov", ".mkv", ".webm", ".avi", ".mpeg", ".mpg", ".3gp", ".png", ".jpg", ".jpeg", ".webp"];
  const ACTIVE_STATUSES = ["queued", "processing", "cancel_requested"];
  const POLL_INTERVAL_MS = 1500;
  const OPERATION_DEFS = [
    { type: "trim", name: "Trim", desc: "Cut start and end times", icon: "trim" },
    { type: "speed", name: "Speed", desc: "Change playback speed", icon: "speed" },
    { type: "volume", name: "Volume", desc: "Adjust audio level", icon: "volume" },
    { type: "flip", name: "Flip", desc: "Mirror horizontally or vertically", icon: "flip" },
    { type: "to_audio", name: "Extract audio", desc: "Save as MP3", icon: "audio" },
  ];

  const els = {
    themeToggle: document.getElementById("themeToggle"),
    userInfo: document.getElementById("userInfo"),
    logoutBtnTop: document.getElementById("logoutBtnTop"),
    backendStatus: document.getElementById("backendStatus"),
    verifyBanner: document.getElementById("verifyBanner"),
    verifyResendBtn: document.getElementById("verifyResendBtn"),
    videoSelectBtn: document.getElementById("videoSelectBtn"),
    videoSelectLabel: document.getElementById("videoSelectLabel"),
    videoSelectMenu: document.getElementById("videoSelectMenu"),
    videoSelectList: document.getElementById("videoSelectList"),
    videoSelectEmpty: document.getElementById("videoSelectEmpty"),
    refreshLibraryBtn: document.getElementById("refreshLibraryBtn"),
    openUploadFromMenu: document.getElementById("openUploadFromMenu"),
    uploadQuickBtn: document.getElementById("uploadQuickBtn"),
    toolsGrid: document.getElementById("toolsGrid"),
    toolConfig: document.getElementById("toolConfig"),
    toolConfigTitle: document.getElementById("toolConfigTitle"),
    toolConfigDesc: document.getElementById("toolConfigDesc"),
    toolConfigBody: document.getElementById("toolConfigBody"),
    addToolBtn: document.getElementById("addToolBtn"),
    closeToolConfig: document.getElementById("closeToolConfig"),
    editsSection: document.getElementById("editsSection"),
    editsList: document.getElementById("editsList"),
    editsCount: document.getElementById("editsCount"),
    editsEmpty: document.getElementById("editsEmpty"),
    processBtn: document.getElementById("processBtn"),
    processHint: document.getElementById("processHint"),
    previewBody: document.getElementById("previewBody"),
    previewModal: document.getElementById("previewModal"),
    previewModalBody: document.getElementById("previewModalBody"),
    previewModalBackdrop: document.getElementById("previewModalBackdrop"),
    closePreviewModal: document.getElementById("closePreviewModal"),
    expandPreviewBtn: document.getElementById("expandPreviewBtn"),
    toggleBtns: Array.from(document.querySelectorAll("[data-preview-mode]")),
    jobBody: document.getElementById("jobBody"),
    historyBody: document.getElementById("historyBody"),
    uploadModal: document.getElementById("uploadModal"),
    uploadModalBackdrop: document.getElementById("uploadModalBackdrop"),
    closeUploadModal: document.getElementById("closeUploadModal"),
    dropzone: document.getElementById("dropzone"),
    fileInput: document.getElementById("fileInput"),
    browseBtn: document.getElementById("browseBtn"),
    uploadProgress: document.getElementById("uploadProgress"),
    uploadProgressFill: document.getElementById("uploadProgressFill"),
    uploadStatusText: document.getElementById("uploadStatusText"),
    uploadPercent: document.getElementById("uploadPercent"),
    deleteVideoBtn: document.getElementById("deleteVideoBtn"),
    openEditorWithVideoBtn: document.getElementById("openEditorWithVideoBtn"),
    dropzoneLimits: document.getElementById("dropzoneLimits"),
    toastContainer: document.getElementById("toastContainer"),
  };

  const state = {
    videos: new Map(),
    selectedId: null,
    edits: [],
    activeTool: null,
    toolConfig: {},
    latestJob: null,
    selectedJobId: null,
    history: [],
    previewMode: "original",
    pollTimer: null,
    verifying: false,
    currentUser: null,
    requireEmailVerification: false,
    maxUploadBytes: 0,
    maxDurationSeconds: 0,
    libraryErrorShown: false,
  };

  function iconSvg(name) {
    if (name === "trim") return '<svg viewBox="0 0 20 20" fill="none" stroke="currentColor" stroke-width="1.6"><path d="M6 6v8M14 6v8M3 10h14" stroke-linecap="round"/></svg>';
    if (name === "speed") return '<svg viewBox="0 0 20 20" fill="none" stroke="currentColor" stroke-width="1.6"><path d="M4 10a6 6 0 1 1 12 0 6 6 0 0 1-12 0Zm6-3v3l2 2" stroke-linecap="round" stroke-linejoin="round"/></svg>';
    if (name === "volume") return '<svg viewBox="0 0 20 20" fill="none" stroke="currentColor" stroke-width="1.6"><path d="M4 8v4h3l4 4V4L7 8H4Zm11 1a3 3 0 0 1 0 2" stroke-linecap="round"/></svg>';
    if (name === "flip") return '<svg viewBox="0 0 20 20" fill="none" stroke="currentColor" stroke-width="1.6"><path d="M7 5 4 8h2v7h2V8h2L7 5Zm6 10 3-3h-2V5h-2v7h-2l3 3Z" stroke-linecap="round" stroke-linejoin="round"/></svg>';
    if (name === "audio") return '<svg viewBox="0 0 20 20" fill="none" stroke="currentColor" stroke-width="1.6"><path d="M9 6v8a2 2 0 1 1-2-2V7l8-2v7a2 2 0 1 1-2-2V3L9 6Z"/></svg>';
    return "";
  }

  function setTheme(mode) {
    const root = document.documentElement;
    if (mode === "system") {
      const prefersDark = window.matchMedia && window.matchMedia("(prefers-color-scheme: dark)").matches;
      root.dataset.theme = prefersDark ? "dark" : "light";
      try { localStorage.setItem("motion:theme", "system"); } catch (e) {}
      return;
    }
    root.dataset.theme = mode;
    try { localStorage.setItem("motion:theme", mode); } catch (e) {}
  }

  function initTheme() {
    if (!els.themeToggle) return;
    els.themeToggle.addEventListener("click", () => {
      const current = document.documentElement.dataset.theme || "dark";
      setTheme(current === "dark" ? "light" : "dark");
    });
    if (window.matchMedia) {
      window.matchMedia("(prefers-color-scheme: dark)").addEventListener("change", (e) => {
        try {
          if (localStorage.getItem("motion:theme") === "system") {
            document.documentElement.dataset.theme = e.matches ? "dark" : "light";
          }
        } catch (err) {}
      });
    }
  }

  function toast(msg, type = "info") {
    if (!els.toastContainer) return;
    const el = document.createElement("div");
    el.className = `toast ${type}`;
    el.textContent = msg;
    els.toastContainer.appendChild(el);
    setTimeout(() => el.remove(), 2500);
  }

  function escapeHtml(s) {
    return String(s || "").replace(/[&<>"']/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" }[c]));
  }

  async function loadUser() {
    try {
      const res = await apiFetch("/api/auth/me");
      if (!res.ok) return;
      const data = await res.json();
      if (els.userInfo && data.user?.email) els.userInfo.textContent = data.user.email;
      state.currentUser = data.user || null;
      renderVerifyBanner(state.currentUser);
    } catch (e) {}
  }

  async function loadConfig() {
    try {
      const res = await apiFetch("/api/config", { cache: "no-store" });
      if (!res.ok) return;
      const data = await res.json();
      state.requireEmailVerification = !!data.requireEmailVerification;
      if (data.maxUploadBytes) state.maxUploadBytes = data.maxUploadBytes;
      if (data.maxDurationSeconds) state.maxDurationSeconds = data.maxDurationSeconds;
      renderVerifyBanner(state.currentUser);
      renderUploadLimits();
    } catch (e) {}
  }

  function renderUploadLimits() {
    if (!els.dropzoneLimits) return;
    const mb = state.maxUploadBytes ? Math.round(state.maxUploadBytes / (1024 * 1024)) : 150;
    const minutes = state.maxDurationSeconds ? Math.round(state.maxDurationSeconds / 60) : 5;
    els.dropzoneLimits.textContent =
      "Video: MP4, MOV, MKV, WebM, AVI, M4V, MPEG, 3GP · Image: PNG, JPEG, WebP · " +
      mb + " MB · video up to " + minutes + " min";
  }

  function renderVerifyBanner(user) {
    if (!els.verifyBanner) return;
    const required = state.requireEmailVerification && user && user.emailVerified === false;
    els.verifyBanner.classList.toggle("hidden", !required);
  }

  function setBackendState(value) {
    if (!els.backendStatus) return;
    els.backendStatus.dataset.state = value;
    els.backendStatus.setAttribute(
      "aria-label",
      value === "online" ? "Backend online" : value === "offline" ? "Backend offline" : "Checking backend status"
    );
  }

  async function checkBackend() {
    try {
      const res = await apiFetch("/health", { cache: "no-store" });
      setBackendState(res.ok ? "online" : "offline");
    } catch (e) {
      setBackendState("offline");
    }
  }

  function renderTools() {
    if (!els.toolsGrid) return;
    els.toolsGrid.innerHTML = "";
    for (const def of OPERATION_DEFS) {
      const btn = document.createElement("button");
      btn.className = "tool-card" + (state.activeTool === def.type ? " is-selected" : "");
      btn.type = "button";
      btn.setAttribute("role", "radio");
      btn.setAttribute("aria-checked", state.activeTool === def.type ? "true" : "false");
      btn.innerHTML = `<div class="tool-icon">${iconSvg(def.icon)}</div><div class="tool-name">${escapeHtml(def.name)}</div><div class="tool-desc">${escapeHtml(def.desc)}</div>`;
      btn.addEventListener("click", () => selectTool(def));
      els.toolsGrid.appendChild(btn);
    }
  }

  function selectTool(def) {
    const selected = state.videos.get(state.selectedId);
    if (selected && selected.kind === "image") {
      toast("Images can only be edited in the multitrack editor.", "warn");
      return;
    }
    state.activeTool = def.type;
    state.toolConfig = {};
    renderTools();
    showToolConfig(def);
  }

  function showToolConfig(def) {
    if (!els.toolConfig) return;
    els.toolConfig.classList.remove("hidden");
    if (els.toolConfigTitle) els.toolConfigTitle.textContent = def.name;
    if (els.toolConfigDesc) els.toolConfigDesc.textContent = def.desc;
    if (els.toolConfigBody) {
      els.toolConfigBody.innerHTML = renderConfigFields(def);
    }
  }

  function renderConfigFields(def) {
    if (def.type === "trim") {
      return `<div class="field"><label class="field-label" for="trimStart">Start time</label><input class="input" id="trimStart" placeholder="00:00:00" /><div class="field-hint">Seconds or HH:MM:SS</div></div><div class="field"><label class="field-label" for="trimEnd">End time</label><input class="input" id="trimEnd" placeholder="00:00:10" /></div>`;
    }
    if (def.type === "speed") {
      return `<div class="field"><label class="field-label" for="speedFactor">Speed</label><select class="select" id="speedFactor"><option value="0.5">0.5× (slower)</option><option value="0.75">0.75×</option><option value="1">1.0×</option><option value="1.25">1.25×</option><option value="1.5">1.5×</option><option value="2">2.0× (faster)</option></select></div>`;
    }
    if (def.type === "volume") {
      return `<div class="field"><label class="field-label" for="volFactor">Volume</label><select class="select" id="volFactor"><option value="0.5">50%</option><option value="1">100%</option><option value="1.5">150%</option><option value="2">200%</option></select></div>`;
    }
    if (def.type === "flip") {
      return `<div class="field"><label class="field-label" for="flipDir">Direction</label><select class="select" id="flipDir"><option value="1">Horizontal (mirror)</option><option value="0">Vertical (upside down)</option></select></div>`;
    }
    if (def.type === "to_audio") {
      return `<div class="field"><span class="field-label">Result</span><div class="field-note">Extracts audio as MP3. This should be the last edit.</div></div>`;
    }
    return "";
  }

  if (els.addToolBtn) {
    els.addToolBtn.addEventListener("click", () => {
      const def = OPERATION_DEFS.find((d) => d.type === state.activeTool);
      if (!def) return;
      if (state.edits.length >= MAX_OPERATIONS) {
        toast("Maximum " + MAX_OPERATIONS + " edits", "warn");
        return;
      }
      const selected = state.videos.get(state.selectedId);
      if (selected && selected.kind === "image") {
        toast("Images can only be edited in the multitrack editor.", "warn");
        return;
      }
      if (def.type !== "to_audio" && state.edits.some((e) => e.type === "to_audio")) {
        toast("Extract audio must be the last edit; remove it before adding more.", "warn");
        return;
      }
      const edit = { id: Date.now().toString(), type: def.type, name: def.name };
      if (def.type === "trim") {
        edit.start = document.getElementById("trimStart")?.value || "";
        edit.end = document.getElementById("trimEnd")?.value || "";
        if (!edit.start || !edit.end) {
          toast("Add start and end times", "warn");
          return;
        }
      } else if (def.type === "speed") {
        edit.factor = parseFloat(document.getElementById("speedFactor")?.value || "1");
      } else if (def.type === "volume") {
        edit.factor = parseFloat(document.getElementById("volFactor")?.value || "1");
      } else if (def.type === "flip") {
        edit.orientation = parseInt(document.getElementById("flipDir")?.value || "1", 10);
      }
      state.edits.push(edit);
      if (els.toolConfig) els.toolConfig.classList.add("hidden");
      state.activeTool = null;
      renderTools();
      renderEdits();
      updateProcessState();
    });
  }

  if (els.closeToolConfig) {
    els.closeToolConfig.addEventListener("click", () => {
      if (els.toolConfig) els.toolConfig.classList.add("hidden");
      state.activeTool = null;
      renderTools();
    });
  }

  function renderEdits() {
    if (!els.editsList) return;
    els.editsList.innerHTML = "";
    if (els.editsCount) els.editsCount.textContent = `${state.edits.length} / ${MAX_OPERATIONS}`;
    if (els.editsEmpty) els.editsEmpty.classList.toggle("hidden", state.edits.length > 0);
    state.edits.forEach((edit, idx) => {
      const item = document.createElement("div");
      item.className = "edit-item";
      let sub = "";
      if (edit.type === "trim") sub = `${edit.start} → ${edit.end}`;
      else if (edit.type === "speed") sub = `${edit.factor}×`;
      else if (edit.type === "volume") sub = `${Math.round(edit.factor * 100)}%`;
      else if (edit.type === "flip") sub = edit.orientation === 1 ? "Horizontal" : "Vertical";
      else if (edit.type === "to_audio") sub = "MP3";
      item.innerHTML = `<div class="edit-info"><div class="edit-title">${idx + 1}. ${escapeHtml(edit.name)}</div><div class="edit-sub">${escapeHtml(sub)}</div></div><div class="edit-actions"><button class="edit-action" data-act="up">Up</button><button class="edit-action" data-act="down">Down</button><button class="edit-action" data-act="remove">Remove</button></div>`;
      item.querySelector('[data-act="remove"]').addEventListener("click", () => {
        state.edits.splice(idx, 1);
        renderEdits();
        updateProcessState();
      });
      item.querySelector('[data-act="up"]').addEventListener("click", () => {
        if (idx === 0) return;
        if (state.edits[idx].type === "to_audio") {
          toast("Extract audio must stay last.", "warn");
          return;
        }
        const tmp = state.edits[idx - 1];
        state.edits[idx - 1] = state.edits[idx];
        state.edits[idx] = tmp;
        renderEdits();
        updateProcessState();
      });
      item.querySelector('[data-act="down"]').addEventListener("click", () => {
        if (idx === state.edits.length - 1) return;
        if (state.edits[idx + 1].type === "to_audio") {
          toast("Extract audio must stay last.", "warn");
          return;
        }
        const tmp = state.edits[idx + 1];
        state.edits[idx + 1] = state.edits[idx];
        state.edits[idx] = tmp;
        renderEdits();
        updateProcessState();
      });
      els.editsList.appendChild(item);
    });
  }

  function updateProcessState() {
    if (!els.processBtn) return;
    const video = state.videos.get(state.selectedId);
    if (video && video.kind === "image") {
      els.processBtn.disabled = true;
      if (els.processHint) els.processHint.textContent = "Images can be placed and animated in the multitrack editor.";
      return;
    }
    if (video && hasActiveJobs()) {
      els.processBtn.disabled = true;
      if (els.processHint) els.processHint.textContent = "A job is already running for this video.";
      return;
    }
    if (!video || state.edits.length === 0) {
      els.processBtn.disabled = true;
      if (els.processHint) els.processHint.textContent = "Add at least one edit to process.";
      return;
    }
    els.processBtn.disabled = false;
    if (els.processHint) els.processHint.textContent = "Ready to export.";
  }

  async function loadVideos() {
    try {
      const res = await apiFetch("/videos", { cache: "no-store" });
      if (!res.ok) {
        if (!state.libraryErrorShown) {
          state.libraryErrorShown = true;
          toast("Could not load the video library", "error");
        }
        return false;
      }
      state.libraryErrorShown = false;
      const data = await res.json();
      state.videos.clear();
      for (const v of data) {
        state.videos.set(v.id, v);
      }
      if (state.selectedId && !state.videos.has(state.selectedId)) {
        state.selectedId = null;
        state.edits = [];
        state.history = [];
        state.latestJob = null;
        state.selectedJobId = null;
        stopPolling();
        if (els.videoSelectLabel) els.videoSelectLabel.textContent = "Choose or upload a video";
        renderEdits();
        updateProcessState();
        renderPreview();
        renderJob();
        renderHistory();
        updateVideoActions();
      }
      renderVideoSelector();
      return true;
    } catch (e) {
      if (!state.libraryErrorShown) {
        state.libraryErrorShown = true;
        toast("Could not load the video library", "error");
      }
      return false;
    }
  }

  function renderVideoSelector() {
    if (!els.videoSelectList) return;
    els.videoSelectList.innerHTML = "";
    const items = Array.from(state.videos.values()).sort((a, b) => (b.createdAt || "").localeCompare(a.createdAt || ""));
    if (items.length === 0 && els.videoSelectEmpty) {
      els.videoSelectEmpty.classList.remove("hidden");
    } else if (els.videoSelectEmpty) {
      els.videoSelectEmpty.classList.add("hidden");
    }
    for (const v of items) {
      const btn = document.createElement("button");
      btn.className = "video-select-item" + (v.id === state.selectedId ? " is-active" : "");
      btn.type = "button";
      const kind = v.kind === "image" ? "image · " : "";
      btn.innerHTML = `<div class="video-select-name">${escapeHtml(v.name || v.id)}</div><div class="video-select-meta">${escapeHtml(kind + (v.status || ""))}</div>`;
      btn.addEventListener("click", () => {
        selectVideo(v.id);
        if (els.videoSelectMenu) els.videoSelectMenu.classList.add("hidden");
        if (els.videoSelectBtn) els.videoSelectBtn.setAttribute("aria-expanded", "false");
      });
      els.videoSelectList.appendChild(btn);
    }
  }

  function selectVideo(id) {
    if (state.selectedId === id && state.videos.has(id)) {
      updateVideoActions();
      return;
    }
    state.selectedId = id;
    const v = state.videos.get(id);
    if (els.videoSelectLabel) els.videoSelectLabel.textContent = v?.name || id;
    state.edits = [];
    state.latestJob = null;
    state.selectedJobId = null;
    state.history = [];
    stopPolling();
    renderEdits();
    updateProcessState();
    renderPreview();
    renderJob();
    renderHistory();
    loadHistory(id);
    renderVideoSelector();
    updateVideoActions();
  }

  function updateVideoActions() {
    if (els.deleteVideoBtn) els.deleteVideoBtn.disabled = !state.selectedId;
    if (els.openEditorWithVideoBtn) els.openEditorWithVideoBtn.disabled = !state.selectedId;
  }

  async function deleteSelectedVideo() {
    if (!state.selectedId) return;
    const v = state.videos.get(state.selectedId);
    if (!confirm("Delete " + ((v && v.name) || "this video") + "? This cannot be undone.")) return;
    const id = state.selectedId;
    try {
      const res = await apiFetch("/videos/" + encodeURIComponent(id), { method: "DELETE" });
      const data = await res.json().catch(() => ({}));
      if (!res.ok) {
        toast(data.error || "Could not delete video", "error");
        return;
      }
      toast("Video deleted", "success");
      state.selectedId = null;
      state.edits = [];
      state.history = [];
      state.latestJob = null;
      state.selectedJobId = null;
      stopPolling();
      if (els.videoSelectLabel) els.videoSelectLabel.textContent = "Choose or upload a video";
      renderEdits();
      updateProcessState();
      renderPreview();
      renderJob();
      renderHistory();
      updateVideoActions();
      await loadVideos();
    } catch (e) {
      toast("Could not delete video", "error");
    }
  }

  if (els.videoSelectBtn) {
    els.videoSelectBtn.addEventListener("click", () => {
      if (!els.videoSelectMenu) return;
      const open = !els.videoSelectMenu.classList.contains("hidden");
      els.videoSelectMenu.classList.toggle("hidden", open);
      els.videoSelectBtn.setAttribute("aria-expanded", open ? "false" : "true");
    });
  }
  document.addEventListener("click", (e) => {
    if (!els.videoSelectBtn || !els.videoSelectMenu) return;
    if (!e.target.closest(".video-selector")) {
      els.videoSelectMenu.classList.add("hidden");
      els.videoSelectBtn.setAttribute("aria-expanded", "false");
    }
  });
  const videoSelector = els.videoSelectBtn ? els.videoSelectBtn.closest(".video-selector") : null;
  if (videoSelector) {
    // Listen on the whole selector: focus starts on the trigger button, and
    // the menu is a sibling of it rather than an ancestor.
    videoSelector.addEventListener("keydown", (event) => {
      if (!["ArrowDown", "ArrowUp", "Home", "End"].includes(event.key)) return;
      if (!els.videoSelectMenu || els.videoSelectMenu.classList.contains("hidden")) return;
      const items = Array.from(els.videoSelectList.querySelectorAll(".video-select-item"));
      if (items.length === 0) return;
      event.preventDefault();
      const index = items.indexOf(document.activeElement);
      let next = 0;
      if (event.key === "End") next = items.length - 1;
      else if (event.key === "ArrowDown") next = index < 0 ? 0 : (index + 1) % items.length;
      else if (event.key === "ArrowUp") next = index < 0 ? items.length - 1 : (index - 1 + items.length) % items.length;
      items[next].focus();
    });
  }

  // trapFocus keeps Tab inside an open dialog.
  function trapFocus(modal) {
    if (!modal) return;
    modal.addEventListener("keydown", (event) => {
      if (event.key !== "Tab") return;
      const focusable = Array.from(
        modal.querySelectorAll(
          'button, [href], input, select, textarea, [tabindex]:not([tabindex="-1"])'
        )
      ).filter((el) => !el.disabled && el.offsetParent !== null);
      if (focusable.length === 0) return;
      const first = focusable[0];
      const last = focusable[focusable.length - 1];
      if (event.shiftKey && document.activeElement === first) {
        event.preventDefault();
        last.focus();
      } else if (!event.shiftKey && document.activeElement === last) {
        event.preventDefault();
        first.focus();
      }
    });
  }
  trapFocus(els.uploadModal);
  trapFocus(els.previewModal);

  let uploadOpener = null;
  function openUpload() {
    uploadOpener = document.activeElement;
    if (els.uploadModal) els.uploadModal.classList.remove("hidden");
    if (els.browseBtn) els.browseBtn.focus();
  }
  function closeUpload() {
    if (els.uploadModal) els.uploadModal.classList.add("hidden");
    if (uploadOpener && typeof uploadOpener.focus === "function") uploadOpener.focus();
    uploadOpener = null;
  }
  if (els.uploadQuickBtn) els.uploadQuickBtn.addEventListener("click", openUpload);
  if (els.openUploadFromMenu) els.openUploadFromMenu.addEventListener("click", () => { if (els.videoSelectMenu) els.videoSelectMenu.classList.add("hidden"); openUpload(); });
  if (els.closeUploadModal) els.closeUploadModal.addEventListener("click", closeUpload);
  if (els.uploadModalBackdrop) els.uploadModalBackdrop.addEventListener("click", closeUpload);
  if (els.browseBtn && els.fileInput) {
    els.browseBtn.addEventListener("click", () => els.fileInput.click());
  }
  if (els.refreshLibraryBtn) {
    els.refreshLibraryBtn.addEventListener("click", async () => {
      const ok = await loadVideos();
      if (state.selectedId) await loadHistory(state.selectedId);
      toast(ok ? "Library refreshed" : "Could not refresh the library", ok ? "success" : "error");
    });
  }

  if (els.dropzone && els.fileInput) {
    els.dropzone.addEventListener("click", (e) => {
      if (e.target.closest("button")) return;
      els.fileInput.click();
    });
    els.dropzone.addEventListener("dragover", (e) => { e.preventDefault(); });
    els.dropzone.addEventListener("drop", (e) => {
      e.preventDefault();
      if (e.dataTransfer.files.length) {
        uploadFile(e.dataTransfer.files[0]);
      }
    });
    els.fileInput.addEventListener("change", () => {
      if (els.fileInput.files.length) uploadFile(els.fileInput.files[0]);
    });
  }

  function hasAllowedExtension(name) {
    const idx = String(name || "").lastIndexOf(".");
    if (idx < 0) return false;
    return ALLOWED_EXTENSIONS.includes(name.slice(idx).toLowerCase());
  }

  // uploadWithProgress uses XHR because fetch has no upload-progress events.
  function uploadWithProgress(formData, onProgress) {
    return new Promise((resolve, reject) => {
      const xhr = new XMLHttpRequest();
      xhr.open("POST", "/upload");
      const csrf = getCsrfToken();
      if (csrf) xhr.setRequestHeader("X-CSRF-Token", csrf);
      xhr.upload.addEventListener("progress", (event) => {
        if (event.lengthComputable) onProgress(event.loaded / event.total);
      });
      xhr.addEventListener("load", () => {
        let data = {};
        try {
          data = JSON.parse(xhr.responseText || "{}");
        } catch (e) {}
        resolve({ ok: xhr.status >= 200 && xhr.status < 300, status: xhr.status, data });
      });
      xhr.addEventListener("error", () => reject(new Error("network error")));
      xhr.addEventListener("abort", () => reject(new Error("upload aborted")));
      xhr.send(formData);
    });
  }

  async function uploadFile(file) {
    if (!file) return;
    if (!hasAllowedExtension(file.name)) {
      toast("Unsupported file type. Use a video (MP4, MOV, MKV, WebM, AVI, M4V, MPEG, 3GP) or an image (PNG, JPEG, WebP).", "error");
      return;
    }
    const maxUpload = state.maxUploadBytes || 150 * 1024 * 1024;
    if (file.size > maxUpload) {
      toast("File too large (" + Math.round(maxUpload / (1024 * 1024)) + " MB max)", "error");
      return;
    }
    const uploadBar = document.getElementById("uploadProgressBar");
    if (els.uploadProgress) {
      els.uploadProgress.classList.remove("hidden");
      if (els.uploadProgressFill) els.uploadProgressFill.style.width = "0%";
      if (els.uploadPercent) els.uploadPercent.textContent = "0%";
      if (els.uploadStatusText) els.uploadStatusText.textContent = "Uploading…";
      if (uploadBar) uploadBar.setAttribute("aria-valuenow", "0");
    }
    const formData = new FormData();
    formData.append("video", file);
    try {
      const res = await uploadWithProgress(formData, (fraction) => {
        const percent = Math.max(1, Math.min(99, Math.round(fraction * 100)));
        if (els.uploadProgressFill) els.uploadProgressFill.style.width = percent + "%";
        if (els.uploadPercent) els.uploadPercent.textContent = percent + "%";
        if (uploadBar) uploadBar.setAttribute("aria-valuenow", String(percent));
      });
      if (els.uploadProgress) {
        if (els.uploadProgressFill) els.uploadProgressFill.style.width = "100%";
        if (els.uploadPercent) els.uploadPercent.textContent = "100%";
        if (els.uploadStatusText) els.uploadStatusText.textContent = res.ok ? "Done" : "Failed";
        if (uploadBar) uploadBar.setAttribute("aria-valuenow", "100");
      }
      if (!res.ok) {
        toast(res.data.error || "Upload failed", "error");
        setTimeout(() => els.uploadProgress?.classList.add("hidden"), 1200);
        return;
      }
      const data = res.data;
      await loadVideos();
      if (data.id) selectVideo(data.id);
      toast("Uploaded", "success");
      setTimeout(() => { els.uploadProgress?.classList.add("hidden"); closeUpload(); }, 800);
    } catch (e) {
      toast("Upload failed", "error");
      setTimeout(() => els.uploadProgress?.classList.add("hidden"), 1200);
    } finally {
      if (els.fileInput) els.fileInput.value = "";
    }
  }

  // Resolve the media element and URL for the current preview mode. When a
  // specific completed job is selected, preview that job's output rather than
  // the video's latest output.
  function resolvePreviewSource() {
    const video = state.videos.get(state.selectedId);
    if (!video) return null;

    if (video.kind === "image") {
      return { url: `/videos/${encodeURIComponent(video.id)}/original`, type: "image" };
    }

    if (state.previewMode === "output") {
      if (state.selectedJobId) {
        const job = state.history.find((j) => j.id === state.selectedJobId);
        if (job && job.status === "completed" && job.hasOutput) {
          return { url: `/jobs/${encodeURIComponent(job.id)}/output`, type: job.outputType || "video" };
        }
      }
      if (video.status === "completed" && video.hasOutput) {
        return { url: `/videos/${encodeURIComponent(video.id)}/output`, type: video.outputType || "video" };
      }
    }
    return { url: `/videos/${encodeURIComponent(video.id)}/original`, type: "video" };
  }

  function previewMarkup(source) {
    if (source.type === "audio") {
      return `<audio src="${source.url}" controls playsinline></audio>`;
    }
    if (source.type === "image") {
      return `<img src="${source.url}" alt="" />`;
    }
    return `<video src="${source.url}" controls playsinline></video>`;
  }

  function renderPreview() {
    if (!els.previewBody) return;
    const video = state.videos.get(state.selectedId);
    if (!video) {
      els.previewBody.innerHTML = '<div class="preview-empty">Select a video to preview</div>';
      return;
    }
    els.previewBody.innerHTML = previewMarkup(resolvePreviewSource());
  }

  function renderPreviewModal() {
    if (!els.previewModalBody) return;
    const video = state.videos.get(state.selectedId);
    if (!video) {
      els.previewModalBody.innerHTML = '<div class="preview-empty">No video</div>';
      return;
    }
    els.previewModalBody.innerHTML = previewMarkup(resolvePreviewSource());
  }

  els.toggleBtns.forEach((btn) => {
    btn.setAttribute("aria-pressed", btn.classList.contains("active") ? "true" : "false");
    btn.addEventListener("click", () => {
      els.toggleBtns.forEach((b) => {
        b.classList.remove("active");
        b.setAttribute("aria-pressed", "false");
      });
      btn.classList.add("active");
      btn.setAttribute("aria-pressed", "true");
      state.previewMode = btn.dataset.previewMode;
      renderPreview();
      renderPreviewModal();
    });
  });

  if (els.expandPreviewBtn) {
    els.expandPreviewBtn.addEventListener("click", openPreviewModal);
  }

  // Escape closes whichever overlay is open and returns focus to its opener.
  document.addEventListener("keydown", (event) => {
    if (event.key !== "Escape") return;
    if (els.uploadModal && !els.uploadModal.classList.contains("hidden")) {
      closeUpload();
      return;
    }
    if (els.previewModal && !els.previewModal.classList.contains("hidden")) {
      closePreviewModal();
      return;
    }
    if (els.videoSelectMenu && !els.videoSelectMenu.classList.contains("hidden")) {
      els.videoSelectMenu.classList.add("hidden");
      els.videoSelectBtn?.setAttribute("aria-expanded", "false");
      els.videoSelectBtn?.focus();
    }
  });
  let previewOpener = null;
  function openPreviewModal() {
    if (!els.previewModal) return;
    previewOpener = document.activeElement;
    els.previewModal.classList.remove("hidden");
    renderPreviewModal();
    if (els.closePreviewModal) els.closePreviewModal.focus();
  }
  function closePreviewModal() {
    if (!els.previewModal) return;
    els.previewModal.classList.add("hidden");
    if (els.previewModalBody) {
      els.previewModalBody.querySelectorAll("video,audio").forEach((el) => el.pause());
      els.previewModalBody.innerHTML = "";
    }
    if (previewOpener && typeof previewOpener.focus === "function") previewOpener.focus();
    previewOpener = null;
  }
  if (els.closePreviewModal) els.closePreviewModal.addEventListener("click", closePreviewModal);
  if (els.previewModalBackdrop) els.previewModalBackdrop.addEventListener("click", closePreviewModal);

  function hasActiveJobs() {
    return state.history.some((j) => ACTIVE_STATUSES.includes(j.status));
  }

  function stopPolling() {
    if (state.pollTimer) {
      clearInterval(state.pollTimer);
      state.pollTimer = null;
    }
  }

  function startPolling() {
    if (state.pollTimer) return;
    if (!hasActiveJobs()) return;
    state.pollTimer = setInterval(async () => {
      const id = state.selectedId;
      if (!id) {
        stopPolling();
        return;
      }
      await loadHistory(id, { poll: true });
      if (!hasActiveJobs()) {
        stopPolling();
        await loadVideos();
        renderPreview();
        renderVideoSelector();
      }
    }, POLL_INTERVAL_MS);
  }

  async function loadHistory(id, options = {}) {
    try {
      const res = await apiFetch(`/jobs?videoId=${encodeURIComponent(id)}`, { cache: "no-store" });
      if (!res.ok) return;
      const data = await res.json();
      if (state.selectedId !== id) return; // a different video was selected
      state.history = Array.isArray(data) ? data : [];
      if (state.history.length > 0) {
        // Prefer the newest active job as the "latest" result; otherwise the
        // newest job.
        state.latestJob = state.history.find((j) => ACTIVE_STATUSES.includes(j.status)) || state.history[0];
      } else {
        state.latestJob = null;
      }
      if (state.selectedJobId && !state.history.some((j) => j.id === state.selectedJobId)) {
        state.selectedJobId = null;
      }
      renderJob();
      renderHistory();
      updateProcessState();
      // Polling must not replace the preview element (it would reset playback).
      if (!options.poll) renderPreview();
      if (options.poll) return;
      if (hasActiveJobs()) startPolling();
    } catch (e) {}
  }

  async function cancelJob(id) {
    try {
      const res = await apiFetch(`/jobs/${encodeURIComponent(id)}/cancel`, { method: "POST" });
      if (!res.ok) {
        const err = await res.json().catch(() => ({}));
        toast(err.error || "Could not cancel job", "error");
        return;
      }
      toast("Cancellation requested", "success");
      if (state.selectedId) {
        await loadHistory(state.selectedId);
      }
    } catch (e) {
      toast("Could not cancel job", "error");
    }
  }

  async function deleteJob(id) {
    if (!confirm("Delete this job and its output?")) return;
    try {
      const res = await apiFetch(`/api/jobs/${encodeURIComponent(id)}`, { method: "DELETE" });
      if (!res.ok) {
        const err = await res.json().catch(() => ({}));
        toast(err.error || "Could not delete job", "error");
        return;
      }
      toast("Job deleted", "success");
      if (state.selectedId) {
        await loadHistory(state.selectedId);
      }
      await loadVideos();
      renderPreview();
    } catch (e) {
      toast("Could not delete job", "error");
    }
  }

  function selectJobPreview(id) {
    state.selectedJobId = id;
    state.previewMode = "output";
    els.toggleBtns.forEach((b) => b.classList.toggle("active", b.dataset.previewMode === "output"));
    renderPreview();
  }

  function renderHistory() {
    if (!els.historyBody) return;
    els.historyBody.innerHTML = "";
    if (state.history.length === 0) {
      els.historyBody.innerHTML = '<div class="results-empty">No history yet</div>';
      return;
    }
    const statusLabels = {
      queued: "Queued",
      processing: "Processing",
      cancel_requested: "Cancelling",
      completed: "Completed",
      failed: "Failed",
      cancelled: "Cancelled",
    };
    for (const job of state.history.slice(0, 10)) {
      const item = document.createElement("div");
      item.className = "history-item";
      const statusLabel = statusLabels[job.status] || job.status || "";
      const when = job.createdAt ? new Date(job.createdAt).toLocaleString() : "";
      const edits = Array.isArray(job.operations) && job.operations.length ? " · " + job.operations.length + " edit(s)" : "";
      item.innerHTML = `<div class="history-top"><span class="history-status">${escapeHtml(statusLabel)}</span><span class="history-meta">${escapeHtml(when + edits)}</span></div>`;
      if (job.status === "failed" && job.error) {
        const err = document.createElement("p");
        err.className = "history-error";
        err.textContent = job.error;
        item.appendChild(err);
      }
      const actions = document.createElement("div");
      actions.className = "history-actions";
      if (job.status === "completed" && job.hasOutput) {
        const dl = document.createElement("button");
        dl.className = "btn-text";
        dl.type = "button";
        dl.textContent = "Download";
        dl.addEventListener("click", () => downloadJob(job.id));
        actions.appendChild(dl);
        const pv = document.createElement("button");
        pv.className = "btn-text";
        pv.type = "button";
        pv.textContent = "Preview";
        pv.addEventListener("click", () => selectJobPreview(job.id));
        actions.appendChild(pv);
      }
      if (ACTIVE_STATUSES.includes(job.status)) {
        const cancel = document.createElement("button");
        cancel.className = "btn-text";
        cancel.type = "button";
        cancel.textContent = "Cancel";
        cancel.disabled = job.status === "cancel_requested";
        cancel.addEventListener("click", () => cancelJob(job.id));
        actions.appendChild(cancel);
      } else if (job.status === "completed" || job.status === "failed" || job.status === "cancelled") {
        const del = document.createElement("button");
        del.className = "btn-text";
        del.type = "button";
        del.textContent = "Delete";
        del.addEventListener("click", () => deleteJob(job.id));
        actions.appendChild(del);
      }
      if (actions.children.length > 0) item.appendChild(actions);
      els.historyBody.appendChild(item);
    }
  }

  function renderJob() {
    if (!els.jobBody) return;
    const video = state.videos.get(state.selectedId);
    const job = state.latestJob;
    if (!job || !video) {
      els.jobBody.innerHTML = '<p class="results-empty">Process your edits to see the result here.</p>';
      return;
    }
    if (job.status === "completed" && job.hasOutput) {
      els.jobBody.innerHTML = `<p class="results-empty">Ready</p><div class="result-actions"><button class="btn-primary" id="pvBtn" type="button">Preview result</button><button class="btn-secondary" id="dlBtn" type="button">Download</button></div>`;
      document.getElementById("pvBtn")?.addEventListener("click", () => { selectJobPreview(job.id); openPreviewModal(); });
      document.getElementById("dlBtn")?.addEventListener("click", () => downloadJob(job.id));
    } else if (job.status === "failed") {
      els.jobBody.innerHTML = `<p class="results-empty">Failed</p><p class="results-empty">${escapeHtml(job.error || "")}</p>`;
    } else if (ACTIVE_STATUSES.includes(job.status)) {
      const label = job.status === "processing" ? "Processing" : job.status === "queued" ? "Queued" : "Cancelling";
      const jobPct = Math.max(0, Math.min(100, job.progress || 0));
      const barStyle = job.status === "processing" ? ` style="width:${Math.max(5, jobPct)}%"` : "";
      els.jobBody.innerHTML = `<p class="results-empty">${label}</p><div class="progress-track" role="progressbar" aria-valuemin="0" aria-valuemax="100" aria-valuenow="${jobPct}"><div class="progress-fill ${job.status === "processing" ? "" : "indeterminate"}"${barStyle}></div></div><div class="result-actions"><button class="btn-secondary" id="cancelJobBtn" type="button">Cancel</button></div>`;
      document.getElementById("cancelJobBtn")?.addEventListener("click", () => cancelJob(job.id));
    } else {
      els.jobBody.innerHTML = '<p class="results-empty">Process your edits to see the result here.</p>';
    }
  }

  function filenameFromDisposition(disposition, fallback) {
    if (!disposition) return fallback;
    const utf8 = disposition.match(/filename\*=UTF-8''([^;]+)/i);
    if (utf8) {
      try { return decodeURIComponent(utf8[1]); } catch (e) { return fallback; }
    }
    const plain = disposition.match(/filename="?([^";]+)"?/i);
    if (plain) return plain[1];
    return fallback;
  }

  async function downloadJob(id) {
    try {
      const res = await apiFetch(`/jobs/${encodeURIComponent(id)}/download`);
      if (!res.ok) throw new Error("failed");
      const job = state.history.find((j) => j.id === id);
      const fallbackExt = job && job.outputType === "audio" ? ".mp3" : ".mp4";
      const fallback = `motion-${id.slice(0, 8)}${fallbackExt}`;
      const filename = filenameFromDisposition(res.headers.get("Content-Disposition"), fallback);
      const blob = await res.blob();
      const url = URL.createObjectURL(blob);
      const a = document.createElement("a");
      a.href = url;
      a.download = filename;
      document.body.appendChild(a);
      a.click();
      a.remove();
      URL.revokeObjectURL(url);
    } catch (e) {
      toast("Download failed", "error");
    }
  }

  if (els.processBtn) {
    els.processBtn.addEventListener("click", async () => {
      const video = state.videos.get(state.selectedId);
      if (!video || state.edits.length === 0) return;
      els.processBtn.disabled = true;
      const ops = state.edits.map((e) => {
        if (e.type === "trim") return { type: "trim", start: e.start, end: e.end };
        if (e.type === "speed") return { type: "speed", factor: e.factor };
        if (e.type === "volume") return { type: "volume", factor: e.factor };
        if (e.type === "flip") return { type: "flip", orientation: e.orientation };
        if (e.type === "to_audio") return { type: "to_audio" };
        return { type: e.type };
      });
      try {
        const res = await apiFetch(`/videos/${encodeURIComponent(video.id)}/process`, { method: "POST", body: { operations: ops } });
        if (!res.ok) {
          const err = await res.json().catch(() => ({}));
          toast(err.error || "Failed to process", "error");
          updateProcessState();
          return;
        }
        state.selectedJobId = null;
        toast("Processing started", "success");
        await loadHistory(video.id);
        startPolling();
      } catch (e) {
        toast("Failed to process", "error");
        updateProcessState();
      }
    });
  }

  if (els.verifyResendBtn) {
    els.verifyResendBtn.addEventListener("click", async () => {
      if (state.verifying) return;
      state.verifying = true;
      els.verifyResendBtn.disabled = true;
      try {
        const res = await apiFetch("/api/auth/verify/resend", { method: "POST" });
        const data = await res.json().catch(() => ({}));
        toast(res.ok ? (data.message || "Verification email sent") : (data.error || "Could not send verification email"), res.ok ? "success" : "error");
      } catch (e) {
        toast("Could not send verification email", "error");
      } finally {
        state.verifying = false;
        els.verifyResendBtn.disabled = false;
      }
    });
  }

  window.addEventListener("beforeunload", stopPolling);

  if (els.deleteVideoBtn) els.deleteVideoBtn.addEventListener("click", deleteSelectedVideo);
  if (els.openEditorWithVideoBtn) {
    els.openEditorWithVideoBtn.addEventListener("click", () => {
      if (!state.selectedId) return;
      window.location.href = "/editor.html?video=" + encodeURIComponent(state.selectedId);
    });
  }

  initTheme();
  loadUser();
  loadConfig();
  checkBackend();
  renderTools();
  renderEdits();
  renderPreview();
  renderHistory();
  loadVideos();
  setInterval(checkBackend, 30000);
})();
