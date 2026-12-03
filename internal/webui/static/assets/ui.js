import { hasActiveFilters } from "./state.js";

export const QUALITIES = ["", "gold", "usable", "noisy", "broken"];
export const MAX_TEXT_PREVIEW_BYTES = 1 * 1024 * 1024;
export const MAX_IMAGE_PREVIEW_BYTES = 20 * 1024 * 1024;
export const MAX_MEDIA_PREVIEW_BYTES = 50 * 1024 * 1024;
export const LARGE_DOWNLOAD_BYTES = 50 * 1024 * 1024;

export function el(tag, attrs = {}, ...children) {
  const node = document.createElement(tag);
  for (const [key, val] of Object.entries(attrs || {})) {
    if (val === undefined || val === null || val === false) {
      continue;
    }
    if (key === "className") {
      node.className = val;
    } else if (key === "dataset") {
      for (const [dk, dv] of Object.entries(val)) {
        if (dv !== undefined && dv !== null) {
          node.dataset[dk] = String(dv);
        }
      }
    } else if (key.startsWith("on") && typeof val === "function") {
      node.addEventListener(key.slice(2).toLowerCase(), val);
    } else if (val === true) {
      node.setAttribute(key, "");
    } else {
      node.setAttribute(key, String(val));
    }
  }
  for (const child of children.flat()) {
    if (child === undefined || child === null || child === false) {
      continue;
    }
    if (child instanceof Node) {
      node.appendChild(child);
    } else {
      node.appendChild(document.createTextNode(String(child)));
    }
  }
  return node;
}

export function clear(node) {
  while (node.firstChild) {
    node.removeChild(node.firstChild);
  }
}

export function formatBytes(bytes) {
  const n = Number(bytes || 0);
  if (!Number.isFinite(n) || n <= 0) return "0 B";
  const units = ["B", "KiB", "MiB", "GiB", "TiB"];
  let idx = 0;
  let val = n;
  while (val >= 1024 && idx < units.length - 1) {
    val /= 1024;
    idx += 1;
  }
  return idx === 0 ? `${Math.round(val)} B` : `${val.toFixed(val >= 10 ? 1 : 2)} ${units[idx]}`;
}

export function formatDuration(sec) {
  if (sec === undefined || sec === null) return "—";
  const s = Number(sec);
  if (!Number.isFinite(s)) return "—";
  if (s < 60) return `${s.toFixed(s >= 10 ? 1 : 2)}s`;
  const m = Math.floor(s / 60);
  const rem = s - m * 60;
  if (m < 60) return `${m}m ${rem.toFixed(0).padStart(2, "0")}s`;
  const h = Math.floor(m / 60);
  const rm = m % 60;
  return `${h}h ${String(rm).padStart(2, "0")}m`;
}

export function formatTimestamp(ts) {
  if (!ts) return "—";
  const d = new Date(ts);
  if (Number.isNaN(d.getTime())) return ts;
  return d.toISOString().replace("T", " ").slice(0, 19) + " UTC";
}

export function shortDigest(sha) {
  if (!sha) return "—";
  return sha.length > 12 ? sha.slice(0, 12) : sha;
}

export function classifyPreview(filename, contentType, sizeBytes) {
  const name = (filename || "").toLowerCase();
  const ext = name.includes(".") ? name.slice(name.lastIndexOf(".") + 1) : "";
  const ct = (contentType || "").toLowerCase();

  const imageExts = new Set(["png", "jpg", "jpeg", "gif", "webp", "bmp", "ico", "svg"]);
  const textExts = new Set(["txt", "log", "json", "jsonl", "csv", "tsv", "yaml", "yml", "toml", "md", "xml", "ini", "conf", "py", "go", "js", "ts"]);
  const videoExts = new Set(["mp4", "webm", "mov", "m4v"]);
  const audioExts = new Set(["mp3", "wav", "ogg", "flac", "m4a"]);

  if (ct.startsWith("image/") || imageExts.has(ext)) {
    return {
      kind: "image",
      ext,
      supported: sizeBytes <= MAX_IMAGE_PREVIEW_BYTES,
      reason: sizeBytes > MAX_IMAGE_PREVIEW_BYTES ? "Image exceeds 20 MiB browser preview limit" : "",
    };
  }
  if (ct.startsWith("text/") || ct === "application/json" || textExts.has(ext)) {
    return {
      kind: "text",
      ext,
      supported: sizeBytes <= MAX_TEXT_PREVIEW_BYTES,
      reason: sizeBytes > MAX_TEXT_PREVIEW_BYTES ? "Text file exceeds 1 MiB browser preview limit" : "",
    };
  }
  if (ct.startsWith("video/") || videoExts.has(ext)) {
    return {
      kind: "video",
      ext,
      supported: sizeBytes <= MAX_MEDIA_PREVIEW_BYTES,
      reason: sizeBytes > MAX_MEDIA_PREVIEW_BYTES ? "Video exceeds 50 MiB browser preview limit" : "",
    };
  }
  if (ct.startsWith("audio/") || audioExts.has(ext)) {
    return {
      kind: "audio",
      ext,
      supported: sizeBytes <= MAX_MEDIA_PREVIEW_BYTES,
      reason: sizeBytes > MAX_MEDIA_PREVIEW_BYTES ? "Audio exceeds 50 MiB browser preview limit" : "",
    };
  }
  return {
    kind: "binary",
    ext,
    supported: false,
    reason: "Binary format has no built-in browser preview",
  };
}

export function renderQualityPills(container, activeQuality, onSelect) {
  clear(container);
  for (const q of QUALITIES) {
    const label = q === "" ? "All" : q;
    const btn = el(
      "button",
      {
        type: "button",
        className: `pill-btn${activeQuality === q ? " active" : ""}`,
        "aria-pressed": activeQuality === q ? "true" : "false",
        onClick: () => onSelect(q),
      },
      label
    );
    container.appendChild(btn);
  }
}

export function renderStats(container, stats, mode, onToggleUnannotated) {
  clear(container);
  if (!stats) {
    for (let i = 0; i < 4; i += 1) {
      container.appendChild(
        el("div", { className: "stat-tile" }, el("span", { className: "skeleton-line short" }), el("span", { className: "skeleton-line med" }))
      );
    }
    return;
  }

  const unannotatedCount = Array.isArray(stats.unannotated_ids) ? stats.unannotated_ids.length : 0;

  container.appendChild(
    el("div", { className: "stat-tile" }, el("span", { className: "stat-value" }, stats.total_recordings ?? 0), el("span", { className: "stat-label" }, "Recordings"))
  );
  container.appendChild(
    el("div", { className: "stat-tile" }, el("span", { className: "stat-value" }, formatBytes(stats.total_bytes)), el("span", { className: "stat-label" }, "Total size"))
  );
  container.appendChild(
    el("div", { className: "stat-tile" }, el("span", { className: "stat-value" }, stats.unique_blobs ?? 0), el("span", { className: "stat-label" }, "Unique blobs"))
  );
  container.appendChild(
    el(
      "button",
      {
        type: "button",
        className: `stat-tile${mode === "unannotated" ? " active" : ""}`,
        title: "Show recordings without summary or tags",
        onClick: onToggleUnannotated,
      },
      el("span", { className: "stat-value" }, unannotatedCount),
      el("span", { className: "stat-label" }, "Unannotated")
    )
  );
}

export function renderViews(container, views, activeView, onSelectView) {
  clear(container);
  container.appendChild(
    el(
      "button",
      {
        type: "button",
        className: `facet-item${!activeView ? " active" : ""}`,
        onClick: () => onSelectView(""),
      },
      el("span", { className: "facet-name" }, "All recordings")
    )
  );
  if (!views || views.length === 0) {
    return;
  }
  for (const v of views) {
    container.appendChild(
      el(
        "button",
        {
          type: "button",
          className: `facet-item${activeView === v.name ? " active" : ""}`,
          title: v.description || v.name,
          onClick: () => onSelectView(v.name),
        },
        el("span", { className: "facet-name" }, v.name)
      )
    );
  }
}

export function renderMapFacet(container, countsMap, activeValue, emptyText, onSelect) {
  clear(container);
  const entries = Object.entries(countsMap || {}).sort((a, b) => b[1] - a[1] || a[0].localeCompare(b[0]));
  if (entries.length === 0) {
    container.appendChild(el("p", { className: "muted-note" }, emptyText));
    return;
  }
  for (const [key, count] of entries.slice(0, 12)) {
    const isActive = activeValue === key;
    container.appendChild(
      el(
        "button",
        {
          type: "button",
          className: `facet-item${isActive ? " active" : ""}`,
          onClick: () => onSelect(isActive ? "" : key),
        },
        el("span", { className: "facet-name" }, key),
        el("span", { className: "facet-count" }, count)
      )
    );
  }
}

export function renderTagFacet(container, tagMap, activeTags, onToggleTag) {
  clear(container);
  const entries = Object.entries(tagMap || {}).sort((a, b) => b[1] - a[1] || a[0].localeCompare(b[0]));
  if (entries.length === 0) {
    container.appendChild(el("p", { className: "muted-note" }, "No tags yet"));
    return;
  }
  const activeSet = new Set(activeTags || []);
  for (const [tag, count] of entries.slice(0, 20)) {
    const active = activeSet.has(tag);
    container.appendChild(
      el(
        "button",
        {
          type: "button",
          className: `tag-chip${active ? " active" : ""}`,
          onClick: () => onToggleTag(tag),
        },
        tag,
        el("span", { className: "facet-count" }, count)
      )
    );
  }
}

export function renderActiveChips(container, filter, onRemove) {
  clear(container);
  const chips = [];
  if (filter.view) chips.push({ key: "view", value: filter.view, label: `view: ${filter.view}` });
  if (filter.query) chips.push({ key: "query", value: filter.query, label: `search: ${filter.query}` });
  if (filter.quality) chips.push({ key: "quality", value: filter.quality, label: `quality: ${filter.quality}` });
  if (filter.source) chips.push({ key: "source", value: filter.source, label: `source: ${filter.source}` });
  if (filter.device) chips.push({ key: "device", value: filter.device, label: `device: ${filter.device}` });
  for (const t of filter.tags) {
    chips.push({ key: "tag", value: t, label: `tag: ${t}` });
  }
  if (filter.include_broken) chips.push({ key: "include_broken", value: true, label: "include broken" });
  if (filter.has_artifact_kind) chips.push({ key: "has_artifact_kind", value: filter.has_artifact_kind, label: `artifact: ${filter.has_artifact_kind}` });
  if (filter.has_event_kind) chips.push({ key: "has_event_kind", value: filter.has_event_kind, label: `event: ${filter.has_event_kind}` });
  if (filter.min_duration_s !== "") chips.push({ key: "min_duration_s", value: filter.min_duration_s, label: `min_s: ${filter.min_duration_s}` });
  if (filter.max_duration_s !== "") chips.push({ key: "max_duration_s", value: filter.max_duration_s, label: `max_s: ${filter.max_duration_s}` });
  for (const m of filter.metrics) {
    chips.push({ key: "metric", value: m, label: `metric: ${m}` });
  }

  container.hidden = chips.length === 0;
  for (const chip of chips) {
    container.appendChild(
      el(
        "span",
        { className: "filter-chip" },
        chip.label,
        el(
          "button",
          {
            type: "button",
            className: "filter-chip-remove",
            "aria-label": `Remove ${chip.label}`,
            onClick: () => onRemove(chip.key, chip.value),
          },
          "x"
        )
      )
    );
  }
}

export function renderCatalogList(container, state, handlers) {
  clear(container);

  if (state.auth.status !== "authenticated") {
    container.appendChild(
      el(
        "div",
        { className: "empty-state" },
        el("p", { className: "empty-title" }, "Authentication required"),
        el("p", { className: "empty-desc" }, "Connect with a read or write bearer token to browse the vault."),
        el("button", { type: "button", className: "btn btn-primary", onClick: handlers.onOpenAuth }, "Enter token")
      )
    );
    return;
  }

  if (state.mode === "unannotated") {
    const ids = (state.stats && state.stats.unannotated_ids) || [];
    if (ids.length === 0) {
      container.appendChild(
        el(
          "div",
          { className: "empty-state" },
          el("p", { className: "empty-title" }, "All recordings are annotated"),
          el("p", { className: "empty-desc" }, "Every recording in this catalog has a summary or at least one tag."),
          el("button", { type: "button", className: "btn btn-secondary", onClick: handlers.onExitUnannotated }, "Back to catalog")
        )
      );
      return;
    }
    for (const id of ids) {
      container.appendChild(
        el(
          "button",
          {
            type: "button",
            className: `rec-row${state.selectedId === id ? " selected" : ""}`,
            onClick: () => handlers.onSelectRecording(id),
          },
          el(
            "div",
            { className: "rec-row-top" },
            el("span", { className: "rec-id" }, id),
            el("span", { className: "rec-meta-right" }, "needs summary or tag")
          )
        )
      );
    }
    return;
  }

  if (state.listStatus === "loading") {
    for (let i = 0; i < 6; i += 1) {
      container.appendChild(
        el(
          "div",
          { className: "skeleton-row" },
          el("span", { className: "skeleton-line short" }),
          el("span", { className: "skeleton-line med" })
        )
      );
    }
    return;
  }

  if (state.listStatus === "error") {
    container.appendChild(
      el(
        "div",
        { className: "error-banner" },
        el("span", {}, state.listError || "Failed to load recordings."),
        el("button", { type: "button", className: "btn btn-secondary btn-sm", onClick: handlers.onRetryList }, "Retry")
      )
    );
    return;
  }

  const recordings = state.recordings || [];
  if (recordings.length === 0) {
    if (hasActiveFilters(state.filter)) {
      container.appendChild(
        el(
          "div",
          { className: "empty-state" },
          el("p", { className: "empty-title" }, "No matching recordings"),
          el("p", { className: "empty-desc" }, "Adjust your search query or active filters to see recordings."),
          el("button", { type: "button", className: "btn btn-secondary", onClick: handlers.onClearFilters }, "Clear all filters")
        )
      );
    } else {
      container.appendChild(
        el(
          "div",
          { className: "empty-state" },
          el("p", { className: "empty-title" }, "This vault has no recordings yet"),
          el("p", { className: "empty-desc" }, "Push a local directory of files using the CLI to populate the catalog."),
          el("pre", { className: "code-snippet" }, "databay push ./session_dir --source field --device rig01 --tag demo")
        )
      );
    }
    return;
  }

  for (const rec of recordings) {
    const files = rec.files || [];
    const totalBytes = files.reduce((acc, f) => acc + (f.size_bytes || 0), 0);
    const attrs = [];
    if (rec.source) attrs.push(`source: ${rec.source}`);
    if (rec.device) attrs.push(`device: ${rec.device}`);
    attrs.push(`${files.length} file${files.length === 1 ? "" : "s"} (${formatBytes(totalBytes)})`);
    if (rec.created_at) attrs.push(formatTimestamp(rec.created_at));

    const tagsEl = el("div", { className: "rec-tags" });
    for (const t of rec.tags || []) {
      tagsEl.appendChild(el("span", { className: "tag-pill" }, t));
    }

    container.appendChild(
      el(
        "button",
        {
          type: "button",
          className: `rec-row${state.selectedId === rec.id ? " selected" : ""}`,
          onClick: () => handlers.onSelectRecording(rec.id),
        },
        el(
          "div",
          { className: "rec-row-top" },
          el(
            "div",
            { className: "rec-row-id-group" },
            el("span", { className: "rec-id" }, rec.id),
            el("span", { className: `badge badge-${rec.quality || "usable"}` }, rec.quality || "usable")
          ),
          el("div", { className: "rec-meta-right" }, el("span", {}, formatDuration(rec.duration_s)))
        ),
        el("p", { className: `rec-summary${rec.summary ? "" : " empty"}` }, rec.summary || "No summary"),
        el(
          "div",
          { className: "rec-row-bottom" },
          el("div", { className: "rec-attrs" }, attrs.join(" · ")),
          tagsEl
        )
      )
    );
  }
}

export function renderInspectorBody(container, state, handlers) {
  clear(container);
  if (!state.selectedId) return;

  if (state.detailStatus === "loading") {
    container.appendChild(
      el(
        "div",
        { className: "detail-section" },
        el("span", { className: "skeleton-line short" }),
        el("span", { className: "skeleton-line med" }),
        el("span", { className: "skeleton-line med" })
      )
    );
    return;
  }

  if (state.detailStatus === "error") {
    container.appendChild(
      el(
        "div",
        { className: "error-banner" },
        el("span", {}, state.detailError || "Failed to load recording details."),
        el("button", { type: "button", className: "btn btn-secondary btn-sm", onClick: handlers.onRetryDetail }, "Retry")
      )
    );
    return;
  }

  const rec = state.selectedRecording;
  if (!rec) return;

  const canWrite = state.auth.role === "write";
  if (state.inspectorTab === "overview") {
    renderOverviewTab(container, rec, canWrite, state.editingOverview, handlers);
  } else if (state.inspectorTab === "files") {
    renderFilesTab(container, rec, handlers);
  } else if (state.inspectorTab === "events") {
    renderEventsTab(container, rec, canWrite, handlers);
  } else if (state.inspectorTab === "facts") {
    renderFactsTab(container, rec, handlers);
  }
}

function renderOverviewTab(container, rec, canWrite, isEditing, handlers) {
  if (isEditing && canWrite) {
    renderEditOverviewForm(container, rec, handlers);
    return;
  }

  const summaryHead = el(
    "div",
    { className: "detail-section-head" },
    el("h3", { className: "detail-section-title" }, "Summary"),
    canWrite
      ? el(
          "button",
          {
            type: "button",
            className: "btn btn-secondary btn-sm",
            id: "edit-annotations-btn",
            onClick: handlers.onStartEditOverview,
          },
          "Edit annotations"
        )
      : null
  );
  container.appendChild(
    el(
      "section",
      { className: "detail-section" },
      summaryHead,
      el("p", { className: "summary-box" }, rec.summary || "No summary recorded.")
    )
  );

  const kv = el("div", { className: "kv-grid" });
  const rows = [
    ["Source", rec.source || "—"],
    ["Device", rec.device || "—"],
    ["Duration", formatDuration(rec.duration_s)],
    ["Captured", formatTimestamp(rec.captured_at)],
    ["Created", formatTimestamp(rec.created_at)],
    ["Updated", formatTimestamp(rec.updated_at)],
    ["Fingerprint", el("span", { className: "mono", title: rec.fingerprint }, shortDigest(rec.fingerprint))],
  ];
  for (const [k, v] of rows) {
    kv.appendChild(el("span", { className: "kv-key" }, k));
    kv.appendChild(el("span", { className: "kv-val" }, v));
  }
  container.appendChild(
    el("section", { className: "detail-section" }, el("h3", { className: "detail-section-title" }, "Properties"), kv)
  );

  const tagsWrap = el("div", { className: "tag-cloud" });
  if (rec.tags && rec.tags.length > 0) {
    for (const tag of rec.tags) {
      tagsWrap.appendChild(el("span", { className: "tag-pill" }, tag));
    }
  } else {
    tagsWrap.appendChild(el("span", { className: "muted-note" }, "No tags"));
  }
  container.appendChild(
    el("section", { className: "detail-section" }, el("h3", { className: "detail-section-title" }, "Tags"), tagsWrap)
  );

  const metricEntries = Object.entries(rec.metrics || {}).sort((a, b) => a[0].localeCompare(b[0]));
  const metricsSec = el("section", { className: "detail-section" }, el("h3", { className: "detail-section-title" }, "Metrics"));
  if (metricEntries.length === 0) {
    metricsSec.appendChild(el("p", { className: "muted-note" }, "No numeric metrics"));
  } else {
    const tbody = el("tbody");
    for (const [k, v] of metricEntries) {
      tbody.appendChild(el("tr", {}, el("td", { className: "mono" }, k), el("td", { className: "mono" }, String(v))));
    }
    metricsSec.appendChild(
      el("table", { className: "data-table" }, el("thead", {}, el("tr", {}, el("th", {}, "Key"), el("th", {}, "Value"))), tbody)
    );
  }
  container.appendChild(metricsSec);
}

function renderEditOverviewForm(container, rec, handlers) {
  const existingMetricsText = Object.entries(rec.metrics || {})
    .sort((a, b) => a[0].localeCompare(b[0]))
    .map(([k, v]) => `${k}=${v}`)
    .join("\n");

  const summaryInput = el("textarea", { id: "edit-summary", rows: "3" }, rec.summary || "");
  summaryInput.value = rec.summary || "";

  const qualitySelect = el(
    "select",
    { id: "edit-quality" },
    ["gold", "usable", "noisy", "broken"].map((q) => el("option", { value: q, selected: rec.quality === q }, q))
  );
  const sourceInput = el("input", { id: "edit-source", type: "text", value: rec.source || "" });
  const deviceInput = el("input", { id: "edit-device", type: "text", value: rec.device || "" });
  const tagsInput = el("input", { id: "edit-tags", type: "text", value: (rec.tags || []).join(", "), placeholder: "tag1, tag2" });
  const metricsInput = el("textarea", { id: "edit-metrics", rows: "4", className: "mono", placeholder: "fps=30\ndrop_rate=0.01" });
  metricsInput.value = existingMetricsText;
  const errEl = el("p", { className: "form-error", hidden: true });
  const submitBtn = el("button", { type: "submit", className: "btn btn-primary btn-sm" }, "Save changes");

  const form = el(
    "form",
    {
      className: "inline-form",
      onSubmit: async (ev) => {
        ev.preventDefault();
        errEl.hidden = true;
        const nextTags = tagsInput.value
          .split(",")
          .map((t) => t.trim())
          .filter(Boolean);
        const prevTags = new Set(rec.tags || []);
        const nextTagSet = new Set(nextTags);
        const add_tags = nextTags.filter((t) => !prevTags.has(t));
        const remove_tags = [...prevTags].filter((t) => !nextTagSet.has(t));

        const nextMetrics = {};
        const lines = metricsInput.value.split("\n");
        for (const rawLine of lines) {
          const line = rawLine.trim();
          if (!line) continue;
          const eq = line.indexOf("=");
          if (eq <= 0) {
            errEl.textContent = `Invalid metric line "${line}" (expected key=number)`;
            errEl.hidden = false;
            return;
          }
          const key = line.slice(0, eq).trim();
          const num = Number(line.slice(eq + 1).trim());
          if (!key || !Number.isFinite(num)) {
            errEl.textContent = `Invalid numeric metric value in "${line}"`;
            errEl.hidden = false;
            return;
          }
          nextMetrics[key] = num;
        }
        const prevMetrics = rec.metrics || {};
        const set_metrics = {};
        for (const [k, v] of Object.entries(nextMetrics)) {
          if (prevMetrics[k] !== v) {
            set_metrics[k] = v;
          }
        }
        const delete_metrics = Object.keys(prevMetrics).filter((k) => !(k in nextMetrics));

        submitBtn.disabled = true;
        try {
          await handlers.onSaveOverview(rec.id, {
            source: sourceInput.value.trim(),
            device: deviceInput.value.trim(),
            quality: qualitySelect.value,
            summary: summaryInput.value.trim(),
            add_tags,
            remove_tags,
            set_metrics,
            delete_metrics,
          });
        } catch (err) {
          errEl.textContent = err.message || "Failed to update annotations";
          errEl.hidden = false;
          submitBtn.disabled = false;
        }
      },
    },
    el("h3", { className: "detail-section-title" }, "Edit annotations"),
    el("label", { className: "field" }, el("span", { className: "field-label" }, "Summary"), summaryInput),
    el(
      "div",
      { className: "inline-form-grid" },
      el("label", { className: "field" }, el("span", { className: "field-label" }, "Quality"), qualitySelect),
      el("label", { className: "field" }, el("span", { className: "field-label" }, "Source"), sourceInput)
    ),
    el(
      "div",
      { className: "inline-form-grid" },
      el("label", { className: "field" }, el("span", { className: "field-label" }, "Device"), deviceInput),
      el("label", { className: "field" }, el("span", { className: "field-label" }, "Tags (comma-separated)"), tagsInput)
    ),
    el("label", { className: "field" }, el("span", { className: "field-label" }, "Metrics (key=value per line)"), metricsInput),
    errEl,
    el(
      "div",
      { className: "inline-form-actions" },
      el("button", { type: "button", className: "btn btn-secondary btn-sm", onClick: handlers.onCancelEditOverview }, "Cancel"),
      submitBtn
    )
  );
  container.appendChild(form);
}

function renderFilesTab(container, rec, handlers) {
  const files = rec.files || [];
  const filesSec = el("section", { className: "detail-section" }, el("h3", { className: "detail-section-title" }, `Files (${files.length})`));

  if (files.length === 0) {
    filesSec.appendChild(el("p", { className: "muted-note" }, "No files attached."));
  } else {
    for (const f of files) {
      const previewInfo = classifyPreview(f.filename, f.content_type, f.size_bytes);
      filesSec.appendChild(
        el(
          "div",
          { className: "file-item" },
          el(
            "div",
            { className: "file-item-top" },
            el("span", { className: "file-name" }, f.filename),
            el("span", { className: "badge badge-role" }, f.role || "file")
          ),
          el(
            "div",
            { className: "file-item-meta" },
            el(
              "span",
              { className: "mono" },
              `${formatBytes(f.size_bytes)} · ${shortDigest(f.sha256)}`
            ),
            el(
              "div",
              { className: "file-actions" },
              previewInfo.supported
                ? el(
                    "button",
                    {
                      type: "button",
                      className: "btn btn-secondary btn-sm",
                      onClick: () => handlers.onPreviewBlob({ ...f, recordingId: rec.id }),
                    },
                    "Preview"
                  )
                : null,
              el(
                "button",
                {
                  type: "button",
                  className: "btn btn-secondary btn-sm",
                  onClick: () => handlers.onDownloadBlob({ ...f, recordingId: rec.id }),
                },
                "Download"
              )
            )
          )
        )
      );
    }
  }
  container.appendChild(filesSec);

  const artifacts = rec.artifacts || [];
  const artSec = el("section", { className: "detail-section" }, el("h3", { className: "detail-section-title" }, `Artifacts (${artifacts.length})`));
  if (artifacts.length === 0) {
    artSec.appendChild(el("p", { className: "muted-note" }, "No derived artifacts registered."));
  } else {
    for (const a of artifacts) {
      const previewInfo = classifyPreview(a.name, "", a.size_bytes);
      artSec.appendChild(
        el(
          "div",
          { className: "file-item" },
          el(
            "div",
            { className: "file-item-top" },
            el("span", { className: "file-name" }, a.name),
            el("span", { className: "badge badge-role" }, a.kind)
          ),
          el(
            "div",
            { className: "file-item-meta" },
            el("span", { className: "mono" }, `${formatBytes(a.size_bytes)} · ${shortDigest(a.sha256)}`),
            el(
              "div",
              { className: "file-actions" },
              previewInfo.supported
                ? el(
                    "button",
                    {
                      type: "button",
                      className: "btn btn-secondary btn-sm",
                      onClick: () => handlers.onPreviewBlob({ filename: a.name, sha256: a.sha256, size_bytes: a.size_bytes, recordingId: rec.id }),
                    },
                    "Preview"
                  )
                : null,
              el(
                "button",
                {
                  type: "button",
                  className: "btn btn-secondary btn-sm",
                  onClick: () => handlers.onDownloadBlob({ filename: a.name, sha256: a.sha256, size_bytes: a.size_bytes, recordingId: rec.id }),
                },
                "Download"
              )
            )
          )
        )
      );
    }
  }
  container.appendChild(artSec);
}

function renderEventsTab(container, rec, canWrite, handlers) {
  const events = rec.events || [];

  if (rec.duration_s > 0 && events.some((e) => e.t_start_s !== undefined && e.t_start_s !== null)) {
    const bar = el("div", { className: "timeline-bar", title: `Duration: ${formatDuration(rec.duration_s)}` });
    for (const ev of events) {
      if (ev.t_start_s === undefined || ev.t_start_s === null) continue;
      const startPct = Math.max(0, Math.min(100, (ev.t_start_s / rec.duration_s) * 100));
      const endVal = ev.t_end_s !== undefined && ev.t_end_s !== null ? ev.t_end_s : ev.t_start_s;
      const widthPct = Math.max(1.2, Math.min(100 - startPct, ((endVal - ev.t_start_s) / rec.duration_s) * 100));
      const mark = el("span", {
        className: "timeline-mark",
        title: `${ev.kind}: ${ev.summary || ""} (${ev.t_start_s}s${ev.t_end_s != null ? "–" + ev.t_end_s + "s" : ""})`,
      });
      mark.style.left = `${startPct.toFixed(2)}%`;
      mark.style.width = `${widthPct.toFixed(2)}%`;
      bar.appendChild(mark);
    }
    container.appendChild(
      el("section", { className: "detail-section" }, el("h3", { className: "detail-section-title" }, "Timeline"), bar)
    );
  }

  const listSec = el("section", { className: "detail-section" }, el("h3", { className: "detail-section-title" }, `Events (${events.length})`));
  if (events.length === 0) {
    listSec.appendChild(el("p", { className: "muted-note" }, "No events recorded."));
  } else {
    for (const ev of events) {
      let timeLabel = "untimed";
      if (ev.t_start_s !== undefined && ev.t_start_s !== null) {
        timeLabel = ev.t_end_s !== undefined && ev.t_end_s !== null ? `${ev.t_start_s}s – ${ev.t_end_s}s` : `@ ${ev.t_start_s}s`;
      }
      listSec.appendChild(
        el(
          "div",
          { className: "event-card" },
          el(
            "div",
            { className: "event-head" },
            el("span", { className: "badge badge-role" }, ev.kind),
            el("span", { className: "event-time" }, timeLabel)
          ),
          ev.summary ? el("p", { className: "rec-summary" }, ev.summary) : null,
          ev.author ? el("span", { className: "muted-note" }, `author: ${ev.author}`) : null
        )
      );
    }
  }
  container.appendChild(listSec);

  if (canWrite) {
    const kindInput = el("input", { id: "event-kind", type: "text", required: true, placeholder: "e.g. anomaly, marker" });
    const authorInput = el("input", { id: "event-author", type: "text", placeholder: "operator" });
    const startInput = el("input", { id: "event-start", type: "number", step: "any", min: "0", placeholder: "1.0" });
    const endInput = el("input", { id: "event-end", type: "number", step: "any", min: "0", placeholder: "2.5" });
    const summaryInput = el("input", { id: "event-summary", type: "text", placeholder: "Describe what occurred" });
    const errEl = el("p", { className: "form-error", hidden: true });
    const submitBtn = el("button", { type: "submit", className: "btn btn-primary btn-sm" }, "Add event");

    const form = el(
      "form",
      {
        className: "inline-form",
        onSubmit: async (e) => {
          e.preventDefault();
          errEl.hidden = true;
          const kind = kindInput.value.trim();
          if (!kind) {
            errEl.textContent = "Event kind is required.";
            errEl.hidden = false;
            return;
          }
          const payload = {
            kind,
            summary: summaryInput.value.trim(),
          };
          if (authorInput.value.trim()) payload.author = authorInput.value.trim();
          if (startInput.value !== "") payload.t_start_s = Number(startInput.value);
          if (endInput.value !== "") payload.t_end_s = Number(endInput.value);
          if (payload.t_start_s !== undefined && payload.t_end_s !== undefined && payload.t_end_s < payload.t_start_s) {
            errEl.textContent = "End time must be greater than or equal to start time.";
            errEl.hidden = false;
            return;
          }
          submitBtn.disabled = true;
          try {
            await handlers.onAddEvent(rec.id, payload);
          } catch (err) {
            errEl.textContent = err.message || "Failed to add event";
            errEl.hidden = false;
            submitBtn.disabled = false;
          }
        },
      },
      el("h3", { className: "detail-section-title" }, "Add event"),
      el(
        "div",
        { className: "inline-form-grid" },
        el("label", { className: "field" }, el("span", { className: "field-label" }, "Kind"), kindInput),
        el("label", { className: "field" }, el("span", { className: "field-label" }, "Author (optional)"), authorInput)
      ),
      el(
        "div",
        { className: "inline-form-grid" },
        el("label", { className: "field" }, el("span", { className: "field-label" }, "Start (s)"), startInput),
        el("label", { className: "field" }, el("span", { className: "field-label" }, "End (s)"), endInput)
      ),
      el("label", { className: "field" }, el("span", { className: "field-label" }, "Summary"), summaryInput),
      errEl,
      el("div", { className: "inline-form-actions" }, submitBtn)
    );
    container.appendChild(form);
  }
}

function renderFactsTab(container, rec, handlers) {
  const factsJSON = JSON.stringify(rec.facts || {}, null, 2);
  const metaJSON = JSON.stringify(rec.metadata || {}, null, 2);

  container.appendChild(
    el(
      "section",
      { className: "detail-section" },
      el(
        "div",
        { className: "detail-section-head" },
        el("h3", { className: "detail-section-title" }, "Facts"),
        el(
          "button",
          {
            type: "button",
            className: "btn btn-secondary btn-sm",
            onClick: () => handlers.onCopyText(factsJSON, "Facts JSON copied"),
          },
          "Copy"
        )
      ),
      el("pre", { className: "code-box" }, factsJSON)
    )
  );

  container.appendChild(
    el(
      "section",
      { className: "detail-section" },
      el(
        "div",
        { className: "detail-section-head" },
        el("h3", { className: "detail-section-title" }, "Metadata"),
        el(
          "button",
          {
            type: "button",
            className: "btn btn-secondary btn-sm",
            onClick: () => handlers.onCopyText(metaJSON, "Metadata JSON copied"),
          },
          "Copy"
        )
      ),
      el("pre", { className: "code-box" }, metaJSON)
    )
  );

  if (rec.inspector_version) {
    container.appendChild(
      el(
        "section",
        { className: "detail-section" },
        el("h3", { className: "detail-section-title" }, "Inspector"),
        el("p", { className: "muted-note mono" }, rec.inspector_version)
      )
    );
  }
}
