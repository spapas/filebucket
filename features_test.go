package main

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func makeZipBytes(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, body := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func multipartBody(t *testing.T, field, filename, content string) (*bytes.Buffer, string) {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, err := mw.CreateFormFile(field, filename)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fw.Write([]byte(content)); err != nil {
		t.Fatal(err)
	}
	mw.Close()
	return &buf, mw.FormDataContentType()
}

func TestRestoreRenamesOnConflict(t *testing.T) {
	st := newTestStore(t)
	os.WriteFile(filepath.Join(st.Root(), "a.txt"), []byte("old"), 0o644)
	if err := st.Delete("a.txt"); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(st.Root(), "a.txt"), []byte("new"), 0o644)
	trash, err := st.Trash()
	if err != nil || len(trash) != 1 {
		t.Fatalf("trash = %+v, %v", trash, err)
	}
	if err := st.Restore(trash[0].ID); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(st.Root(), "a.txt")); string(b) != "new" {
		t.Fatalf("existing file changed: %q", b)
	}
	if b, err := os.ReadFile(filepath.Join(st.Root(), "a (1).txt")); err != nil || string(b) != "old" {
		t.Fatalf("restored renamed file = %q, %v", b, err)
	}
}

func TestHistorySnapshotsAndRestore(t *testing.T) {
	st := newTestStore(t)
	os.WriteFile(filepath.Join(st.Root(), "note.txt"), []byte("v1"), 0o644)
	if err := st.SaveText("note.txt", "v2"); err != nil {
		t.Fatal(err)
	}
	list, err := st.History("note.txt")
	if err != nil || len(list) != 1 {
		t.Fatalf("history = %+v, %v", list, err)
	}
	got, err := st.ReadHistory("note.txt", list[0].ID)
	if err != nil || got != "v1" {
		t.Fatalf("snapshot = %q, %v", got, err)
	}
	if err := st.SaveText("note.txt", "v3"); err != nil {
		t.Fatal(err)
	}
	list, _ = st.History("note.txt")
	if len(list) != 2 {
		t.Fatalf("history after second save = %+v", list)
	}
	newest, err := st.ReadHistory("note.txt", list[0].ID)
	if err != nil || newest != "v2" {
		t.Fatalf("newest snapshot = %q, %v", newest, err)
	}
	for i := 0; i < maxHistory+3; i++ {
		if err := st.SaveText("note.txt", "x"+string(rune('a'+i))); err != nil {
			t.Fatal(err)
		}
	}
	list, _ = st.History("note.txt")
	if len(list) > maxHistory {
		t.Fatalf("history not pruned: %d > %d", len(list), maxHistory)
	}
	if _, err := st.List(".fb-history"); !errors.Is(err, ErrBadPath) {
		t.Fatalf("history dir exposed: %v", err)
	}
	if _, err := st.ReadHistory("note.txt", "../x"); !errors.Is(err, ErrBadPath) {
		t.Fatalf("bad history id = %v", err)
	}
	if _, err := st.ReadHistory("note.txt", "123"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing history id = %v", err)
	}
	os.WriteFile(filepath.Join(st.Root(), "bin.dat"), []byte("x"), 0o644)
	if _, err := st.History("bin.dat"); !errors.Is(err, ErrBadType) {
		t.Fatalf("binary history = %v", err)
	}
}

func TestHistoryHandlers(t *testing.T) {
	st, h := newTestServer(t)
	os.WriteFile(filepath.Join(st.Root(), "doc.md"), []byte("first"), 0o644)
	req := httptest.NewRequest("PUT", "/api/text?path=doc.md", strings.NewReader("second"))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("save = %d", rec.Code)
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/api/history?path=doc.md", nil))
	var entries []HistoryEntry
	if err := json.Unmarshal(rec.Body.Bytes(), &entries); err != nil || len(entries) != 1 {
		t.Fatalf("history API = %d %s err=%v", rec.Code, rec.Body, err)
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("POST", "/api/history/restore",
		strings.NewReader(`{"path":"doc.md","id":"`+entries[0].ID+`"}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("restore history = %d %s", rec.Code, rec.Body)
	}
	if b, _ := os.ReadFile(filepath.Join(st.Root(), "doc.md")); string(b) != "first" {
		t.Fatalf("restored content = %q", b)
	}
	var out struct {
		Text string `json:"text"`
		ETag string `json:"etag"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || out.Text != "first" || out.ETag == "" {
		t.Fatalf("restore response = %+v, %v", out, err)
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("POST", "/api/history/restore",
		strings.NewReader(`{"path":"doc.md","id":"999"}`)))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("missing snapshot = %d, want 404", rec.Code)
	}
}

func TestExtractZip(t *testing.T) {
	st := newTestStore(t)
	z := makeZipBytes(t, map[string]string{
		"a.txt":     "alpha",
		"sub/b.txt": "beta",
	})
	os.WriteFile(filepath.Join(st.Root(), "bundle.zip"), z, 0o644)
	if err := st.ExtractZip("bundle.zip"); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(filepath.Join(st.Root(), "bundle", "sub", "b.txt")); err != nil || string(b) != "beta" {
		t.Fatalf("extracted = %q, %v", b, err)
	}
	if err := st.ExtractZip("bundle.zip"); !errors.Is(err, ErrExists) {
		t.Fatalf("extract again = %v, want ErrExists", err)
	}
	if err := st.ExtractZip("bundle/a.txt"); !errors.Is(err, ErrBadType) {
		t.Fatalf("extract non-zip = %v, want ErrBadType", err)
	}
	evil := makeZipBytes(t, map[string]string{"../evil.txt": "x"})
	os.WriteFile(filepath.Join(st.Root(), "evil.zip"), evil, 0o644)
	if err := st.ExtractZip("evil.zip"); !errors.Is(err, ErrBadPath) {
		t.Fatalf("zip slip = %v, want ErrBadPath", err)
	}
	hidden := makeZipBytes(t, map[string]string{".fb-x": "x"})
	os.WriteFile(filepath.Join(st.Root(), "hidden.zip"), hidden, 0o644)
	if err := st.ExtractZip("hidden.zip"); !errors.Is(err, ErrBadPath) {
		t.Fatalf("hidden zip entry = %v, want ErrBadPath", err)
	}
	bigStore, err := NewStore(t.TempDir(), 4)
	if err != nil {
		t.Fatal(err)
	}
	big := makeZipBytes(t, map[string]string{"big.txt": "1234567890"})
	os.WriteFile(filepath.Join(bigStore.Root(), "big.zip"), big, 0o644)
	if err := bigStore.ExtractZip("big.zip"); !errors.Is(err, ErrTooBig) {
		t.Fatalf("big zip = %v, want ErrTooBig", err)
	}
}

func TestExtractHandler(t *testing.T) {
	st, h := newTestServer(t)
	z := makeZipBytes(t, map[string]string{"x.txt": "hello"})
	os.WriteFile(filepath.Join(st.Root(), "pack.zip"), z, 0o644)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("POST", "/api/extract", strings.NewReader(`{"path":"pack.zip"}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("extract handler = %d %s", rec.Code, rec.Body)
	}
	if b, err := os.ReadFile(filepath.Join(st.Root(), "pack", "x.txt")); err != nil || string(b) != "hello" {
		t.Fatalf("extracted file = %q, %v", b, err)
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("POST", "/api/extract", strings.NewReader(`{"path":"pack.zip"}`)))
	if rec.Code != http.StatusConflict {
		t.Fatalf("extract conflict = %d, want 409", rec.Code)
	}
}

func TestShareDropPasswordTTLAndRevoke(t *testing.T) {
	st := newTestStore(t)
	os.MkdirAll(filepath.Join(st.Root(), "docs"), 0o755)
	os.WriteFile(filepath.Join(st.Root(), "docs", "visible.txt"), []byte("hidden from drop"), 0o644)
	h := newShareRouter(t, st)

	req := httptest.NewRequest("POST", "http://files.test/api/share",
		strings.NewReader(`{"path":"docs","drop":true,"ttlHours":2,"password":"pw"}`))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("drop create = %d %s", rec.Code, rec.Body)
	}
	var created struct {
		URL     string `json:"url"`
		Expires int64  `json:"expires"`
		ID      string `json:"id"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	if created.Expires < time.Now().Unix()+3600 || created.Expires > time.Now().Unix()+7200+5 {
		t.Fatalf("ttl expires = %d", created.Expires)
	}
	token := shareTokenFromURL(t, created.URL)

	// Password challenge.
	rec = shareGET(t, h, "http://share.test/s/"+token)
	if rec.Code != http.StatusUnauthorized || !strings.Contains(rec.Header().Get("WWW-Authenticate"), "Basic") {
		t.Fatalf("password challenge = %d %v", rec.Code, rec.Header())
	}
	req = httptest.NewRequest("GET", "http://share.test/s/"+token, nil)
	req.SetBasicAuth("share", "bad")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("bad password = %d, want 401", rec.Code)
	}
	req = httptest.NewRequest("GET", "http://share.test/s/"+token, nil)
	req.SetBasicAuth("share", "pw")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `<form`) {
		t.Fatalf("drop page = %d %s", rec.Code, rec.Body)
	}
	if strings.Contains(rec.Body.String(), "visible.txt") {
		t.Fatalf("drop page leaked files: %s", rec.Body)
	}

	// Drop upload.
	body, ct := multipartBody(t, "file", "incoming.txt", "from drop")
	req = httptest.NewRequest("POST", "http://share.test/s/"+token, body)
	req.Header.Set("Content-Type", ct)
	req.SetBasicAuth("share", "pw")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("drop upload = %d %s", rec.Code, rec.Body)
	}
	if b, err := os.ReadFile(filepath.Join(st.Root(), "docs", "incoming.txt")); err != nil || string(b) != "from drop" {
		t.Fatalf("dropped file = %q, %v", b, err)
	}

	// Read-only token rejects POST.
	readURL, _ := postShare(t, h, "docs/visible.txt")
	readToken := shareTokenFromURL(t, readURL)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("POST", "http://share.test/s/"+readToken, nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("POST read token = %d, want 404", rec.Code)
	}

	// Shares list and revoke.
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/api/shares", nil))
	var list []map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil || len(list) != 2 {
		t.Fatalf("shares list = %d %s err=%v", rec.Code, rec.Body, err)
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("POST", "/api/shares/revoke", strings.NewReader(`{"id":"`+created.ID+`"}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("revoke = %d", rec.Code)
	}
	req = httptest.NewRequest("GET", "http://share.test/s/"+token, nil)
	req.SetBasicAuth("share", "pw")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("revoked token = %d, want 404", rec.Code)
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("POST", "/api/shares/revoke", strings.NewReader(`{"id":"`+created.ID+`"}`)))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("revoke twice = %d, want 404", rec.Code)
	}
	// Registry hidden from listing/search.
	for _, e := range mustList(t, st, "") {
		if strings.HasPrefix(e.Name, hiddenPrefix) {
			t.Fatalf("hidden file leaked: %+v", e)
		}
	}
}

func mustList(t *testing.T, st *Store, rel string) []Entry {
	t.Helper()
	entries, err := st.List(rel)
	if err != nil {
		t.Fatal(err)
	}
	return entries
}

func TestReadOnlyBlocksDropUpload(t *testing.T) {
	st := newTestStore(t)
	os.MkdirAll(filepath.Join(st.Root(), "drop"), 0o755)
	h := newRouterCfg(st, routerConfig{
		ReadOnly:    true,
		ShareSecret: "test-secret",
		ShareHost:   "share.test",
		ShareTTL:    time.Hour,
	})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("POST", "http://files.test/api/share",
		strings.NewReader(`{"path":"drop","drop":true}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("drop create = %d %s", rec.Code, rec.Body)
	}
	var created struct {
		URL string `json:"url"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	token := shareTokenFromURL(t, created.URL)
	body, ct := multipartBody(t, "file", "incoming.txt", "from drop")
	req := httptest.NewRequest("POST", "http://share.test/s/"+token, body)
	req.Header.Set("Content-Type", ct)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("drop upload in read-only = %d, want 403", rec.Code)
	}
	if _, err := os.Stat(filepath.Join(st.Root(), "drop", "incoming.txt")); !os.IsNotExist(err) {
		t.Fatalf("file written in read-only mode: %v", err)
	}
}

func TestShareFolderZip(t *testing.T) {
	st := newTestStore(t)
	os.MkdirAll(filepath.Join(st.Root(), "docs"), 0o755)
	os.WriteFile(filepath.Join(st.Root(), "docs", "a.txt"), []byte("hello"), 0o644)
	h := newShareRouter(t, st)
	shareURL, _ := postShare(t, h, "docs")
	token := shareTokenFromURL(t, shareURL)
	rec := shareGET(t, h, "http://share.test/s/"+token+"?zip=1")
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "application/zip" {
		t.Fatalf("share zip = %d %q", rec.Code, rec.Header().Get("Content-Type"))
	}
	zr, err := zip.NewReader(bytes.NewReader(rec.Body.Bytes()), int64(rec.Body.Len()))
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, f := range zr.File {
		if strings.HasSuffix(f.Name, "docs/a.txt") {
			found = true
		}
	}
	if !found {
		t.Fatalf("zip missing file: %+v", zr.File)
	}
}

func TestShareTargetUpload(t *testing.T) {
	st, h := newTestServer(t)
	body, ct := multipartBody(t, "file", "shared.txt", "from pwa")
	req := httptest.NewRequest("POST", "/share-target", body)
	req.Header.Set("Content-Type", ct)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/?path=Shared" {
		t.Fatalf("share target = %d %q", rec.Code, rec.Header().Get("Location"))
	}
	if b, err := os.ReadFile(filepath.Join(st.Root(), "Shared", "shared.txt")); err != nil || string(b) != "from pwa" {
		t.Fatalf("shared file = %q, %v", b, err)
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/manifest.json", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"share_target"`) {
		t.Fatalf("manifest share_target = %d %s", rec.Code, rec.Body)
	}
}

func TestActivityLog(t *testing.T) {
	st, h := newTestServer(t)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("POST", "/api/newfile", strings.NewReader(`{"path":"note.md"}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("newfile = %d", rec.Code)
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("POST", "/api/delete", strings.NewReader(`{"path":"note.md"}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("delete = %d", rec.Code)
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/api/activity", nil))
	var lines []string
	if err := json.Unmarshal(rec.Body.Bytes(), &lines); err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(lines, "\n")
	if !strings.Contains(joined, "newfile note.md") || !strings.Contains(joined, "delete note.md") {
		t.Fatalf("activity = %s", joined)
	}
	entries := mustList(t, st, "")
	if len(entries) != 0 {
		t.Fatalf("hidden entries leaked in list: %+v", entries)
	}
	if hits := st.Search("newfile"); len(hits) != 0 {
		t.Fatalf("activity leaked in search: %+v", hits)
	}
}
