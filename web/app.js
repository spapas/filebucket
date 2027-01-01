"use strict";

const $ = (s) => document.querySelector(s);
const t = (key, vars) => window.i18n.t(key, vars);

const OPEN_CATS = new Set(["html", "image", "pdf", "audio", "video"]);
const READ_CAT = "epub";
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
  sortDir: "filebucket.sortDir",
  searches: "filebucket.searches",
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
  searchSeq: 0,
  trashSeq: 0,
  editorSeq: 0,
  favs: getList(PREF_KEYS.favs),
  recent: getList(PREF_KEYS.recent),
  searches: getList(PREF_KEYS.searches),
  quickItems: [],
  visible: [],
  lastSel: null,
  sort: SORTS.has(getPref(PREF_KEYS.sort, "")) ? getPref(PREF_KEYS.sort, "") : "name",
  sortDir: getPref(PREF_KEYS.sortDir, "asc") === "desc" ? "desc" : "asc",
  view: VIEWS.has(getPref(PREF_KEYS.view, "")) ? getPref(PREF_KEYS.view, "") : "list",
  listCache: new Map(),
  trashCache: null,
  listSig: "",
  trashSig: "",
  pendingMuts: 0,
  mutSeq: 0,
};

// ---- loading feedback ----------------------------------------------------

// Every in-flight request registers a busy task so the progress bar stays up
// until all of them settle, success or error. Listing fetches dim the listing
// and stale content is blocked; optimistic mutations leave it usable.
const busy = (() => {
  const tasks = new Map();
  let nextId = 1;

  function render() {
    const on = tasks.size > 0;
    let dim = false;
    let block = false;
    for (const task of tasks.values()) {
      if (task.dim) dim = true;
      if (task.block) block = true;
    }
    $("#progress").hidden = !on;
    $("#loading").hidden = !on;
    const browse = $("#browse");
    browse.classList.toggle("is-loading", dim);
    browse.classList.toggle("is-blocked", block);
    if (on) browse.setAttribute("aria-busy", "true");
    else browse.removeAttribute("aria-busy");
  }

  function start(opts) {
    const id = nextId++;
    tasks.set(id, { dim: !!(opts && opts.dim), block: !!(opts && opts.block) });
    render();
    let done = false;
    return () => {
      if (done) return;
      done = true;
      tasks.delete(id);
      render();
    };
  }

  return { start };
})();

// withBusy wraps an action: the loading indicator runs and the clicked control
// is disabled with a spinner until the promise settles.
async function withBusy(el, fn, opts) {
  const done = busy.start(opts);
  const btn = el && el.tagName === "BUTTON" ? el : null;
  const wasDisabled = btn ? btn.disabled : false;
  if (btn) {
    btn.disabled = true;
    btn.classList.add("is-busy");
    btn.setAttribute("aria-busy", "true");
  }
  try {
    return await fn();
  } finally {
    if (btn) {
      btn.disabled = wasDisabled;
      btn.classList.remove("is-busy");
      btn.removeAttribute("aria-busy");
    }
    done();
  }
}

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

async function shareEntry(path, drop, el) {
  const form = await askForm(drop ? t("dropLink") : t("share"), [
    { name: "ttl", label: t("shareTtlPrompt"), value: "" },
    { name: "password", label: t("sharePasswordPrompt"), value: "", type: "password" },
  ]);
  if (!form) return;
  let ttlHours = 0;
  if (form.ttl.trim()) {
    ttlHours = parseInt(form.ttl.trim(), 10);
    if (!Number.isFinite(ttlHours) || ttlHours <= 0) {
      flash(errorText("bad path"));
      return;
    }
  }
  await withBusy(el, async () => {
    try {
      const out = await api("/api/share", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ path, drop: !!drop, ttlHours, password: form.password }),
      });
      const copied = await copyText(out.url);
      if (copied) flash(t("shareCopied"));
      else showValue(t("shareLink"), t("infoPath"), out.url);
    } catch (e) { flashErr(e); }
  });
}

function renderShares(items) {
  const list = $("#sharesList");
  if (!items.length) {
    list.innerHTML = `<p class="empty-dlg">${esc(t("shareEmpty"))}</p>`;
    return;
  }
  list.innerHTML = items.map((s) => `<div class="dlg-row">
    <div><strong>${esc(s.path)}</strong><span class="muted">${s.kind === "drop" ? " · drop" : ""} · ${esc(fmtDate(s.expires))}</span></div>
    <div class="acts">
      <button data-share-act="copy" data-url="${esc(s.url)}">${esc(t("copyPath"))}</button>
      <button data-share-act="revoke" data-id="${esc(s.id)}">${esc(t("revoke"))}</button>
    </div>
  </div>`).join("");
}

async function showShares() {
  await withBusy($("#sharesBtn"), async () => {
    const dlg = $("#sharesDlg");
    let items;
    try {
      items = await api("/api/shares");
    } catch (e) { flashErr(e); return; }
    renderShares(items);
    if (dlg.showModal) dlg.showModal();
    else dlg.setAttribute("open", "");
  });
}

async function refreshShares() {
  try {
    renderShares(await api("/api/shares"));
  } catch (e) { flashErr(e); }
}

async function restoreHistory(id) {
  const ed = state.editing;
  if (!ed) return;
  const path = ed.path;
  if (!await askConfirm(t("restore"), t("restoreConfirm"))) return;
  if (state.editing !== ed) return;
  await withBusy(null, async () => {
    try {
      const out = await api("/api/history/restore", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ path, id }),
      });
      if (state.editing !== ed) return;
      $("#edText").value = out.text;
      ed.saved = out.text;
      if (out.etag) ed.etag = out.etag;
      clearDraft(path);
      updateWordCount();
      if (!$("#edPrev").hidden) {
        $("#edPrev").hidden = true;
        $("#panes").classList.remove("split");
        $("#preview").textContent = t("preview");
      }
      $("#historyDlg").close();
    } catch (e) { flashErr(e); }
  });
}

async function openHistory() {
  const ed = state.editing;
  if (!ed) return;
  await withBusy($("#historyBtn"), async () => {
    let entries;
    try {
      entries = await api("/api/history?path=" + encodeURIComponent(ed.path));
    } catch (e) { flashErr(e); return; }
    if (state.editing !== ed) return;
    const list = $("#historyList");
    list.innerHTML = entries.length
      ? entries.map((h) => `<div class="dlg-row">
          <div>${esc(fmtDate(h.mod))} <span class="muted">· ${esc(fmtSize(h.size))}</span></div>
          <div class="acts"><button data-history-id="${esc(h.id)}">${esc(t("restore"))}</button></div>
        </div>`).join("")
      : `<p class="empty-dlg">${esc(t("historyEmpty"))}</p>`;
    const dlg = $("#historyDlg");
    if (dlg.showModal) dlg.showModal();
    else dlg.setAttribute("open", "");
  });
}

async function extractZip(path, el) {
  const basePath = state.path;
  await withBusy(el, async () => {
    try {
      await api("/api/extract", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ path }),
      });
      if (stillInFolder(basePath)) await load(basePath);
      updateControls();
    } catch (e) { flashErr(e); }
  });
}

async function moveSelected() {
  const paths = [...state.selected];
  if (!paths.length) return;
  const raw = await askText(t("move"), t("movePrompt"), state.path);
  if (raw === null) return;
  const dest = raw.trim().replace(/^\/+|\/+$/g, "");
  const folder = state.path;
  const moves = [];
  for (const p of paths) {
    const to = join(dest, baseName(p));
    if (to !== p) moves.push({ from: p, to });
  }
  if (!moves.length) return;
  state.selected.clear();
  const removed = removeFromFolder(folder, moves.map((m) => m.from));
  await withBusy($("#moveSel"), async () => {
    mutBegin();
    let failedAt = moves.length;
    for (let i = 0; i < moves.length; i++) {
      const { from, to } = moves[i];
      try {
        await api("/api/rename", {
          method: "POST",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify({ from, to }),
        });
        if (parent(to) !== folder) invalidateFolder(parent(to));
      } catch (e) {
        failedAt = i;
        flashErr(e);
        break;
      }
    }
    if (removed && failedAt < moves.length) {
      const remaining = new Set(moves.slice(failedAt).map((m) => m.from));
      if (stillInFolder(folder)) {
        for (const p of remaining) state.selected.add(p);
      }
      putBackInFolder(folder, removed.filter((e) => remaining.has(e.path)));
      if (stillInFolder(folder)) applySelection();
    }
    mutEnd();
  });
  if (stillInFolder(folder)) updateControls();
}

async function copyEntryPath(path) {
  if (await copyText(path)) flash(t("copied"));
  else showValue(t("copyPath"), t("infoPath"), path);
}

async function showInfo(path, el) {
  await withBusy(el, async () => {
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
  });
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

function askConfirm(title, message, opts = {}) {
  const dlg = $("#askDlg");
  const fields = $("#askFields");
  const ok = $("#askOk");
  const cancel = $("#askCancel");
  const close = $("#askClose");
  $("#askTitle").textContent = title;
  fields.innerHTML = message ? `<p class="ask-msg">${esc(message)}</p>` : "";
  ok.textContent = opts.okLabel || t("ok");
  ok.className = opts.danger ? "danger" : "primary";
  cancel.hidden = !!opts.hideCancel;
  cancel.textContent = t("cancel");
  return new Promise((resolve) => {
    let done = false;
    const finish = (val) => {
      if (done) return;
      done = true;
      ok.onclick = null;
      cancel.onclick = null;
      close.onclick = null;
      dlg.onclick = null;
      dlg.oncancel = null;
      if (dlg.open) dlg.close();
      resolve(val);
    };
    ok.onclick = () => finish(true);
    cancel.onclick = () => finish(false);
    close.onclick = () => finish(false);
    dlg.onclick = (ev) => { if (ev.target === dlg) finish(false); };
    dlg.oncancel = (ev) => { ev.preventDefault(); finish(false); };
    if (dlg.open) dlg.close();
    dlg.showModal();
    ok.focus();
  });
}

function askForm(title, defs, opts = {}) {
  const dlg = $("#askDlg");
  const fields = $("#askFields");
  const ok = $("#askOk");
  const cancel = $("#askCancel");
  const close = $("#askClose");
  $("#askTitle").textContent = title;
  fields.innerHTML = defs.map((f, i) =>
    `<label>${esc(f.label)}<input id="askField${i}" type="${esc(f.type || "text")}" value="${esc(f.value || "")}" placeholder="${esc(f.placeholder || "")}"${f.readonly ? " readonly" : ""}></label>`).join("");
  ok.textContent = opts.okLabel || t("ok");
  ok.className = "primary";
  cancel.hidden = !!opts.hideCancel;
  cancel.textContent = t("cancel");
  return new Promise((resolve) => {
    let done = false;
    const read = () => {
      const out = {};
      defs.forEach((f, i) => { out[f.name] = $("#askField" + i).value; });
      return out;
    };
    const finish = (val) => {
      if (done) return;
      done = true;
      ok.onclick = null;
      cancel.onclick = null;
      close.onclick = null;
      dlg.onclick = null;
      dlg.oncancel = null;
      fields.onkeydown = null;
      if (dlg.open) dlg.close();
      resolve(val);
    };
    ok.onclick = () => finish(read());
    cancel.onclick = () => finish(null);
    close.onclick = () => finish(null);
    dlg.onclick = (ev) => { if (ev.target === dlg) finish(null); };
    dlg.oncancel = (ev) => { ev.preventDefault(); finish(null); };
    fields.onkeydown = (ev) => {
      if (ev.key === "Enter") { ev.preventDefault(); ok.click(); }
    };
    if (dlg.open) dlg.close();
    dlg.showModal();
    const first = $("#askField0");
    if (first) {
      first.focus();
      if (!defs[0].readonly) first.select();
    } else {
      ok.focus();
    }
  });
}

async function askText(title, label, value) {
  const out = await askForm(title, [{ name: "value", label, value: value || "" }]);
  return out ? out.value : null;
}

function showValue(title, label, value) {
  return askForm(title, [{ name: "value", label, value, readonly: true }], { okLabel: t("close"), hideCancel: true });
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
const readURL = (p) => "/read?path=" + encodeURIComponent(p);

// normPath drops leading and trailing slashes so a folder path spelled with a
// trailing slash still matches the paths returned by the server.
const normPath = (p) => String(p || "").replace(/^\/+|\/+$/g, "");

function pathFromURL() {
  const raw = new URLSearchParams(location.search).get("path") || "";
  return normPath(raw);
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

// uiLang is part of the rendering signatures: rows carry translated labels and
// tooltips that i18n.apply() cannot refresh, so a language change must count
// as a listing change and repaint the rows.
function uiLang() {
  return (window.i18n && window.i18n.lang) || "";
}

function entriesSig(entries) {
  return uiLang() + "|" + JSON.stringify(entries.map((e) => [e.path, e.dir, e.size, e.mod, e.cat || ""]));
}

function trashSig(items) {
  return uiLang() + "|" + JSON.stringify(items.map((e) => [e.id, e.path, e.size, e.deleted]));
}

// pruneSelection drops selected paths that are no longer in the listing, so a
// stale selection (after a drag-move or an external delete) never reaches the
// bulk toolbar, zip or delete.
function pruneSelection(entries) {
  if (!state.selected.size) return false;
  const keep = new Set(entries.map((e) => e.path));
  let changed = false;
  for (const p of [...state.selected]) {
    if (!keep.has(p)) {
      state.selected.delete(p);
      changed = true;
    }
  }
  return changed;
}

function cacheFolder(path, entries) {
  state.listCache.delete(path);
  state.listCache.set(path, entries);
  while (state.listCache.size > 40) {
    const oldest = state.listCache.keys().next().value;
    if (oldest === path || oldest === state.path) break;
    state.listCache.delete(oldest);
  }
}

// applyEntries paints a folder listing, skipping the DOM rebuild when the
// listing already shows exactly these entries: a refresh landing after an
// optimistic update or a cached redraw must not flicker.
function applyEntries(entries) {
  const sig = entriesSig(entries);
  state.entries = entries;
  if (!state.trashView && !state.search) pruneSelection(entries);
  if (!state.trashView && !state.search && sig === state.listSig) {
    applySelection();
    updateControls();
    return;
  }
  renderRows(entries);
  updateControls();
}

// clearListing blanks the listing while another folder loads so rows of the
// previous folder are never shown under the new crumbs.
function clearListing() {
  state.entries = [];
  state.visible = [];
  state.listSig = "";
  $("#rows").innerHTML = "";
  $("#grid").innerHTML = "";
  $("#list").hidden = true;
  $("#grid").hidden = true;
  $("#empty").hidden = true;
}

async function load(path, push = false) {
  const seq = ++state.loadSeq;
  ++state.editorSeq; // cancels any editor still loading from an earlier click
  path = normPath(path);
  if (push && path === state.path && !state.trashView && !state.search) push = false;
  state.path = path;
  state.search = "";
  state.trashView = false;
  state.selected.clear();
  $("#q").value = "";
  showBrowse();
  flash("");
  syncURL(path, push);
  renderCrumbs(path);
  // Back/forward and breadcrumbs show the cached listing straight away; the
  // server refresh below reconciles it when it lands.
  const cached = state.listCache.get(path);
  if (cached) {
    applyEntries(cached);
  } else {
    clearListing();
  }
  updateControls();
  const done = busy.start({ dim: !cached, block: !cached });
  let entries;
  let mutAtStart = 0;
  try {
    // Wait out an optimistic mutation still awaiting the server: fetching now
    // would return pre-mutation state and flicker the listing back.
    await waitForMuts();
    if (seq !== state.loadSeq) return;
    mutAtStart = state.mutSeq;
    entries = await api("/api/list?path=" + encodeURIComponent(path));
  } catch (e) {
    if (seq === state.loadSeq) flashErr(e);
    return;
  } finally {
    done();
  }
  // Drop a listing that started before an optimistic change or a mutation
  // settlement: repainting it would momentarily show state the user changed.
  if (seq !== state.loadSeq || mutAtStart !== state.mutSeq) return;
  cacheFolder(path, entries);
  applyEntries(entries);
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
  const sign = state.sortDir === "desc" ? -1 : 1;
  const nameCmp = (a, b) => a.name.localeCompare(b.name, undefined, { sensitivity: "base" });
  out.sort((a, b) => {
    if (a.dir !== b.dir) return a.dir ? -1 : 1;
    if (state.sort === "size") return sign * (a.size - b.size) || nameCmp(a, b);
    if (state.sort === "modified") return sign * (a.mod - b.mod) || nameCmp(a, b);
    return sign * nameCmp(a, b);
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
    `<button class="icon-act" data-act="drop" data-path="${esc(e.path)}" title="${esc(t("dropLink"))}" aria-label="${esc(t("dropLink"))}">📥</button>` +
    actionIcons(e) +
    `<button data-act="rename" data-path="${esc(e.path)}" data-name="${esc(e.name)}">${esc(t("rename"))}</button>` +
    `<button data-act="delete" data-path="${esc(e.path)}">${esc(t("del"))}</button>`;
}

function fileActions(e) {
  let html = "";
  if (e.cat === "text" || e.cat === "markdown") {
    html += `<button data-act="edit" data-path="${esc(e.path)}" data-cat="${esc(e.cat)}">${esc(t("edit"))}</button>`;
  }
  if (e.cat === READ_CAT) {
    html += `<a href="${readURL(e.path)}">${esc(t("read"))}</a>`;
  }
  if (OPEN_CATS.has(e.cat)) {
    html += `<a href="${fileURL(e.path)}" target="_blank" rel="noopener">${esc(t("open"))}</a>`;
  }
  html += `<a href="${fileURL(e.path, true)}">${esc(t("download"))}</a>`;
  if (e.name.toLowerCase().endsWith(".zip")) {
    html += `<button data-act="extract" data-path="${esc(e.path)}">${esc(t("extract"))}</button>`;
  }
  html += actionIcons(e);
  html += `<button data-act="rename" data-path="${esc(e.path)}" data-name="${esc(e.name)}">${esc(t("rename"))}</button>`;
  html += `<button data-act="delete" data-path="${esc(e.path)}">${esc(t("del"))}</button>`;
  return html;
}

function renderRows(entries) {
  state.entries = entries;
  state.listSig = entriesSig(entries);
  const sorted = sortEntries(entries);
  state.visible = sorted;
  const showGrid = !state.search && !state.trashView && state.view === "grid";
  const checks = !state.search && !state.trashView;
  const empty = $("#empty");
  empty.textContent = t("empty");
  empty.hidden = sorted.length > 0;
  $("#list").hidden = showGrid || sorted.length === 0;
  $("#grid").hidden = !showGrid || sorted.length === 0;

  $("#rows").innerHTML = sorted.map((e) => {
    const icon = e.dir ? "📁 " : (e.cat === "image" ? "🖼️ " : e.cat === READ_CAT ? "📖 " : "📄 ");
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
      : `<span class="ico">${e.dir ? "📁" : e.cat === READ_CAT ? "📖" : "📄"}</span>`;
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
  if (cat === READ_CAT) {
    window.location.href = readURL(path);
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
      else await withBusy(el, () => openFile(path, el.dataset.cat));
      break;
    case "edit":
      openEditor(path, el.dataset.cat);
      break;
    case "share":
      shareEntry(path, false, el);
      break;
    case "drop":
      shareEntry(path, true, el);
      break;
    case "extract":
      extractZip(path, el);
      break;
    case "copy":
      copyEntryPath(path);
      break;
    case "fav":
      toggleFav(path, el.dataset.dir, el.dataset.cat);
      break;
    case "info":
      showInfo(path, el);
      break;
    case "rename":
      renameEntry(path, el.dataset.name, el);
      break;
    case "delete":
      deleteEntry(path, el);
      break;
    case "restore":
      restoreEntry(el.dataset.id, el);
      break;
    case "purge":
      purgeEntry(el.dataset.id, el.dataset.path, el);
      break;
  }
}

// ---- optimistic updates --------------------------------------------------

// folderView returns the listing in memory for a folder: the live listing when
// it is on screen, otherwise its cached copy. Null when nothing is known.
function folderView(folder) {
  if (!state.trashView && !state.search && state.path === folder) {
    return { entries: state.entries };
  }
  if (state.listCache.has(folder)) return { entries: state.listCache.get(folder) };
  return null;
}

// setFolderEntries stores an optimistic listing change and repaints when that
// folder is on screen. It bumps mutSeq so a background refresh that started
// earlier is discarded instead of overwriting the change.
function setFolderEntries(folder, entries) {
  state.mutSeq++;
  cacheFolder(folder, entries);
  if (!state.trashView && !state.search && state.path === folder) {
    state.entries = entries;
    renderRows(entries);
    updateControls();
  }
}

// removeFromFolder drops the given paths from a folder listing optimistically
// and returns the removed entries so the caller can restore them on error.
function removeFromFolder(folder, paths) {
  const view = folderView(folder);
  if (!view) return null;
  const gone = new Set(paths);
  const removed = view.entries.filter((e) => gone.has(e.path));
  if (!removed.length) return null;
  setFolderEntries(folder, view.entries.filter((e) => !gone.has(e.path)));
  return removed;
}

// putBackInFolder reverts an optimistic removal without clobbering other
// changes made in the meantime.
function putBackInFolder(folder, entries) {
  if (!entries || !entries.length) return;
  const view = folderView(folder);
  const cur = view ? view.entries : [];
  const have = new Set(cur.map((e) => e.path));
  const extra = entries.filter((e) => !have.has(e.path));
  if (!extra.length) return;
  setFolderEntries(folder, [...cur, ...extra]);
}

// destinationTaken reports whether the folder listing already has an entry at
// the target path. Renaming onto it is rejected by the server, so there is
// nothing to show optimistically: the action waits for the server reply.
function destinationTaken(folder, to) {
  if (parent(to) !== folder) return false;
  const view = folderView(folder);
  return !!view && view.entries.some((e) => e.path === to);
}

// ---- mutation bookkeeping ------------------------------------------------

// pendingMuts counts optimistic changes still awaiting the server. A fetch that
// would race one waits until they settle (waitForMuts), and every settlement
// bumps mutSeq so a fetch that began earlier is discarded; the current view is
// then reconciled against the server so the optimistic guess never sticks.
let mutWaiters = [];

function mutBegin() {
  state.pendingMuts++;
}

function mutEnd() {
  state.mutSeq++;
  state.pendingMuts = Math.max(0, state.pendingMuts - 1);
  if (state.pendingMuts === 0) {
    const waiters = mutWaiters;
    mutWaiters = [];
    for (const w of waiters) w();
    reconcileView();
  }
}

function waitForMuts() {
  if (state.pendingMuts <= 0) return Promise.resolve();
  return new Promise((resolve) => mutWaiters.push(resolve));
}

function reconcileView() {
  if (state.editing) return;
  if (state.trashView) reconcileTrash();
  else if (!state.search) refreshCurrent();
}

function sortTrash(items) {
  return [...items].sort((a, b) => b.deleted - a.deleted);
}

function invalidateTrash() {
  state.trashCache = null;
  state.trashSig = "";
}

function invalidateFolder(folder) {
  if (folder !== state.path) state.listCache.delete(folder);
  else if (state.trashView || state.search) state.listCache.delete(folder);
}

async function renameEntry(path, name, el) {
  const next = await askText(t("rename"), t("newNamePrompt"), name);
  if (!next || next === name) return;
  const trimmed = next.trim();
  if (!trimmed || trimmed === name) return;
  const from = path;
  const to = join(parent(from), trimmed);
  if (to === from) return;
  const folder = state.path;
  const entry = state.entries.find((e) => e.path === from);
  const optimistic = !!entry && !state.trashView && !state.search && state.path === folder && !destinationTaken(folder, to);
  const wasSelected = state.selected.has(from);
  let renamed = null;
  let ok = false;
  await withBusy(el, async () => {
    mutBegin();
    try {
      if (optimistic) {
        renamed = { ...entry, name: trimmed, path: to };
        if (wasSelected) {
          state.selected.delete(from);
          state.selected.add(to);
        }
        // Match by identity: another entry may already sit at the target path.
        setFolderEntries(folder, state.entries.map((e) => (e === entry ? renamed : e)));
      }
      await api("/api/rename", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ from, to }),
      });
      ok = true;
      if (parent(to) !== folder) invalidateFolder(parent(to));
      if (!optimistic) invalidateFolder(folder);
    } catch (e) {
      if (renamed) {
        const view = folderView(folder);
        if (view) {
          // Revert only this operation's entry, never a pre-existing sibling.
          const back = view.entries.map((e) => (e === renamed ? entry : e));
          if (wasSelected) {
            state.selected.delete(to);
            state.selected.add(from);
          }
          setFolderEntries(folder, back);
        }
      }
      flashErr(e);
    } finally {
      mutEnd();
    }
  });
  // A non-optimistic rename (known destination collision) relies on the
  // server reply: refresh the folder if it was accepted after all.
  if (ok && !optimistic && stillInFolder(folder)) await load(folder);
}

async function deleteEntry(path, el) {
  if (!await askConfirm(t("del"), t("deleteConfirm", { path }), { danger: true })) return;
  const folder = state.path;
  const entry = state.entries.find((e) => e.path === path);
  const optimistic = !!entry && !state.trashView && !state.search && state.path === folder;
  const wasSelected = state.selected.has(path);
  let removed = null;
  if (optimistic) {
    if (wasSelected) state.selected.delete(path);
    removed = removeFromFolder(folder, [path]);
  }
  await withBusy(el, async () => {
    mutBegin();
    try {
      await api("/api/delete", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ path }),
      });
      invalidateTrash();
      if (stillInFolder(folder)) flash(t("movedToTrash"));
    } catch (e) {
      if (removed) {
        if (wasSelected && stillInFolder(folder)) state.selected.add(path);
        putBackInFolder(folder, removed);
        if (wasSelected && stillInFolder(folder)) applySelection();
      }
      flashErr(e);
    } finally {
      mutEnd();
    }
  });
}

// ---- trash ---------------------------------------------------------------

function renderTrashCrumbs() {
  const nav = $("#crumbs");
  $("#crumbs").innerHTML = `<a data-path="">${esc(t("root"))}</a><span class="sep">/</span><strong>${esc(t("trash"))}</strong>`;
}

function renderTrash(items) {
  state.trashItems = items;
  state.trashCache = items;
  state.trashSig = trashSig(items);
  state.entries = [];
  state.listSig = "";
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

function setTrashItems(items) {
  state.mutSeq++;
  state.trashCache = items;
  if (state.trashView) renderTrash(items);
}

async function showTrash() {
  const seq = ++state.trashSeq;
  ++state.loadSeq;
  ++state.searchSeq;
  state.trashView = true;
  state.search = "";
  state.selected.clear();
  $("#q").value = "";
  showBrowse();
  flash("");
  if (state.trashCache) {
    renderTrash(state.trashCache);
  } else {
    renderTrashCrumbs();
    clearListing();
  }
  updateControls();
  const done = busy.start({ dim: !state.trashCache, block: !state.trashCache });
  let items;
  let mutAtStart = 0;
  try {
    // Never race a pending restore/purge/empty: wait for it to settle so the
    // fetched trash list already reflects it.
    await waitForMuts();
    if (seq !== state.trashSeq) return;
    mutAtStart = state.mutSeq;
    items = await api("/api/trash");
  } catch (e) {
    if (seq === state.trashSeq) flashErr(e);
    return;
  } finally {
    done();
  }
  if (seq !== state.trashSeq || !state.trashView || mutAtStart !== state.mutSeq) return;
  state.trashCache = items;
  if (trashSig(items) === state.trashSig) {
    state.trashItems = items;
    updateControls();
    return;
  }
  renderTrash(items);
}

// reconcileTrash refreshes the trash list in the background after an optimistic
// mutation settled, so a server rejection or a concurrent change is picked up
// even though the periodic refresh skips the trash view.
async function reconcileTrash() {
  if (!state.trashView) return;
  const seq = state.trashSeq;
  const mutAtStart = state.mutSeq;
  let items;
  try {
    items = await api("/api/trash");
  } catch (_) {
    return;
  }
  if (seq !== state.trashSeq || !state.trashView || state.pendingMuts > 0 || mutAtStart !== state.mutSeq) return;
  state.trashCache = items;
  if (trashSig(items) === state.trashSig) {
    state.trashItems = items;
    updateControls();
    return;
  }
  renderTrash(items);
}

async function restoreEntry(id, el) {
  await withBusy(el, async () => {
    const list = state.trashView ? state.trashItems : (state.trashCache || []);
    const item = list.find((x) => x.id === id);
    mutBegin();
    if (item) setTrashItems(list.filter((x) => x.id !== id));
    try {
      await api("/api/restore", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ id }),
      });
      if (item) {
        state.listCache.delete(parent(item.path));
      }
    } catch (e) {
      if (item) {
        const cur = state.trashCache || [];
        if (!cur.some((x) => x.id === id)) setTrashItems(sortTrash([...cur, item]));
      }
      flashErr(e);
    } finally {
      mutEnd();
    }
  });
}

async function purgeEntry(id, path, el) {
  if (!await askConfirm(t("purge"), t("purgeConfirm", { path }), { danger: true })) return;
  await withBusy(el, async () => {
    const list = state.trashView ? state.trashItems : (state.trashCache || []);
    const item = list.find((x) => x.id === id);
    mutBegin();
    if (item) setTrashItems(list.filter((x) => x.id !== id));
    try {
      await api("/api/trash/purge", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ id }),
      });
    } catch (e) {
      if (item) {
        const cur = state.trashCache || [];
        if (!cur.some((x) => x.id === id)) setTrashItems(sortTrash([...cur, item]));
      }
      flashErr(e);
    } finally {
      mutEnd();
    }
  });
}

async function emptyTrash() {
  if (!await askConfirm(t("emptyTrash"), t("emptyTrashConfirm"), { danger: true })) return;
  const before = state.trashCache || (state.trashView ? state.trashItems : []);
  await withBusy($("#emptyTrash"), async () => {
    mutBegin();
    if (before.length) setTrashItems([]);
    try {
      await api("/api/trash/empty", { method: "POST" });
    } catch (e) {
      if (before.length) setTrashItems(sortTrash(before));
      flashErr(e);
    } finally {
      mutEnd();
    }
  });
}

// ---- folder + upload -----------------------------------------------------

function stillInFolder(basePath) {
  return state.path === basePath && !state.search && !state.trashView;
}

async function makeFolder() {
  const basePath = state.path;
  const name = await askText(t("newFolder"), t("folderPrompt"), "");
  if (!name || !name.trim()) return;
  await withBusy($("#mkdir"), async () => {
    try {
      await api("/api/mkdir", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ path: join(basePath, name.trim()) }),
      });
      if (stillInFolder(basePath)) await load(basePath);
    } catch (e) { flashErr(e); }
  });
}

async function makeFile() {
  const basePath = state.path;
  let name = await askText(t("newFile"), t("fileNamePrompt"), "note.md");
  if (!name || !name.trim()) return;
  name = name.trim();
  if (!name.includes(".")) name += ".md";
  const path = join(basePath, name);
  await withBusy($("#newFile"), async () => {
    try {
      await api("/api/newfile", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ path }),
      });
      if (stillInFolder(basePath)) await load(basePath);
      await openEditor(path, /\.(md|markdown)$/i.test(name) ? "markdown" : "text");
    } catch (e) { flashErr(e); }
  });
}

function uploadGroup(targetDir, items, onProgress) {
  return new Promise((resolve, reject) => {
    const fd = new FormData();
    for (const it of items) fd.append("file", it.file, it.name || it.file.name);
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
  // The destination folder is fixed when the upload starts, even if the user
  // navigates elsewhere while the confirmation dialog or the upload runs.
  const basePath = state.path;
  items = items.map((it) => ({ file: it.file, dir: it.dir || "", name: it.file.name }));
  const existing = new Set(state.entries.filter((e) => !e.dir).map((e) => e.name.toLowerCase()));
  const dups = items.filter((it) => !it.dir && existing.has(it.name.toLowerCase()));
  if (dups.length) {
    const names = dups.map((it) => it.name).join(", ");
    if (!await askConfirm(t("upload"), t("overwriteConfirm", { names }))) {
      const used = new Set(existing);
      for (const it of dups) {
        const dot = it.name.lastIndexOf(".");
        const stem = dot > 0 ? it.name.slice(0, dot) : it.name;
        const ext = dot > 0 ? it.name.slice(dot) : "";
        let candidate = it.name;
        let n = 1;
        while (used.has(candidate.toLowerCase())) {
          candidate = `${stem} (${n})${ext}`;
          n++;
        }
        used.add(candidate.toLowerCase());
        it.name = candidate;
      }
    }
  }
  if (!items.length) return;
  const groups = new Map();
  for (const it of items) {
    const dir = it.dir || "";
    if (!groups.has(dir)) groups.set(dir, []);
    groups.get(dir).push(it);
  }
  const totalBytes = items.reduce((sum, it) => sum + (it.file.size || 0), 0) || 1;
  let doneBytes = 0;
  const btn = $("#pick");
  btn.disabled = true;
  const done = busy.start();
  flash(t("uploadProgress", { n: 0 }));
  try {
    for (const [dir, group] of groups) {
      const target = normPath(join(basePath, dir));
      await uploadGroup(target, group, (loaded) => {
        const pct = Math.min(100, Math.round((doneBytes + loaded) / totalBytes * 100));
        flash(t("uploadProgress", { n: pct }));
      });
      doneBytes += group.reduce((sum, it) => sum + (it.file.size || 0), 0);
    }
    if (stillInFolder(basePath)) await load(basePath);
  } catch (e) {
    flashErr(e);
    // Refresh so a commit-phase failure still shows whatever was saved.
    if (stillInFolder(basePath)) await load(basePath);
  } finally {
    btn.disabled = false;
    done();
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
  // Only the latest open request may fill the editor: an older, slower
  // response must never overwrite what the user opened later.
  const seq = ++state.editorSeq;
  let data;
  try {
    data = await api("/api/text?path=" + encodeURIComponent(path));
  } catch (e) {
    if (seq === state.editorSeq) flashErr(e);
    return;
  }
  if (seq !== state.editorSeq) return;
  let text = data.text;
  const raw = getPref(draftKey(path), "");
  if (raw) {
    let draft = null;
    try { draft = JSON.parse(raw); } catch (_) {}
    if (draft && typeof draft.text === "string" && draft.text !== data.text) {
      if (await askConfirm(t("edit"), t("draftRestore"))) text = draft.text;
      else clearDraft(path);
    } else {
      clearDraft(path);
    }
  }
  if (seq !== state.editorSeq) return;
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
  // Capture the editor being saved: a slow request or a conflict dialog must
  // never update the state of an editor the user opened afterwards.
  const ed = state.editing;
  if (!ed) return;
  const path = ed.path;
  const text = $("#edText").value;
  const btn = $("#save");
  btn.disabled = true;
  const done = busy.start();
  try {
    let out;
    try {
      out = await putText(path, text, ed.etag);
    } catch (e) {
      if (e.status !== 409) throw e;
      if (!await askConfirm(t("save"), t("conflictConfirm"))) return;
      if (state.editing !== ed) return;
      out = await putText(path, text, "");
    }
    ed.saved = text;
    if (out && out.etag) ed.etag = out.etag;
    clearDraft(path);
    if (state.editing === ed) {
      btn.textContent = t("saved");
      setTimeout(() => { if (state.editing === ed) btn.textContent = t("save"); }, 900);
    }
  } catch (e) {
    flashErr(e);
  } finally {
    btn.disabled = false;
    done();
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
  const done = busy.start();
  let html;
  try {
    html = await api("/api/render", { method: "POST", body: $("#edText").value });
  } catch (e) {
    flashErr(e);
    return;
  } finally {
    done();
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

function updateSearchHistory() {
  const dl = $("#searchHistory");
  if (dl) dl.innerHTML = state.searches.map((s) => `<option value="${esc(s)}"></option>`).join("");
}

function rememberSearch(q) {
  state.searches = [q, ...state.searches.filter((s) => s !== q)].slice(0, 8);
  setList(PREF_KEYS.searches, state.searches);
  updateSearchHistory();
}

async function runSearch(q) {
  const seq = ++state.searchSeq;
  ++state.loadSeq;
  state.search = q;
  state.trashView = false;
  state.selected.clear();
  flash("");
  if (!q) {
    await load(state.path);
    return;
  }
  const done = busy.start({ dim: true, block: true });
  let hits;
  try {
    hits = await api("/api/search?q=" + encodeURIComponent(q));
  } catch (e) {
    if (seq === state.searchSeq) flashErr(e);
    return;
  } finally {
    done();
  }
  if (seq !== state.searchSeq || state.search !== q) return;
  rememberSearch(q);
  showBrowse();
  state.listSig = "";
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
  $("#sharesBtn").hidden = hideSort;
  $("#sort").hidden = hideSort;
  $("#view").hidden = hideSort;
  $("#view").textContent = state.view === "grid" ? t("listView") : t("gridView");
  $("#checkAll").hidden = hideSort;
  const labels = { name: t("colName"), size: t("colSize"), modified: t("colModified") };
  $("#sort").innerHTML = Object.entries(labels).map(([v, label]) =>
    `<option value="${v}"${v === state.sort ? " selected" : ""}>${esc(label)}</option>`).join("");
  $("#sort").value = state.sort;
  $("#thDate").textContent = state.trashView ? t("deleted") : t("colModified");
  document.querySelectorAll("#list th[data-sort]").forEach((th) => {
    if (!hideSort && th.dataset.sort === state.sort) {
      th.setAttribute("aria-sort", state.sortDir === "asc" ? "ascending" : "descending");
    } else {
      th.removeAttribute("aria-sort");
    }
  });
  const filters = $("#filters");
  filters.hidden = !searchMode;
  if (searchMode) {
    const toks = state.search.toLowerCase().split(/\s+/).filter(Boolean);
    filters.querySelectorAll("[data-add]").forEach((b) => {
      b.classList.toggle("active", toks.includes(b.dataset.add.toLowerCase()));
    });
    const scope = $("#scopeBtn");
    scope.hidden = !state.path;
    const inTok = state.path ? "in:" + state.path.toLowerCase() : "";
    scope.classList.toggle("active", !!state.path && toks.includes(inTok));
  }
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
  const folder = state.path;
  const entry = state.entries.find((e) => e.path === from);
  const inPlace = parent(to) === folder;
  const optimistic = !!entry && !state.trashView && !state.search && state.path === folder &&
    !(inPlace && destinationTaken(folder, to));
  const wasSelected = state.selected.has(from);
  let selMoved = false;
  let removed = null;
  let renamed = null;
  let ok = false;
  await withBusy(null, async () => {
    mutBegin();
    try {
      if (optimistic) {
        // The dragged row leaves its old path (or takes a new one in place):
        // move the selection with it, or drop it when it left the folder.
        if (wasSelected) {
          state.selected.delete(from);
          if (inPlace) state.selected.add(to);
          selMoved = true;
        }
        if (inPlace) {
          renamed = { ...entry, name: baseName(to), path: to };
          // Identity match: never touch another entry that happens to share the
          // target path when a rename collides.
          setFolderEntries(folder, state.entries.map((e) => (e === entry ? renamed : e)));
        } else {
          removed = removeFromFolder(folder, [from]);
        }
      }
      await api("/api/rename", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ from, to }),
      });
      ok = true;
      if (wasSelected && !selMoved) {
        state.selected.delete(from);
        if (inPlace) state.selected.add(to);
        selMoved = true;
        if (stillInFolder(folder)) applySelection();
      }
      if (!inPlace) invalidateFolder(parent(to));
      if (!optimistic) invalidateFolder(folder);
    } catch (e) {
      if (selMoved) {
        if (inPlace) state.selected.delete(to);
        state.selected.add(from);
        selMoved = false;
      }
      if (renamed) {
        const view = folderView(folder);
        if (view) {
          // Revert only this operation's entry, keeping any existing sibling.
          setFolderEntries(folder, view.entries.map((x) => (x === renamed ? entry : x)));
        }
      } else if (removed) {
        putBackInFolder(folder, removed);
      }
      if (stillInFolder(folder)) applySelection();
      flashErr(e);
    } finally {
      mutEnd();
    }
  });
  if (ok && !optimistic && inPlace && stillInFolder(folder)) await load(folder);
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
$("#photoBtn").onclick = () => $("#photo").click();
$("#photo").onchange = (ev) => {
  uploadItems([...ev.target.files].map((file) => ({ file, dir: "" })));
  ev.target.value = "";
};
$("#rows").onclick = onRowsClick;
$("#grid").onclick = onRowsClick;

function onSelClick(ev) {
  const cb = ev.target.closest("input.sel");
  if (!cb) return;
  const path = cb.dataset.sel;
  const checked = cb.checked;
  if (ev.shiftKey && state.lastSel && state.lastSel !== path) {
    const paths = state.visible.map((e) => e.path);
    const a = paths.indexOf(state.lastSel);
    const b = paths.indexOf(path);
    if (a >= 0 && b >= 0) {
      const lo = Math.min(a, b);
      const hi = Math.max(a, b);
      for (let i = lo; i <= hi; i++) {
        if (checked) state.selected.add(paths[i]);
        else state.selected.delete(paths[i]);
      }
      state.lastSel = path;
      applySelection();
      return;
    }
  }
  if (checked) state.selected.add(path);
  else state.selected.delete(path);
  state.lastSel = path;
  updateBulk();
}

$("#rows").addEventListener("click", onSelClick);
$("#grid").addEventListener("click", onSelClick);
$("#checkAll").onchange = (ev) => {
  if (ev.target.checked) {
    for (const e of state.visible) state.selected.add(e.path);
  } else {
    state.selected.clear();
  }
  applySelection();
};
$("#zipSel").onclick = () => {
  if (state.selected.size) window.location.href = zipURL([...state.selected]);
};
$("#moveSel").onclick = moveSelected;
$("#delSel").onclick = async () => {
  const paths = [...state.selected];
  if (!paths.length || !await askConfirm(t("del"), t("deleteSelectedConfirm", { n: paths.length }), { danger: true })) return;
  const folder = state.path;
  state.selected.clear();
  const removed = removeFromFolder(folder, paths);
  await withBusy($("#delSel"), async () => {
    mutBegin();
    let failedAt = paths.length;
    for (let i = 0; i < paths.length; i++) {
      try {
        await api("/api/delete", {
          method: "POST",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify({ path: paths[i] }),
        });
      } catch (e) {
        failedAt = i;
        flashErr(e);
        break;
      }
    }
    if (failedAt > 0) invalidateTrash();
    if (failedAt < paths.length) {
      const remaining = paths.slice(failedAt);
      if (stillInFolder(folder)) {
        for (const p of remaining) state.selected.add(p);
      }
      putBackInFolder(folder, (removed || []).filter((e) => remaining.includes(e.path)));
      if (stillInFolder(folder)) applySelection();
    } else if (stillInFolder(folder)) {
      flash(t("movedToTrash"));
    }
    mutEnd();
  });
};
$("#clearSel").onclick = () => {
  state.selected.clear();
  applySelection();
};
function setSortField(field, dir) {
  state.sort = field;
  state.sortDir = dir;
  setPref(PREF_KEYS.sort, field);
  setPref(PREF_KEYS.sortDir, dir);
  if (!state.search && !state.trashView) {
    renderRows(state.entries);
    updateControls();
  }
}

$("#sort").onchange = (ev) => {
  const field = ev.target.value;
  setSortField(field, field === "name" ? "asc" : "desc");
};
$("#list thead").addEventListener("click", (ev) => {
  const th = ev.target.closest("th[data-sort]");
  if (!th || state.trashView || state.search) return;
  const field = th.dataset.sort;
  if (state.sort === field) {
    setSortField(field, state.sortDir === "asc" ? "desc" : "asc");
  } else {
    setSortField(field, field === "name" ? "asc" : "desc");
  }
});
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
$("#sharesBtn").onclick = showShares;
$("#sharesClose").onclick = () => $("#sharesDlg").close();
$("#sharesDlg").addEventListener("click", (ev) => {
  if (ev.target === $("#sharesDlg")) $("#sharesDlg").close();
});
$("#sharesList").onclick = async (ev) => {
  const btn = ev.target.closest("[data-share-act]");
  if (!btn) return;
  if (btn.dataset.shareAct === "copy") {
    const ok = await copyText(btn.dataset.url);
    if (ok) flash(t("shareCopied"));
    else showValue(t("shareLink"), t("infoPath"), btn.dataset.url);
  } else if (btn.dataset.shareAct === "revoke") {
    await withBusy(btn, async () => {
      try {
        await api("/api/shares/revoke", {
          method: "POST",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify({ id: btn.dataset.id }),
        });
        await refreshShares();
      } catch (e) { flashErr(e); }
    });
  }
};
$("#historyBtn").onclick = openHistory;
$("#historyClose").onclick = () => $("#historyDlg").close();
$("#historyDlg").addEventListener("click", (ev) => {
  if (ev.target === $("#historyDlg")) $("#historyDlg").close();
});
$("#historyList").onclick = (ev) => {
  const btn = ev.target.closest("[data-history-id]");
  if (btn) restoreHistory(btn.dataset.historyId);
};
$("#filters").onclick = (ev) => {
  const cur = () => $("#q").value.trim().split(/\s+/).filter(Boolean);
  if (ev.target.id === "scopeBtn") {
    if (!state.path) return;
    const tok = "in:" + state.path;
    const toks = cur();
    const idx = toks.findIndex((x) => x.toLowerCase() === tok.toLowerCase());
    if (idx >= 0) toks.splice(idx, 1);
    else toks.push(tok);
    const q = toks.join(" ");
    $("#q").value = q;
    clearTimeout(searchTimer);
    runSearch(q);
    return;
  }
  const btn = ev.target.closest("[data-add]");
  if (!btn) return;
  const add = btn.dataset.add;
  const toks = cur();
  const idx = toks.findIndex((x) => x.toLowerCase() === add.toLowerCase());
  if (idx >= 0) toks.splice(idx, 1);
  else toks.push(add);
  const q = toks.join(" ");
  $("#q").value = q;
  clearTimeout(searchTimer);
  runSearch(q);
};
$("#rows").addEventListener("click", (ev) => {
  const el = ev.target.closest("[data-hit]");
  if (!el) return;
  openFile(el.dataset.hit, el.dataset.cat);
});
$("#back").onclick = async () => {
  if (state.editing && $("#edText").value !== state.editing.saved) {
    if (!await askConfirm(t("back"), t("discardConfirm"), { okLabel: t("ok") })) return;
  }
  if (state.editing) clearDraft(state.editing.path);
  state.editing = null;
  ++state.editorSeq;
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
  if ($("#infoDlg").open || $("#historyDlg").open || $("#sharesDlg").open) return;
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

let refreshBusy = false;

async function refreshCurrent() {
  // Never race an optimistic mutation: wait until it settles, and drop a
  // response that started before the latest optimistic change.
  if (refreshBusy || state.pendingMuts > 0 || document.hidden || state.editing || state.search || state.trashView) return;
  if (!$("#lightbox").hidden || $("#infoDlg").open || $("#historyDlg").open || $("#sharesDlg").open) return;
  const pathAtStart = state.path;
  const seqAtStart = state.loadSeq;
  const mutAtStart = state.mutSeq;
  refreshBusy = true;
  try {
    const entries = await api("/api/list?path=" + encodeURIComponent(pathAtStart));
    if (seqAtStart !== state.loadSeq || mutAtStart !== state.mutSeq) return;
    if (state.path !== pathAtStart || state.editing || state.search || state.trashView) return;
    // Prune a stale selection even when the listing itself is unchanged.
    if (entriesSig(entries) === entriesSig(state.entries)) {
      if (pruneSelection(entries)) updateControls();
      return;
    }
    pruneSelection(entries);
    cacheFolder(pathAtStart, entries);
    renderRows(entries);
    updateControls();
  } catch (_) {
  } finally {
    refreshBusy = false;
  }
}

updateSearchHistory();

if ("serviceWorker" in navigator) {
  navigator.serviceWorker.register("/sw.js").catch(() => {});
}

load(pathFromURL());
showVersion();
setInterval(refreshCurrent, 5000);
