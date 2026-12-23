package main

import (
	"bytes"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func newTestServer(t *testing.T) (*Store, http.Handler) {
	t.Helper()
	st := newTestStore(t)
	return st, newRouter(st)
}

func TestListAndUploadHandlers(t *testing.T) {
	st, h := newTestServer(t)

	body := &bytes.Buffer{}
	mw := multipart.NewWriter(body)
	fw, err := mw.CreateFormFile("file", "hello.md")
	if err != nil {
		t.Fatal(err)
	}
	fw.Write([]byte("# Hello"))
	mw.Close()

	req := httptest.NewRequest("POST", "/api/upload?path=notes", body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("upload status = %d, body=%s", rec.Code, rec.Body)
	}
	if _, err := os.Stat(filepath.Join(st.Root(), "notes", "hello.md")); err != nil {
		t.Fatalf("uploaded file missing: %v", err)
	}

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/api/list?path=notes", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("list status = %d", rec.Code)
	}
	var entries []Entry
	if err := json.Unmarshal(rec.Body.Bytes(), &entries); err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Cat != "markdown" {
		t.Fatalf("entries = %+v", entries)
	}
}

func TestFilesHandlerSandboxesHTML(t *testing.T) {
	st, h := newTestServer(t)
	os.WriteFile(filepath.Join(st.Root(), "page.html"), []byte("<script>alert(1)</script>"), 0o644)

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/files?path=page.html", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	if csp := rec.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "sandbox") {
		t.Fatalf("CSP = %q, want sandbox", csp)
	}

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/files?path=page.html&download=1", nil))
	if cd := rec.Header().Get("Content-Disposition"); !strings.Contains(cd, "attachment") {
		t.Fatalf("Content-Disposition = %q, want attachment", cd)
	}
}

func TestTextHandlers(t *testing.T) {
	st, h := newTestServer(t)
	os.WriteFile(filepath.Join(st.Root(), "a.txt"), []byte("old"), 0o644)

	rec := httptest.NewRecorder()
	req := httptest.NewRequest("PUT", "/api/text?path="+url.QueryEscape("a.txt"), strings.NewReader("new"))
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("save status = %d, body=%s", rec.Code, rec.Body)
	}

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/api/text?path=a.txt", nil))
	var out struct{ Text string }
	json.Unmarshal(rec.Body.Bytes(), &out)
	if out.Text != "new" {
		t.Fatalf("text = %q, want new", out.Text)
	}
}

func TestRenderDropsRawHTML(t *testing.T) {
	_, h := newTestServer(t)
	req := httptest.NewRequest("POST", "/api/render", strings.NewReader("# Title\n\n<b>x</b>\n\n[link](https://example.com)"))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	body, _ := io.ReadAll(rec.Body)
	if !strings.Contains(string(body), "<h1>Title</h1>") {
		t.Fatalf("markdown not rendered: %s", body)
	}
	if strings.Contains(string(body), "<b>x</b>") {
		t.Fatalf("raw HTML leaked: %s", body)
	}
}

func TestTraversalReturns400(t *testing.T) {
	_, h := newTestServer(t)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/api/list?path=..%2F..", nil))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rec.Code)
	}
}
