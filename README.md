# filebucket

Minimal file bucket: a poor man's Nextcloud. One Go binary, embedded UI, no
database, no auth. Put Cloudflare in front for access control.

## Screenshots

![Desktop file browser](screenshots/browse.png)

![Markdown editor with preview in Greek](screenshots/editor.png)

![Dark mode](screenshots/dark.png)

<img src="screenshots/mobile.png" alt="Mobile card layout" width="300">

## Features

- Browse, create, rename, delete folders; upload (streamed to disk) and
  download files. Folder paths live in the URL (`?path=Documents`) so reload,
  deep links and browser back/forward work.
- Soft delete to a trash folder with restore, permanent delete and empty
  trash.
- Download a folder or selected items as a streamed ZIP archive.
- Edit `.txt` and `.md` in the browser; markdown preview rendered server-side.
  Saves detect concurrent changes and unsaved drafts are kept locally.
- Open `.html`, images, PDF, audio and video in a new tab. HTML runs in a CSP
  sandbox (opaque origin) so it cannot call the app API.
- Search filenames and contents of text/markdown/html files (on-demand walk,
  no index). Operators: `ext:md`, `in:Documents`, `size:>1mb`, with match
  highlighting.
- Drag files or whole folders onto the page to upload; upload progress and
  overwrite confirmation. Drag rows onto folders to move them.
- Dark mode, list/grid gallery with image thumbnails, sorting and multi-select.
- UI in 10 languages: English, Ελληνικά, Deutsch, Français, Español, Italiano,
  Português, Русский, 中文, 日本語. Auto-detects the browser language; the
  header picker saves the choice locally. API errors are localized too.
- Mobile card layout and PWA manifest; add to home screen for standalone
  mode. A service worker caches the app shell so the UI opens offline;
  file listing and edits still need the network.

## Run

```sh
BUCKET_ROOT=./data go run .
```

| Env | Default | |
|---|---|---|
| `BUCKET_ROOT` | `data` | folder to serve |
| `BUCKET_ADDR` | `:8080` | listen address |
| `BUCKET_MAX_MB` | `1024` | max upload size |
| `BUCKET_READONLY` | off | set `1` to reject all writes |

## Docker

```sh
sudo chown -R 65532:65532 ./data
docker compose up -d --build
```

`FROM scratch`, static binary, no shell, runs as uid 65532.

## Deploy (home server + Cloudflare)

There is no auth in the app itself. Expose it only through Cloudflare
Tunnel with an Access policy, or over LAN only.

1. Copy the repo to the server and start it:

```sh
cd filebucket
mkdir -p data
sudo chown -R 65532:65532 data
docker compose up -d --build
curl http://localhost:8080/api/list   # []
```

Put files in `./data` (or whatever the bind mount points to). Backups are
a plain copy of that folder.

2. Cloudflare Tunnel on the host:

```sh
cloudflared tunnel login
cloudflared tunnel create filebucket
cloudflared tunnel route dns filebucket files.example.com
```

`~/.cloudflared/config.yml`:

```yaml
tunnel: filebucket
credentials-file: /home/USER/.cloudflared/<tunnel-id>.json
ingress:
  - hostname: files.example.com
    service: http://localhost:8080
  - service: http_status:404
```

```sh
sudo cloudflared service install
```

Or create a dashboard-managed tunnel: Public Hostname
`files.example.com` → Service `HTTP` → `localhost:8080`.

3. In Cloudflare Zero Trust → Access → Applications, add a self-hosted
app for `files.example.com` with an allow policy (emails), so only you
can reach it. DNS-only / tunnel without Access leaves the bucket public.

4. Optional: keep the port off the LAN by changing compose to
`"127.0.0.1:8080:8080"`. If `cloudflared` runs as another container
instead of on the host, attach both to the same Docker network and point
the tunnel at `http://filebucket:8080`.

## Footprint

Measured on Docker Desktop (Windows), idle after start:

- Image: **10.9 MB**
- RAM: **2.3 MiB**
- CPU idle: 0%
- Binary: ~8 MB (Windows), ~7 MB (Linux)

## Tests

```sh
go test ./...
```
