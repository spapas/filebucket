# filebucket

Minimal file bucket: a poor man's Nextcloud. One Go binary, embedded UI, no
database, no auth. Put Cloudflare in front for access control.

## Screenshots

![Desktop file browser](screenshots/browse.png)

![Markdown editor with preview in Greek](screenshots/editor.png)

![Dark mode](screenshots/dark.png)

![Styled in-app dialog](screenshots/dialog.png)

<img src="screenshots/mobile.png" alt="Mobile card layout" width="300">

## Features

- Browse, create, rename, delete folders; upload (streamed to disk) and
  download files. Folder paths live in the URL (`?path=Documents`) so reload,
  deep links and browser back/forward work.
- Soft delete to a trash folder with restore, permanent delete and empty
  trash.
- Download a folder or selected items as a ZIP archive (built to a temp file
  in the system scratch dir with Content-Length so errors surface before the
  download starts and read-only bucket volumes still work).
- Edit `.txt` and `.md` in the browser; markdown preview rendered server-side.
  Saves detect concurrent changes and unsaved drafts are kept locally.
- Open `.html`, images, PDF, audio and video in a new tab. HTML runs in a CSP
  sandbox (opaque origin) so it cannot call the app API.
- **Read `.epub` books** in the browser at `/read?path=<file>`: paginated
  reading, table of contents, font size, light/sepia/dark themes and reading
  position remembered per book. Books are fetched as raw files; EPUBs are not
  treated as text (not editable, not searchable).
- Search filenames and contents of text/markdown/html files (on-demand walk,
  no index). Operators: `ext:md`, `in:Documents`, `size:>1mb`, with match
  highlighting.
- Drag files or whole folders onto the page to upload; upload progress and
  overwrite confirmation. Drag rows onto folders to move them.
- Dark mode, list/grid gallery with image thumbnails, **lightbox** preview,
  sorting and multi-select.
- **Favorites and recent** folders in the toolbar, **markdown toolbar** with
  word count.
- **Styled in-app dialogs** for new file/folder, rename, delete, move, share
  and overwrite prompts; no native browser prompt/confirm boxes.
- **Copy path**, **file info** (size, modified, type, SHA-256) and
  **read-only share links** for a file or folder, signed with HMAC. Share
  links support per-link TTL, optional password, active-share list/revoke,
  folder ZIP download and **upload-only drop box links**.
- **Version history** for text/markdown saves (last 10 snapshots) with restore.
- **Extract ZIP** uploads into a sibling folder, with zip-slip and size limits.
- **New file**, **paste upload**, **camera upload** on mobile, PWA share target.
- Search filter chips (`*.md`, `*.txt`, `>1 MB`), current-folder scope and
  recent searches. Sortable table headers, shift-select range, bulk move.
- Trash auto-purges after `BUCKET_TRASH_DAYS` (default 30); restoring on
  conflict renames to `file (1).ext`. Hidden activity log in
  `.fb-activity.log` and `GET /api/activity`.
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
| `BUCKET_TRASH_DAYS` | `30` | days before trash items auto-purge |
| `BUCKET_SHARE_SECRET` | empty | HMAC secret; empty disables sharing |
| `BUCKET_SHARE_HOST` | empty | public share hostname; exposes only `/s/*` |
| `BUCKET_SHARE_BASE_URL` | empty | optional base URL, e.g. `https://share.example.com` |
| `BUCKET_SHARE_TTL_HOURS` | `168` | default share link lifetime |

## Sharing

Read-only share links are off unless `BUCKET_SHARE_SECRET` is set. The public
share hostname serves only `GET /s/<token>`; the admin hostname keeps
Cloudflare Access in front.

`~/.cloudflared/config.yml`:

```yaml
ingress:
  - hostname: files.example.com
    service: http://localhost:8080
  - hostname: share.example.com
    service: http://localhost:8080
  - service: http_status:404
```

Put Cloudflare Access only on `files.example.com`, not on
`share.example.com`. Configure:

```sh
BUCKET_SHARE_SECRET=<random-long-secret>
BUCKET_SHARE_HOST=share.example.com
BUCKET_SHARE_BASE_URL=https://share.example.com
```

Rotating the secret invalidates all existing share links.

## EPUB reader

An `.epub` file lists with `cat: "epub"`, shows a **Read** action, and opens
`GET /read?path=<relative path>`. The reader page is served by the Go binary
only for an existing `.epub` inside the root (anything else is a 404, and the
share host still exposes only `/s/*`). It carries its own stricter CSP, separate
from the app page's `uiHeaders` policy, so the rest of the UI is unchanged.

`web/reader.js` fetches the book from `/files?path=...`, checks the zip
structure with JSZip first (missing `META-INF/container.xml` → "not a readable
EPUB"; encrypted content / DRM → clear error instead of a blank page), then
renders it with epub.js in paginated mode with `allowScriptedContent: false`.
Controls: previous/next buttons and arrow keys, contents from the book's
navigation, font size +/−, theme cycling (light/sepia/dark), progress percent,
and the reading position (CFI) kept in `localStorage` keyed by the book path.
The document title is the book's title. A back link returns to the folder.

Vendored dependencies (no build step, no `node_modules`):

- `web/vendor/epub.min.js` — [epub.js](https://github.com/futurepress/epub.js)
  `0.3.93`, BSD-2-Clause; licence in `web/vendor/EPUBJS-LICENSE.txt`.
- `web/vendor/jszip.min.js` — [JSZip](https://github.com/Stuk/jszip)
  `3.10.1`, MIT or GPL-3.0-or-later; licence in
  `web/vendor/JSZIP-LICENSE.markdown`.

Not in scope yet: reading through share links, in-book search, `.mobi` and
other formats.

## Docker

```sh
sudo chown -R 65532:65532 ./data
docker compose up -d --build
```

`FROM scratch`, static binary, no shell, runs as uid 65532. The image
contains a writable `/tmp` owned by that uid and sets `TMPDIR=/tmp`; ZIP
downloads are built there (never in `BUCKET_ROOT`), so the bucket volume can
be mounted read-only. When running the binary outside Docker, set `TMPDIR`
(or rely on the OS default scratch dir) to a writable location.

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

## Security notes

- State-changing requests (`POST`, `PUT`, `DELETE`, ...) are rejected when the
  browser reports a cross-site `Origin` or `Sec-Fetch-Site`. Non-browser
  clients that send neither header keep working. JSON endpoints require
  `Content-Type: application/json`; uploads stay `multipart/form-data`.
- All writes canonicalize the deepest existing ancestor (following symlinks
  and Windows junctions) and refuse destinations outside `BUCKET_ROOT` or
  through a link.
- Internal `.fb-*` names are reserved case-insensitively, so `.FB-shares.json`
  cannot alias the share registry on Windows or default macOS volumes.
- Drop-box uploads never overwrite: a name clash is saved as `file (1).ext`.
  A failed multipart request commits no files: parts are staged first in a
  hidden `.fb-tmp-stage-*` directory beside the destination (in it, or in its
  nearest existing ancestor before it is created), so a read-only
  `BUCKET_ROOT` with a writable nested directory or mounted sub-volume still
  accepts uploads. Upload commits copy to a hidden temp file beside the
  destination when the staging directory and destination are on different
  filesystems (mounted sub-volumes). The Store tracks every active staging
  directory in a registry (staging path → batch) and updates it whenever an
  operation moves or deletes a directory, so no tree search is ever needed and
  tracking does not depend on bucket size or depth. If the destination
  directory is renamed while an upload is in progress the staging directory
  moves with it: Abort and error paths remove exactly the registered copies of
  it (also when the destination was deleted to the trash, restored, or when a
  failed cross-device trash move or rename left both the source and the moved
  copy behind, so a later restore brings back no staging debris) after
  re-validating each path as a real hidden directory in an allowed location,
  and Commit fails cleanly (409) instead of recreating the old path.
- Share tokens are redacted from request logs (`/s/[redacted]`).

## Tests

```sh
go test ./...
```
