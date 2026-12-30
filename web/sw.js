"use strict";

// App shell cache: lets the UI open offline. /api and /files stay online.
const CACHE = "filebucket-v4";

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
    if (res.ok) {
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
  if (url.pathname.startsWith("/api/") || url.pathname === "/files" || url.pathname === "/healthz") return;

  // Network-first keeps online clients on one consistent version; the cache
  // only serves when offline.
  ev.respondWith(
    fetch(req, { cache: "no-store" }).then((res) => {
      if (res.ok) {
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
