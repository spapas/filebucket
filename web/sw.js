"use strict";

// App shell cache: lets the UI open offline. /api and /files stay online.
const CACHE = "filebucket-v3";
const SHELL = ["/", "/style.css", "/i18n.js", "/app.js", "/manifest.json", "/icon.svg"];

self.addEventListener("install", (ev) => {
  ev.waitUntil(
    caches.open(CACHE)
      .then((c) => c.addAll(SHELL))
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

  // Stale-while-revalidate: cached shell replies immediately, background
  // fetch updates the cache so deploys need no manual cache bump.
  const network = fetch(req).then((res) => {
    if (res.ok) {
      const copy = res.clone();
      caches.open(CACHE).then((c) => c.put(req, copy));
    }
    return res;
  });
  ev.waitUntil(network.then(() => {}).catch(() => {}));
  ev.respondWith(
    caches.match(req).then((hit) => hit || network).catch(() => caches.match("/"))
  );
});
