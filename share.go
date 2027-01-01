package main

import (
	"bytes"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"html"
	"io"
	"log"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

const sharesFileName = hiddenPrefix + "shares.json"

var errBadToken = errors.New("bad share token")

type sharePayload struct {
	Path string `json:"p"`
	Exp  int64  `json:"e"`
	Kind string `json:"k,omitempty"`
	Pw   string `json:"w,omitempty"`
	ID   string `json:"i,omitempty"`
}

type shareRecord struct {
	ID      string `json:"id"`
	Token   string `json:"token"`
	Path    string `json:"path"`
	Kind    string `json:"kind"`
	Exp     int64  `json:"exp"`
	Created int64  `json:"created"`
}

func (a *api) signShare(p sharePayload) (string, error) {
	if len(a.shareSecret) == 0 {
		return "", ErrShareDisabled
	}
	data, err := json.Marshal(p)
	if err != nil {
		return "", err
	}
	body := base64.RawURLEncoding.EncodeToString(data)
	mac := hmac.New(sha256.New, a.shareSecret)
	mac.Write([]byte(body))
	sig := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	return body + "." + sig, nil
}

func (a *api) serializeShare(rel string) (string, int64, error) {
	exp := time.Now().Add(a.shareTTL).Unix()
	token, err := a.signShare(sharePayload{Path: filepath.ToSlash(rel), Exp: exp})
	return token, exp, err
}

func parseShareToken(token string, secret []byte) (sharePayload, error) {
	var payload sharePayload
	if len(secret) == 0 {
		return payload, errBadToken
	}
	parts := strings.Split(token, ".")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return payload, errBadToken
	}
	sig, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return payload, errBadToken
	}
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte(parts[0]))
	if !hmac.Equal(sig, mac.Sum(nil)) {
		return payload, errBadToken
	}
	data, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return payload, errBadToken
	}
	if err := json.Unmarshal(data, &payload); err != nil || payload.Path == "" {
		return payload, errBadToken
	}
	if payload.Exp > 0 && time.Now().Unix() > payload.Exp {
		return payload, errBadToken
	}
	return payload, nil
}

func (a *api) passwordTag(password string) string {
	mac := hmac.New(sha256.New, a.shareSecret)
	mac.Write([]byte("pw:" + password))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func (a *api) checkSharePassword(w http.ResponseWriter, r *http.Request, payload sharePayload) bool {
	if payload.Pw == "" {
		return true
	}
	_, pass, ok := r.BasicAuth()
	got := a.passwordTag(pass)
	if !ok || !hmac.Equal([]byte(got), []byte(payload.Pw)) {
		w.Header().Set("WWW-Authenticate", `Basic realm="filebucket share", charset="UTF-8"`)
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return false
	}
	return true
}

func newShareID() string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return strconv.FormatInt(time.Now().UnixNano(), 16)
	}
	return hex.EncodeToString(b[:])
}

func (a *api) sharesPath() string {
	return filepath.Join(a.store.Root(), sharesFileName)
}

func (a *api) loadSharesLocked() ([]shareRecord, error) {
	b, err := os.ReadFile(a.sharesPath())
	if errors.Is(err, os.ErrNotExist) {
		return []shareRecord{}, nil
	}
	if err != nil {
		return nil, err
	}
	var recs []shareRecord
	if err := json.Unmarshal(b, &recs); err != nil {
		return []shareRecord{}, nil
	}
	return recs, nil
}

func (a *api) saveSharesLocked(recs []shareRecord) error {
	data, err := json.Marshal(recs)
	if err != nil {
		return err
	}
	return a.store.writeAtomic(a.sharesPath(), bytes.NewReader(data))
}

func pruneShareRecords(recs []shareRecord) ([]shareRecord, bool) {
	now := time.Now().Unix()
	out := make([]shareRecord, 0, len(recs))
	changed := false
	for _, r := range recs {
		if r.Exp > 0 && r.Exp < now {
			changed = true
			continue
		}
		out = append(out, r)
	}
	return out, changed
}

func (a *api) addShareRecord(rec shareRecord) error {
	a.shareMu.Lock()
	defer a.shareMu.Unlock()
	recs, err := a.loadSharesLocked()
	if err != nil {
		return err
	}
	recs, _ = pruneShareRecords(recs)
	recs = append(recs, rec)
	return a.saveSharesLocked(recs)
}

func (a *api) shareActive(id string) bool {
	if id == "" {
		return false
	}
	a.shareMu.Lock()
	defer a.shareMu.Unlock()
	recs, err := a.loadSharesLocked()
	if err != nil {
		return false
	}
	for _, r := range recs {
		if r.ID == id && (r.Exp == 0 || r.Exp >= time.Now().Unix()) {
			return true
		}
	}
	return false
}

func (a *api) listShares() ([]shareRecord, error) {
	a.shareMu.Lock()
	defer a.shareMu.Unlock()
	recs, err := a.loadSharesLocked()
	if err != nil {
		return nil, err
	}
	recs, changed := pruneShareRecords(recs)
	if changed {
		_ = a.saveSharesLocked(recs)
	}
	sort.Slice(recs, func(i, j int) bool { return recs[i].Created > recs[j].Created })
	return recs, nil
}

func (a *api) revokeShare(id string) error {
	a.shareMu.Lock()
	defer a.shareMu.Unlock()
	recs, err := a.loadSharesLocked()
	if err != nil {
		return err
	}
	out := recs[:0]
	found := false
	for _, r := range recs {
		if r.ID == id {
			found = true
			continue
		}
		out = append(out, r)
	}
	if !found {
		return ErrNotFound
	}
	return a.saveSharesLocked(out)
}

func normalizeHost(h string) string {
	h = strings.ToLower(strings.TrimSpace(h))
	if host, _, err := net.SplitHostPort(h); err == nil {
		return host
	}
	return h
}

func hostMatches(reqHost, cfgHost string) bool {
	reqHost = strings.ToLower(strings.TrimSpace(reqHost))
	cfgHost = strings.ToLower(strings.TrimSpace(cfgHost))
	if reqHost == cfgHost {
		return true
	}
	if !strings.Contains(cfgHost, ":") {
		return normalizeHost(reqHost) == cfgHost
	}
	return false
}

// shareHostGate limits the public share hostname to GET/HEAD/POST /s/* only.
func shareHostGate(next http.Handler, shareHost string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !hostMatches(r.Host, shareHost) {
			next.ServeHTTP(w, r)
			return
		}
		methodOK := r.Method == http.MethodGet || r.Method == http.MethodHead || r.Method == http.MethodPost
		if methodOK && strings.HasPrefix(r.URL.Path, "/s/") {
			next.ServeHTTP(w, r)
			return
		}
		http.NotFound(w, r)
	})
}

func (a *api) shareURL(r *http.Request, token string) string {
	base := strings.TrimRight(a.shareBase, "/")
	if base == "" {
		host := a.shareHost
		if host == "" {
			host = r.Host
		}
		scheme := r.Header.Get("X-Forwarded-Proto")
		if scheme == "" {
			if r.TLS != nil {
				scheme = "https"
			} else {
				scheme = "http"
			}
		}
		base = scheme + "://" + host
	}
	return base + "/s/" + token
}

func (a *api) shareCreate(w http.ResponseWriter, r *http.Request) {
	if len(a.shareSecret) == 0 {
		fail(w, ErrShareDisabled)
		return
	}
	var in struct {
		Path     string `json:"path"`
		Drop     bool   `json:"drop"`
		TTLHours int64  `json:"ttlHours"`
		Password string `json:"password"`
	}
	if !decodeJSON(w, r, &in) {
		return
	}
	if in.Path == "" {
		fail(w, ErrBadPath)
		return
	}
	full, err := a.store.ResolveExisting(in.Path)
	if err != nil {
		fail(w, err)
		return
	}
	info, err := os.Stat(full)
	if err != nil {
		fail(w, err)
		return
	}
	kind := ""
	if in.Drop {
		if !info.IsDir() {
			fail(w, ErrBadPath)
			return
		}
		kind = "drop"
	}
	ttl := a.shareTTL
	if in.TTLHours > 0 {
		ttl = time.Duration(in.TTLHours) * time.Hour
	}
	exp := time.Now().Add(ttl).Unix()
	id := newShareID()
	payload := sharePayload{Path: filepath.ToSlash(in.Path), Exp: exp, Kind: kind, ID: id}
	if in.Password != "" {
		payload.Pw = a.passwordTag(in.Password)
	}
	token, err := a.signShare(payload)
	if err != nil {
		fail(w, err)
		return
	}
	rec := shareRecord{ID: id, Token: token, Path: payload.Path, Kind: kind, Exp: exp, Created: time.Now().Unix()}
	if err := a.addShareRecord(rec); err != nil {
		fail(w, err)
		return
	}
	if a.store != nil {
		a.store.Log("share", payload.Path)
	}
	writeJSON(w, map[string]any{"url": a.shareURL(r, token), "expires": exp, "id": id})
}

func (a *api) sharesList(w http.ResponseWriter, r *http.Request) {
	recs, err := a.listShares()
	if err != nil {
		fail(w, err)
		return
	}
	out := make([]map[string]any, 0, len(recs))
	for _, rec := range recs {
		out = append(out, map[string]any{
			"id":      rec.ID,
			"path":    rec.Path,
			"kind":    rec.Kind,
			"expires": rec.Exp,
			"created": rec.Created,
			"url":     a.shareURL(r, rec.Token),
		})
	}
	writeJSON(w, out)
}

func (a *api) shareRevoke(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ID string `json:"id"`
	}
	if !decodeJSON(w, r, &in) {
		return
	}
	if err := a.revokeShare(in.ID); err != nil {
		fail(w, err)
		return
	}
	a.store.Log("revoke_share", in.ID)
	writeJSON(w, map[string]string{"id": in.ID})
}

func (a *api) activeShareForRequest(w http.ResponseWriter, r *http.Request) (sharePayload, string, bool) {
	token := r.PathValue("token")
	payload, err := parseShareToken(token, a.shareSecret)
	if err != nil || !a.shareActive(payload.ID) {
		http.NotFound(w, r)
		return sharePayload{}, "", false
	}
	if !a.checkSharePassword(w, r, payload) {
		return sharePayload{}, "", false
	}
	return payload, token, true
}

func cleanShareSubpath(raw string) (string, error) {
	raw = strings.Trim(raw, "/")
	if raw == "" {
		return "", nil
	}
	if strings.Contains(raw, "\\") || strings.ContainsRune(raw, 0) {
		return "", ErrBadPath
	}
	for _, seg := range strings.Split(raw, "/") {
		// hasHiddenName is case-insensitive: .FB-shares.json is the same
		// file as .fb-shares.json on Windows and default macOS volumes.
		if seg == "" || seg == "." || seg == ".." || hasHiddenName(seg) {
			return "", ErrBadPath
		}
	}
	return raw, nil
}

func parentShareSub(sub string) string {
	i := strings.LastIndex(sub, "/")
	if i < 0 {
		return ""
	}
	return sub[:i]
}

func shareListHref(token, sub string) string {
	if sub == "" {
		return "/s/" + url.PathEscape(token)
	}
	return "/s/" + url.PathEscape(token) + "?path=" + url.QueryEscape(sub)
}

func shareZipHref(token, sub string) string {
	href := shareListHref(token, sub)
	if strings.Contains(href, "?") {
		return href + "&zip=1"
	}
	return href + "?zip=1"
}

func (a *api) serveSharedFile(w http.ResponseWriter, r *http.Request, full, rel string) {
	f, err := os.Open(full)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || info.IsDir() {
		http.NotFound(w, r)
		return
	}
	h := w.Header()
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("X-Robots-Tag", "noindex")
	h.Set("Cache-Control", "no-store")
	h.Set("Content-Security-Policy", "sandbox allow-scripts allow-popups")
	if r.URL.Query().Get("download") != "" {
		cd := mime.FormatMediaType("attachment", map[string]string{"filename": path.Base(rel)})
		if cd == "" {
			cd = "attachment"
		}
		h.Set("Content-Disposition", cd)
	} else if ct := mime.TypeByExtension(path.Ext(rel)); ct != "" {
		h.Set("Content-Type", ct)
	} else if cat := category(rel); cat == CatText || cat == CatMarkdown {
		h.Set("Content-Type", "text/plain; charset=utf-8")
	}
	http.ServeContent(w, r, info.Name(), info.ModTime(), f)
}

func (a *api) shareGet(w http.ResponseWriter, r *http.Request) {
	payload, token, ok := a.activeShareForRequest(w, r)
	if !ok {
		return
	}
	sharedFull, err := a.store.ResolveExisting(payload.Path)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	sharedInfo, err := os.Stat(sharedFull)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	if payload.Kind == "drop" {
		if !sharedInfo.IsDir() {
			http.NotFound(w, r)
			return
		}
		a.shareDropPage(w, r, token)
		return
	}
	if !sharedInfo.IsDir() {
		if r.URL.Query().Get("path") != "" || r.URL.Query().Get("zip") != "" {
			http.NotFound(w, r)
			return
		}
		a.serveSharedFile(w, r, sharedFull, payload.Path)
		return
	}
	sub, err := cleanShareSubpath(r.URL.Query().Get("path"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	targetRel := payload.Path
	if sub != "" {
		targetRel = path.Join(payload.Path, sub)
	}
	targetFull, err := a.store.ResolveExisting(targetRel)
	if err != nil || !within(sharedFull, targetFull) {
		http.NotFound(w, r)
		return
	}
	targetInfo, err := os.Stat(targetFull)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	if !targetInfo.IsDir() {
		if r.URL.Query().Get("zip") != "" {
			http.NotFound(w, r)
			return
		}
		a.serveSharedFile(w, r, targetFull, targetRel)
		return
	}
	if r.URL.Query().Get("zip") != "" {
		// Build the whole archive before sending headers so a read error can
		// never turn into a truncated but seemingly successful 200.
		temp, size, err := a.store.buildZip([]string{targetRel})
		if err != nil {
			// Nothing has been written yet: report the real status (404/400/
			// 413/500) instead of an apparently successful truncated archive.
			fail(w, err)
			return
		}
		defer os.Remove(temp)
		err = serveZipFile(w, temp, path.Base(targetRel)+".zip", size, func(h http.Header) {
			h.Set("X-Robots-Tag", "noindex")
			h.Set("Cache-Control", "no-store")
		})
		if err != nil {
			log.Printf("share zip: %v", err)
			fail(w, err)
		}
		return
	}
	entries, err := a.store.List(targetRel)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	a.shareListing(w, r, payload.Path, sub, entries)
}

func (a *api) shareUpload(w http.ResponseWriter, r *http.Request) {
	payload, token, ok := a.activeShareForRequest(w, r)
	if !ok {
		return
	}
	if payload.Kind != "drop" {
		http.NotFound(w, r)
		return
	}
	if a.readOnly {
		fail(w, ErrReadOnly)
		return
	}
	full, err := a.store.ResolveExisting(payload.Path)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	info, err := os.Stat(full)
	if err != nil || !info.IsDir() {
		http.NotFound(w, r)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, a.store.MaxUpload())
	mr, err := r.MultipartReader()
	if err != nil {
		logMultipartFail(r, err)
		fail(w, ErrBadMultipart)
		return
	}
	// Drop uploads never replace existing files and every part is staged
	// first: a failed or oversized request commits nothing.
	batch, err := a.store.NewUploadBatch(payload.Path, true)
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
			log.Printf("share upload: dir=%q filename=%q: %v", payload.Path, name, err)
			fail(w, err)
			return
		}
		part.Close()
	}
	saved, err := batch.Commit()
	if err != nil {
		log.Printf("share upload: dir=%q: %v", payload.Path, err)
		fail(w, err)
		return
	}
	for _, p := range saved {
		a.store.Log("upload", p)
	}
	http.Redirect(w, r, "/s/"+url.PathEscape(token)+"?ok="+strconv.Itoa(len(saved)), http.StatusSeeOther)
}

func (a *api) shareDropPage(w http.ResponseWriter, r *http.Request, token string) {
	uploaded := ""
	if ok := r.URL.Query().Get("ok"); ok != "" {
		n, err := strconv.Atoi(ok)
		if err == nil && n > 1 {
			uploaded = `<p class="ok">Uploaded ` + strconv.Itoa(n) + ` files. Existing files were not overwritten; duplicates were saved with a new name.</p>`
		} else {
			uploaded = `<p class="ok">Uploaded. Existing files were not overwritten; a duplicate is saved with a new name.</p>`
		}
	}
	page := `<!doctype html><html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><meta name="robots" content="noindex"><title>Drop files</title>` +
		`<style>body{margin:0;font:15px/1.5 system-ui,sans-serif;background:#f5f6fa;color:#1d2433}main{max-width:560px;margin:0 auto;padding:32px 20px}h1{font-size:20px;margin:0 0 6px}p.sub{margin:0 0 20px;color:#6c7587;font-size:13px}form{display:flex;flex-direction:column;gap:12px;padding:20px;background:#fff;border:1px solid #e2e5ed;border-radius:12px}input[type=file]{font:inherit}button{font:inherit;font-weight:500;color:#fff;background:#2563eb;border:0;border-radius:8px;padding:9px 14px;cursor:pointer;align-self:flex-start}p.ok{margin:0 0 12px;color:#15803d;font-weight:600}</style></head><body><main>` +
		`<h1>Drop files</h1><p class="sub">Upload only, no listing.</p>` + uploaded +
		`<form method="post" enctype="multipart/form-data" action="/s/` + html.EscapeString(url.PathEscape(token)) + `">` +
		`<input type="file" name="file" multiple required><button type="submit">Upload</button></form></main></body></html>`
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("X-Robots-Tag", "noindex")
	h.Set("Cache-Control", "no-store")
	h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; form-action 'self'; base-uri 'none'")
	_, _ = w.Write([]byte(page))
}

func (a *api) shareListing(w http.ResponseWriter, r *http.Request, root, sub string, entries []Entry) {
	token := r.PathValue("token")
	display := root
	parent := ""
	if sub != "" {
		display = path.Join(root, sub)
		parent = parentShareSub(sub)
	}
	var b strings.Builder
	esc := html.EscapeString
	b.WriteString(`<!doctype html><html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><meta name="robots" content="noindex"><title>Shared files</title>`)
	b.WriteString(`<style>body{margin:0;font:15px/1.5 system-ui,sans-serif;background:#f5f6fa;color:#1d2433}main{max-width:820px;margin:0 auto;padding:24px}h1{font-size:20px;margin:0 0 4px}p.sub{margin:0 0 18px;color:#6c7587;font-size:13px}ul{list-style:none;margin:0;padding:0;background:#fff;border:1px solid #e2e5ed;border-radius:12px;overflow:hidden}li{display:flex;align-items:center;justify-content:space-between;gap:12px;padding:11px 14px;border-bottom:1px solid #e2e5ed}li:last-child{border-bottom:0}a{color:#2563eb;text-decoration:none;font-weight:500}a:hover{text-decoration:underline}span.meta{color:#6c7587;font-size:13px;white-space:nowrap}nav{display:flex;gap:14px;margin-bottom:14px;font-size:14px}</style></head><body><main>`)
	b.WriteString(`<h1>`)
	b.WriteString(esc(display))
	b.WriteString(`</h1><p class="sub">Read-only shared folder</p>`)
	b.WriteString(`<nav>`)
	if parent != "" || sub != "" {
		b.WriteString(`<a href="`)
		b.WriteString(esc(shareListHref(token, parent)))
		b.WriteString(`">← Up</a>`)
	}
	b.WriteString(`<a href="`)
	b.WriteString(esc(shareZipHref(token, sub)))
	b.WriteString(`">Download ZIP</a></nav>`)
	b.WriteString(`<ul>`)
	if len(entries) == 0 {
		b.WriteString(`<li><span class="meta">Empty folder</span></li>`)
	}
	for _, e := range entries {
		rel := path.Join(sub, e.Name)
		href := shareListHref(token, rel)
		b.WriteString(`<li><a href="`)
		b.WriteString(esc(href))
		b.WriteString(`">`)
		if e.Dir {
			b.WriteString(`📁 `)
		} else {
			b.WriteString(`📄 `)
		}
		b.WriteString(esc(e.Name))
		b.WriteString(`</a><span class="meta">`)
		if !e.Dir {
			b.WriteString(esc(fmtSizeHTML(e.Size)))
		}
		b.WriteString(`</span></li>`)
	}
	b.WriteString(`</ul></main></body></html>`)
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("X-Robots-Tag", "noindex")
	h.Set("Cache-Control", "no-store")
	h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; img-src 'self' data:; base-uri 'none'; form-action 'none'")
	_, _ = w.Write([]byte(b.String()))
}

func fmtSizeHTML(n int64) string {
	if n < 1024 {
		return strconv.FormatInt(n, 10) + " B"
	}
	units := []string{"KB", "MB", "GB", "TB"}
	v := float64(n)
	i := -1
	for v >= 1024 && i < len(units)-1 {
		v /= 1024
		i++
	}
	return strconv.FormatFloat(v, 'f', 1, 64) + " " + units[i]
}
