export class ApiError extends Error {
  constructor(status, message) {
    super(message);
    this.name = "ApiError";
    this.status = status;
  }
}

export class DatabayAPI {
  constructor({ onRole, onUnauthorized } = {}) {
    this.token = "";
    this.onRole = onRole || (() => {});
    this.onUnauthorized = onUnauthorized || (() => {});
  }

  setToken(token) {
    this.token = (token || "").trim();
  }

  getToken() {
    return this.token;
  }

  async request(path, { method = "GET", body, headers = {}, signal } = {}) {
    const reqHeaders = new Headers(headers);
    if (this.token) {
      reqHeaders.set("Authorization", `Bearer ${this.token}`);
    }
    let payload = body;
    if (body !== undefined && typeof body !== "string" && !(body instanceof Blob)) {
      reqHeaders.set("Content-Type", "application/json");
      payload = JSON.stringify(body);
    }

    const resp = await fetch(path, {
      method,
      headers: reqHeaders,
      body: payload,
      signal,
    });

    const roleHeader = resp.headers.get("X-Databay-Role");
    if (roleHeader === "read" || roleHeader === "write") {
      this.onRole(roleHeader);
    }

    if (resp.status === 401) {
      this.onUnauthorized();
      throw new ApiError(401, "Authentication required or invalid bearer token");
    }

    if (!resp.ok) {
      let msg = `Request failed (${resp.status})`;
      try {
        const errData = await resp.json();
        if (errData && errData.error) {
          msg = errData.error;
        }
      } catch {
        // Keep fallback HTTP status message.
      }
      throw new ApiError(resp.status, msg);
    }

    return resp;
  }

  async stats() {
    const resp = await this.request("/api/v1/stats");
    return resp.json();
  }

  async listViews() {
    const resp = await this.request("/api/v1/views");
    const data = await resp.json();
    return Array.isArray(data.views) ? data.views : [];
  }

  async saveView(name, payload) {
    const resp = await this.request(`/api/v1/views/${encodeURIComponent(name)}`, {
      method: "PUT",
      body: payload,
    });
    return resp.json();
  }

  async listRecordings(filter, signal) {
    const qs = buildRecordingsQuery(filter);
    const resp = await this.request(`/api/v1/recordings${qs ? "?" + qs : ""}`, { signal });
    const data = await resp.json();
    return Array.isArray(data.recordings) ? data.recordings : [];
  }

  async getRecording(id, signal) {
    const resp = await this.request(`/api/v1/recordings/${encodeURIComponent(id)}`, { signal });
    return resp.json();
  }

  async annotateRecording(id, patch) {
    const resp = await this.request(`/api/v1/recordings/${encodeURIComponent(id)}`, {
      method: "PATCH",
      body: patch,
    });
    return resp.json();
  }

  async addEvent(id, payload) {
    const resp = await this.request(`/api/v1/recordings/${encodeURIComponent(id)}/events`, {
      method: "POST",
      body: payload,
    });
    return resp.json();
  }

  async fetchBlob(sha256, signal) {
    const resp = await this.request(`/api/v1/blobs/${encodeURIComponent(sha256)}`, { signal });
    return resp.blob();
  }
}

export function buildRecordingsQuery(filter) {
  const params = new URLSearchParams();
  if (filter.view) {
    params.set("view", filter.view);
  }
  if (filter.query) {
    params.set("query", filter.query);
  }
  if (filter.quality) {
    params.set("quality", filter.quality);
  }
  if (filter.source) {
    params.set("source", filter.source);
  }
  if (filter.device) {
    params.set("device", filter.device);
  }
  for (const tag of filter.tags || []) {
    if (tag) {
      params.append("tag", tag);
    }
  }
  if (filter.include_broken) {
    params.set("include_broken", "true");
  }
  if (filter.has_artifact_kind) {
    params.set("has_artifact_kind", filter.has_artifact_kind);
  }
  if (filter.has_event_kind) {
    params.set("has_event_kind", filter.has_event_kind);
  }
  if (filter.min_duration_s !== "" && filter.min_duration_s !== null && filter.min_duration_s !== undefined) {
    params.set("min_duration_s", String(filter.min_duration_s));
  }
  if (filter.max_duration_s !== "" && filter.max_duration_s !== null && filter.max_duration_s !== undefined) {
    params.set("max_duration_s", String(filter.max_duration_s));
  }
  for (const metricExpr of filter.metrics || []) {
    if (metricExpr) {
      params.append("metric", metricExpr);
    }
  }
  if (filter.limit) {
    params.set("limit", String(filter.limit));
  }
  if (filter.offset > 0) {
    params.set("offset", String(filter.offset));
  }
  return params.toString();
}

export function parseMetricExpr(expr) {
  const ops = [">=", "<=", "!=", "=", ">", "<"];
  for (const op of ops) {
    const idx = expr.indexOf(op);
    if (idx > 0) {
      const key = expr.slice(0, idx).trim();
      const valRaw = expr.slice(idx + op.length).trim();
      const value = Number(valRaw);
      if (key && valRaw !== "" && Number.isFinite(value)) {
        return { key, op, value };
      }
      return null;
    }
  }
  return null;
}

export function toSavedViewFilter(filter) {
  const out = {};
  if (filter.query) out.query = filter.query;
  if (filter.tags && filter.tags.length > 0) out.tags = [...filter.tags];
  if (filter.source) out.source = filter.source;
  if (filter.device) out.device = filter.device;
  if (filter.quality) out.quality = filter.quality;
  if (filter.include_broken) out.include_broken = true;
  if (filter.has_artifact_kind) out.has_artifact_kind = filter.has_artifact_kind;
  if (filter.has_event_kind) out.has_event_kind = filter.has_event_kind;
  if (filter.min_duration_s !== "" && filter.min_duration_s !== null) {
    const minVal = Number(filter.min_duration_s);
    if (Number.isFinite(minVal)) out.min_duration_s = minVal;
  }
  if (filter.max_duration_s !== "" && filter.max_duration_s !== null) {
    const maxVal = Number(filter.max_duration_s);
    if (Number.isFinite(maxVal)) out.max_duration_s = maxVal;
  }
  const metricFilters = (filter.metrics || []).map(parseMetricExpr).filter(Boolean);
  if (metricFilters.length > 0) {
    out.metric_filters = metricFilters;
  }
  return out;
}
