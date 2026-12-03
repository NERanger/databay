export const PAGE_LIMIT = 50;

export function createEmptyFilter() {
  return {
    query: "",
    quality: "",
    source: "",
    device: "",
    tags: [],
    include_broken: false,
    has_artifact_kind: "",
    has_event_kind: "",
    min_duration_s: "",
    max_duration_s: "",
    metrics: [],
    view: "",
    offset: 0,
  };
}

export function readFilterFromURL(searchStr = window.location.search) {
  const params = new URLSearchParams(searchStr);
  const filter = createEmptyFilter();
  filter.query = params.get("q") || "";
  filter.quality = params.get("quality") || "";
  filter.source = params.get("source") || "";
  filter.device = params.get("device") || "";
  filter.tags = params.getAll("tag").filter(Boolean);
  filter.include_broken = params.get("include_broken") === "1" || params.get("include_broken") === "true";
  filter.has_artifact_kind = params.get("has_artifact_kind") || "";
  filter.has_event_kind = params.get("has_event_kind") || "";
  filter.min_duration_s = params.get("min_duration_s") || "";
  filter.max_duration_s = params.get("max_duration_s") || "";
  filter.metrics = params.getAll("metric").filter(Boolean);
  filter.view = params.get("view") || "";

  return {
    filter,
    selectedId: params.get("selected") || "",
  };
}

export function writeStateToURL(state) {
  const params = new URLSearchParams();
  const f = state.filter;
  if (f.view) params.set("view", f.view);
  if (f.query) params.set("q", f.query);
  if (f.quality) params.set("quality", f.quality);
  if (f.source) params.set("source", f.source);
  if (f.device) params.set("device", f.device);
  for (const t of f.tags) {
    params.append("tag", t);
  }
  if (f.include_broken) params.set("include_broken", "1");
  if (f.has_artifact_kind) params.set("has_artifact_kind", f.has_artifact_kind);
  if (f.has_event_kind) params.set("has_event_kind", f.has_event_kind);
  if (f.min_duration_s !== "") params.set("min_duration_s", String(f.min_duration_s));
  if (f.max_duration_s !== "") params.set("max_duration_s", String(f.max_duration_s));
  for (const m of f.metrics) {
    params.append("metric", m);
  }
  if (state.selectedId) params.set("selected", state.selectedId);

  const qs = params.toString();
  const nextURL = `${window.location.pathname}${qs ? "?" + qs : ""}`;
  window.history.replaceState(null, "", nextURL);
}

export function hasActiveFilters(filter) {
  return Boolean(
    filter.view ||
      filter.query ||
      filter.quality ||
      filter.source ||
      filter.device ||
      filter.tags.length > 0 ||
      filter.include_broken ||
      filter.has_artifact_kind ||
      filter.has_event_kind ||
      filter.min_duration_s !== "" ||
      filter.max_duration_s !== "" ||
      filter.metrics.length > 0
  );
}

export function createStore(initialState) {
  let state = initialState;
  const listeners = new Set();

  return {
    getState() {
      return state;
    },
    setState(updater) {
      const next = typeof updater === "function" ? updater(state) : { ...state, ...updater };
      state = next;
      for (const listener of listeners) {
        listener(state);
      }
    },
    subscribe(listener) {
      listeners.add(listener);
      return () => listeners.delete(listener);
    },
  };
}
