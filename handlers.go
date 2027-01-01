package main

import (
	"bytes"
	"crypto/sha256"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/yuin/goldmark"
)

//go:embed web
var webFS embed.FS

type api struct {
	store       *Store
	md          goldmark.Markdown
	readOnly    bool
	shareSecret []byte
	shareHost   string
	shareBase   string
	shareTTL    time.Duration
	shareMu     sync.Mutex
}

type routerConfig struct {
	ReadOnly    bool
	ShareSecret string
	ShareHost   string
	ShareBase   string
	ShareTTL    time.Duration
}

func newRouter(st *Store) http.Handler {
	return newRouterCfg(st, routerConfig{})
}

func newRouterCfg(st *Store, cfg routerConfig) http.Handler {
	a := &api{
		store:       st,
		md:          goldmark.New(),
		readOnly:    cfg.ReadOnly,
		shareSecret: []byte(cfg.ShareSecret),
		shareHost:   cfg.ShareHost,
		shareBase:   cfg.ShareBase,
		shareTTL:    cfg.ShareTTL,
	}
	if a.shareTTL <= 0 {
		a.shareTTL = 7 * 24 * time.Hour
	}
	mux := http.NewServeMux()

	sub, err := fs.Sub(webFS, "web")
	if err != nil {
		log.Fatalf("embed: %v", err)
	}
	mux.Handle("GET /", uiHeaders(newUIHandler(sub)))
	mux.HandleFunc("GET /read", newReaderHandler(a, buildReaderPage(sub)))

	mux.HandleFunc("GET /api/list", a.list)
	mux.HandleFunc("GET /api/search", a.search)
	mux.HandleFunc("GET /api/text", a.readText)
	mux.HandleFunc("GET /api/trash", a.trash)
	mux.HandleFunc("GET /api/zip", a.zip)
	mux.HandleFunc("GET /api/info", a.info)
	mux.HandleFunc("GET /api/history", a.history)
	mux.HandleFunc("GET /api/activity", a.activity)
	mux.HandleFunc("GET /api/shares", a.sharesList)
	mux.HandleFunc("POST /api/shares/revoke", a.shareRevoke)
	mux.HandleFunc("POST /api/share", a.shareCreate)
	mux.HandleFunc("GET /s/{token}", a.shareGet)
	mux.HandleFunc("POST /s/{token}", a.shareUpload)
	mux.HandleFunc("POST /api/render", a.render)
	mux.HandleFunc("GET /files", a.file)
	mux.HandleFunc("GET /healthz", a.health)

	if cfg.ReadOnly {
		readOnly := func(w http.ResponseWriter, r *http.Request) { fail(w, ErrReadOnly) }
		mux.HandleFunc("PUT /api/text", readOnly)
		mux.HandleFunc("POST /api/history/restore", readOnly)
		mux.HandleFunc("POST /api/mkdir", readOnly)
		mux.HandleFunc("POST /api/newfile", readOnly)
		mux.HandleFunc("POST /api/upload", readOnly)
		mux.HandleFunc("POST /api/delete", readOnly)
		mux.HandleFunc("POST /api/rename", readOnly)
		mux.HandleFunc("POST /api/restore", readOnly)
		mux.HandleFunc("POST /api/extract", readOnly)
		mux.HandleFunc("POST /api/trash/purge", readOnly)
		mux.HandleFunc("POST /api/trash/empty", readOnly)
		mux.HandleFunc("POST /share-target", readOnly)
	} else {
		mux.HandleFunc("PUT /api/text", a.saveText)
		mux.HandleFunc("POST /api/history/restore", a.historyRestore)
		mux.HandleFunc("POST /api/mkdir", a.mkdir)
		mux.HandleFunc("POST /api/newfile", a.newFile)
		mux.HandleFunc("POST /api/upload", a.upload)
		mux.HandleFunc("POST /api/delete", a.remove)
		mux.HandleFunc("POST /api/rename", a.rename)
		mux.HandleFunc("POST /api/restore", a.restore)
		mux.HandleFunc("POST /api/extract", a.extract)
		mux.HandleFunc("POST /api/trash/purge", a.purge)
		mux.HandleFunc("POST /api/trash/empty", a.emptyTrash)
		mux.HandleFunc("POST /share-target", a.shareTarget)
	}

	var handler http.Handler = sameOrigin(mux)
	if cfg.ShareHost != "" {
		handler = shareHostGate(handler, cfg.ShareHost)
	}
	return logReq(handler)
}

// sameOrigin blocks cross-site state-changing requests. Browsers attach Origin
// and/or Sec-Fetch-Site to cross-origin writes; non-browser clients (curl,
// scripts) normally send neither and stay allowed. Endpoints that accept JSON
// additionally require application/json so a plain HTML form cannot reach them.
func sameOrigin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet, http.MethodHead, http.MethodOptions, http.MethodTrace:
			next.ServeHTTP(w, r)
			return
		}
		if !sameOriginRequest(r) {
			http.Error(w, "cross-site request forbidden", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func sameOriginRequest(r *http.Request) bool {
	if sfs := strings.ToLower(strings.TrimSpace(r.Header.Get("Sec-Fetch-Site"))); sfs != "" {
		if sfs != "same-origin" && sfs != "none" {
			return false
		}
	}
	origin := strings.TrimSpace(r.Header.Get("Origin"))
	if origin == "" {
		return true
	}
	if strings.EqualFold(origin, "null") {
		return false
	}
	u, err := url.Parse(origin)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return false
	}
	reqName, reqPort := splitHostPortLoose(r.Host)
	origName := u.Hostname()
	origPort := u.Port()
	if !strings.EqualFold(strings.TrimSuffix(reqName, "."), strings.TrimSuffix(origName, ".")) {
		return false
	}
	if origPort == "" {
		origPort = defaultPort(u.Scheme)
	}
	effectiveScheme := "http"
	if r.TLS != nil {
		effectiveScheme = "https"
	}
	xfp := r.Header.Get("X-Forwarded-Proto")
	if xfp != "" {
		if i := strings.IndexByte(xfp, ','); i >= 0 {
			xfp = xfp[:i]
		}
		xfp = strings.ToLower(strings.TrimSpace(xfp))
		if xfp == "http" || xfp == "https" {
			effectiveScheme = xfp
		}
	}
	if reqPort == "" {
		// A TLS-terminating proxy that did not set X-Forwarded-Proto still
		// sends the browser's https origin; same host is what matters here.
		if effectiveScheme == "http" && u.Scheme == "https" && r.TLS == nil && r.Header.Get("X-Forwarded-Proto") == "" {
			return true
		}
		reqPort = defaultPort(effectiveScheme)
	}
	return origPort == reqPort
}

func splitHostPortLoose(h string) (string, string) {
	if host, port, err := net.SplitHostPort(h); err == nil {
		return host, port
	}
	return strings.Trim(h, "[]"), ""
}

func defaultPort(scheme string) string {
	if scheme == "https" {
		return "443"
	}
	return "80"
}

// redactLogPath hides bearer share tokens: /s/<token> is a credential and must
// never be written to logs or the activity feed.
func redactLogPath(p string) string {
	if len(p) > 3 && strings.EqualFold(p[:3], "/s/") {
		return p[:3] + "[redacted]"
	}
	return p
}

// logReq logs one line per request with status and duration.
func logReq(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &statusRec{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, r)
		log.Printf("%s %s %d %s", r.Method, redactLogPath(r.URL.Path), rec.status, time.Since(start).Round(time.Millisecond))
	})
}

type statusRec struct {
	http.ResponseWriter
	status int
}

func (r *statusRec) WriteHeader(code int) {
	r.status = code
	r.ResponseWriter.WriteHeader(code)
}

// Unwrap lets http.ResponseController reach the underlying writer.
func (r *statusRec) Unwrap() http.ResponseWriter { return r.ResponseWriter }

// uiHeaders adds conservative headers to the embedded app pages only;
// /files sets its own CSP sandbox instead.
func uiHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Cache-Control", "no-cache")
		h.Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data:; style-src 'self' 'unsafe-inline'; script-src 'self'; connect-src 'self'; frame-src 'self' about:; object-src 'none'; base-uri 'none'; form-action 'none'")
		next.ServeHTTP(w, r)
	})
}

// assetTag hashes the given embedded assets so a deploy can never mix a
// stale cached script with a fresh page.
func assetTag(sub fs.FS, assets []string) string {
	hash := sha256.New()
	for _, name := range assets {
		b, err := fs.ReadFile(sub, name)
		if err != nil {
			log.Fatalf("embed %s: %v", name, err)
		}
		hash.Write(b)
	}
	return fmt.Sprintf("%x", hash.Sum(nil)[:6])
}

// versionedPage reads an embedded HTML page and appends an asset hash to the
// listed URL paths in it. pairs are old,new URL suffixes for each asset.
func versionedPage(sub fs.FS, page string, tag string, assets []string) []byte {
	pairs := make([]string, 0, len(assets)*2)
	for _, a := range assets {
		pairs = append(pairs, `"/`+a+`"`, `"/`+a+`?v=`+tag+`"`)
	}
	b, err := fs.ReadFile(sub, page)
	if err != nil {
		log.Fatalf("embed %s: %v", page, err)
	}
	return []byte(strings.NewReplacer(pairs...).Replace(string(b)))
}

// newUIHandler versions asset URLs in index.html so a stale cached app.js
// can never be mixed with a fresh index after a deploy.
func newUIHandler(sub fs.FS) http.Handler {
	assets := []string{"style.css", "i18n.js", "app.js", "manifest.json", "icon.svg"}
	tag := assetTag(sub, assets)
	indexHTML, err := fs.ReadFile(sub, "index.html")
	if err != nil {
		log.Fatalf("embed index: %v", err)
	}
	repl := strings.NewReplacer(
		`href="/style.css"`, `href="/style.css?v=`+tag+`"`,
		`href="/manifest.json"`, `href="/manifest.json?v=`+tag+`"`,
		`href="/icon.svg"`, `href="/icon.svg?v=`+tag+`"`,
		`src="/i18n.js"`, `src="/i18n.js?v=`+tag+`"`,
		`src="/app.js"`, `src="/app.js?v=`+tag+`"`,
	)
	page := []byte(repl.Replace(string(indexHTML)))
	files := http.FileServerFS(sub)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/" || r.URL.Path == "/index.html" {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Write(page)
			return
		}
		files.ServeHTTP(w, r)
	})
}

// readerCSP is the reader page's own policy. It is stricter than the app
// page: scripts come only from this origin, while blob:/data: resources are
// needed for the images and fonts that epub.js extracts from the book.
// base-uri 'self' (not 'none') is required because epub.js sets a same-origin
// <base> inside each chapter so relative images and styles resolve; external
// base URLs are still refused.
const readerCSP = "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; " +
	"img-src 'self' data: blob:; font-src 'self' data: blob:; " +
	"connect-src 'self' blob:; frame-src 'self' blob: about:; " +
	"object-src 'none'; base-uri 'self'; form-action 'none'"

var readerAssets = []string{"reader.css", "i18n.js", "reader.js", "vendor/epub.min.js", "vendor/jszip.min.js"}

func buildReaderPage(sub fs.FS) []byte {
	return versionedPage(sub, "read.html", assetTag(sub, readerAssets), readerAssets)
}

// newReaderHandler serves the reader shell for an existing EPUB only. The
// page itself resolves the file through /files, so nothing about the book is
// embedded here; the path is validated early for a clean 404 otherwise.
func newReaderHandler(a *api, page []byte) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		rel := r.URL.Query().Get("path")
		if category(rel) != CatEPUB {
			http.Error(w, ErrNotFound.Error(), http.StatusNotFound)
			return
		}
		full, err := a.store.ResolveExisting(rel)
		if err != nil {
			if errors.Is(err, ErrNotFound) || errors.Is(err, ErrBadPath) {
				http.Error(w, ErrNotFound.Error(), http.StatusNotFound)
				return
			}
			fail(w, err)
			return
		}
		info, err := os.Stat(full)
		if err != nil || info.IsDir() {
			http.Error(w, ErrNotFound.Error(), http.StatusNotFound)
			return
		}
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Cache-Control", "no-cache")
		h.Set("Content-Security-Policy", readerCSP)
		h.Set("Content-Type", "text/html; charset=utf-8")
		w.Write(page)
	}
}

const maxJSONBytes = 1 << 20

// decodeJSON reads a small JSON body and writes the error response itself.
// Returns false when the caller must stop.
func decodeJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	mt, _, ctErr := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if ctErr != nil || !strings.EqualFold(mt, "application/json") {
		fail(w, ErrUnsupportedMediaType)
		return false
	}
	err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxJSONBytes)).Decode(v)
	if err == nil {
		return true
	}
	var maxErr *http.MaxBytesError
	if errors.As(err, &maxErr) {
		fail(w, err)
		return false
	}
	fail(w, ErrBadPath)
	return false
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(v); err != nil {
		log.Printf("json: %v", err)
	}
}

func fail(w http.ResponseWriter, err error) {
	var maxErr *http.MaxBytesError
	status := http.StatusInternalServerError
	msg := "internal error"
	switch {
	case errors.Is(err, ErrBadPath), errors.Is(err, ErrBadType), errors.Is(err, ErrBadMultipart):
		status, msg = http.StatusBadRequest, err.Error()
	case errors.Is(err, ErrNotFound):
		status, msg = http.StatusNotFound, err.Error()
	case errors.Is(err, ErrExists), errors.Is(err, ErrConflict):
		status, msg = http.StatusConflict, err.Error()
	case errors.Is(err, ErrTooBig), errors.As(err, &maxErr):
		status, msg = http.StatusRequestEntityTooLarge, ErrTooBig.Error()
	case errors.Is(err, ErrReadOnly), errors.Is(err, ErrShareDisabled):
		status, msg = http.StatusForbidden, err.Error()
	case errors.Is(err, ErrUnsupportedMediaType):
		status, msg = http.StatusUnsupportedMediaType, err.Error()
	case os.IsPermission(err):
		status, msg = http.StatusForbidden, "forbidden"
	case errors.Is(err, fs.ErrNotExist):
		status, msg = http.StatusNotFound, ErrNotFound.Error()
	case errors.Is(err, fs.ErrExist):
		status, msg = http.StatusConflict, ErrExists.Error()
	}
	// Internal errors are logged but never leaked to the client; raw os
	// errors contain absolute server paths.
	if status == http.StatusInternalServerError {
		log.Printf("error: %v", err)
	}
	http.Error(w, msg, status)
}

func (a *api) list(w http.ResponseWriter, r *http.Request) {
	entries, err := a.store.List(r.URL.Query().Get("path"))
	if err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, entries)
}

func (a *api) search(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, a.store.Search(r.URL.Query().Get("q")))
}

func (a *api) readText(w http.ResponseWriter, r *http.Request) {
	p := r.URL.Query().Get("path")
	text, etag, err := a.store.ReadTextMeta(p)
	if err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, map[string]string{"path": p, "text": text, "etag": etag})
}

func (a *api) saveText(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(io.LimitReader(r.Body, maxTextBytes+1))
	if err != nil {
		fail(w, err)
		return
	}
	if len(body) > maxTextBytes {
		fail(w, ErrTooBig)
		return
	}
	p := r.URL.Query().Get("path")
	etag, err := a.store.SaveTextIf(p, string(body), r.Header.Get("If-Match"))
	if err != nil {
		fail(w, err)
		return
	}
	a.store.Log("save", p)
	writeJSON(w, map[string]string{"path": p, "etag": etag})
}

func (a *api) history(w http.ResponseWriter, r *http.Request) {
	entries, err := a.store.History(r.URL.Query().Get("path"))
	if err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, entries)
}

func (a *api) historyRestore(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Path string `json:"path"`
		ID   string `json:"id"`
	}
	if !decodeJSON(w, r, &in) {
		return
	}
	text, err := a.store.ReadHistory(in.Path, in.ID)
	if err != nil {
		fail(w, err)
		return
	}
	etag, err := a.store.SaveTextIf(in.Path, text, "")
	if err != nil {
		fail(w, err)
		return
	}
	a.store.Log("restore_history", in.Path+"#"+in.ID)
	writeJSON(w, map[string]string{"path": in.Path, "text": text, "etag": etag})
}

func (a *api) activity(w http.ResponseWriter, r *http.Request) {
	lines, err := a.store.Activity(maxActivityLines)
	if err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, lines)
}

func (a *api) extract(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Path string `json:"path"`
	}
	if !decodeJSON(w, r, &in) {
		return
	}
	if err := a.store.ExtractZip(in.Path); err != nil {
		fail(w, err)
		return
	}
	a.store.Log("extract", in.Path)
	writeJSON(w, map[string]string{"path": in.Path})
}

// render converts markdown from the request body to an HTML fragment.
// Goldmark runs without WithUnsafe, so raw HTML in markdown is omitted.
func (a *api) render(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(io.LimitReader(r.Body, maxTextBytes+1))
	if err != nil {
		fail(w, err)
		return
	}
	if len(body) > maxTextBytes {
		fail(w, ErrTooBig)
		return
	}
	var buf bytes.Buffer
	if err := a.md.Convert(body, &buf); err != nil {
		fail(w, err)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Write(buf.Bytes())
}

func (a *api) newFile(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Path string `json:"path"`
	}
	if !decodeJSON(w, r, &in) {
		return
	}
	if err := a.store.CreateText(in.Path); err != nil {
		fail(w, err)
		return
	}
	a.store.Log("newfile", in.Path)
	writeJSON(w, map[string]string{"path": in.Path})
}

func (a *api) info(w http.ResponseWriter, r *http.Request) {
	p := r.URL.Query().Get("path")
	info, err := a.store.Info(p)
	if err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, info)
}

func (a *api) mkdir(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Path string `json:"path"`
	}
	if !decodeJSON(w, r, &in) {
		return
	}
	if err := a.store.Mkdir(in.Path); err != nil {
		fail(w, err)
		return
	}
	a.store.Log("mkdir", in.Path)
	writeJSON(w, map[string]string{"path": in.Path})
}

func (a *api) remove(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Path string `json:"path"`
	}
	if !decodeJSON(w, r, &in) {
		return
	}
	if err := a.store.Delete(in.Path); err != nil {
		fail(w, err)
		return
	}
	a.store.Log("delete", in.Path)
	writeJSON(w, map[string]string{"path": in.Path})
}

func (a *api) trash(w http.ResponseWriter, r *http.Request) {
	entries, err := a.store.Trash()
	if err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, entries)
}

func (a *api) restore(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ID string `json:"id"`
	}
	if !decodeJSON(w, r, &in) {
		return
	}
	if err := a.store.Restore(in.ID); err != nil {
		fail(w, err)
		return
	}
	a.store.Log("restore", in.ID)
	writeJSON(w, map[string]string{"id": in.ID})
}

func (a *api) purge(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ID string `json:"id"`
	}
	if !decodeJSON(w, r, &in) {
		return
	}
	if err := a.store.Purge(in.ID); err != nil {
		fail(w, err)
		return
	}
	a.store.Log("purge", in.ID)
	writeJSON(w, map[string]string{"id": in.ID})
}

func (a *api) emptyTrash(w http.ResponseWriter, r *http.Request) {
	if err := a.store.EmptyTrash(); err != nil {
		fail(w, err)
		return
	}
	a.store.Log("empty_trash", "")
	writeJSON(w, map[string]string{"status": "ok"})
}

func (a *api) rename(w http.ResponseWriter, r *http.Request) {
	var in struct {
		From string `json:"from"`
		To   string `json:"to"`
	}
	if !decodeJSON(w, r, &in) {
		return
	}
	if err := a.store.Rename(in.From, in.To); err != nil {
		fail(w, err)
		return
	}
	a.store.Log("rename", in.From+" -> "+in.To)
	writeJSON(w, map[string]string{"path": in.To})
}

func zipFilename(paths []string) string {
	if len(paths) == 1 && paths[0] != "" {
		if base := path.Base(paths[0]); base != "." && base != "/" {
			return base + ".zip"
		}
	}
	return "files.zip"
}

func (a *api) zip(w http.ResponseWriter, r *http.Request) {
	paths := r.URL.Query()["path"]
	temp, size, err := a.store.buildZip(paths)
	if err != nil {
		fail(w, err)
		return
	}
	defer os.Remove(temp)
	if err := serveZipFile(w, temp, zipFilename(paths), size, nil); err != nil {
		fail(w, err)
		return
	}
}

// serveZipFile opens the finished archive before writing any headers and sets
// Content-Length so a truncated download is detectable by the client.
func serveZipFile(w http.ResponseWriter, tempPath, filename string, size int64, extra func(http.Header)) error {
	f, err := os.Open(tempPath)
	if err != nil {
		return err
	}
	defer f.Close()
	h := w.Header()
	h.Set("Content-Type", "application/zip")
	cd := mime.FormatMediaType("attachment", map[string]string{"filename": filename})
	if cd == "" {
		cd = "attachment"
	}
	h.Set("Content-Disposition", cd)
	h.Set("Content-Length", strconv.FormatInt(size, 10))
	h.Set("X-Content-Type-Options", "nosniff")
	if extra != nil {
		extra(h)
	}
	if _, err := io.Copy(w, f); err != nil {
		log.Printf("zip: serving: %v", err)
	}
	return nil
}

func buildVersion() string {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return "dev"
	}
	rev := ""
	dirty := false
	for _, s := range info.Settings {
		if s.Key == "vcs.revision" && len(s.Value) >= 7 {
			rev = s.Value[:7]
		}
		if s.Key == "vcs.modified" && s.Value == "true" {
			dirty = true
		}
	}
	if rev == "" || dirty {
		return "dev"
	}
	return rev
}

func (a *api) health(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, map[string]string{"status": "ok", "version": buildVersion()})
}

// upload streams each multipart part to a hidden staging directory and only
// moves files into place after the whole request parses successfully.
func (a *api) upload(w http.ResponseWriter, r *http.Request) {
	dir := r.URL.Query().Get("path")
	r.Body = http.MaxBytesReader(w, r.Body, a.store.MaxUpload())
	mr, err := r.MultipartReader()
	if err != nil {
		logMultipartFail(r, err)
		fail(w, ErrBadMultipart)
		return
	}
	batch, err := a.store.NewUploadBatch(dir, false)
	if err != nil {
		fail(w, err)
		return
	}
	defer batch.Abort()
	for {
		part, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			fail(w, err)
			return
		}
		name := part.FileName()
		if name == "" {
			part.Close()
			continue
		}
		if err := batch.Add(name, part); err != nil {
			part.Close()
			log.Printf("upload: dir=%q filename=%q: %v", dir, name, err)
			fail(w, err)
			return
		}
		part.Close()
	}
	saved, err := batch.Commit()
	if err != nil {
		fail(w, err)
		return
	}
	for _, p := range saved {
		a.store.Log("upload", p)
	}
	writeJSON(w, map[string]any{"saved": saved})
}

// logMultipartFail records why a multipart request was rejected. A proxy in
// front (Cloudflare Access, a tunnel, an ingress) can rewrite or drop the
// Content-Type, and the client only sees a bare 400, so the cause must land
// in the server log.
func logMultipartFail(r *http.Request, err error) {
	log.Printf("multipart: %v (content-type=%q content-length=%d transfer-encoding=%v)",
		err, r.Header.Get("Content-Type"), r.ContentLength, r.TransferEncoding)
}

func (a *api) shareTarget(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, a.store.MaxUpload())
	mr, err := r.MultipartReader()
	if err != nil {
		logMultipartFail(r, err)
		fail(w, ErrBadMultipart)
		return
	}
	batch, err := a.store.NewUploadBatch("Shared", false)
	if err != nil {
		fail(w, err)
		return
	}
	defer batch.Abort()
	for {
		part, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			fail(w, err)
			return
		}
		name := part.FileName()
		if name == "" {
			part.Close()
			continue
		}
		if err := batch.Add(name, part); err != nil {
			part.Close()
			log.Printf("share target upload: filename=%q: %v", name, err)
			fail(w, err)
			return
		}
		part.Close()
	}
	saved, err := batch.Commit()
	if err != nil {
		fail(w, err)
		return
	}
	for _, p := range saved {
		a.store.Log("upload", p)
	}
	http.Redirect(w, r, "/?path=Shared", http.StatusSeeOther)
}

// file serves raw bytes inline or as attachment. Every response carries a
// CSP sandbox so uploaded HTML/SVG runs isolated from the app origin.
func (a *api) file(w http.ResponseWriter, r *http.Request) {
	rel := r.URL.Query().Get("path")
	full, err := a.store.ResolveExisting(rel)
	if err != nil {
		fail(w, err)
		return
	}
	f, err := os.Open(full)
	if err != nil {
		fail(w, ErrNotFound)
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		fail(w, err)
		return
	}
	if info.IsDir() {
		fail(w, ErrBadPath)
		return
	}
	h := w.Header()
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", "sandbox allow-scripts allow-popups")
	if r.URL.Query().Get("download") != "" {
		cd := mime.FormatMediaType("attachment", map[string]string{"filename": path.Base(rel)})
		if cd == "" {
			cd = "attachment"
		}
		h.Set("Content-Disposition", cd)
	} else if category(rel) == CatEPUB {
		// Set explicitly so /files does not depend on platform MIME tables.
		h.Set("Content-Type", "application/epub+zip")
	} else if ct := mime.TypeByExtension(path.Ext(rel)); ct != "" {
		h.Set("Content-Type", ct)
	} else if cat := category(rel); cat == CatText || cat == CatMarkdown {
		h.Set("Content-Type", "text/plain; charset=utf-8")
	}
	http.ServeContent(w, r, info.Name(), info.ModTime(), f)
}
