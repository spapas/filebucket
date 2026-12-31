"use strict";

const $ = (s) => document.querySelector(s);
const t = (key, vars) => window.i18n.t(key, vars);

const OPEN_CATS = new Set(["html", "image", "pdf", "audio", "video"]);
const ERROR_KEYS = {
  "bad path": "errBadPath",
  "not found": "errNotFound",
  "already exists": "errExists",
  "too big": "errTooBig",
  "not a text file": "errBadType",
  "file changed": "errConflict",
  "read only": "errReadOnly",
  "forbidden": "errForbidden",
  "internal error": "errInternal",
};
const PREF_KEYS = {
  sort: "filebucket.sort",
  view: "filebucket.view",
  theme: "filebucket.theme",
  favs: "filebucket.favs",
  recent: "filebucket.recent",
};
const SORTS = new Set(["name", "size", "modified"]);
const VIEWS = new Set(["list", "grid"]);

const state = {
  path: "",
  editing: null,
  search: "",
  entries: [],
  trashItems: [],
  trashView: false,
  selected: new Set(),
  loadSeq: 0,
  favs: getList(PREF_KEYS.favs),
  recent: getList(PREF_KEYS.recent),
  quickItems: [],
  sort: SORTS.has(getPref(PREF_KEYS.sort, "")) ? getPref(PREF_KEYS.sort, "") : "name",
  view: VIEWS.has(getPref(PREF_KEYS.view, "")) ? getPref(PREF_KEYS.view, "") : "list",
};

// ---- helpers -------------------------------------------------------------

function getPref(key, def) {
  try {
    const v = localStorage.getItem(key);
    return v === null ? def : v;
  } catch (_) {
    return def;
  }
}

function setPref(key, val) {
  try {
    localStorage.setItem(key, val);
  } catch (_) {
    // Storage can be blocked in private mode.
  }
}

function getList(key) {
  try {
    const v = JSON.parse(localStorage.getItem(key) || "[]");
    return Array.isArray(v) ? v : [];
  } catch (_) {
    return [];
  }
}

function setList(key, arr) {
  setPref(key, JSON.stringify(arr));
}

function isFav(path) {
  return state.favs.some((f) => f && f.path === path);
}

function toggleFav(path, dir, cat) {
  if (isFav(path)) {
    state.favs = state.favs.filter((f) => f && f.path !== path);
  } else {
    state.favs = [{ path, dir: dir === "1", cat: cat || "" }, ...state.favs.filter((f) => f && f.path !== path)];
  }
  setList(PREF_KEYS.favs, state.favs);
  renderRows(state.entries);
  updateControls();
}

function recordRecent(path) {
  if (!path) return;
  state.recent = [path, ...state.recent.filter((p) => p !== path)].slice(0, 6);
  setList(PREF_KEYS.recent, state.recent);
}

function updateQuick() {
  const sel = $("#quick");
  const items = [];
  const seen = new Set();
  for (const f of state.favs) {
    if (!f || !f.path || seen.has(f.path)) continue;
    seen.add(f.path);
    items.push({ path: f.path, dir: !!f.dir, cat: f.cat || "", fav: true });
  }
  for (const p of state.recent) {
    if (!p || seen.has(p)) continue;
    seen.add(p);
    items.push({ path: p, dir: true, cat: "", fav: false });
  }
  state.quickItems = items;
  if (!items.length) {
    sel.hidden = true;
    sel.innerHTML = "";
    return;
  }
  sel.hidden = false;
  sel.innerHTML = `<option value="">${esc(t("quickAccess"))}</option>` + items.map((it) =>
    `<option value="${esc(it.path)}">${it.fav ? "★ " : "🕘 "}${esc(it.path)}</option>`).join("");
}

async function copyText(text) {
  if (navigator.clipboard && navigator.clipboard.writeText) {
    try {
      await navigator.clipboard.writeText(text);
      return true;
    } catch (_) {}
  }
  return false;
}

async function shareEntry(path) {
  try {
    const out = await api("/api/share", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ path }),
    });
    const copied = await copyText(out.url);
    if (copied) flash(t("shareCopied"));
    else prompt(t("shareLink"), out.url);
  } catch (e) { flashErr(e); }
}

async function copyEntryPath(path) {
  if (await copyText(path)) flash(t("copied"));
  else prompt(t("copyPath"), path);
}

async function showInfo(path) {
  let info;
  try {
    info = await api("/api/info?path=" + encodeURIComponent(path));
  } catch (e) { flashErr(e); return; }
  $("#infoTitle").textContent = info.name || t("fileInfo");
  const rows = [
    [t("infoPath"), info.path],
    [t("colSize"), info.dir ? "—" : fmtSize(info.size)],
    [t("colModified"), fmtDate(info.mod)],
  ];
  if (!info.dir) rows.push([t("infoType"), info.cat || "other"]);
  if (info.hash) rows.push([t("infoHash"), info.hash]);
  $("#infoList").innerHTML = rows.map(([k, v]) => `<dt>${esc(k)}</dt><dd>${esc(v)}</dd>`).join("");
  const dlg = $("#infoDlg");
  if (dlg.showModal) dlg.showModal();
  else dlg.setAttribute("open", "");
}

const esc = (s) => String(s).replace(/[&<>"']/g, (c) => ({
  "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;",
}[c]));

const join = (base, name) => base ? base + "/" + name : name;
const parent = (p) => { const i = p.lastIndexOf("/"); return i < 0 ? "" : p.slice(0, i); };
const baseName = (p) => { const i = p.lastIndexOf("/"); return i < 0 ? p : p.slice(i + 1); };

function fmtSize(n) {
  if (n < 1024) return n + " B";
  const u = ["KB", "MB", "GB", "TB"];
  let i = -1;
  do { n /= 1024; i++; } while (n >= 1024 && i < u.length - 1);
  return n.toFixed(n < 10 ? 1 : 0) + " " + u[i];
}

function fmtDate(ts) {
  const d = new Date(ts * 1000);
  const p = (x) => String(x).padStart(2, "0");
  return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())} ${p(d.getHours())}:${p(d.getMinutes())}`;
}

function flash(msg) {
  const el = $("#flash");
  el.textContent = msg;
  el.hidden = !msg;
}

function errorText(msg) {
  const raw = String(msg || "").trim();
  const key = ERROR_KEYS[raw.toLowerCase()];
  return key ? t(key) : raw;
}

function flashErr(e) {
  flash(errorText(e && e.message ? e.message : e));
}

async function api(url, opts) {
  const res = await fetch(url, opts);
  if (!res.ok) {
    const msg = (await res.text()).trim() || res.statusText;
    const err = new Error(msg);
    err.status = res.status;
    throw err;
  }
  const ct = res.headers.get("content-type") || "";
  return ct.includes("json") ? res.json() : res.text();
}

const fileURL = (p, dl) => "/files?path=" + encodeURIComponent(p) + (dl ? "&download=1" : "");
const zipURL = (paths) => "/api/zip?" + paths.map((p) => "path=" + encodeURIComponent(p)).join("&");
const folderURL = (p) => p ? "/?path=" + encodeURIComponent(p) : "/";

function pathFromURL() {
  const raw = new URLSearchParams(location.search).get("path") || "";
  return raw.replace(/^\/+|\/+$/g, "");
}

function syncURL(path, push) {
  const url = folderURL(path);
  if (push) {
    history.pushState({ path }, "", url);
  } else {
    history.replaceState({ path }, "", url);
  }
}

function draftKey(path) {
  return "filebucket.draft." + path;
}

function clearDraft(path) {
  try {
    localStorage.removeItem(draftKey(path));
  } catch (_) {}
}

// ---- theme ---------------------------------------------------------------

function initialTheme() {
  const saved = getPref(PREF_KEYS.theme, "");
  if (saved === "dark" || saved === "light") return saved;
  return window.matchMedia && window.matchMedia("(prefers-color-scheme: dark)").matches ? "dark" : "light";
}

function setTheme(theme, persist) {
  document.documentElement.dataset.theme = theme;
  if (persist) setPref(PREF_KEYS.theme, theme);
  const btn = $("#theme");
  if (btn) btn.textContent = theme === "dark" ? "☀" : "☾";
  const meta = document.querySelector('meta[name="theme-color"]');
  if (meta) meta.content = theme === "dark" ? "#0f1117" : "#2563eb";
}

// ---- browsing ------------------------------------------------------------

async function load(path, push = false) {
  const seq = ++state.loadSeq;
  if (push && path === state.path && !state.trashView && !state.search) push = false;
  state.path = path;
  state.search = "";
  state.trashView = false;
  state.selected.clear();
  $("#q").value = "";
  showBrowse();
  flash("");
  syncURL(path, push);
  updateControls();
  let entries;
  try {
    entries = await api("/api/list?path=" + encodeURIComponent(path));
  } catch (e) {
    if (seq === state.loadSeq) flashErr(e);
    return;
  }
  if (seq !== state.loadSeq) return;
  renderCrumbs(path);
  renderRows(entries);
  recordRecent(path);
  updateControls();
}

function showBrowse() {
  $("#browse").hidden = false;
  $("#editor").hidden = true;
}

function renderCrumbs(path) {
  const parts = path ? path.split("/") : [];
  let html = `<a data-path="" data-drop="">${esc(t("root"))}</a>`;
  let acc = "";
  for (const part of parts) {
    acc = join(acc, part);
    html += `<span class="sep">/</span><a data-path="${esc(acc)}" data-drop="${esc(acc)}">${esc(part)}</a>`;
  }
  $("#crumbs").innerHTML = html;
}

function sortEntries(entries) {
  const out = [...entries];
  out.sort((a, b) => {
    if (a.dir !== b.dir) return a.dir ? -1 : 1;
    if (state.sort === "size") return b.size - a.size || a.name.localeCompare(b.name, undefined, { sensitivity: "base" });
    if (state.sort === "modified") return b.mod - a.mod || a.name.localeCompare(b.name, undefined, { sensitivity: "base" });
    return a.name.localeCompare(b.name, undefined, { sensitivity: "base" });
  });
  return out;
}

function actionIcons(e) {
  const fav = isFav(e.path);
  const favLabel = fav ? t("unfavorite") : t("favorite");
  return `<button class="icon-act" data-act="share" data-path="${esc(e.path)}" title="${esc(t("share"))}" aria-label="${esc(t("share"))}">↗</button>` +
    `<button class="icon-act" data-act="copy" data-path="${esc(e.path)}" title="${esc(t("copyPath"))}" aria-label="${esc(t("copyPath"))}">⧉</button>` +
    `<button class="icon-act${fav ? " fav" : ""}" data-act="fav" data-path="${esc(e.path)}" data-dir="${e.dir ? 1 : 0}" data-cat="${esc(e.cat || "")}" title="${esc(favLabel)}" aria-label="${esc(favLabel)}">${fav ? "★" : "☆"}</button>` +
    `<button class="icon-act" data-act="info" data-path="${esc(e.path)}" title="${esc(t("fileInfo"))}" aria-label="${esc(t("fileInfo"))}">ⓘ</button>`;
}

function folderActions(e) {
  return `<a href="${zipURL([e.path])}">ZIP</a>` +
    actionIcons(e) +
    `<button data-act="rename" data-path="${esc(e.path)}" data-name="${esc(e.name)}">${esc(t("rename"))}</button>` +
    `<button data-act="delete" data-path="${esc(e.path)}">${esc(t("del"))}</button>`;
}

function fileActions(e) {
  let html = "";
  if (e.cat === "text" || e.cat === "markdown") {
    html += `<button data-act="edit" data-path="${esc(e.path)}" data-cat="${esc(e.cat)}">${esc(t("edit"))}</button>`;
  }
  if (OPEN_CATS.has(e.cat)) {
    html += `<a href="${fileURL(e.path)}" target="_blank" rel="noopener">${esc(t("open"))}</a>`;
  }
  html += `<a href="${fileURL(e.path, true)}">${esc(t("download"))}</a>`;
  html += actionIcons(e);
  html += `<button data-act="rename" data-path="${esc(e.path)}" data-name="${esc(e.name)}">${esc(t("rename"))}</button>`;
  html += `<button data-act="delete" data-path="${esc(e.path)}">${esc(t("del"))}</button>`;
  return html;
}

function renderRows(entries) {
  state.entries = entries;
  const sorted = sortEntries(entries);
  const showGrid = !state.search && !state.trashView && state.view === "grid";
  const checks = !state.search && !state.trashView;
  const empty = $("#empty");
  empty.textContent = t("empty");
  empty.hidden = sorted.length > 0;
  $("#list").hidden = showGrid || sorted.length === 0;
  $("#grid").hidden = !showGrid || sorted.length === 0;

  $("#rows").innerHTML = sorted.map((e) => {
    const icon = e.dir ? "📁 " : (e.cat === "image" ? "🖼️ " : "📄 ");
    const check = checks
      ? `<td class="chk"><input type="checkbox" class="sel" data-sel="${esc(e.path)}"${state.selected.has(e.path) ? " checked" : ""}></td>`
      : `<td class="chk"></td>`;
    const drop = e.dir ? ` data-drop="${esc(e.path)}"` : "";
    const acts = e.dir ? folderActions(e) : fileActions(e);
    return `<tr${drop}>${check}
      <td><a class="name" draggable="true" data-act="open" data-path="${esc(e.path)}" data-cat="${esc(e.cat || "")}" data-dir="${e.dir ? 1 : 0}">${icon}${esc(e.name)}</a></td>
      <td class="num">${e.dir ? "" : fmtSize(e.size)}</td>
      <td class="num">${fmtDate(e.mod)}</td>
      <td class="acts">${acts}</td>
    </tr>`;
  }).join("");

  $("#grid").innerHTML = sorted.map((e) => {
    const thumb = !e.dir && e.cat === "image"
      ? `<img loading="lazy" src="${fileURL(e.path)}" alt="">`
      : `<span class="ico">${e.dir ? "📁" : "📄"}</span>`;
    const check = checks
      ? `<input type="checkbox" class="sel card-sel" data-sel="${esc(e.path)}"${state.selected.has(e.path) ? " checked" : ""}>`
      : "";
    const drop = e.dir ? ` data-drop="${esc(e.path)}"` : "";
    const acts = e.dir ? folderActions(e) : fileActions(e);
    return `<div class="card"${drop}>${check}
      <a class="card-open" draggable="true" data-act="open" data-path="${esc(e.path)}" data-cat="${esc(e.cat || "")}" data-dir="${e.dir ? 1 : 0}">
        <div class="thumb">${thumb}</div>
        <div class="card-name">${esc(e.name)}</div>
      </a>
      <div class="card-meta">${e.dir ? "" : fmtSize(e.size)}${e.dir ? "" : " · "}${fmtDate(e.mod)}</div>
      <div class="acts">${acts}</div>
    </div>`;
  }).join("");
}

let lb = { paths: [], index: 0 };

function imagePaths() {
  return state.entries.filter((e) => !e.dir && e.cat === "image").map((e) => e.path);
}

function renderLightbox() {
  if (!lb.paths.length) return;
  const path = lb.paths[lb.index];
  $("#lbImg").src = fileURL(path);
  $("#lbImg").alt = baseName(path);
  $("#lbPrev").hidden = lb.paths.length < 2;
  $("#lbNext").hidden = lb.paths.length < 2;
}

function openLightbox(path) {
  const paths = imagePaths();
  if (!paths.includes(path)) paths.push(path);
  lb = { paths, index: Math.max(0, paths.indexOf(path)) };
  renderLightbox();
  $("#lightbox").hidden = false;
  document.body.classList.add("lb-open");
}

function closeLightbox() {
  $("#lightbox").hidden = true;
  $("#lbImg").removeAttribute("src");
  document.body.classList.remove("lb-open");
}

function stepLightbox(delta) {
  if (lb.paths.length < 2) return;
  lb.index = (lb.index + delta + lb.paths.length) % lb.paths.length;
  renderLightbox();
}

function openFile(path, cat) {
  if (cat === "text" || cat === "markdown") {
    openEditor(path, cat);
    return;
  }
  if (cat === "image") {
    openLightbox(path);
    return;
  }
  if (OPEN_CATS.has(cat)) {
    window.open(fileURL(path), "_blank", "noopener");
    return;
  }
  window.location.href = fileURL(path, true);
}

async function onRowsClick(ev) {
  const el = ev.target.closest("[data-act]");
  if (!el) return;
  const path = el.dataset.path;
  switch (el.dataset.act) {
    case "open":
      if (el.dataset.dir === "1") load(path, true);
      else openFile(path, el.dataset.cat);
      break;
    case "edit":
      openEditor(path, el.dataset.cat);
      break;
    case "share":
      shareEntry(path);
      break;
    case "copy":
      copyEntryPath(path);
      break;
    case "fav":
      toggleFav(path, el.dataset.dir, el.dataset.cat);
      break;
    case "info":
      showInfo(path);
      break;
    case "rename":
      renameEntry(path, el.dataset.name);
      break;
    case "delete":
      deleteEntry(path);
      break;
    case "restore":
      restoreEntry(el.dataset.id);
      break;
    case "purge":
      purgeEntry(el.dataset.id, el.dataset.path);
      break;
  }
}

async function renameEntry(path, name) {
  const next = prompt(t("newNamePrompt"), name);
  if (!next || next === name) return;
  const to = join(parent(path), next.trim());
  try {
    await api("/api/rename", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ from: path, to }),
    });
    await load(state.path);
  } catch (e) { flashErr(e); }
}

async function deleteEntry(path) {
  if (!confirm(t("deleteConfirm", { path }))) return;
  try {
    await api("/api/delete", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ path }),
    });
    await load(state.path);
    flash(t("movedToTrash"));
  } catch (e) { flashErr(e); }
}

// ---- trash ---------------------------------------------------------------

function renderTrashCrumbs() {
  const nav = $("#crumbs");
  $("#crumbs").innerHTML = `<a data-path="">${esc(t("root"))}</a><span class="sep">/</span><strong>${esc(t("trash"))}</strong>`;
}

function renderTrash(items) {
  state.trashItems = items;
  state.entries = [];
  renderTrashCrumbs();
  const empty = $("#empty");
  empty.textContent = t("trashEmpty");
  empty.hidden = items.length > 0;
  $("#list").hidden = items.length === 0;
  $("#grid").hidden = true;
  $("#grid").innerHTML = "";
  $("#thDate").textContent = t("deleted");
  $("#checkAll").hidden = true;
  $("#rows").innerHTML = items.map((e) => `<tr>
    <td class="chk"></td>
    <td><strong>${e.dir ? "📁 " : "📄 "}${esc(e.path)}</strong></td>
    <td class="num">${e.dir ? "" : fmtSize(e.size)}</td>
    <td class="num">${fmtDate(e.deleted)}</td>
    <td class="acts"><button data-act="restore" data-id="${esc(e.id)}">${esc(t("restore"))}</button><button data-act="purge" data-id="${esc(e.id)}" data-path="${esc(e.path)}">${esc(t("purge"))}</button></td>
  </tr>`).join("");
  updateControls();
}

async function showTrash() {
  state.trashView = true;
  state.search = "";
  state.selected.clear();
  $("#q").value = "";
  showBrowse();
  flash("");
  updateControls();
  let items;
  try {
    items = await api("/api/trash");
  } catch (e) {
    flashErr(e);
    return;
  }
  renderTrash(items);
}

async function restoreEntry(id) {
  try {
    await api("/api/restore", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ id }),
    });
    await showTrash();
  } catch (e) { flashErr(e); }
}

async function purgeEntry(id, path) {
  if (!confirm(t("purgeConfirm", { path }))) return;
  try {
    await api("/api/trash/purge", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ id }),
    });
    await showTrash();
  } catch (e) { flashErr(e); }
}

async function emptyTrash() {
  if (!confirm(t("emptyTrashConfirm"))) return;
  try {
    await api("/api/trash/empty", { method: "POST" });
    await showTrash();
  } catch (e) { flashErr(e); }
}

// ---- folder + upload -----------------------------------------------------

async function makeFolder() {
  const name = prompt(t("folderPrompt"));
  if (!name || !name.trim()) return;
  try {
    await api("/api/mkdir", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ path: join(state.path, name.trim()) }),
    });
    await load(state.path);
  } catch (e) { flashErr(e); }
}

async function makeFile() {
  let name = prompt(t("fileNamePrompt"), "note.md");
  if (!name || !name.trim()) return;
  name = name.trim();
  if (!name.includes(".")) name += ".md";
  const path = join(state.path, name);
  try {
    await api("/api/newfile", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ path }),
    });
    await load(state.path);
    await openEditor(path, /\.(md|markdown)$/i.test(name) ? "markdown" : "text");
  } catch (e) { flashErr(e); }
}

function uploadGroup(targetDir, files, onProgress) {
  return new Promise((resolve, reject) => {
    const fd = new FormData();
    for (const f of files) fd.append("file", f, f.name);
    const xhr = new XMLHttpRequest();
    xhr.open("POST", "/api/upload?path=" + encodeURIComponent(targetDir));
    xhr.upload.onprogress = (ev) => {
      if (ev.lengthComputable && onProgress) onProgress(ev.loaded);
    };
    xhr.onload = () => {
      if (xhr.status >= 200 && xhr.status < 300) {
        resolve();
        return;
      }
      const err = new Error((xhr.responseText || "").trim() || "internal error");
      err.status = xhr.status;
      reject(err);
    };
    xhr.onerror = () => reject(new Error("internal error"));
    xhr.send(fd);
  });
}

async function uploadItems(items) {
  if (!items.length) return;
  const existing = new Map(state.entries.filter((e) => !e.dir).map((e) => [e.name, e]));
  const dups = items.filter((it) => !it.dir && existing.has(it.file.name));
  if (dups.length) {
    const names = dups.map((it) => it.file.name).join(", ");
    if (!confirm(t("overwriteConfirm", { names }))) {
      const skip = new Set(dups.map((it) => it.file.name));
      items = items.filter((it) => it.dir || !skip.has(it.file.name));
    }
  }
  if (!items.length) return;
  const groups = new Map();
  for (const it of items) {
    const dir = it.dir || "";
    if (!groups.has(dir)) groups.set(dir, []);
    groups.get(dir).push(it.file);
  }
  const totalBytes = items.reduce((sum, it) => sum + (it.file.size || 0), 0) || 1;
  let doneBytes = 0;
  const btn = $("#pick");
  btn.disabled = true;
  flash(t("uploadProgress", { n: 0 }));
  try {
    for (const [dir, files] of groups) {
      const target = join(state.path, dir);
      await uploadGroup(target, files, (loaded) => {
        const pct = Math.min(100, Math.round((doneBytes + loaded) / totalBytes * 100));
        flash(t("uploadProgress", { n: pct }));
      });
      doneBytes += files.reduce((sum, f) => sum + (f.size || 0), 0);
    }
    await load(state.path);
  } catch (e) {
    flashErr(e);
  } finally {
    btn.disabled = false;
  }
}

function readEntries(reader) {
  return new Promise((resolve, reject) => reader.readEntries(resolve, reject));
}

async function walkEntry(entry, dir, out) {
  if (entry.isFile) {
    const file = await new Promise((resolve, reject) => entry.file(resolve, reject));
    out.push({ file, dir });
    return;
  }
  if (!entry.isDirectory) return;
  const sub = join(dir, entry.name);
  const reader = entry.createReader();
  for (;;) {
    const batch = await readEntries(reader);
    if (!batch.length) break;
    for (const child of batch) await walkEntry(child, sub, out);
  }
}

async function collectDrops(dt) {
  const roots = [];
  if (dt.items) {
    for (const it of dt.items) {
      if (it.webkitGetAsEntry) {
        const entry = it.webkitGetAsEntry();
        if (entry) roots.push(entry);
      }
    }
  }
  if (!roots.length) {
    return [...dt.files].map((file) => ({ file, dir: "" }));
  }
  const out = [];
  for (const root of roots) await walkEntry(root, "", out);
  return out;
}

// ---- editor --------------------------------------------------------------

let draftTimer = 0;

function saveDraft() {
  clearTimeout(draftTimer);
  draftTimer = setTimeout(() => {
    if (!state.editing) return;
    try {
      localStorage.setItem(draftKey(state.editing.path), JSON.stringify({ text: $("#edText").value }));
    } catch (_) {}
  }, 300);
}

function updateWordCount() {
  const text = $("#edText").value.trim();
  const n = text ? text.split(/\s+/).length : 0;
  $("#wordCount").textContent = t("wordCount", { n });
}

function mdWrap(before, after) {
  const ta = $("#edText");
  const start = ta.selectionStart;
  const end = ta.selectionEnd;
  const val = ta.value;
  const sel = val.slice(start, end);
  ta.value = val.slice(0, start) + before + sel + after + val.slice(end);
  const inner = start + before.length;
  ta.focus();
  ta.setSelectionRange(inner, inner + sel.length);
  saveDraft();
  updateWordCount();
}

function mdPrefix(prefix) {
  const ta = $("#edText");
  const start = ta.selectionStart;
  const end = ta.selectionEnd;
  const val = ta.value;
  const lineStart = val.lastIndexOf("\n", start - 1) + 1;
  const nextNL = val.indexOf("\n", end);
  const lineEnd = nextNL === -1 ? val.length : nextNL;
  const block = val.slice(lineStart, lineEnd);
  const replaced = (block || "").split("\n").map((line) => prefix + line).join("\n");
  ta.value = val.slice(0, lineStart) + replaced + val.slice(lineEnd);
  ta.focus();
  ta.setSelectionRange(lineStart, lineStart + replaced.length);
  saveDraft();
  updateWordCount();
}

function applyMd(action) {
  switch (action) {
    case "bold": mdWrap("**", "**"); break;
    case "italic": mdWrap("*", "*"); break;
    case "code": mdWrap("`", "`"); break;
    case "link": mdWrap("[", "](https://)"); break;
    case "heading": mdPrefix("## "); break;
    case "list": mdPrefix("- "); break;
  }
}

async function openEditor(path, cat) {
  let data;
  try {
    data = await api("/api/text?path=" + encodeURIComponent(path));
  } catch (e) {
    flashErr(e);
    return;
  }
  let text = data.text;
  const raw = getPref(draftKey(path), "");
  if (raw) {
    let draft = null;
    try { draft = JSON.parse(raw); } catch (_) {}
    if (draft && typeof draft.text === "string" && draft.text !== data.text) {
      if (confirm(t("draftRestore"))) text = draft.text;
      else clearDraft(path);
    } else {
      clearDraft(path);
    }
  }
  state.editing = { path, cat, saved: data.text, etag: data.etag };
  $("#edTitle").textContent = path;
  $("#edText").value = text;
  $("#edText").hidden = false;
  $("#edPrev").hidden = true;
  $("#panes").classList.remove("split");
  $("#preview").hidden = cat !== "markdown";
  $("#preview").textContent = t("preview");
  $("#mdTools").hidden = cat !== "markdown";
  updateWordCount();
  $("#browse").hidden = true;
  $("#editor").hidden = false;
  $("#edText").focus();
}

function putText(path, body, etag) {
  const headers = {};
  if (etag) headers["If-Match"] = etag;
  return api("/api/text?path=" + encodeURIComponent(path), { method: "PUT", headers, body });
}

async function saveEditor() {
  if (!state.editing) return;
  const path = state.editing.path;
  const text = $("#edText").value;
  const btn = $("#save");
  btn.disabled = true;
  try {
    let out;
    try {
      out = await putText(path, text, state.editing.etag);
    } catch (e) {
      if (e.status !== 409) throw e;
      if (!confirm(t("conflictConfirm"))) return;
      out = await putText(path, text, "");
    }
    state.editing.saved = text;
    if (out && out.etag) state.editing.etag = out.etag;
    clearDraft(path);
    btn.textContent = t("saved");
    setTimeout(() => { btn.textContent = t("save"); }, 900);
  } catch (e) {
    flashErr(e);
  } finally {
    btn.disabled = false;
  }
}

// Preview is rendered server-side and shown in a sandboxed iframe so
// markdown can never run script in the app origin.
async function togglePreview() {
  const frame = $("#edPrev");
  if (!frame.hidden) {
    frame.hidden = true;
    $("#edText").hidden = false;
    $("#panes").classList.remove("split");
    $("#preview").textContent = t("preview");
    return;
  }
  let html;
  try {
    html = await api("/api/render", { method: "POST", body: $("#edText").value });
  } catch (e) {
    flashErr(e);
    return;
  }
  frame.srcdoc = `<!doctype html><meta charset="utf-8">
<style>body{font:15px/1.55 system-ui,sans-serif;margin:16px;color:#1f1f1d}
pre,code{background:#f1f0ec;border-radius:4px}pre{padding:10px;overflow:auto}
code{padding:1px 4px}pre code{padding:0}
a{color:#2b6cb0}blockquote{margin:0;padding-left:12px;border-left:3px solid #ddd;color:#666}
table{border-collapse:collapse}td,th{border:1px solid #ddd;padding:4px 8px}</style>
${html}`;
  frame.hidden = false;
  $("#edText").hidden = false;
  $("#panes").classList.add("split");
  $("#preview").textContent = t("closePreview");
}

// ---- search --------------------------------------------------------------

let searchTimer = 0;
const OP_RE = /^(ext|in|size):/i;
const MARK_RE = /[.*+?^${}()|[\]\\]/g;

function plainQuery(q) {
  return String(q).split(/\s+/).filter((tok) => tok && !OP_RE.test(tok)).join(" ");
}

function markText(text, q) {
  const src = String(text);
  const terms = plainQuery(q).split(/\s+/).filter(Boolean);
  if (!terms.length) return esc(src);
  terms.sort((a, b) => b.length - a.length);
  const re = new RegExp(terms.map((x) => x.replace(MARK_RE, "\\$&")).join("|"), "gi");
  let out = "";
  let last = 0;
  let m;
  while ((m = re.exec(src)) !== null) {
    if (m[0] === "") { re.lastIndex++; continue; }
    out += esc(src.slice(last, m.index)) + "<mark>" + esc(m[0]) + "</mark>";
    last = m.index + m[0].length;
  }
  return out + esc(src.slice(last));
}

async function runSearch(q) {
  state.search = q;
  state.trashView = false;
  state.selected.clear();
  flash("");
  if (!q) {
    await load(state.path);
    return;
  }
  let hits;
  try {
    hits = await api("/api/search?q=" + encodeURIComponent(q));
  } catch (e) {
    flashErr(e);
    return;
  }
  showBrowse();
  $("#list").hidden = hits.length === 0;
  $("#grid").hidden = true;
  $("#grid").innerHTML = "";
  const empty = $("#empty");
  empty.textContent = t("noHits");
  empty.hidden = hits.length > 0;
  $("#crumbs").innerHTML = `${esc(t("search"))}: <strong>${esc(q)}</strong> — ${esc(t("hits", { n: hits.length }))}`;
  $("#rows").innerHTML = hits.map((h) => {
    const line = h.kind === "content" ? ` <span class="muted">:${h.line}</span> ${markText(h.text || "", q)}` : "";
    return `<tr>
      <td class="chk"></td>
      <td><a class="name" data-hit="${esc(h.path)}" data-cat="${esc(h.cat || "")}">${markText(h.path, q)}</a>${line}</td>
      <td class="num"></td>
      <td class="num"></td>
      <td class="acts"><a href="${fileURL(h.path, true)}">${esc(t("download"))}</a></td>
    </tr>`;
  }).join("");
  updateControls();
}

// ---- controls ------------------------------------------------------------

function updateBulk() {
  const n = state.selected.size;
  const all = state.entries.length > 0 && state.entries.every((e) => state.selected.has(e.path));
  $("#checkAll").checked = all;
  const show = n > 0 && !state.search && !state.trashView;
  $("#bulk").hidden = !show;
  if (!show) return;
  $("#selCount").textContent = t("selectedCount", { n });
  $("#delSel").textContent = t("del");
  $("#clearSel").textContent = t("clear");
}

function updateControls() {
  const searchMode = !!state.search;
  const hideSort = state.trashView || searchMode;
  $("#trashBtn").textContent = state.trashView ? t("back") : t("trash");
  $("#emptyTrash").hidden = !state.trashView;
  $("#newFile").hidden = hideSort;
  $("#sort").hidden = hideSort;
  $("#view").hidden = hideSort;
  $("#view").textContent = state.view === "grid" ? t("listView") : t("gridView");
  $("#checkAll").hidden = hideSort;
  const labels = { name: t("colName"), size: t("colSize"), modified: t("colModified") };
  $("#sort").innerHTML = Object.entries(labels).map(([v, label]) =>
    `<option value="${v}"${v === state.sort ? " selected" : ""}>${esc(label)}</option>`).join("");
  $("#sort").value = state.sort;
  $("#thDate").textContent = state.trashView ? t("deleted") : t("colModified");
  updateQuick();
  if (hideSort) $("#quick").hidden = true;
  updateBulk();
}

function applySelection() {
  document.querySelectorAll("input.sel").forEach((cb) => {
    cb.checked = state.selected.has(cb.dataset.sel);
  });
  updateBulk();
}

function redraw() {
  if (!$("#editor").hidden) {
    $("#save").textContent = t("save");
    $("#preview").textContent = $("#edPrev").hidden ? t("preview") : t("closePreview");
    if (!$("#mdTools").hidden) updateWordCount();
    return;
  }
  updateControls();
  if (state.trashView) {
    renderTrash(state.trashItems);
    return;
  }
  if (state.search) {
    runSearch(state.search);
    return;
  }
  load(state.path);
}

// ---- drag move -----------------------------------------------------------

function dragTarget(ev) {
  return ev.target.closest("[data-drop]");
}

function onMoveOver(ev) {
  const target = dragTarget(ev);
  if (!target || !ev.dataTransfer || !ev.dataTransfer.types.includes("text/fbpath")) return;
  ev.preventDefault();
  ev.dataTransfer.dropEffect = "move";
  target.classList.add("drag-over");
}

function onMoveLeave(ev) {
  const target = dragTarget(ev);
  if (target) target.classList.remove("drag-over");
}

async function onMoveDrop(ev) {
  const target = dragTarget(ev);
  if (!target || !ev.dataTransfer || !ev.dataTransfer.types.includes("text/fbpath")) return;
  ev.preventDefault();
  ev.stopPropagation();
  target.classList.remove("drag-over");
  const from = ev.dataTransfer.getData("text/fbpath");
  if (!from) return;
  const to = join(target.dataset.drop || "", baseName(from));
  if (to === from) return;
  try {
    await api("/api/rename", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ from, to }),
    });
    await load(state.path);
  } catch (e) { flashErr(e); }
}

function onMoveStart(ev) {
  const el = ev.target.closest("a.name, a.card-open");
  if (!el || !el.dataset.path || !ev.dataTransfer) return;
  ev.dataTransfer.setData("text/fbpath", el.dataset.path);
  ev.dataTransfer.effectAllowed = "move";
}

async function showVersion() {
  try {
    const info = await api("/healthz");
    if (info && info.version && info.version !== "dev") {
      $("#ver").textContent = "filebucket " + info.version;
      $("#foot").hidden = false;
    }
  } catch (_) {}
}

// ---- wiring --------------------------------------------------------------

window.i18n.init($("#lang"), redraw);
setTheme(initialTheme(), false);
$("#theme").onclick = () => {
  const next = document.documentElement.dataset.theme === "dark" ? "light" : "dark";
  setTheme(next, true);
};

$("#home").onclick = (ev) => { ev.preventDefault(); load("", true); };
$("#mkdir").onclick = makeFolder;
$("#newFile").onclick = makeFile;
$("#pick").onclick = () => $("#file").click();
$("#quick").onchange = (ev) => {
  const path = ev.target.value;
  ev.target.value = "";
  const item = state.quickItems.find((x) => x.path === path);
  if (!item) return;
  if (item.dir) load(path, true);
  else openFile(path, item.cat);
};
$("#file").onchange = (ev) => {
  uploadItems([...ev.target.files].map((file) => ({ file, dir: "" })));
  ev.target.value = "";
};
$("#rows").onclick = onRowsClick;
$("#grid").onclick = onRowsClick;
$("#rows").addEventListener("change", (ev) => {
  const cb = ev.target.closest("input.sel");
  if (!cb) return;
  if (cb.checked) state.selected.add(cb.dataset.sel);
  else state.selected.delete(cb.dataset.sel);
  updateBulk();
});
$("#grid").addEventListener("change", (ev) => {
  const cb = ev.target.closest("input.sel");
  if (!cb) return;
  if (cb.checked) state.selected.add(cb.dataset.sel);
  else state.selected.delete(cb.dataset.sel);
  updateBulk();
});
$("#checkAll").onchange = (ev) => {
  if (ev.target.checked) {
    for (const e of state.entries) state.selected.add(e.path);
  } else {
    state.selected.clear();
  }
  applySelection();
};
$("#zipSel").onclick = () => {
  if (state.selected.size) window.location.href = zipURL([...state.selected]);
};
$("#delSel").onclick = async () => {
  const paths = [...state.selected];
  if (!paths.length || !confirm(t("deleteSelectedConfirm", { n: paths.length }))) return;
  try {
    for (const p of paths) {
      await api("/api/delete", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ path: p }),
      });
    }
    state.selected.clear();
    await load(state.path);
    flash(t("movedToTrash"));
  } catch (e) { flashErr(e); }
};
$("#clearSel").onclick = () => {
  state.selected.clear();
  applySelection();
};
$("#sort").onchange = (ev) => {
  state.sort = ev.target.value;
  setPref(PREF_KEYS.sort, state.sort);
  if (!state.search && !state.trashView) {
    renderRows(state.entries);
    updateControls();
  }
};
$("#view").onclick = () => {
  state.view = state.view === "grid" ? "list" : "grid";
  setPref(PREF_KEYS.view, state.view);
  renderRows(state.entries);
  updateControls();
};
$("#trashBtn").onclick = () => {
  if (state.trashView) load(state.path);
  else showTrash();
};
$("#emptyTrash").onclick = emptyTrash;
$("#rows").addEventListener("click", (ev) => {
  const el = ev.target.closest("[data-hit]");
  if (!el) return;
  openFile(el.dataset.hit, el.dataset.cat);
});
$("#back").onclick = () => {
  if (state.editing && $("#edText").value !== state.editing.saved) {
    if (!confirm(t("discardConfirm"))) return;
  }
  if (state.editing) clearDraft(state.editing.path);
  state.editing = null;
  load(state.path);
};
$("#save").onclick = saveEditor;
$("#preview").onclick = togglePreview;
$("#mdTools").onmousedown = (ev) => {
  if (ev.target.closest("[data-md]")) ev.preventDefault();
};
$("#mdTools").onclick = (ev) => {
  const btn = ev.target.closest("[data-md]");
  if (btn) applyMd(btn.dataset.md);
};
$("#edText").addEventListener("input", () => {
  saveDraft();
  updateWordCount();
});
$("#lbClose").onclick = closeLightbox;
$("#lbPrev").onclick = () => stepLightbox(-1);
$("#lbNext").onclick = () => stepLightbox(1);
$("#lightbox").onclick = (ev) => {
  if (ev.target.id === "lightbox") closeLightbox();
};
$("#infoClose").onclick = () => $("#infoDlg").close();
$("#infoDlg").addEventListener("click", (ev) => {
  if (ev.target === $("#infoDlg")) $("#infoDlg").close();
});
$("#q").oninput = (ev) => {
  const q = ev.target.value.trim();
  clearTimeout(searchTimer);
  searchTimer = setTimeout(() => runSearch(q), 250);
};
$("#crumbs").addEventListener("click", (ev) => {
  const a = ev.target.closest("a[data-path]");
  if (!a) return;
  ev.preventDefault();
  load(a.dataset.path, true);
});
for (const id of ["#rows", "#grid", "#crumbs"]) {
  const el = $(id);
  el.addEventListener("dragstart", onMoveStart);
  el.addEventListener("dragover", onMoveOver);
  el.addEventListener("dragleave", onMoveLeave);
  el.addEventListener("drop", onMoveDrop);
}

document.addEventListener("keydown", (ev) => {
  if (!$("#lightbox").hidden) {
    if (ev.key === "Escape") { ev.preventDefault(); closeLightbox(); }
    else if (ev.key === "ArrowLeft") { ev.preventDefault(); stepLightbox(-1); }
    else if (ev.key === "ArrowRight") { ev.preventDefault(); stepLightbox(1); }
    return;
  }
  if ($("#infoDlg").open) return;
  const el = document.activeElement;
  const tag = el && el.tagName;
  const typing = tag === "INPUT" || tag === "TEXTAREA" || (el && el.isContentEditable);
  if ((ev.ctrlKey || ev.metaKey) && ev.key.toLowerCase() === "s" && state.editing) {
    ev.preventDefault();
    saveEditor();
    return;
  }
  if ((ev.ctrlKey || ev.metaKey) && ev.key.toLowerCase() === "k" && !state.editing) {
    ev.preventDefault();
    $("#q").focus();
    return;
  }
  if (ev.key === "/" && !typing && !state.editing) {
    ev.preventDefault();
    $("#q").focus();
    return;
  }
  if ((ev.ctrlKey || ev.metaKey) && ev.shiftKey && ev.key.toLowerCase() === "n" && !state.editing) {
    ev.preventDefault();
    makeFolder();
    return;
  }
  if (ev.key === "Escape" && state.search) {
    ev.preventDefault();
    $("#q").value = "";
    runSearch("");
  }
});

window.addEventListener("popstate", () => {
  load(pathFromURL());
});

// Drag and drop uploads into the current folder.
let dragDepth = 0;
document.addEventListener("dragenter", (ev) => {
  if (!ev.dataTransfer || !ev.dataTransfer.types.includes("Files")) return;
  dragDepth++;
  $("#drop").hidden = false;
});
document.addEventListener("dragleave", () => {
  dragDepth = Math.max(0, dragDepth - 1);
  if (dragDepth === 0) $("#drop").hidden = true;
});
document.addEventListener("dragover", (ev) => ev.preventDefault());
document.addEventListener("drop", (ev) => {
  ev.preventDefault();
  dragDepth = 0;
  $("#drop").hidden = true;
  if (ev.dataTransfer && ev.dataTransfer.types.includes("Files")) {
    collectDrops(ev.dataTransfer).then(uploadItems).catch(flashErr);
  }
});
document.addEventListener("dragend", () => {
  document.querySelectorAll(".drag-over").forEach((el) => el.classList.remove("drag-over"));
});
document.addEventListener("paste", (ev) => {
  const el = document.activeElement;
  const tag = el && el.tagName;
  if (tag === "INPUT" || tag === "TEXTAREA" || (el && el.isContentEditable)) return;
  const files = ev.clipboardData && ev.clipboardData.files;
  if (files && files.length) {
    ev.preventDefault();
    uploadItems([...files].map((file) => ({ file, dir: "" })));
  }
});

if ("serviceWorker" in navigator) {
  navigator.serviceWorker.register("/sw.js").catch(() => {});
}

load(pathFromURL());
showVersion();
