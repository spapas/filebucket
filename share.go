package main

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"html"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

var errBadToken = errors.New("bad share token")

type sharePayload struct {
	Path string `json:"p"`
	Exp  int64  `json:"e"`
}

func (a *api) serializeShare(rel string) (string, int64, error) {
	if len(a.shareSecret) == 0 {
		return "", 0, ErrShareDisabled
	}
	exp := time.Now().Add(a.shareTTL).Unix()
	data, err := json.Marshal(sharePayload{Path: filepath.ToSlash(rel), Exp: exp})
	if err != nil {
		return "", 0, err
	}
	body := base64.RawURLEncoding.EncodeToString(data)
	mac := hmac.New(sha256.New, a.shareSecret)
	mac.Write([]byte(body))
	sig := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	return body + "." + sig, exp, nil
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

// shareHostGate limits the public share hostname to GET /s/* only.
func shareHostGate(next http.Handler, shareHost string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !hostMatches(r.Host, shareHost) {
			next.ServeHTTP(w, r)
			return
		}
		if (r.Method == http.MethodGet || r.Method == http.MethodHead) && strings.HasPrefix(r.URL.Path, "/s/") {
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
		Path string `json:"path"`
	}
	if !decodeJSON(w, r, &in) {
		return
	}
	if in.Path == "" {
		fail(w, ErrBadPath)
		return
	}
	if _, err := a.store.ResolveExisting(in.Path); err != nil {
		fail(w, err)
		return
	}
	token, exp, err := a.serializeShare(in.Path)
	if err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, map[string]any{"url": a.shareURL(r, token), "expires": exp})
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
		if seg == "" || seg == "." || seg == ".." || strings.HasPrefix(seg, hiddenPrefix) {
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
	payload, err := parseShareToken(r.PathValue("token"), a.shareSecret)
	if err != nil {
		http.NotFound(w, r)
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
	if !sharedInfo.IsDir() {
		if r.URL.Query().Get("path") != "" {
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
		a.serveSharedFile(w, r, targetFull, targetRel)
		return
	}
	entries, err := a.store.List(targetRel)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	a.shareListing(w, r, payload.Path, sub, entries)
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
	b.WriteString(`<style>body{margin:0;font:15px/1.5 system-ui,sans-serif;background:#f5f6fa;color:#1d2433}main{max-width:820px;margin:0 auto;padding:24px}h1{font-size:20px;margin:0 0 4px}p.sub{margin:0 0 18px;color:#6c7587;font-size:13px}ul{list-style:none;margin:0;padding:0;background:#fff;border:1px solid #e2e5ed;border-radius:12px;overflow:hidden}li{display:flex;align-items:center;justify-content:space-between;gap:12px;padding:11px 14px;border-bottom:1px solid #e2e5ed}li:last-child{border-bottom:0}a{color:#2563eb;text-decoration:none;font-weight:500}a:hover{text-decoration:underline}span.meta{color:#6c7587;font-size:13px;white-space:nowrap}nav{margin-bottom:14px;font-size:14px}</style></head><body><main>`)
	b.WriteString(`<h1>`)
	b.WriteString(esc(display))
	b.WriteString(`</h1><p class="sub">Read-only shared folder</p>`)
	if parent != "" || sub != "" {
		b.WriteString(`<nav><a href="`)
		b.WriteString(esc(shareListHref(token, parent)))
		b.WriteString(`">← Up</a></nav>`)
	}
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
