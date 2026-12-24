const PASTEL_PALETTE = [
  { bg: "#f8bed7", fg: "#5c2742" }, // blossom pink
  { bg: "#fbebda", fg: "#6e523c" }, // warm cream
  { bg: "#e8d2e1", fg: "#6b3859" }, // dusty mauve
  { bg: "#f2ded2", fg: "#754f3c" }, // soft peach
  { bg: "#ead6ea", fg: "#52366f" }, // plum mist
  { bg: "#f7d5e4", fg: "#86396e" }, // berry blush
  { bg: "#e6d8cc", fg: "#5e4633" }, // cocoa cream
  { bg: "#e4d8ee", fg: "#462e63" }, // royal mist
  { bg: "#f9e0d9", fg: "#8c3d59" }, // rose sand
  { bg: "#d9e1f2", fg: "#1d356d" }, // navy mist
];

export function paletteAt(idx) {
  return PASTEL_PALETTE[Math.abs(idx) % PASTEL_PALETTE.length];
}

export function appColor(name) {
  const key = (name || "unknown").toLowerCase();
  let hash = 0;
  for (let i = 0; i < key.length; i++) {
    hash = (hash * 31 + key.charCodeAt(i)) | 0;
  }
  return PASTEL_PALETTE[Math.abs(hash) % PASTEL_PALETTE.length];
}

export function createEl(tag, attrs = {}, children = []) {
  const el = document.createElement(tag);
  for (const [k, v] of Object.entries(attrs)) {
    if (v === undefined || v === null || v === false) continue;
    if (k === "class") el.className = v;
    else if (k === "text") el.textContent = v;
    else if (k.startsWith("on") && typeof v === "function") el.addEventListener(k.slice(2), v);
    else el.setAttribute(k, v === true ? "" : String(v));
  }
  for (const child of Array.isArray(children) ? children : [children]) {
    if (child === null || child === undefined || child === false) continue;
    el.append(typeof child === "string" ? document.createTextNode(child) : child);
  }
  return el;
}

export function makeAppBadge(appName) {
  if (!appName) return null;
  const c = appColor(appName);
  const badge = createEl("span", { class: "app-badge", text: appName });
  badge.style.background = c.bg;
  badge.style.color = c.fg;
  return badge;
}

// Safely renders server highlight strings containing only <mark>...</mark> markers.
export function renderHighlightNodes(target, highlightStr, fallbackText) {
  target.textContent = "";
  const source = highlightStr || fallbackText || "";
  if (!source) {
    target.textContent = "(No readable text detected)";
    return;
  }
  // Decode basic HTML entities from server output and emit real DOM nodes.
  const parser = new DOMParser();
  const doc = parser.parseFromString(`<div>${source}</div>`, "text/html");
  const container = doc.body.firstChild;
  if (!container) {
    target.textContent = fallbackText || "";
    return;
  }
  for (const node of container.childNodes) {
    if (node.nodeType === Node.TEXT_NODE) {
      target.append(document.createTextNode(node.textContent));
    } else if (node.nodeType === Node.ELEMENT_NODE && node.tagName === "MARK") {
      const m = document.createElement("mark");
      m.textContent = node.textContent;
      target.append(m);
    } else {
      target.append(document.createTextNode(node.textContent));
    }
  }
}

export function formatTime(iso) {
  if (!iso) return "";
  return new Date(iso).toLocaleString(undefined, {
    month: "short",
    day: "numeric",
    hour: "2-digit",
    minute: "2-digit",
  });
}

export function formatTimeFull(iso) {
  if (!iso) return "";
  return new Date(iso).toLocaleString(undefined, {
    weekday: "short",
    month: "short",
    day: "numeric",
    year: "numeric",
    hour: "2-digit",
    minute: "2-digit",
    second: "2-digit",
  });
}

export function formatRelative(iso) {
  if (!iso) return "";
  const diff = Math.round((Date.now() - new Date(iso).getTime()) / 1000);
  if (diff < 10) return "just now";
  if (diff < 60) return `${diff}s ago`;
  const m = Math.floor(diff / 60);
  if (m < 60) return `${m}m ago`;
  const h = Math.floor(m / 60);
  if (h < 24) return `${h}h ago`;
  const d = Math.floor(h / 24);
  if (d < 7) return `${d}d ago`;
  return new Date(iso).toLocaleDateString(undefined, { month: "short", day: "numeric" });
}

export function formatDayLabel(dayStr) {
  const today = toLocalDay(new Date());
  const y = new Date();
  y.setDate(y.getDate() - 1);
  if (dayStr === today) return "Today";
  if (dayStr === toLocalDay(y)) return "Yesterday";
  const [yr, mo, da] = dayStr.split("-").map(Number);
  return new Date(yr, mo - 1, da).toLocaleDateString(undefined, { month: "short", day: "numeric" });
}

export function toLocalDay(date) {
  const y = date.getFullYear();
  const m = String(date.getMonth() + 1).padStart(2, "0");
  const d = String(date.getDate()).padStart(2, "0");
  return `${y}-${m}-${d}`;
}

export function formatBytes(bytes) {
  if (!bytes || bytes <= 0) return "0 B";
  const units = ["B", "KB", "MB", "GB", "TB"];
  const idx = Math.min(units.length - 1, Math.floor(Math.log(bytes) / Math.log(1024)));
  const val = bytes / Math.pow(1024, idx);
  return `${val >= 10 || idx === 0 ? val.toFixed(0) : val.toFixed(1)} ${units[idx]}`;
}

export function rangeToISO(range) {
  const now = new Date();
  if (range === "hour") {
    return { from: new Date(now.getTime() - 3600 * 1000).toISOString(), to: "" };
  }
  if (range === "today") {
    const start = new Date(now.getFullYear(), now.getMonth(), now.getDate());
    return { from: start.toISOString(), to: "" };
  }
  if (range === "yesterday") {
    const start = new Date(now.getFullYear(), now.getMonth(), now.getDate() - 1);
    const end = new Date(now.getFullYear(), now.getMonth(), now.getDate() - 1, 23, 59, 59, 999);
    return { from: start.toISOString(), to: end.toISOString() };
  }
  if (range === "week") {
    const start = new Date(now.getTime() - 7 * 86400 * 1000);
    return { from: start.toISOString(), to: "" };
  }
  return { from: "", to: "" };
}

export function toast(message, kind = "info") {
  const stack = document.getElementById("toast-stack");
  if (!stack) return;
  const el = createEl("div", { class: `toast ${kind}`, text: message });
  stack.append(el);
  setTimeout(() => {
    el.style.opacity = "0";
    el.style.transition = "opacity 220ms ease";
    setTimeout(() => el.remove(), 240);
  }, 2600);
}

export function emptyStateEl(title, body, iconSvg) {
  const art = createEl("div", { class: "empty-art" });
  art.innerHTML = iconSvg;
  return createEl("div", { class: "empty-state" }, [
    art,
    createEl("h2", { text: title }),
    createEl("p", { text: body }),
  ]);
}
