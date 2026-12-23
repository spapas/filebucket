package main

import (
	"bytes"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"mime"
	"net/http"
	"os"
	"path"

	"github.com/yuin/goldmark"
)

//go:embed web
var webFS embed.FS

type api struct {
	store *Store
	md    goldmark.Markdown
}

func newRouter(st *Store) http.Handler {
	a := &api{store: st, md: goldmark.New()}
	mux := http.NewServeMux()

	sub, err := fs.Sub(webFS, "web")
	if err != nil {
		log.Fatalf("embed: %v", err)
	}
	mux.Handle("GET /", http.FileServerFS(sub))

	mux.HandleFunc("GET /api/list", a.list)
	mux.HandleFunc("GET /api/search", a.search)
	mux.HandleFunc("GET /api/text", a.readText)
	mux.HandleFunc("PUT /api/text", a.saveText)
	mux.HandleFunc("POST /api/mkdir", a.mkdir)
	mux.HandleFunc("POST /api/upload", a.upload)
	mux.HandleFunc("POST /api/delete", a.remove)
	mux.HandleFunc("POST /api/rename", a.rename)
	mux.HandleFunc("POST /api/render", a.render)
	mux.HandleFunc("GET /files", a.file)

	return logReq(mux)
}

// logReq logs one line per request with status and duration.
func logReq(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec := &statusRec{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, r)
		log.Printf("%s %s %d", r.Method, r.URL.Path, rec.status)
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

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(v); err != nil {
		log.Printf("json: %v", err)
	}
}

func fail(w http.ResponseWriter, err error) {
	var maxErr *http.MaxBytesError
	status := http.StatusInternalServerError
	switch {
	case errors.Is(err, ErrBadPath), errors.Is(err, ErrBadType):
		status = http.StatusBadRequest
	case errors.Is(err, ErrNotFound):
		status = http.StatusNotFound
	case errors.Is(err, ErrExists):
		status = http.StatusConflict
	case errors.Is(err, ErrTooBig), errors.As(err, &maxErr):
		status = http.StatusRequestEntityTooLarge
	}
	http.Error(w, err.Error(), status)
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
	text, err := a.store.ReadText(p)
	if err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, map[string]string{"path": p, "text": text})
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
	if err := a.store.SaveText(p, string(body)); err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, map[string]string{"path": p})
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

func (a *api) mkdir(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Path string `json:"path"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		fail(w, ErrBadPath)
		return
	}
	if err := a.store.Mkdir(in.Path); err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, map[string]string{"path": in.Path})
}

func (a *api) remove(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Path string `json:"path"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		fail(w, ErrBadPath)
		return
	}
	if err := a.store.Delete(in.Path); err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, map[string]string{"path": in.Path})
}

func (a *api) rename(w http.ResponseWriter, r *http.Request) {
	var in struct {
		From string `json:"from"`
		To   string `json:"to"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		fail(w, ErrBadPath)
		return
	}
	if err := a.store.Rename(in.From, in.To); err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, map[string]string{"path": in.To})
}

// upload streams each multipart part straight to disk. Nothing is buffered
// in memory or /tmp regardless of file size.
func (a *api) upload(w http.ResponseWriter, r *http.Request) {
	dir := r.URL.Query().Get("path")
	r.Body = http.MaxBytesReader(w, r.Body, a.store.MaxUpload())
	mr, err := r.MultipartReader()
	if err != nil {
		fail(w, ErrBadPath)
		return
	}
	saved := []string{}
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
		p, err := a.store.Upload(dir, name, part)
		part.Close()
		if err != nil {
			fail(w, err)
			return
		}
		saved = append(saved, p)
	}
	writeJSON(w, map[string]any{"saved": saved})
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
		h.Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", path.Base(rel)))
	} else if ct := mime.TypeByExtension(path.Ext(rel)); ct != "" {
		h.Set("Content-Type", ct)
	} else if cat := category(rel); cat == CatText || cat == CatMarkdown {
		h.Set("Content-Type", "text/plain; charset=utf-8")
	}
	http.ServeContent(w, r, info.Name(), info.ModTime(), f)
}
