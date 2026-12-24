import { api, frameImageUrl } from "./api.js";
import {
  createEl,
  emptyStateEl,
  formatBytes,
  formatDayLabel,
  formatRelative,
  formatTime,
  formatTimeFull,
  makeAppBadge,
  paletteAt,
  rangeToISO,
  renderHighlightNodes,
  toast,
} from "./utils.js";

const ICONS = {
  search: `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><circle cx="11" cy="11" r="7"/><path d="m20 20-3.5-3.5"/></svg>`,
  clock: `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><circle cx="12" cy="12" r="9"/><path d="M12 7v5l3 2"/></svg>`,
  inbox: `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><polyline points="22 12 16 12 14 15 10 15 8 12 2 12"/><path d="M5.45 5.11 2 12v6a2 2 0 0 0 2 2h16a2 2 0 0 0 2-2v-6l-3.45-6.89A2 2 0 0 0 16.76 4H7.24a2 2 0 0 0-1.79 1.11z"/></svg>`,
  play: `<svg viewBox="0 0 24 24" fill="currentColor" width="14" height="14"><polygon points="6,4 20,12 6,20"/></svg>`,
  pause: `<svg viewBox="0 0 24 24" fill="currentColor" width="14" height="14"><rect x="6" y="4" width="4" height="16" rx="1"/><rect x="14" y="4" width="4" height="16" rx="1"/></svg>`,
};

const state = {
  view: "search",
  query: "",
  range: "all",
  app: "",
  sort: "relevance",
  searchFrames: [],
  timelineFrames: [],
  timelineDays: [],
  timelineBuckets: [],
  timelineDay: "",
  timelineIdx: 0,
  playing: false,
  playTimer: null,
  showOCR: true,
  paused: false,
  modalList: [],
  modalIdx: -1,
  modalZoom: false,
  debounceTimer: null,
  settingsDraft: null,
};

// DOM references
const queryInput = document.getElementById("query-input");
const searchForm = document.getElementById("search-form");
const searchMeta = document.getElementById("search-meta");
const searchContent = document.getElementById("search-content");
const filterApp = document.getElementById("filter-app");
const filterSort = document.getElementById("filter-sort");
const captureToggle = document.getElementById("capture-toggle");
const captureLabel = document.getElementById("capture-label");

const frameModal = document.getElementById("frame-modal");
const modalTitle = document.getElementById("modal-title");
const modalBadges = document.getElementById("modal-badges");
const modalImg = document.getElementById("modal-img");
const modalImgPane = document.getElementById("modal-image-pane");
const modalOcr = document.getElementById("modal-ocr");
const modalDownload = document.getElementById("modal-download");
const shortcutsModal = document.getElementById("shortcuts-modal");

// Theme initialization
function applyTheme(theme) {
  document.documentElement.setAttribute("data-theme", theme);
  localStorage.setItem("rewind-theme", theme);
}
applyTheme(localStorage.getItem("rewind-theme") || "light");

document.getElementById("theme-toggle").addEventListener("click", () => {
  const cur = document.documentElement.getAttribute("data-theme");
  applyTheme(cur === "dark" ? "light" : "dark");
  if (state.view === "insights") loadInsights();
});

// Brand resets home
document.getElementById("brand-btn").addEventListener("click", () => {
  queryInput.value = "";
  state.query = "";
  state.app = "";
  filterApp.value = "";
  switchView("search");
  runSearch();
});

// Navigation
document.querySelectorAll(".nav-pill").forEach((btn) => {
  btn.addEventListener("click", () => switchView(btn.dataset.view));
});

function switchView(view) {
  if (state.view === "timeline" && view !== "timeline") stopPlayback();
  state.view = view;
  document.querySelectorAll(".nav-pill").forEach((b) =>
    b.classList.toggle("active", b.dataset.view === view)
  );
  document.querySelectorAll(".view").forEach((v) =>
    v.classList.toggle("active", v.id === `view-${view}`)
  );

  if (view === "search") runSearch();
  if (view === "timeline") loadTimeline(state.timelineDay);
  if (view === "insights") loadInsights();
  if (view === "settings") loadSettings();
}

// Search wiring
searchForm.addEventListener("submit", (e) => {
  e.preventDefault();
  state.query = queryInput.value.trim();
  if (state.view !== "search") switchView("search");
  else runSearch();
});

queryInput.addEventListener("input", () => {
  clearTimeout(state.debounceTimer);
  state.debounceTimer = setTimeout(() => {
    state.query = queryInput.value.trim();
    if (state.view === "search") runSearch();
  }, 220);
});

document.getElementById("quick-filters").addEventListener("click", (e) => {
  const btn = e.target.closest(".chip");
  if (!btn) return;
  state.range = btn.dataset.range;
  document.querySelectorAll("#quick-filters .chip").forEach((c) =>
    c.classList.toggle("active", c === btn)
  );
  runSearch();
});

filterApp.addEventListener("change", () => {
  state.app = filterApp.value;
  runSearch();
});

filterSort.addEventListener("change", () => {
  state.sort = filterSort.value;
  runSearch();
});

async function runSearch() {
  renderSearchSkeleton();
  const { from, to } = rangeToISO(state.range);
  try {
    const res = await api.search({
      q: state.query,
      app: state.app,
      from,
      to,
      sort: state.sort,
      limit: 48,
    });
    updateAppOptions(res.apps || []);
    const hits = res.hits || [];
    state.searchFrames = hits.map((h) => h.frame);

    if (hits.length === 0) {
      searchMeta.textContent = "";
      searchContent.innerHTML = "";
      searchContent.append(
        state.query
          ? emptyStateEl(
              `No matches for "${state.query}"`,
              "Try a shorter keyword, wrap exact phrases in quotes, or widen your date range.",
              ICONS.search
            )
          : emptyStateEl(
              "Your screen memory is ready",
              "Rewind quietly captures meaningful screen changes, encrypts them locally, and indexes every word for instant search.",
              ICONS.inbox
            )
      );
      return;
    }

    const label = state.query
      ? `${res.total} match${res.total === 1 ? "" : "es"} for "${state.query}" · ${res.took_ms} ms`
      : `Showing ${hits.length} of ${res.total} recent capture${res.total === 1 ? "" : "s"}`;
    searchMeta.textContent = label;

    const grid = createEl("div", { class: "cards-grid" });
    hits.forEach((hit, idx) => {
      const f = hit.frame;
      const thumb = createEl("div", { class: "card-thumb" }, [
        createEl("img", {
          src: frameImageUrl(f.id, true),
          alt: f.window_title || f.app_name || "Screen capture",
          loading: "lazy",
        }),
      ]);
      const badge = makeAppBadge(f.app_name);
      if (badge) {
        thumb.append(createEl("div", { class: "card-app-overlay" }, badge));
      }

      const snippetEl = createEl("div", { class: "card-snippet" });
      renderHighlightNodes(snippetEl, hit.highlight, hit.snippet);

      const body = createEl("div", { class: "card-body" }, [
        createEl("div", { class: "card-top-meta" }, [
          createEl("span", { class: "card-time", text: formatTime(f.timestamp) }),
          createEl("span", { class: "card-rel", text: formatRelative(f.timestamp) }),
        ]),
        f.window_title ? createEl("div", { class: "card-title", text: f.window_title }) : null,
        snippetEl,
      ]);

      const card = createEl(
        "button",
        {
          type: "button",
          class: "frame-card",
          onclick: () => openModal(state.searchFrames, idx),
        },
        [thumb, body]
      );
      grid.append(card);
    });

    searchContent.innerHTML = "";
    searchContent.append(grid);
  } catch (err) {
    searchMeta.textContent = "";
    searchContent.innerHTML = "";
    searchContent.append(
      emptyStateEl("Unable to search", err.message, ICONS.search)
    );
  }
}

function renderSearchSkeleton() {
  const grid = createEl("div", { class: "cards-grid" });
  for (let i = 0; i < 6; i++) {
    grid.append(createEl("div", { class: "skeleton skel-card" }));
  }
  searchContent.innerHTML = "";
  searchContent.append(grid);
}

function updateAppOptions(apps) {
  const current = filterApp.value;
  filterApp.innerHTML = `<option value="">All apps</option>`;
  for (const app of apps) {
    const opt = createEl("option", { value: app, text: app });
    if (app === current) opt.selected = true;
    filterApp.append(opt);
  }
}

// Capture toggle
captureToggle.addEventListener("click", async () => {
  try {
    const res = state.paused ? await api.resume() : await api.pause();
    setPausedUI(res.paused);
    toast(res.paused ? "Capture paused" : "Capture resumed", res.paused ? "info" : "success");
  } catch (err) {
    toast(err.message, "error");
  }
});

function setPausedUI(paused) {
  state.paused = paused;
  captureToggle.classList.toggle("live", !paused);
  captureToggle.classList.toggle("paused", paused);
  captureLabel.textContent = paused ? "Paused" : "Live";
}

async function refreshHealth() {
  try {
    const h = await api.health();
    setPausedUI(Boolean(h.paused));
  } catch (_) {
    // ignore background polling error
  }
}

// Timeline Scrubber
document.getElementById("tl-play").addEventListener("click", () => {
  if (state.playing) stopPlayback();
  else startPlayback();
});

document.getElementById("tl-toggle-ocr").addEventListener("click", () => {
  state.showOCR = !state.showOCR;
  const layout = document.querySelector(".timeline-layout");
  if (layout) layout.classList.toggle("no-ocr", !state.showOCR);
});

function startPlayback() {
  if (state.timelineFrames.length <= 1) return;
  state.playing = true;
  updatePlayBtn();
  const speed = Number(document.getElementById("tl-speed").value) || 1200;
  state.playTimer = setInterval(() => {
    if (state.timelineIdx >= state.timelineFrames.length - 1) {
      stopPlayback();
      return;
    }
    selectTimelineIndex(state.timelineIdx + 1);
  }, speed);
}

function stopPlayback() {
  state.playing = false;
  clearInterval(state.playTimer);
  state.playTimer = null;
  updatePlayBtn();
}

function updatePlayBtn() {
  const btn = document.getElementById("tl-play");
  btn.innerHTML = `${state.playing ? ICONS.pause : ICONS.play}<span>${state.playing ? "Pause" : "Play"}</span>`;
}

async function loadTimeline(day = "") {
  const wrap = document.getElementById("timeline-stage-wrap");
  const daysEl = document.getElementById("timeline-days");
  wrap.innerHTML = `<div class="skeleton" style="height:420px;border-radius:20px"></div>`;

  try {
    const page = await api.timeline({ day, limit: 240 });
    state.timelineDays = page.days || [];
    state.timelineBuckets = page.buckets || [];
    // Chronological order (oldest -> newest) feels natural for a left-to-right scrubber.
    state.timelineFrames = (page.frames || []).slice().reverse();

    if (!day && state.timelineDays.length > 0) {
      state.timelineDay = state.timelineDays[0].day;
    } else {
      state.timelineDay = day;
    }

    daysEl.innerHTML = "";
    const allChip = createEl("button", {
      type: "button",
      class: `chip${day === "" ? " active" : ""}`,
      text: "Recent",
      onclick: () => loadTimeline(""),
    });
    daysEl.append(allChip);

    for (const d of state.timelineDays.slice(0, 7)) {
      daysEl.append(
        createEl("button", {
          type: "button",
          class: `chip${day === d.day ? " active" : ""}`,
          text: `${formatDayLabel(d.day)} (${d.count})`,
          onclick: () => loadTimeline(d.day),
        })
      );
    }

    if (state.timelineFrames.length === 0) {
      wrap.innerHTML = "";
      wrap.append(
        emptyStateEl(
          "No frames on this timeline yet",
          "Keep Rewind running and your screen history will appear here ready to scrub.",
          ICONS.clock
        )
      );
      return;
    }

    state.timelineIdx = state.timelineFrames.length - 1;
    renderTimelineView(wrap);
  } catch (err) {
    wrap.innerHTML = "";
    wrap.append(emptyStateEl("Timeline unavailable", err.message, ICONS.clock));
  }
}

function renderTimelineView(wrap) {
  const f = state.timelineFrames[state.timelineIdx];
  const maxIdx = Math.max(0, state.timelineFrames.length - 1);

  const stageImg = createEl("img", {
    id: "tl-stage-img",
    src: frameImageUrl(f.id, false),
    alt: f.window_title || "Timeline frame",
  });

  const stageMeta = createEl("div", { class: "stage-meta", id: "tl-stage-meta" });
  const ocrText = createEl("pre", { class: "ocr-text", id: "tl-ocr-text", text: f.text || "(No readable text detected)" });

  const stage = createEl("div", { class: "timeline-stage" }, [
    createEl("div", { class: "stage-top" }, [
      stageMeta,
      createEl("button", {
        type: "button",
        class: "pill-btn ghost small",
        text: "Inspect",
        onclick: () => openModal(state.timelineFrames, state.timelineIdx),
      }),
    ]),
    createEl(
      "div",
      {
        class: "stage-img-wrap",
        onclick: () => openModal(state.timelineFrames, state.timelineIdx),
      },
      stageImg
    ),
  ]);

  const ocrPanel = createEl("aside", { class: "timeline-ocr" }, [
    createEl("div", { class: "ocr-head" }, [
      createEl("span", { text: "OCR text" }),
      createEl("button", {
        type: "button",
        class: "pill-btn small",
        text: "Copy",
        onclick: () => copyText(state.timelineFrames[state.timelineIdx]?.text || ""),
      }),
    ]),
    ocrText,
  ]);

  const layout = createEl(
    "div",
    { class: `timeline-layout${state.showOCR ? "" : " no-ocr"}` },
    [stage, ocrPanel]
  );

  // Density sparkline
  const spark = createEl("div", { class: "sparkline", id: "tl-sparkline" });
  const maxBucket = Math.max(1, ...state.timelineBuckets.map((b) => b.count));
  const buckets = state.timelineBuckets.length
    ? state.timelineBuckets
    : [{ count: 1 }];
  for (const b of buckets) {
    const bar = createEl("div", {
      class: "spark-bar",
      title: b.time ? `${formatTime(b.time)} · ${b.count} frames` : "",
    });
    bar.style.height = `${Math.max(10, Math.round((b.count / maxBucket) * 100))}%`;
    spark.append(bar);
  }

  const rangeInput = createEl("input", {
    type: "range",
    class: "scrubber-range",
    id: "tl-range",
    min: "0",
    max: String(maxIdx),
    value: String(state.timelineIdx),
    "aria-label": "Scrub timeline frames",
    oninput: (e) => selectTimelineIndex(Number(e.target.value)),
  });

  const strip = createEl("div", { class: "filmstrip", id: "tl-filmstrip" });
  state.timelineFrames.forEach((item, idx) => {
    const thumb = createEl(
      "button",
      {
        type: "button",
        class: `film-item${idx === state.timelineIdx ? " active" : ""}`,
        "data-idx": String(idx),
        title: formatTime(item.timestamp),
        onclick: () => selectTimelineIndex(idx),
      },
      createEl("img", {
        src: frameImageUrl(item.id, true),
        alt: "",
        loading: "lazy",
      })
    );
    strip.append(thumb);
  });

  const first = state.timelineFrames[0];
  const last = state.timelineFrames[maxIdx];
  const scrubber = createEl("div", { class: "scrubber-panel" }, [
    spark,
    rangeInput,
    createEl("div", { class: "scrubber-labels" }, [
      createEl("span", { text: formatTime(first.timestamp) }),
      createEl("span", {
        id: "tl-counter",
        text: `${state.timelineIdx + 1} / ${state.timelineFrames.length}`,
      }),
      createEl("span", { text: formatTime(last.timestamp) }),
    ]),
    strip,
  ]);

  wrap.innerHTML = "";
  wrap.append(layout, scrubber);
  updateTimelineFrameMeta(f);
  scrollFilmstripTo(state.timelineIdx);
}

function selectTimelineIndex(idx) {
  if (!state.timelineFrames.length) return;
  state.timelineIdx = Math.max(0, Math.min(state.timelineFrames.length - 1, idx));
  const f = state.timelineFrames[state.timelineIdx];

  const img = document.getElementById("tl-stage-img");
  if (img) img.src = frameImageUrl(f.id, false);
  const ocrEl = document.getElementById("tl-ocr-text");
  if (ocrEl) ocrEl.textContent = f.text || "(No readable text detected)";
  const range = document.getElementById("tl-range");
  if (range) range.value = String(state.timelineIdx);
  const counter = document.getElementById("tl-counter");
  if (counter) counter.textContent = `${state.timelineIdx + 1} / ${state.timelineFrames.length}`;

  document.querySelectorAll(".film-item").forEach((el) =>
    el.classList.toggle("active", Number(el.dataset.idx) === state.timelineIdx)
  );
  updateTimelineFrameMeta(f);
  scrollFilmstripTo(state.timelineIdx);
}

function updateTimelineFrameMeta(f) {
  const meta = document.getElementById("tl-stage-meta");
  if (!meta) return;
  meta.innerHTML = "";
  const badge = makeAppBadge(f.app_name);
  if (badge) meta.append(badge);
  meta.append(createEl("strong", { text: formatTimeFull(f.timestamp) }));
  if (f.window_title) {
    meta.append(createEl("span", { class: "card-rel", text: f.window_title }));
  }
}

function scrollFilmstripTo(idx) {
  const el = document.querySelector(`.film-item[data-idx="${idx}"]`);
  if (el) el.scrollIntoView({ behavior: "smooth", inline: "center", block: "nearest" });
}

// Insights View
async function loadInsights() {
  const target = document.getElementById("insights-content");
  target.innerHTML = `<div class="skeleton" style="height:260px;border-radius:20px"></div>`;
  try {
    const data = await api.stats();
    const s = data.store || {};
    const c = data.capture || {};

    const kpis = createEl("div", { class: "kpi-grid" }, [
      kpiCard("Frames stored", String(s.total_frames || 0), `${s.frames_today || 0} captured today`, "lavender"),
      kpiCard("Dedup savings", `${c.dedup_ratio_pct || 0}%`, `${c.skipped_diff || 0} idle screens skipped`, "mint"),
      kpiCard("Encrypted vault", formatBytes(s.total_bytes || 0), `${formatBytes(s.image_bytes || 0)} screenshots`, "sky"),
      kpiCard("Privacy skips", String(c.skipped_excluded || 0), `Provider: ${c.provider || "auto"}`, "peach"),
    ]);

    // 24-hour activity heatmap
    const hourly = s.hourly_activity || new Array(24).fill(0);
    const maxH = Math.max(1, ...hourly);
    const heat = createEl("div", { class: "heatmap-grid" });
    hourly.forEach((cnt, hr) => {
      const cell = createEl("div", {
        class: "heat-cell",
        title: `${String(hr).padStart(2, "0")}:00 — ${cnt} frames`,
      }, [
        createEl("div", { text: String(cnt) }),
        createEl("span", { text: `${String(hr).padStart(2, "0")}h` }),
      ]);
      if (cnt > 0) {
        const alpha = 0.22 + 0.78 * (cnt / maxH);
        const rgb = getComputedStyle(document.documentElement).getPropertyValue("--heat-rgb").trim() || "192, 146, 173";
        cell.style.background = `rgba(${rgb}, ${alpha.toFixed(2)})`;
        if (cnt / maxH > 0.45) cell.style.color = "#ffffff";
      }
      heat.append(cell);
    });

    const heatCard = createEl("div", { class: "panel-card" }, [
      createEl("h3", { text: "Hourly activity" }),
      createEl("p", { class: "panel-sub", text: "Distribution of captured frames across the day (local time)." }),
      heat,
    ]);

    // Top apps
    const apps = s.top_apps || [];
    const maxApp = Math.max(1, ...apps.map((a) => a.count));
    const appBars = createEl("div", { class: "app-bars" });
    if (apps.length === 0) {
      appBars.append(createEl("p", { class: "panel-sub", text: "No application data yet." }));
    } else {
      apps.forEach((a, idx) => {
        const clr = paletteAt(idx);
        const fill = createEl("div", { class: "bar-fill" });
        fill.style.width = `${Math.max(6, Math.round((a.count / maxApp) * 100))}%`;
        fill.style.background = clr.fg;
        fill.style.opacity = "0.78";
        appBars.append(
          createEl("div", { class: "app-bar-row" }, [
            createEl("div", { class: "app-bar-name", text: a.app }),
            createEl("div", { class: "bar-track" }, fill),
            createEl("div", { class: "app-bar-count", text: String(a.count) }),
          ])
        );
      });
    }

    const totalB = Math.max(1, s.total_bytes || 0);
    const css = getComputedStyle(document.documentElement);
    const c1 = css.getPropertyValue("--seg-1").trim() || "#92745b";
    const c2 = css.getPropertyValue("--seg-2").trim() || "#c092ad";
    const c3 = css.getPropertyValue("--seg-3").trim() || "#f8bed7";
    const segImg = createEl("div");
    segImg.style.width = `${Math.round(((s.image_bytes || 0) / totalB) * 100)}%`;
    segImg.style.background = c1;
    const segThumb = createEl("div");
    segThumb.style.width = `${Math.round(((s.thumb_bytes || 0) / totalB) * 100)}%`;
    segThumb.style.background = c2;
    const segIdx = createEl("div");
    segIdx.style.width = `${Math.max(2, Math.round(((s.index_bytes || 0) / totalB) * 100))}%`;
    segIdx.style.background = c3;

    const appsCard = createEl("div", { class: "panel-card" }, [
      createEl("h3", { text: "Top applications" }),
      createEl("p", { class: "panel-sub", text: "Most captured windows in your encrypted vault." }),
      appBars,
      createEl("h3", { text: "Storage breakdown", style: "margin-top:1.4rem" }),
      createEl("div", { class: "storage-bar" }, [segImg, segThumb, segIdx]),
      createEl("div", { class: "storage-legend" }, [
        legendItem(c1, `Screenshots ${formatBytes(s.image_bytes || 0)}`),
        legendItem(c2, `Thumbnails ${formatBytes(s.thumb_bytes || 0)}`),
        legendItem(c3, `Index ${formatBytes(s.index_bytes || 0)}`),
      ]),
    ]);

    target.innerHTML = "";
    target.append(kpis, createEl("div", { class: "insights-grid" }, [heatCard, appsCard]));
  } catch (err) {
    target.innerHTML = "";
    target.append(emptyStateEl("Insights unavailable", err.message, ICONS.inbox));
  }
}

function kpiCard(label, value, sub, tone) {
  return createEl("div", { class: `kpi-card ${tone}` }, [
    createEl("div", { class: "kpi-label", text: label }),
    createEl("div", { class: "kpi-value", text: value }),
    createEl("div", { class: "kpi-sub", text: sub }),
  ]);
}

function legendItem(color, label) {
  const dot = createEl("span", { class: "legend-dot" });
  dot.style.background = color;
  return createEl("span", {}, [dot, label]);
}

// Settings View
async function loadSettings() {
  const target = document.getElementById("settings-content");
  target.innerHTML = `<div class="skeleton" style="height:260px;border-radius:20px"></div>`;
  try {
    const cfg = await api.getSettings();
    state.settingsDraft = structuredClone(cfg);
    renderSettings(target);
  } catch (err) {
    target.innerHTML = "";
    target.append(emptyStateEl("Settings unavailable", err.message, ICONS.inbox));
  }
}

function renderSettings(target) {
  const cfg = state.settingsDraft;

  const intervalInput = createEl("input", {
    type: "number",
    class: "text-input",
    min: "1",
    max: "3600",
    value: String(cfg.interval_seconds || 5),
    oninput: (e) => { cfg.interval_seconds = Number(e.target.value); },
  });

  const threshVal = createEl("span", { text: String(cfg.phash_threshold) });
  const threshInput = createEl("input", {
    type: "range",
    class: "scrubber-range",
    min: "0",
    max: "32",
    value: String(cfg.phash_threshold),
    oninput: (e) => {
      cfg.phash_threshold = Number(e.target.value);
      threshVal.textContent = String(cfg.phash_threshold);
    },
  });

  const retentionInput = createEl("input", {
    type: "number",
    class: "text-input",
    min: "0",
    max: "3650",
    value: String(cfg.retention_days || 0),
    oninput: (e) => { cfg.retention_days = Number(e.target.value); },
  });

  const quotaInput = createEl("input", {
    type: "number",
    class: "text-input",
    min: "0",
    step: "0.5",
    value: String(cfg.max_storage_gb || 0),
    oninput: (e) => { cfg.max_storage_gb = Number(e.target.value); },
  });

  const captureCard = createEl("div", { class: "panel-card" }, [
    createEl("h3", { text: "Capture cadence" }),
    createEl("p", { class: "panel-sub", text: "Control how often Rewind checks for screen changes." }),
    createEl("div", { class: "field" }, [
      createEl("label", { text: "Capture interval (seconds)" }),
      intervalInput,
      createEl("span", { class: "field-hint", text: "Higher values reduce CPU and battery usage." }),
    ]),
    createEl("div", { class: "field" }, [
      createEl("label", {}, ["Diff sensitivity (pHash)", threshVal]),
      threshInput,
      createEl("span", { class: "field-hint", text: "Lower catches subtle edits; higher skips minor scroll changes." }),
    ]),
  ]);

  const retentionCard = createEl("div", { class: "panel-card" }, [
    createEl("h3", { text: "Storage & retention" }),
    createEl("p", { class: "panel-sub", text: "Automatically prune older encrypted frames to stay lean." }),
    createEl("div", { class: "field" }, [
      createEl("label", { text: "Keep frames for (days, 0 = forever)" }),
      retentionInput,
    ]),
    createEl("div", { class: "field" }, [
      createEl("label", { text: "Max vault size (GB, 0 = unlimited)" }),
      quotaInput,
    ]),
    createEl("button", {
      type: "button",
      class: "pill-btn ghost",
      text: "Prune now",
      onclick: async () => {
        try {
          const r = await api.prune({
            retention_days: cfg.retention_days,
            max_storage_gb: cfg.max_storage_gb,
          });
          toast(`Pruned ${r.removed} frame${r.removed === 1 ? "" : "s"}`, "success");
        } catch (err) {
          toast(err.message, "error");
        }
      },
    }),
  ]);

  const appsEditor = makeTagEditor(
    "Excluded applications",
    "Skip capture when these app names are focused.",
    cfg.excluded_apps || [],
    (next) => { cfg.excluded_apps = next; }
  );

  const titlesEditor = makeTagEditor(
    "Excluded window titles",
    "Skip capture if the focused window title contains any phrase.",
    cfg.excluded_titles || [],
    (next) => { cfg.excluded_titles = next; }
  );

  const privacyCard = createEl("div", { class: "panel-card" }, [
    createEl("h3", { text: "Privacy exclusions" }),
    createEl("p", { class: "panel-sub", text: "Password managers and incognito windows are skipped automatically." }),
    appsEditor,
    titlesEditor,
  ]);

  const footer = createEl("div", { class: "settings-footer" }, [
    createEl("span", {
      class: "field-hint",
      text: `Vault: ${cfg.data_dir} · Config: ${cfg.config_path || "memory"}`,
    }),
    createEl("button", {
      type: "button",
      class: "pill-btn",
      text: "Save settings",
      onclick: async () => {
        try {
          const updated = await api.updateSettings(cfg);
          state.settingsDraft = structuredClone(updated);
          toast("Settings saved & applied", "success");
        } catch (err) {
          toast(err.message, "error");
        }
      },
    }),
  ]);

  target.innerHTML = "";
  target.append(
    createEl("div", { class: "settings-grid" }, [captureCard, retentionCard, privacyCard]),
    footer
  );
}

function makeTagEditor(title, hint, initial, onChange) {
  let items = [...initial];
  const listEl = createEl("div", { class: "tag-list" });
  const input = createEl("input", {
    type: "text",
    class: "text-input",
    placeholder: "Add rule…",
  });

  const renderTags = () => {
    listEl.innerHTML = "";
    items.forEach((item, idx) => {
      listEl.append(
        createEl("span", { class: "tag-item" }, [
          item,
          createEl("button", {
            type: "button",
            "aria-label": `Remove ${item}`,
            text: "×",
            onclick: () => {
              items.splice(idx, 1);
              onChange([...items]);
              renderTags();
            },
          }),
        ])
      );
    });
  };
  renderTags();

  const add = () => {
    const val = input.value.trim();
    if (!val || items.includes(val)) return;
    items.push(val);
    input.value = "";
    onChange([...items]);
    renderTags();
  };

  input.addEventListener("keydown", (e) => {
    if (e.key === "Enter") {
      e.preventDefault();
      add();
    }
  });

  return createEl("div", { class: "field" }, [
    createEl("label", { text: title }),
    listEl,
    createEl("div", { class: "tag-add-row" }, [
      input,
      createEl("button", { type: "button", class: "pill-btn ghost small", text: "Add", onclick: add }),
    ]),
    createEl("span", { class: "field-hint", text: hint }),
  ]);
}

// Frame Lightbox Modal
function openModal(list, idx) {
  state.modalList = list;
  state.modalIdx = idx;
  state.modalZoom = false;
  modalImgPane.classList.remove("zoomed");
  frameModal.hidden = false;
  renderModalFrame();
}

function closeModal() {
  frameModal.hidden = true;
  state.modalIdx = -1;
}

function renderModalFrame() {
  const f = state.modalList[state.modalIdx];
  if (!f) return;
  modalTitle.textContent = formatTimeFull(f.timestamp);
  modalBadges.innerHTML = "";
  const badge = makeAppBadge(f.app_name);
  if (badge) modalBadges.append(badge);
  if (f.width && f.height) {
    modalBadges.append(createEl("span", { class: "chip", text: `${f.width}×${f.height}` }));
  }
  if (f.size_bytes) {
    modalBadges.append(createEl("span", { class: "chip", text: formatBytes(f.size_bytes) }));
  }
  const url = frameImageUrl(f.id, false);
  modalImg.src = url;
  modalDownload.href = url;
  modalDownload.download = `rewind-${f.id}.png`;
  modalOcr.textContent = f.text || "(No readable text detected)";
}

document.getElementById("modal-close").addEventListener("click", closeModal);
frameModal.addEventListener("click", (e) => {
  if (e.target === frameModal) closeModal();
});

document.getElementById("modal-prev").addEventListener("click", () => {
  if (state.modalIdx > 0) {
    state.modalIdx--;
    renderModalFrame();
  }
});

document.getElementById("modal-next").addEventListener("click", () => {
  if (state.modalIdx < state.modalList.length - 1) {
    state.modalIdx++;
    renderModalFrame();
  }
});

const toggleZoom = () => {
  state.modalZoom = !state.modalZoom;
  modalImgPane.classList.toggle("zoomed", state.modalZoom);
};
document.getElementById("modal-zoom").addEventListener("click", toggleZoom);
modalImgPane.addEventListener("click", toggleZoom);

document.getElementById("modal-copy").addEventListener("click", () => {
  const f = state.modalList[state.modalIdx];
  copyText(f?.text || "");
});

document.getElementById("modal-delete").addEventListener("click", async () => {
  const f = state.modalList[state.modalIdx];
  if (!f) return;
  if (!window.confirm("Permanently delete this encrypted frame?")) return;
  try {
    await api.deleteFrame(f.id);
    toast("Frame deleted", "success");
    closeModal();
    if (state.view === "search") runSearch();
    if (state.view === "timeline") loadTimeline(state.timelineDay);
  } catch (err) {
    toast(err.message, "error");
  }
});

// Shortcuts modal
document.getElementById("shortcuts-btn").addEventListener("click", () => {
  shortcutsModal.hidden = false;
});
document.getElementById("shortcuts-close").addEventListener("click", () => {
  shortcutsModal.hidden = true;
});
shortcutsModal.addEventListener("click", (e) => {
  if (e.target === shortcutsModal) shortcutsModal.hidden = true;
});

// Global keyboard shortcuts
document.addEventListener("keydown", (e) => {
  const tag = document.activeElement?.tagName;
  const typing = tag === "INPUT" || tag === "TEXTAREA" || tag === "SELECT";

  if (e.key === "Escape") {
    if (!frameModal.hidden) closeModal();
    else if (!shortcutsModal.hidden) shortcutsModal.hidden = true;
    return;
  }

  if (!frameModal.hidden) {
    if (e.key === "ArrowLeft" && state.modalIdx > 0) {
      state.modalIdx--;
      renderModalFrame();
    } else if (e.key === "ArrowRight" && state.modalIdx < state.modalList.length - 1) {
      state.modalIdx++;
      renderModalFrame();
    }
    return;
  }

  if (typing) return;

  if (e.key === "/") {
    e.preventDefault();
    queryInput.focus();
  } else if (e.key === "?") {
    shortcutsModal.hidden = false;
  } else if (e.key === "1") switchView("search");
  else if (e.key === "2") switchView("timeline");
  else if (e.key === "3") switchView("insights");
  else if (e.key === "4") switchView("settings");
  else if (state.view === "timeline") {
    if (e.key === "ArrowLeft") selectTimelineIndex(state.timelineIdx - 1);
    else if (e.key === "ArrowRight") selectTimelineIndex(state.timelineIdx + 1);
    else if (e.key === " ") {
      e.preventDefault();
      if (state.playing) stopPlayback();
      else startPlayback();
    }
  }
});

async function copyText(text) {
  if (!text) {
    toast("No text to copy", "info");
    return;
  }
  try {
    await navigator.clipboard.writeText(text);
    toast("Copied OCR text", "success");
  } catch (_) {
    toast("Clipboard unavailable", "error");
  }
}

// Initial boot
refreshHealth();
runSearch();
setInterval(refreshHealth, 15000);
