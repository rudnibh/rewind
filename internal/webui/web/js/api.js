async function request(path, options = {}) {
  const res = await fetch(path, {
    headers: options.body ? { "Content-Type": "application/json" } : undefined,
    ...options,
  });
  if (!res.ok) {
    let msg = `Request failed (${res.status})`;
    try {
      const err = await res.json();
      if (err && err.error) msg = err.error;
    } catch (_) {
      // keep default message
    }
    throw new Error(msg);
  }
  return res.json();
}

export const api = {
  health: () => request("/api/health"),

  search: ({ q = "", app = "", from = "", to = "", sort = "relevance", limit = 48, offset = 0 } = {}) => {
    const p = new URLSearchParams();
    if (q) p.set("q", q);
    if (app) p.set("app", app);
    if (from) p.set("from", from);
    if (to) p.set("to", to);
    if (sort) p.set("sort", sort);
    p.set("limit", String(limit));
    p.set("offset", String(offset));
    return request(`/api/search?${p}`);
  },

  timeline: ({ day = "", app = "", limit = 200, offset = 0 } = {}) => {
    const p = new URLSearchParams();
    if (day) p.set("day", day);
    if (app) p.set("app", app);
    p.set("limit", String(limit));
    p.set("offset", String(offset));
    return request(`/api/timeline?${p}`);
  },

  getFrame: (id) => request(`/api/frames/${encodeURIComponent(id)}`),
  deleteFrame: (id) => request(`/api/frames/${encodeURIComponent(id)}`, { method: "DELETE" }),

  pause: () => request("/api/capture/pause", { method: "POST" }),
  resume: () => request("/api/capture/resume", { method: "POST" }),

  stats: () => request("/api/stats"),
  getSettings: () => request("/api/settings"),
  updateSettings: (payload) =>
    request("/api/settings", { method: "PATCH", body: JSON.stringify(payload) }),

  prune: (payload = {}) =>
    request("/api/prune", { method: "POST", body: JSON.stringify(payload) }),
};

export function frameImageUrl(id, thumb = false) {
  return `/api/frames/${encodeURIComponent(id)}/image${thumb ? "?thumb=1" : ""}`;
}
