"use strict";

const $ = (s) => document.querySelector(s);
const t = (key, vars) => window.i18n.t(key, vars);
const state = { path: "", editing: null, search: "" };

// ---- helpers -------------------------------------------------------------

const esc = (s) => String(s).replace(/[&<>"']/g, (c) => ({
  "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;",
}[c]));

const join = (base, name) => base ? base + "/" + name : name;
const parent = (p) => { const i = p.lastIndexOf("/"); return i < 0 ? "" : p.slice(0, i); };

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

async function api(url, opts) {
  const res = await fetch(url, opts);
  if (!res.ok) {
    const msg = (await res.text()).trim() || res.statusText;
    throw new Error(msg);
  }
  const ct = res.headers.get("content-type") || "";
  return ct.includes("json") ? res.json() : res.text();
}

const fileURL = (p, dl) => "/files?path=" + encodeURIComponent(p) + (dl ? "&download=1" : "");

// ---- browsing ------------------------------------------------------------

async function load(path) {
  state.path = path;
  state.search = "";
  $("#q").value = "";
  showBrowse();
  flash("");
  let entries;
  try {
    entries = await api("/api/list?path=" + encodeURIComponent(path));
  } catch (e) {
    flash(e.message);
    return;
  }
  renderCrumbs(path);
  renderRows(entries);
}

function showBrowse() {
  $("#browse").hidden = false;
  $("#editor").hidden = true;
}

function renderCrumbs(path) {
  const parts = path ? path.split("/") : [];
  let html = `<a data-path="">${esc(t("root"))}</a>`;
  let acc = "";
  for (const part of parts) {
    acc = join(acc, part);
    html += `<span class="sep">/</span><a data-path="${esc(acc)}">${esc(part)}</a>`;
  }
  const nav = $("#crumbs");
  nav.innerHTML = html;
  nav.querySelectorAll("a").forEach((a) => {
    a.onclick = () => load(a.dataset.path);
  });
}

function renderRows(entries) {
  const rows = $("#rows");
  $("#empty").hidden = entries.length > 0;
  rows.innerHTML = entries.map((e) => {
    const icon = e.dir ? "📁 " : "";
    const name = `<a class="name" data-act="open" data-path="${esc(e.path)}" data-cat="${esc(e.cat || "")}" data-dir="${e.dir ? 1 : 0}">${icon}${esc(e.name)}</a>`;
    const acts = e.dir
      ? `<button data-act="rename" data-path="${esc(e.path)}" data-name="${esc(e.name)}">${esc(t("rename"))}</button><button data-act="delete" data-path="${esc(e.path)}">${esc(t("del"))}</button>`
      : fileActions(e);
    return `<tr>
      <td>${name}</td>
      <td class="num">${e.dir ? "" : fmtSize(e.size)}</td>
      <td class="num">${fmtDate(e.mod)}</td>
      <td class="acts">${acts}</td>
    </tr>`;
  }).join("");
}

function fileActions(e) {
  let html = "";
  if (e.cat === "text" || e.cat === "markdown") {
    html += `<button data-act="edit" data-path="${esc(e.path)}" data-cat="${esc(e.cat)}">${esc(t("edit"))}</button>`;
  }
  if (e.cat === "html" || e.cat === "image") {
    html += `<a href="${fileURL(e.path)}" target="_blank" rel="noopener">${esc(t("open"))}</a>`;
  }
  html += `<a href="${fileURL(e.path, true)}">${esc(t("download"))}</a>`;
  html += `<button data-act="rename" data-path="${esc(e.path)}" data-name="${esc(e.name)}">${esc(t("rename"))}</button>`;
  html += `<button data-act="delete" data-path="${esc(e.path)}">${esc(t("del"))}</button>`;
  return html;
}

async function onRowsClick(ev) {
  const el = ev.target.closest("[data-act]");
  if (!el) return;
  const path = el.dataset.path;
  switch (el.dataset.act) {
    case "open":
      if (el.dataset.dir === "1") { load(path); }
      else { openFile(path, el.dataset.cat); }
      break;
    case "edit":
      openEditor(path, el.dataset.cat);
      break;
    case "rename":
      renameEntry(path, el.dataset.name);
      break;
    case "delete":
      deleteEntry(path);
      break;
  }
}

function openFile(path, cat) {
  if (cat === "text" || cat === "markdown") {
    openEditor(path, cat);
    return;
  }
  if (cat === "html" || cat === "image") {
    window.open(fileURL(path), "_blank", "noopener");
    return;
  }
  window.location.href = fileURL(path, true);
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
  } catch (e) { flash(e.message); }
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
  } catch (e) { flash(e.message); }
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
  } catch (e) { flash(e.message); }
}

async function uploadFiles(files) {
  if (!files.length) return;
  const fd = new FormData();
  for (const f of files) fd.append("file", f, f.name);
  flash(t("uploading", { n: files.length }));
  const btn = $("#pick");
  btn.disabled = true;
  try {
    await api("/api/upload?path=" + encodeURIComponent(state.path), { method: "POST", body: fd });
    await load(state.path);
  } catch (e) {
    flash(e.message);
  } finally {
    btn.disabled = false;
  }
}

// ---- editor --------------------------------------------------------------

async function openEditor(path, cat) {
  let data;
  try {
    data = await api("/api/text?path=" + encodeURIComponent(path));
  } catch (e) {
    flash(e.message);
    return;
  }
  state.editing = { path, cat, saved: data.text };
  $("#edTitle").textContent = path;
  $("#edText").value = data.text;
  $("#edText").hidden = false;
  $("#edPrev").hidden = true;
  $("#panes").classList.remove("split");
  $("#preview").hidden = cat !== "markdown";
  $("#preview").textContent = t("preview");
  $("#browse").hidden = true;
  $("#editor").hidden = false;
  $("#edText").focus();
}

async function saveEditor() {
  if (!state.editing) return;
  const btn = $("#save");
  btn.disabled = true;
  try {
    await api("/api/text?path=" + encodeURIComponent(state.editing.path), {
      method: "PUT",
      body: $("#edText").value,
    });
    state.editing.saved = $("#edText").value;
    btn.textContent = t("saved");
    setTimeout(() => { btn.textContent = t("save"); }, 900);
  } catch (e) {
    flash(e.message);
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
    flash(e.message);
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

async function runSearch(q) {
  state.search = q;
  flash("");
  if (!q) {
    await load(state.path);
    return;
  }
  let hits;
  try {
    hits = await api("/api/search?q=" + encodeURIComponent(q));
  } catch (e) {
    flash(e.message);
    return;
  }
  showBrowse();
  $("#crumbs").innerHTML = `${esc(t("search"))}: <strong>${esc(q)}</strong> — ${esc(t("hits", { n: hits.length }))}`;
  $("#empty").hidden = hits.length > 0;
  $("#rows").innerHTML = hits.map((h) => {
    const line = h.kind === "content" ? ` <span class="muted">:${h.line}</span> ${esc(h.text || "")}` : "";
    return `<tr>
      <td><a class="name" data-hit="${esc(h.path)}" data-cat="${esc(h.cat || "")}">${esc(h.path)}</a>${line}</td>
      <td class="num"></td>
      <td class="num"></td>
      <td class="acts"><a href="${fileURL(h.path, true)}">${esc(t("download"))}</a></td>
    </tr>`;
  }).join("");
}

// ---- wiring --------------------------------------------------------------

function redraw() {
  if (!$("#editor").hidden) {
    $("#save").textContent = t("save");
    $("#preview").textContent = $("#edPrev").hidden ? t("preview") : t("closePreview");
    return;
  }
  if (state.search) {
    runSearch(state.search);
    return;
  }
  load(state.path);
}

$("#home").onclick = (ev) => { ev.preventDefault(); load(""); };
$("#mkdir").onclick = makeFolder;
$("#pick").onclick = () => $("#file").click();
$("#file").onchange = (ev) => {
  uploadFiles([...ev.target.files]);
  ev.target.value = "";
};
$("#rows").onclick = onRowsClick;
$("#back").onclick = () => {
  if (state.editing && $("#edText").value !== state.editing.saved) {
    if (!confirm(t("discardConfirm"))) return;
  }
  state.editing = null;
  load(state.path);
};
$("#save").onclick = saveEditor;
$("#preview").onclick = togglePreview;
$("#q").oninput = (ev) => {
  const q = ev.target.value.trim();
  clearTimeout(searchTimer);
  searchTimer = setTimeout(() => runSearch(q), 250);
};
$("#rows").addEventListener("click", (ev) => {
  const el = ev.target.closest("[data-hit]");
  if (!el) return;
  openFile(el.dataset.hit, el.dataset.cat);
});

document.addEventListener("keydown", (ev) => {
  if ((ev.ctrlKey || ev.metaKey) && ev.key.toLowerCase() === "s" && state.editing) {
    ev.preventDefault();
    saveEditor();
  }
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
  if (ev.dataTransfer && ev.dataTransfer.files.length) {
    uploadFiles([...ev.dataTransfer.files]);
  }
});

window.i18n.init($("#lang"), redraw);

if ("serviceWorker" in navigator) {
  navigator.serviceWorker.register("/sw.js").catch(() => {});
}

load("");
