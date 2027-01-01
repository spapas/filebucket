"use strict";

// EPUB reader shell. The Go handler validates the path and serves this page;
// fetching the book from /files, rendering it with epub.js and keeping reader
// preferences is all done here.

const CFI_PREFIX = "filebucket.epub.cfi.";
const FONT_KEY = "filebucket.epub.font";
const THEME_KEY = "filebucket.epub.theme";
const FONT_STEPS = [80, 90, 100, 110, 120, 130, 150, 170, 200];
const THEMES = ["light", "sepia", "dark"];
const THEME_ICONS = { light: "☀", sepia: "◐", dark: "☾" };

// Font obfuscation is not DRM; real content encryption such as LCP or Adobe
// ADEPT uses other algorithms and is refused with a clear message.
const OBFUSCATION_ALGORITHMS = new Set([
  "http://www.idpf.org/2008/embedding",
  "http://ns.adobe.com/pdf/enc#RC",
]);

const ERROR_KEYS = {
  missing: "readerErrMissing",
  invalid: "readerErrInvalid",
  drm: "readerErrDrm",
  fetch: "readerErrFetch",
  open: "readerErrOpen",
};

const $ = (sel) => document.querySelector(sel);
const t = (key) => (window.i18n ? window.i18n.t(key) : key);

const bookPath = new URLSearchParams(location.search).get("path") || "";
const cfiKey = CFI_PREFIX + bookPath;

let book = null;
let rendition = null;
let fontPct = readFont();
let theme = readTheme();

// ---- pure helpers ---------------------------------------------------------

function parentDir(p) {
  const i = p.lastIndexOf("/");
  return i < 0 ? "" : p.slice(0, i);
}

function backURL(p) {
  const dir = parentDir(p);
  return dir ? "/?path=" + encodeURIComponent(dir) : "/";
}

function baseName(p) {
  const i = p.lastIndexOf("/");
  return i < 0 ? p : p.slice(i + 1);
}

// flattenToc turns the nested navigation tree epub.js returns into a flat
// list of entries with their nesting depth.
function flattenToc(items, depth, out) {
  out = out || [];
  depth = depth || 0;
  for (const item of items || []) {
    if (item && item.href) {
      out.push({
        href: item.href,
        label: String(item.label || "").trim() || item.href,
        depth: depth,
      });
    }
    if (item && Array.isArray(item.subitems) && item.subitems.length) {
      flattenToc(item.subitems, depth + 1, out);
    }
  }
  return out;
}

// progressPercent estimates reading position from the spine section index
// and the displayed page within that section. It avoids generating epub.js
// locations (an expensive pass over the whole book) for a coarse indicator.
// The start of the book is 0% and the last page of the last section is 100%.
function progressPercent(loc, spineLength) {
  if (!loc || !loc.start || !spineLength) {
    return 0;
  }
  const idx = Math.max(0, Number(loc.start.index) || 0);
  const shown = loc.start.displayed || {};
  const page = Math.max(1, Number(shown.page) || 1);
  const pages = Math.max(1, Number(shown.total) || 1);
  if (idx >= spineLength - 1 && page >= pages) {
    return 100;
  }
  const frac = (idx + (Math.min(page, pages) - 1) / pages) / spineLength;
  return Math.round(Math.max(0, Math.min(1, frac)) * 100);
}

// ---- storage --------------------------------------------------------------

function readString(key) {
  try {
    return localStorage.getItem(key) || "";
  } catch (_) {
    return "";
  }
}

function writeString(key, value) {
  try {
    localStorage.setItem(key, value);
  } catch (_) {
    // Ignore storage failures; reading still works for this session.
  }
}

function readFont() {
  const n = parseInt(readString(FONT_KEY), 10);
  return FONT_STEPS.includes(n) ? n : 100;
}

function readTheme() {
  const v = readString(THEME_KEY);
  return THEMES.includes(v) ? v : "light";
}

// ---- status and theme -----------------------------------------------------

function showStatus(key, isError) {
  const box = $("#status");
  const text = $("#statusText");
  text.textContent = t(key);
  box.hidden = false;
  box.classList.toggle("error", !!isError);
}

function hideStatus() {
  $("#status").hidden = true;
}

function applyPageTheme() {
  document.documentElement.dataset.theme = theme;
  $("#themeBtn").textContent = THEME_ICONS[theme] || "☾";
  const meta = document.querySelector('meta[name="theme-color"]');
  if (meta) {
    meta.content = theme === "dark" ? "#0f1117" : theme === "sepia" ? "#f4ecd8" : "#2563eb";
  }
}

function setTheme(next) {
  if (!THEMES.includes(next)) {
    return;
  }
  theme = next;
  writeString(THEME_KEY, theme);
  applyPageTheme();
  if (rendition) {
    rendition.themes.select(theme);
  }
}

function stepFont(delta) {
  const i = FONT_STEPS.indexOf(fontPct);
  const next = FONT_STEPS[Math.max(0, Math.min(FONT_STEPS.length - 1, (i < 0 ? 2 : i) + delta))];
  if (next === fontPct) {
    return;
  }
  fontPct = next;
  writeString(FONT_KEY, String(fontPct));
  if (rendition) {
    rendition.themes.fontSize(fontPct + "%");
  }
}

// ---- error helpers --------------------------------------------------------

function bookError(code) {
  const err = new Error(code);
  err.bookCode = code;
  return err;
}

// inspectBook checks the zip structure before handing it to epub.js so a
// non-EPUB file or an encrypted book fails with a clear message instead of a
// blank page.
async function inspectBook(buf) {
  let zip;
  try {
    zip = await window.JSZip.loadAsync(buf);
  } catch (_) {
    throw bookError("invalid");
  }
  if (!zip.file("META-INF/container.xml")) {
    throw bookError("invalid");
  }
  if (zip.file("META-INF/license.lcpl")) {
    throw bookError("drm");
  }
  const enc = zip.file("META-INF/encryption.xml");
  if (enc) {
    let xml = "";
    try {
      xml = await enc.async("string");
    } catch (_) {
      throw bookError("drm");
    }
    const algorithms = Array.from(xml.matchAll(/Algorithm\s*=\s*"([^"]+)"/g), (m) => m[1]);
    if (!algorithms.length || algorithms.some((a) => !OBFUSCATION_ALGORITHMS.has(a))) {
      throw bookError("drm");
    }
  }
}

async function fetchBook() {
  let res;
  try {
    res = await fetch("/files?path=" + encodeURIComponent(bookPath), { cache: "no-store" });
  } catch (_) {
    throw bookError("fetch");
  }
  if (res.status === 404) {
    throw bookError("missing");
  }
  if (!res.ok) {
    throw bookError("fetch");
  }
  return res.arrayBuffer();
}

// ---- reader ---------------------------------------------------------------

function registerThemes() {
  rendition.themes.register("light", { body: { color: "#111827", background: "#ffffff" } });
  rendition.themes.register("sepia", { body: { color: "#3b2f2f", background: "#f4ecd8" } });
  rendition.themes.register("dark", { body: { color: "#e5e7eb", background: "#14161b" } });
}

function updateProgress(loc) {
  const total = book && book.spine ? book.spine.length : 0;
  $("#progress").textContent = progressPercent(loc, total) + "%";
}

function onRelocated(loc) {
  if (!loc || !loc.start) {
    return;
  }
  if (loc.start.cfi) {
    writeString(cfiKey, loc.start.cfi);
  }
  updateProgress(loc);
}

function refreshProgress() {
  if (!rendition || typeof rendition.currentLocation !== "function") {
    return;
  }
  try {
    const cur = rendition.currentLocation();
    if (cur && typeof cur.then === "function") {
      cur.then(updateProgress).catch(() => {});
    } else if (cur && cur.start) {
      updateProgress(cur);
    }
  } catch (_) {
    // Progress is cosmetic; a failure here must never break reading.
  }
}

function renderToc(items) {
  const list = $("#tocList");
  list.textContent = "";
  if (!items.length) {
    return;
  }
  for (const item of items) {
    const a = document.createElement("a");
    a.href = "#";
    a.textContent = item.label;
    a.style.paddingLeft = 8 + item.depth * 14 + "px";
    a.addEventListener("click", (ev) => {
      ev.preventDefault();
      if (rendition) {
        rendition.display(item.href).catch(() => {});
      }
      $("#toc").hidden = true;
    });
    list.appendChild(a);
  }
  $("#tocBtn").hidden = false;
}

async function openBook(buf) {
  book = window.ePub(buf);
  // epub.js emits openFailed when the container or package document cannot
  // be read, and leaves book.ready pending forever in that case. Race it so a
  // broken book reaches the error state instead of staying on "Loading".
  const failed = new Promise((_, reject) => {
    book.on("openFailed", () => reject(bookError("invalid")));
  });
  await Promise.race([book.ready, failed]);

  let title = baseName(bookPath);
  try {
    const meta = await book.loaded.metadata;
    if (meta && meta.title) {
      title = meta.title;
    }
  } catch (_) {
    // Fall back to the file name.
  }
  document.title = title + " · filebucket";
  $("#bookTitle").textContent = title;

  rendition = book.renderTo($("#viewer"), {
    width: "100%",
    height: "100%",
    flow: "paginated",
    spread: "auto",
    allowScriptedContent: false,
  });
  registerThemes();
  rendition.themes.select(theme);
  rendition.themes.fontSize(fontPct + "%");
  rendition.on("relocated", onRelocated);
  // Key events inside the chapter iframe never reach the parent document; the
  // rendition re-emits them, so pagination keys keep working once the reader
  // clicks or selects text in the book. epub.js listens inside the iframe
  // passively, so preventDefault is skipped for these forwarded events.
  rendition.on("keydown", (ev) => onKey(ev, true));

  // Wait for the first page before hiding the loading state. A stale CFI from
  // localStorage falls back to the start of the book.
  const saved = readString(cfiKey);
  let shown = false;
  if (saved) {
    try {
      await rendition.display(saved);
      shown = true;
    } catch (_) {
      shown = false;
    }
  }
  if (!shown) {
    await rendition.display();
  }
  hideStatus();
  refreshProgress();

  try {
    const nav = await book.loaded.navigation;
    renderToc(flattenToc(nav && nav.toc));
  } catch (_) {
    // No navigation document: the book is still readable.
  }
}

// ---- wiring ---------------------------------------------------------------

function onKey(ev, forwarded) {
  if (ev.altKey || ev.ctrlKey || ev.metaKey) {
    return;
  }
  const tag = ev.target && ev.target.tagName;
  if (tag === "INPUT" || tag === "TEXTAREA" || tag === "SELECT") {
    return;
  }
  if (ev.key === "ArrowLeft") {
    if (!forwarded) ev.preventDefault();
    if (rendition) rendition.prev();
  } else if (ev.key === "ArrowRight") {
    if (!forwarded) ev.preventDefault();
    if (rendition) rendition.next();
  } else if (ev.key === "Escape") {
    $("#toc").hidden = true;
  }
}

function setupUI() {
  $("#back").href = backURL(bookPath);
  if (window.i18n) {
    window.i18n.apply();
  }
  applyPageTheme();
  $("#progress").textContent = "";
  $("#prevBtn").addEventListener("click", () => rendition && rendition.prev());
  $("#nextBtn").addEventListener("click", () => rendition && rendition.next());
  $("#fontDown").addEventListener("click", () => stepFont(-1));
  $("#fontUp").addEventListener("click", () => stepFont(1));
  $("#themeBtn").addEventListener("click", () => {
    setTheme(THEMES[(THEMES.indexOf(theme) + 1) % THEMES.length]);
  });
  $("#tocBtn").addEventListener("click", () => {
    const toc = $("#toc");
    toc.hidden = !toc.hidden;
  });
  document.addEventListener("keydown", onKey);
}

async function main() {
  setupUI();
  if (!bookPath) {
    showStatus("readerErrMissing", true);
    return;
  }
  $("#bookTitle").textContent = baseName(bookPath);
  document.title = baseName(bookPath) + " · filebucket";
  if (!window.JSZip || !window.ePub) {
    showStatus("readerErrOpen", true);
    return;
  }
  showStatus("readerLoading", false);
  try {
    const buf = await fetchBook();
    await inspectBook(buf);
    await openBook(buf);
  } catch (err) {
    showStatus(ERROR_KEYS[err && err.bookCode] || "readerErrOpen", true);
  }
}

main();
