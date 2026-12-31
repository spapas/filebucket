package main

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func newShareRouter(t *testing.T, st *Store) http.Handler {
	t.Helper()
	return newRouterCfg(st, routerConfig{
		ShareSecret: "test-secret",
		ShareHost:   "share.test",
		ShareTTL:    time.Hour,
	})
}

func postShare(t *testing.T, h http.Handler, path string) (string, int64) {
	t.Helper()
	req := httptest.NewRequest("POST", "http://files.test/api/share", strings.NewReader(`{"path":"`+path+`"}`))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("share status = %d, body=%s", rec.Code, rec.Body)
	}
	var out struct {
		URL     string `json:"url"`
		Expires int64  `json:"expires"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	return out.URL, out.Expires
}

func shareTokenFromURL(t *testing.T, url string) string {
	t.Helper()
	const prefix = "http://share.test/s/"
	if !strings.HasPrefix(url, prefix) {
		t.Fatalf("unexpected share URL %q", url)
	}
	token := strings.TrimPrefix(url, prefix)
	if idx := strings.IndexByte(token, '?'); idx >= 0 {
		token = token[:idx]
	}
	return token
}

func shareGET(t *testing.T, h http.Handler, url string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", url, nil))
	return rec
}

func TestShareFileAndHostGate(t *testing.T) {
	st := newTestStore(t)
	os.MkdirAll(filepath.Join(st.Root(), "docs"), 0o755)
	os.WriteFile(filepath.Join(st.Root(), "docs", "a.md"), []byte("hello"), 0o644)
	h := newShareRouter(t, st)

	shareURL, exp := postShare(t, h, "docs/a.md")
	if exp <= time.Now().Unix() {
		t.Fatalf("expires = %d, want future", exp)
	}
	token := shareTokenFromURL(t, shareURL)

	rec := shareGET(t, h, "http://share.test/s/"+token)
	if rec.Code != http.StatusOK || rec.Body.String() != "hello" {
		t.Fatalf("share file = %d %q", rec.Code, rec.Body)
	}
	if rec.Header().Get("X-Robots-Tag") != "noindex" || !strings.Contains(rec.Header().Get("Content-Security-Policy"), "sandbox") {
		t.Fatalf("share headers = %v", rec.Header())
	}

	rec = shareGET(t, h, "http://share.test/s/"+token+"?download=1")
	if !strings.Contains(rec.Header().Get("Content-Disposition"), "attachment") {
		t.Fatalf("download disposition = %q", rec.Header().Get("Content-Disposition"))
	}

	// Share hostname must expose only /s/*.
	for _, path := range []string{"/", "/api/list", "/api/text?path=docs/a.md", "/files?path=docs/a.md"} {
		rec = shareGET(t, h, "http://share.test"+path)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("share host %s = %d, want 404", path, rec.Code)
		}
	}
	// Admin hostname still works.
	rec = shareGET(t, h, "http://files.test/")
	if rec.Code != http.StatusOK {
		t.Fatalf("admin host = %d", rec.Code)
	}
	// Invalid and tampered tokens.
	rec = shareGET(t, h, "http://share.test/s/bad")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("bad token = %d", rec.Code)
	}
	rec = shareGET(t, h, "http://share.test/s/"+token+"x")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("tampered token = %d", rec.Code)
	}
}

func TestShareFolderListingAndTraversal(t *testing.T) {
	st := newTestStore(t)
	os.MkdirAll(filepath.Join(st.Root(), "docs", "sub"), 0o755)
	os.WriteFile(filepath.Join(st.Root(), "docs", "a.md"), []byte("hello"), 0o644)
	os.WriteFile(filepath.Join(st.Root(), "docs", "sub", "b.txt"), []byte("world"), 0o644)
	os.WriteFile(filepath.Join(st.Root(), "docs", ".fb-secret"), []byte("nope"), 0o644)
	os.WriteFile(filepath.Join(st.Root(), "secret.txt"), []byte("outside share"), 0o644)
	if err := os.Symlink(filepath.Join(st.Root(), "secret.txt"), filepath.Join(st.Root(), "docs", "link.txt")); err != nil {
		t.Logf("symlink skipped: %v", err)
	}
	h := newShareRouter(t, st)

	shareURL, _ := postShare(t, h, "docs")
	token := shareTokenFromURL(t, shareURL)

	rec := shareGET(t, h, "http://share.test/s/"+token)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "a.md") || !strings.Contains(rec.Body.String(), "sub") {
		t.Fatalf("root listing = %d %s", rec.Code, rec.Body)
	}
	if strings.Contains(rec.Body.String(), ".fb-secret") || strings.Contains(rec.Body.String(), "secret.txt") {
		t.Fatalf("listing leaked hidden/outside entry: %s", rec.Body)
	}
	rec = shareGET(t, h, "http://share.test/s/"+token+"?path=sub")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "b.txt") {
		t.Fatalf("sub listing = %d %s", rec.Code, rec.Body)
	}
	rec = shareGET(t, h, "http://share.test/s/"+token+"?path=a.md")
	if rec.Code != http.StatusOK || rec.Body.String() != "hello" {
		t.Fatalf("file via query = %d %q", rec.Code, rec.Body)
	}
	rec = shareGET(t, h, "http://share.test/s/"+token+"?path=sub/b.txt&download=1")
	if !strings.Contains(rec.Header().Get("Content-Disposition"), "attachment") || rec.Body.String() != "world" {
		t.Fatalf("download via query = %d %q %q", rec.Code, rec.Body, rec.Header().Get("Content-Disposition"))
	}
	for _, q := range []string{"../secret.txt", "sub/../../secret.txt", ".fb-secret", "link.txt"} {
		rec = shareGET(t, h, "http://share.test/s/"+token+"?path="+q)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("traversal %q = %d, want 404", q, rec.Code)
		}
	}
}

func TestShareDisabledAndCreateErrors(t *testing.T) {
	st, h := newTestServer(t)
	os.WriteFile(filepath.Join(st.Root(), "a.txt"), []byte("hi"), 0o644)
	req := httptest.NewRequest("POST", "/api/share", strings.NewReader(`{"path":"a.txt"}`))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("disabled share = %d, want 403", rec.Code)
	}

	sh := newShareRouter(t, st)
	for body, want := range map[string]int{
		`{"path":""}`:            http.StatusBadRequest,
		`{"path":"../x"}`:        http.StatusBadRequest,
		`{"path":"missing.txt"}`: http.StatusNotFound,
		`not json`:               http.StatusBadRequest,
	} {
		rec = httptest.NewRecorder()
		sh.ServeHTTP(rec, httptest.NewRequest("POST", "/api/share", strings.NewReader(body)))
		if rec.Code != want {
			t.Errorf("share create %s = %d, want %d", body, rec.Code, want)
		}
	}
}

func TestShareURLConfig(t *testing.T) {
	st := newTestStore(t)
	os.WriteFile(filepath.Join(st.Root(), "a.txt"), []byte("hi"), 0o644)

	h := newRouterCfg(st, routerConfig{ShareSecret: "s", ShareHost: "share.test", ShareTTL: time.Hour})
	req := httptest.NewRequest("POST", "http://files.test/api/share", strings.NewReader(`{"path":"a.txt"}`))
	req.Header.Set("X-Forwarded-Proto", "https")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"url":"https://share.test/s/`) {
		t.Fatalf("proto share url = %d %s", rec.Code, rec.Body)
	}

	h = newRouterCfg(st, routerConfig{ShareSecret: "s", ShareHost: "share.test", ShareBase: "https://s.example.com/", ShareTTL: time.Hour})
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("POST", "http://files.test/api/share", strings.NewReader(`{"path":"a.txt"}`)))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"url":"https://s.example.com/s/`) {
		t.Fatalf("base share url = %d %s", rec.Code, rec.Body)
	}
}

func TestShareTokenExpiryAndSignature(t *testing.T) {
	secret := []byte("test-secret")
	data, _ := json.Marshal(sharePayload{Path: "a.txt", Exp: time.Now().Add(-time.Hour).Unix()})
	body := base64.RawURLEncoding.EncodeToString(data)
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte(body))
	sig := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	if _, err := parseShareToken(body+"."+sig, secret); err == nil {
		t.Fatal("expired token accepted")
	}
	if _, err := parseShareToken(body+"."+sig, []byte("other")); err == nil {
		t.Fatal("wrong secret accepted")
	}
	valid, _, err := (&api{store: newTestStore(t), shareSecret: secret, shareTTL: time.Hour}).serializeShare("a.txt")
	if err != nil {
		t.Fatal(err)
	}
	payload, err := parseShareToken(valid, secret)
	if err != nil || payload.Path != "a.txt" {
		t.Fatalf("valid token = %+v, %v", payload, err)
	}
}
