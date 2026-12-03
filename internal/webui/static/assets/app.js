import { DatabayAPI, parseMetricExpr, toSavedViewFilter } from "./api.js";
import {
  PAGE_LIMIT,
  createEmptyFilter,
  createStore,
  hasActiveFilters,
  readFilterFromURL,
  writeStateToURL,
} from "./state.js";
import {
  LARGE_DOWNLOAD_BYTES,
  classifyPreview,
  clear,
  el,
  formatBytes,
  renderActiveChips,
  renderCatalogList,
  renderInspectorBody,
  renderMapFacet,
  renderQualityPills,
  renderStats,
  renderTagFacet,
  renderViews,
} from "./ui.js";

const TOKEN_KEY = "databay_token";
const THEME_KEY = "databay_theme";

const initialURL = readFilterFromURL();

const store = createStore({
  auth: {
    status: "booting", // booting | unauthenticated | authenticated
    role: "none", // none | read | write
    token: sessionStorage.getItem(TOKEN_KEY) || "",
    error: "",
  },
  mode: "catalog", // catalog | unannotated
  filter: initialURL.filter,
  stats: null,
  views: [],
  recordings: [],
  hasMore: false,
  listStatus: "idle", // idle | loading | error
  listError: "",
  selectedId: initialURL.selectedId,
  selectedRecording: null,
  detailStatus: "idle", // idle | loading | error
  detailError: "",
  inspectorTab: "overview",
  editingOverview: false,
});

const dom = {
  workspace: document.querySelector(".workspace"),
  sidebar: document.getElementById("sidebar"),
  sidebarBackdrop: document.getElementById("sidebar-backdrop"),
  sidebarToggle: document.getElementById("sidebar-toggle"),
  brandReset: document.getElementById("brand-reset"),
  searchInput: document.getElementById("search-input"),
  qualityPills: document.getElementById("quality-pills"),
  roleBadge: document.getElementById("role-badge"),
  roleLabel: document.getElementById("role-label"),
  themeToggle: document.getElementById("theme-toggle"),
  themeIconSun: document.getElementById("theme-icon-sun"),
  themeIconMoon: document.getElementById("theme-icon-moon"),
  refreshBtn: document.getElementById("refresh-btn"),
  statsGrid: document.getElementById("stats-grid"),
  openSaveViewBtn: document.getElementById("open-save-view-btn"),
  viewsList: document.getElementById("views-list"),
  sourcesList: document.getElementById("sources-list"),
  devicesList: document.getElementById("devices-list"),
  tagsList: document.getElementById("tags-list"),
  catalogHeading: document.getElementById("catalog-heading"),
  catalogCount: document.getElementById("catalog-count"),
  toggleAdvancedBtn: document.getElementById("toggle-advanced-btn"),
  clearFiltersBtn: document.getElementById("clear-filters-btn"),
  advancedFilters: document.getElementById("advanced-filters"),
  filterSource: document.getElementById("filter-source"),
  filterDevice: document.getElementById("filter-device"),
  filterArtifactKind: document.getElementById("filter-artifact-kind"),
  filterEventKind: document.getElementById("filter-event-kind"),
  filterMinDur: document.getElementById("filter-min-dur"),
  filterMaxDur: document.getElementById("filter-max-dur"),
  filterMetricInput: document.getElementById("filter-metric-input"),
  addMetricBtn: document.getElementById("add-metric-btn"),
  filterIncludeBroken: document.getElementById("filter-include-broken"),
  activeChips: document.getElementById("active-chips"),
  catalogList: document.getElementById("catalog-list"),
  paginationBar: document.getElementById("pagination-bar"),
  paginationInfo: document.getElementById("pagination-info"),
  prevPageBtn: document.getElementById("prev-page-btn"),
  nextPageBtn: document.getElementById("next-page-btn"),
  inspectorBackdrop: document.getElementById("inspector-backdrop"),
  inspector: document.getElementById("inspector"),
  inspectorId: document.getElementById("inspector-id"),
  inspectorQuality: document.getElementById("inspector-quality"),
  copyPullBtn: document.getElementById("copy-pull-btn"),
  closeInspectorBtn: document.getElementById("close-inspector-btn"),
  inspectorTabs: Array.from(document.querySelectorAll(".tab-btn")),
  inspectorBody: document.getElementById("inspector-body"),
  authDialog: document.getElementById("auth-dialog"),
  authForm: document.getElementById("auth-form"),
  authTokenInput: document.getElementById("auth-token-input"),
  authError: document.getElementById("auth-error"),
  authClearBtn: document.getElementById("auth-clear-btn"),
  authCancelBtn: document.getElementById("auth-cancel-btn"),
  authCloseBtn: document.getElementById("auth-close-btn"),
  saveViewDialog: document.getElementById("save-view-dialog"),
  saveViewForm: document.getElementById("save-view-form"),
  saveViewName: document.getElementById("save-view-name"),
  saveViewDesc: document.getElementById("save-view-desc"),
  saveViewPreview: document.getElementById("save-view-preview"),
  saveViewError: document.getElementById("save-view-error"),
  saveViewCancelBtn: document.getElementById("save-view-cancel-btn"),
  saveViewCloseBtn: document.getElementById("save-view-close-btn"),
  previewDialog: document.getElementById("preview-dialog"),
  previewTitle: document.getElementById("preview-title"),
  previewMeta: document.getElementById("preview-meta"),
  previewBody: document.getElementById("preview-body"),
  previewCopyShaBtn: document.getElementById("preview-copy-sha-btn"),
  previewDownloadBtn: document.getElementById("preview-download-btn"),
  previewCloseBtn: document.getElementById("preview-close-btn"),
  toastRegion: document.getElementById("toast-region"),
};

let activeListController = null;
let activeDetailController = null;
let activePreviewBlobURL = "";
let activePreviewItem = null;
let searchDebounceTimer = null;

const api = new DatabayAPI({
  onRole(role) {
    const prev = store.getState();
    if (prev.auth.role !== role) {
      store.setState((s) => ({ ...s, auth: { ...s.auth, role } }));
    }
  },
  onUnauthorized() {
    store.setState((s) => ({
      ...s,
      auth: { ...s.auth, status: "unauthenticated", role: "none" },
    }));
    openAuthDialog("Token required or invalid. Enter a valid bearer token.");
  },
});

api.setToken(store.getState().auth.token);

function showToast(message, isError = false) {
  const toast = el("div", { className: `toast${isError ? " toast-error" : ""}` }, message);
  dom.toastRegion.appendChild(toast);
  setTimeout(() => {
    toast.remove();
  }, 3200);
}

async function copyText(text, successMsg = "Copied to clipboard") {
  try {
    await navigator.clipboard.writeText(text);
    showToast(successMsg);
  } catch {
    showToast("Clipboard unavailable; copy manually", true);
  }
}

function initTheme() {
  const saved = localStorage.getItem(THEME_KEY);
  const prefersDark = window.matchMedia && window.matchMedia("(prefers-color-scheme: dark)").matches;
  const theme = saved || (prefersDark ? "dark" : "light");
  applyTheme(theme);
}

function applyTheme(theme) {
  document.documentElement.dataset.theme = theme;
  localStorage.setItem(THEME_KEY, theme);
  dom.themeIconSun.hidden = theme === "dark";
  dom.themeIconMoon.hidden = theme !== "dark";
}

function closeMobileSidebar() {
  dom.sidebar.classList.remove("open");
  dom.sidebarBackdrop.hidden = true;
  dom.sidebarToggle.setAttribute("aria-expanded", "false");
}

function openAuthDialog(errorMsg = "") {
  dom.authTokenInput.value = store.getState().auth.token || "";
  if (errorMsg) {
    dom.authError.textContent = errorMsg;
    dom.authError.hidden = false;
  } else {
    dom.authError.hidden = true;
  }
  dom.authClearBtn.hidden = !store.getState().auth.token;
  if (!dom.authDialog.open) {
    dom.authDialog.showModal();
  }
  dom.authTokenInput.focus();
}

function revokePreviewURL() {
  if (activePreviewBlobURL) {
    URL.revokeObjectURL(activePreviewBlobURL);
    activePreviewBlobURL = "";
  }
}

async function connectAndLoad() {
  try {
    const stats = await api.stats();
    store.setState((s) => ({
      ...s,
      auth: { ...s.auth, status: "authenticated", error: "" },
      stats,
    }));
    if (dom.authDialog.open) {
      dom.authDialog.close();
    }
    await Promise.all([loadViews(), loadRecordings()]);
    if (store.getState().selectedId) {
      await loadRecordingDetail(store.getState().selectedId);
    }
  } catch (err) {
    if (err.status !== 401) {
      showToast(err.message || "Failed to connect to databay", true);
    }
  }
}

async function refreshMetadata() {
  try {
    const [stats, views] = await Promise.all([api.stats(), api.listViews()]);
    store.setState((s) => ({ ...s, stats, views }));
  } catch (err) {
    if (err.status !== 401) {
      showToast(err.message || "Failed to refresh stats", true);
    }
  }
}

async function loadViews() {
  try {
    const views = await api.listViews();
    store.setState((s) => ({ ...s, views }));
  } catch (err) {
    if (err.status !== 401) {
      showToast(err.message || "Failed to load saved views", true);
    }
  }
}

async function loadRecordings() {
  if (activeListController) {
    activeListController.abort();
  }
  activeListController = new AbortController();
  const { signal } = activeListController;

  store.setState((s) => ({ ...s, listStatus: "loading", listError: "" }));

  try {
    const filter = store.getState().filter;
    const rows = await api.listRecordings({ ...filter, limit: PAGE_LIMIT + 1 }, signal);
    const hasMore = rows.length > PAGE_LIMIT;
    const recordings = hasMore ? rows.slice(0, PAGE_LIMIT) : rows;
    store.setState((s) => ({
      ...s,
      recordings,
      hasMore,
      listStatus: "idle",
      listError: "",
    }));
  } catch (err) {
    if (err.name === "AbortError" || err.status === 401) return;
    store.setState((s) => ({
      ...s,
      listStatus: "error",
      listError: err.message || "Failed to query recordings",
    }));
  }
}

async function loadRecordingDetail(id) {
  if (!id) {
    store.setState((s) => ({
      ...s,
      selectedId: "",
      selectedRecording: null,
      detailStatus: "idle",
      detailError: "",
      editingOverview: false,
    }));
    return;
  }

  if (activeDetailController) {
    activeDetailController.abort();
  }
  activeDetailController = new AbortController();
  const { signal } = activeDetailController;

  store.setState((s) => ({
    ...s,
    selectedId: id,
    detailStatus: "loading",
    detailError: "",
    editingOverview: false,
  }));

  try {
    const rec = await api.getRecording(id, signal);
    store.setState((s) => ({
      ...s,
      selectedRecording: rec,
      detailStatus: "idle",
      detailError: "",
    }));
  } catch (err) {
    if (err.name === "AbortError" || err.status === 401) return;
    store.setState((s) => ({
      ...s,
      selectedRecording: null,
      detailStatus: "error",
      detailError: err.message || "Failed to load recording",
    }));
  }
}

function updateFilter(patch, { resetPage = true } = {}) {
  store.setState((s) => {
    const nextFilter = {
      ...s.filter,
      ...patch,
      offset: resetPage ? 0 : (patch.offset !== undefined ? patch.offset : s.filter.offset),
    };
    return { ...s, mode: "catalog", filter: nextFilter };
  });
  loadRecordings();
}

function clearAllFilters() {
  store.setState((s) => ({
    ...s,
    mode: "catalog",
    filter: createEmptyFilter(),
  }));
  loadRecordings();
}

function toggleTagFilter(tag) {
  const cur = store.getState().filter.tags;
  const exists = cur.includes(tag);
  const next = exists ? cur.filter((t) => t !== tag) : [...cur, tag];
  updateFilter({ tags: next });
}

function removeFilterChip(key, value) {
  const f = store.getState().filter;
  switch (key) {
    case "view":
      updateFilter({ view: "" });
      break;
    case "query":
      updateFilter({ query: "" });
      break;
    case "quality":
      updateFilter({ quality: "" });
      break;
    case "source":
      updateFilter({ source: "" });
      break;
    case "device":
      updateFilter({ device: "" });
      break;
    case "tag":
      updateFilter({ tags: f.tags.filter((t) => t !== value) });
      break;
    case "include_broken":
      updateFilter({ include_broken: false });
      break;
    case "has_artifact_kind":
      updateFilter({ has_artifact_kind: "" });
      break;
    case "has_event_kind":
      updateFilter({ has_event_kind: "" });
      break;
    case "min_duration_s":
      updateFilter({ min_duration_s: "" });
      break;
    case "max_duration_s":
      updateFilter({ max_duration_s: "" });
      break;
    case "metric":
      updateFilter({ metrics: f.metrics.filter((m) => m !== value) });
      break;
    default:
      break;
  }
}

async function triggerBlobDownload(item) {
  try {
    showToast(`Downloading ${item.filename}...`);
    const blob = await api.fetchBlob(item.sha256);
    const url = URL.createObjectURL(blob);
    const a = document.createElement("a");
    a.href = url;
    a.download = item.filename || item.sha256;
    document.body.appendChild(a);
    a.click();
    a.remove();
    setTimeout(() => URL.revokeObjectURL(url), 1000);
  } catch (err) {
    if (err.status !== 401) {
      showToast(err.message || "Download failed", true);
    }
  }
}

async function openPreviewOrLargeWarning(item, { forceDownloadWarning = false } = {}) {
  revokePreviewURL();
  activePreviewItem = item;
  dom.previewTitle.textContent = item.filename;
  dom.previewMeta.textContent = `${formatBytes(item.size_bytes)} · ${item.sha256}`;
  clear(dom.previewBody);

  if (!dom.previewDialog.open) {
    dom.previewDialog.showModal();
  }

  if (forceDownloadWarning) {
    const pullCmd = `databay pull ${item.recordingId}`;
    const curlCmd = `curl -H "Authorization: Bearer <DATABAY_TOKEN>" -o "${item.filename}" "${window.location.origin}/api/v1/blobs/${item.sha256}"`;
    dom.previewBody.appendChild(
      el(
        "div",
        { className: "empty-state" },
        el("p", { className: "empty-title" }, "Large file download"),
        el(
          "p",
          { className: "empty-desc" },
          "Browser downloads with bearer authentication buffer the entire file in memory. For multi-gigabyte blobs, use the CLI pull cache or curl."
        ),
        el("pre", { className: "code-snippet" }, `${pullCmd}\n${curlCmd}`),
        el(
          "div",
          { className: "dialog-footer-right" },
          el("button", { type: "button", className: "btn btn-secondary btn-sm", onClick: () => copyText(pullCmd, "Pull command copied") }, "Copy pull"),
          el("button", { type: "button", className: "btn btn-primary btn-sm", onClick: () => triggerBlobDownload(item) }, "Download in browser anyway")
        )
      )
    );
    return;
  }

  const info = classifyPreview(item.filename, item.content_type, item.size_bytes);
  if (!info.supported) {
    dom.previewBody.appendChild(
      el(
        "div",
        { className: "empty-state" },
        el("p", { className: "empty-title" }, "Preview unavailable"),
        el("p", { className: "empty-desc" }, info.reason)
      )
    );
    return;
  }

  dom.previewBody.appendChild(el("p", { className: "muted-note" }, "Loading blob..."));
  try {
    const blob = await api.fetchBlob(item.sha256);
    if (activePreviewItem !== item) return;
    clear(dom.previewBody);

    if (info.kind === "text") {
      let text = await blob.text();
      if (info.ext === "json") {
        try {
          text = JSON.stringify(JSON.parse(text), null, 2);
        } catch {
          // Display raw text if invalid JSON.
        }
      }
      dom.previewBody.appendChild(el("pre", { className: "preview-text" }, text));
      return;
    }

    activePreviewBlobURL = URL.createObjectURL(blob);
    if (info.kind === "image") {
      dom.previewBody.appendChild(el("img", { className: "preview-image", src: activePreviewBlobURL, alt: item.filename }));
    } else if (info.kind === "video") {
      dom.previewBody.appendChild(el("video", { className: "preview-media", src: activePreviewBlobURL, controls: true }));
    } else if (info.kind === "audio") {
      dom.previewBody.appendChild(el("audio", { className: "preview-media", src: activePreviewBlobURL, controls: true }));
    }
  } catch (err) {
    if (err.status !== 401) {
      clear(dom.previewBody);
      dom.previewBody.appendChild(el("p", { className: "form-error" }, err.message || "Failed to load preview"));
    }
  }
}

function handleDownloadRequest(item) {
  if (item.size_bytes > LARGE_DOWNLOAD_BYTES) {
    openPreviewOrLargeWarning(item, { forceDownloadWarning: true });
    return;
  }
  triggerBlobDownload(item);
}

const inspectorHandlers = {
  onRetryDetail: () => loadRecordingDetail(store.getState().selectedId),
  onStartEditOverview: () => store.setState((s) => ({ ...s, editingOverview: true })),
  onCancelEditOverview: () => store.setState((s) => ({ ...s, editingOverview: false })),
  onSaveOverview: async (id, patch) => {
    const updated = await api.annotateRecording(id, patch);
    store.setState((s) => ({
      ...s,
      selectedRecording: updated,
      editingOverview: false,
    }));
    showToast("Annotations saved");
    await Promise.all([loadRecordings(), refreshMetadata()]);
  },
  onAddEvent: async (id, payload) => {
    await api.addEvent(id, payload);
    showToast("Event added");
    await Promise.all([loadRecordingDetail(id), refreshMetadata()]);
  },
  onPreviewBlob: (item) => openPreviewOrLargeWarning(item),
  onDownloadBlob: (item) => handleDownloadRequest(item),
  onCopyText: (text, msg) => copyText(text, msg),
};

const listHandlers = {
  onOpenAuth: () => openAuthDialog(),
  onExitUnannotated: () => store.setState((s) => ({ ...s, mode: "catalog" })),
  onRetryList: () => loadRecordings(),
  onClearFilters: clearAllFilters,
  onSelectRecording: (id) => {
    closeMobileSidebar();
    loadRecordingDetail(id);
  },
};

function render(state) {
  writeStateToURL(state);

  // Sync top search and advanced inputs without overwriting active typing if identical.
  if (document.activeElement !== dom.searchInput) {
    dom.searchInput.value = state.filter.query;
  }
  if (document.activeElement !== dom.filterSource) dom.filterSource.value = state.filter.source;
  if (document.activeElement !== dom.filterDevice) dom.filterDevice.value = state.filter.device;
  if (document.activeElement !== dom.filterArtifactKind) dom.filterArtifactKind.value = state.filter.has_artifact_kind;
  if (document.activeElement !== dom.filterEventKind) dom.filterEventKind.value = state.filter.has_event_kind;
  if (document.activeElement !== dom.filterMinDur) dom.filterMinDur.value = state.filter.min_duration_s;
  if (document.activeElement !== dom.filterMaxDur) dom.filterMaxDur.value = state.filter.max_duration_s;
  dom.filterIncludeBroken.checked = Boolean(state.filter.include_broken);

  // Role badge
  dom.roleBadge.dataset.role = state.auth.role;
  if (state.auth.status === "booting") {
    dom.roleLabel.textContent = "Connecting";
  } else if (state.auth.status === "unauthenticated") {
    dom.roleLabel.textContent = "Sign in";
  } else if (state.auth.role === "write") {
    dom.roleLabel.textContent = state.auth.token ? "Write token" : "Loopback write";
  } else if (state.auth.role === "read") {
    dom.roleLabel.textContent = "Read-only";
  }

  dom.openSaveViewBtn.hidden = state.auth.role !== "write";

  renderQualityPills(dom.qualityPills, state.filter.quality, (q) => updateFilter({ quality: q }));

  renderStats(dom.statsGrid, state.stats, state.mode, () => {
    closeMobileSidebar();
    store.setState((s) => ({
      ...s,
      mode: s.mode === "unannotated" ? "catalog" : "unannotated",
    }));
  });

  renderViews(dom.viewsList, state.views, state.filter.view, (viewName) => {
    closeMobileSidebar();
    updateFilter({ view: viewName });
  });

  renderMapFacet(dom.sourcesList, state.stats && state.stats.by_source, state.filter.source, "No sources", (src) => {
    closeMobileSidebar();
    updateFilter({ source: src });
  });

  renderMapFacet(dom.devicesList, state.stats && state.stats.by_device, state.filter.device, "No devices", (dev) => {
    closeMobileSidebar();
    updateFilter({ device: dev });
  });

  renderTagFacet(dom.tagsList, state.stats && state.stats.by_tag, state.filter.tags, (tag) => {
    closeMobileSidebar();
    toggleTagFilter(tag);
  });

  if (state.mode === "unannotated") {
    const ids = (state.stats && state.stats.unannotated_ids) || [];
    dom.catalogHeading.textContent = "Unannotated queue";
    dom.catalogCount.textContent = `${ids.length} pending`;
  } else {
    dom.catalogHeading.textContent = state.filter.view ? `View: ${state.filter.view}` : "Recordings";
    if (state.listStatus === "loading") {
      dom.catalogCount.textContent = "Loading...";
    } else {
      dom.catalogCount.textContent = `${state.recordings.length}${state.hasMore ? "+" : ""} shown`;
    }
  }

  dom.clearFiltersBtn.hidden = !hasActiveFilters(state.filter);
  renderActiveChips(dom.activeChips, state.filter, removeFilterChip);
  renderCatalogList(dom.catalogList, state, listHandlers);

  // Pagination
  const showPagination =
    state.mode === "catalog" &&
    state.auth.status === "authenticated" &&
    state.listStatus === "idle" &&
    (state.filter.offset > 0 || state.hasMore);
  dom.paginationBar.hidden = !showPagination;
  if (showPagination) {
    const start = state.filter.offset + 1;
    const end = state.filter.offset + state.recordings.length;
    dom.paginationInfo.textContent = `Showing ${start}–${end}`;
    dom.prevPageBtn.disabled = state.filter.offset <= 0;
    dom.nextPageBtn.disabled = !state.hasMore;
  }

  // Inspector drawer
  const hasSelection = Boolean(state.selectedId);
  dom.workspace.classList.toggle("has-inspector", hasSelection);
  dom.inspector.hidden = !hasSelection;
  dom.inspectorBackdrop.hidden = !(hasSelection && window.innerWidth <= 1160);

  if (hasSelection) {
    dom.inspectorId.textContent = state.selectedId;
    const q = (state.selectedRecording && state.selectedRecording.quality) || "";
    dom.inspectorQuality.hidden = !q;
    dom.inspectorQuality.className = `badge${q ? " badge-" + q : ""}`;
    dom.inspectorQuality.textContent = q;
    for (const tabBtn of dom.inspectorTabs) {
      tabBtn.setAttribute("aria-selected", tabBtn.dataset.tab === state.inspectorTab ? "true" : "false");
    }
    renderInspectorBody(dom.inspectorBody, state, inspectorHandlers);
  }
}

store.subscribe(render);

// Event wiring
dom.themeToggle.addEventListener("click", () => {
  const cur = document.documentElement.dataset.theme === "dark" ? "dark" : "light";
  applyTheme(cur === "dark" ? "light" : "dark");
});

dom.sidebarToggle.addEventListener("click", () => {
  const open = dom.sidebar.classList.toggle("open");
  dom.sidebarBackdrop.hidden = !open;
  dom.sidebarToggle.setAttribute("aria-expanded", open ? "true" : "false");
});

dom.sidebarBackdrop.addEventListener("click", closeMobileSidebar);

dom.brandReset.addEventListener("click", (e) => {
  e.preventDefault();
  clearAllFilters();
  loadRecordingDetail("");
});

dom.refreshBtn.addEventListener("click", async () => {
  await Promise.all([refreshMetadata(), loadRecordings()]);
  if (store.getState().selectedId) {
    await loadRecordingDetail(store.getState().selectedId);
  }
  showToast("Catalog refreshed");
});

dom.searchInput.addEventListener("input", () => {
  clearTimeout(searchDebounceTimer);
  const val = dom.searchInput.value.trim();
  searchDebounceTimer = setTimeout(() => {
    updateFilter({ query: val });
  }, 200);
});

dom.toggleAdvancedBtn.addEventListener("click", () => {
  const nextHidden = !dom.advancedFilters.hidden;
  dom.advancedFilters.hidden = nextHidden;
  dom.toggleAdvancedBtn.setAttribute("aria-expanded", nextHidden ? "false" : "true");
});

dom.clearFiltersBtn.addEventListener("click", clearAllFilters);

dom.addMetricBtn.addEventListener("click", () => {
  const expr = dom.filterMetricInput.value.trim();
  if (!expr) return;
  if (!parseMetricExpr(expr)) {
    showToast("Metric filter must look like key>=value", true);
    return;
  }
  const cur = store.getState().filter.metrics;
  if (!cur.includes(expr)) {
    updateFilter({ metrics: [...cur, expr] });
  }
  dom.filterMetricInput.value = "";
});

dom.advancedFilters.addEventListener("submit", (e) => {
  e.preventDefault();
  const pendingMetric = dom.filterMetricInput.value.trim();
  let metrics = [...store.getState().filter.metrics];
  if (pendingMetric) {
    if (!parseMetricExpr(pendingMetric)) {
      showToast("Metric filter must look like key>=value", true);
      return;
    }
    if (!metrics.includes(pendingMetric)) {
      metrics.push(pendingMetric);
    }
    dom.filterMetricInput.value = "";
  }
  updateFilter({
    source: dom.filterSource.value.trim(),
    device: dom.filterDevice.value.trim(),
    has_artifact_kind: dom.filterArtifactKind.value.trim(),
    has_event_kind: dom.filterEventKind.value.trim(),
    min_duration_s: dom.filterMinDur.value.trim(),
    max_duration_s: dom.filterMaxDur.value.trim(),
    include_broken: dom.filterIncludeBroken.checked,
    metrics,
  });
});

dom.prevPageBtn.addEventListener("click", () => {
  const cur = store.getState().filter.offset;
  updateFilter({ offset: Math.max(0, cur - PAGE_LIMIT) }, { resetPage: false });
});

dom.nextPageBtn.addEventListener("click", () => {
  const cur = store.getState().filter.offset;
  updateFilter({ offset: cur + PAGE_LIMIT }, { resetPage: false });
});

// Inspector controls
dom.closeInspectorBtn.addEventListener("click", () => loadRecordingDetail(""));
dom.inspectorBackdrop.addEventListener("click", () => loadRecordingDetail(""));

dom.copyPullBtn.addEventListener("click", () => {
  const id = store.getState().selectedId;
  if (id) {
    copyText(`databay pull ${id}`, "Pull command copied");
  }
});

for (const tabBtn of dom.inspectorTabs) {
  tabBtn.addEventListener("click", () => {
    store.setState((s) => ({
      ...s,
      inspectorTab: tabBtn.dataset.tab,
      editingOverview: false,
    }));
  });
}

// Auth dialog
dom.roleBadge.addEventListener("click", () => openAuthDialog());
dom.authCancelBtn.addEventListener("click", () => dom.authDialog.close());
dom.authCloseBtn.addEventListener("click", () => dom.authDialog.close());

dom.authClearBtn.addEventListener("click", () => {
  sessionStorage.removeItem(TOKEN_KEY);
  api.setToken("");
  dom.authTokenInput.value = "";
  store.setState((s) => ({
    ...s,
    auth: { status: "unauthenticated", role: "none", token: "", error: "" },
    stats: null,
    views: [],
    recordings: [],
    selectedId: "",
    selectedRecording: null,
  }));
  connectAndLoad();
});

dom.authForm.addEventListener("submit", async (e) => {
  e.preventDefault();
  const tok = dom.authTokenInput.value.trim();
  dom.authError.hidden = true;
  if (!tok) {
    dom.authError.textContent = "Enter a bearer token.";
    dom.authError.hidden = false;
    return;
  }
  sessionStorage.setItem(TOKEN_KEY, tok);
  api.setToken(tok);
  store.setState((s) => ({
    ...s,
    auth: { ...s.auth, token: tok },
  }));
  await connectAndLoad();
});

// Save View dialog
dom.openSaveViewBtn.addEventListener("click", () => {
  dom.saveViewName.value = "";
  dom.saveViewDesc.value = "";
  dom.saveViewError.hidden = true;
  const payload = toSavedViewFilter(store.getState().filter);
  dom.saveViewPreview.textContent = JSON.stringify(payload, null, 2);
  dom.saveViewDialog.showModal();
  dom.saveViewName.focus();
});

dom.saveViewCancelBtn.addEventListener("click", () => dom.saveViewDialog.close());
dom.saveViewCloseBtn.addEventListener("click", () => dom.saveViewDialog.close());

dom.saveViewForm.addEventListener("submit", async (e) => {
  e.preventDefault();
  dom.saveViewError.hidden = true;
  const name = dom.saveViewName.value.trim();
  if (!name) {
    dom.saveViewError.textContent = "View name is required.";
    dom.saveViewError.hidden = false;
    return;
  }
  try {
    const saved = await api.saveView(name, {
      name,
      description: dom.saveViewDesc.value.trim(),
      filter: toSavedViewFilter(store.getState().filter),
    });
    dom.saveViewDialog.close();
    showToast(`Saved view "${saved.name}"`);
    await loadViews();
    updateFilter({ view: saved.name });
  } catch (err) {
    dom.saveViewError.textContent = err.message || "Failed to save view";
    dom.saveViewError.hidden = false;
  }
});

// Preview dialog
dom.previewCloseBtn.addEventListener("click", () => {
  dom.previewDialog.close();
});
dom.previewDialog.addEventListener("close", () => {
  revokePreviewURL();
  activePreviewItem = null;
});
dom.previewCopyShaBtn.addEventListener("click", () => {
  if (activePreviewItem) {
    copyText(activePreviewItem.sha256, "SHA-256 copied");
  }
});
dom.previewDownloadBtn.addEventListener("click", () => {
  if (activePreviewItem) {
    triggerBlobDownload(activePreviewItem);
  }
});

// Keyboard shortcuts
document.addEventListener("keydown", (e) => {
  if (e.key === "/" && !e.metaKey && !e.ctrlKey && !e.altKey) {
    const tag = document.activeElement && document.activeElement.tagName;
    if (tag !== "INPUT" && tag !== "TEXTAREA" && tag !== "SELECT") {
      e.preventDefault();
      dom.searchInput.focus();
      dom.searchInput.select();
    }
  } else if (e.key === "Escape") {
    if (!dom.previewDialog.open && !dom.authDialog.open && !dom.saveViewDialog.open) {
      if (store.getState().selectedId) {
        loadRecordingDetail("");
      }
    }
  }
});

window.addEventListener("resize", () => {
  if (store.getState().selectedId) {
    dom.inspectorBackdrop.hidden = window.innerWidth > 1160;
  }
});

// Boot
initTheme();
render(store.getState());
connectAndLoad();
