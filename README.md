# filebucket

Minimal file bucket: a poor man's Nextcloud. One Go binary, embedded UI, no
database, no auth. Put Cloudflare in front for access control.

## Features

- Browse, create, rename, delete folders; upload (streamed to disk) and
  download files.
- Edit `.txt` and `.md` in the browser; markdown preview rendered server-side.
- Open `.html` and images in a new tab. HTML runs in a CSP sandbox (opaque
  origin) so it cannot call the app API.
- Search filenames and contents of text/markdown/html files (on-demand walk,
  no index).

## Run

```sh
BUCKET_ROOT=./data go run .
```

| Env | Default | |
|---|---|---|
| `BUCKET_ROOT` | `data` | folder to serve |
| `BUCKET_ADDR` | `:8080` | listen address |
| `BUCKET_MAX_MB` | `1024` | max upload size |

## Docker

```sh
sudo chown -R 65532:65532 ./data
docker compose up -d --build
```

`FROM scratch`, static binary, no shell, runs as uid 65532.

## Tests

```sh
go test ./...
```
