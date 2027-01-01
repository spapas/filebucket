"use strict";

// App shell cache: lets the UI open offline. /api, /s, /files and /healthz
// stay online and are never cached.
const CACHE = "filebucket-v5";

// Only same-origin, successful, cacheable (basic) responses may enter the
// cache. Share pages send Cache-Control: no-store and must not be stored.
function cacheable(res) {
  if (!res || !res.ok || res.type !== "basic") return false;
  const cc = (res.headers.get("cache-control") || "").toLowerCase();
  if (cc.includes("no-store") || cc.includes("private")) return false;
  return true;
}

async function cacheShell() {
  const cache = await caches.open(CACHE);
  const indexRes = await fetch("/", { cache: "no-store" });
  if (!indexRes.ok) {
    return;
  }
  await cache.put("/", indexRes.clone());
  const html = await indexRes.text();
  const re = /(?:src|href)="(\/[^"#]*\.(?:css|js|svg|json)(?:\?[^"]*)?)"/g;
  for (const m of html.matchAll(re)) {
    const res = await fetch(m[1], { cache: "no-store" });
    if (cacheable(res)) {
      await cache.put(m[1], res);
    }
  }
}

self.addEventListener("install", (ev) => {
  ev.waitUntil(
    cacheShell()
      .then(() => self.skipWaiting())
  );
});

self.addEventListener("activate", (ev) => {
  ev.waitUntil(
    caches.keys()
      .then((keys) => Promise.all(keys.filter((k) => k !== CACHE).map((k) => caches.delete(k))))
      .then(() => self.clients.claim())
  );
});

self.addEventListener("fetch", (ev) => {
  const req = ev.request;
  if (req.method !== "GET") return;
  const url = new URL(req.url);
  if (url.origin !== location.origin) return;
  if (url.pathname.startsWith("/api/") || url.pathname.startsWith("/s/") || url.pathname === "/files" || url.pathname === "/healthz") return;

  // Network-first keeps online clients on one consistent version; the cache
  // only serves when offline.
  ev.respondWith(
    fetch(req, { cache: "no-store" }).then((res) => {
      if (cacheable(res)) {
        const copy = res.clone();
        caches.open(CACHE).then((c) => c.put(req, copy));
      }
      return res;
    }).catch(() =>
      caches.match(req).then((hit) => {
        if (hit) return hit;
        if (req.mode === "navigate") return caches.match("/");
        return new Response("", { status: 504 });
      })
    )
  );
});
