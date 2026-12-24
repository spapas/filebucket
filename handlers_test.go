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

func TestUploadTooLargeReturns413(t *testing.T) {
	st, err := NewStore(t.TempDir(), 8)
	if err != nil {
		t.Fatal(err)
	}
	h := newRouter(st)

	body := &bytes.Buffer{}
	mw := multipart.NewWriter(body)
	fw, _ := mw.CreateFormFile("file", "big.bin")
	fw.Write([]byte(strings.Repeat("x", 64)))
	mw.Close()

	req := httptest.NewRequest("POST", "/api/upload", body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("status = %d, want 413", rec.Code)
	}
}

func TestOversizedJSONReturns413(t *testing.T) {
	_, h := newTestServer(t)
	big := strings.Repeat("x", maxJSONBytes+1)
	req := httptest.NewRequest("POST", "/api/mkdir", strings.NewReader(`{"path":"`+big+`"}`))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("status = %d, want 413", rec.Code)
	}
}

func TestRenameConflictReturns409(t *testing.T) {
	st, h := newTestServer(t)
	os.WriteFile(filepath.Join(st.Root(), "a.txt"), []byte("a"), 0o644)
	os.WriteFile(filepath.Join(st.Root(), "b.txt"), []byte("b"), 0o644)
	req := httptest.NewRequest("POST", "/api/rename", strings.NewReader(`{"from":"a.txt","to":"b.txt"}`))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusConflict {
		t.Fatalf("status = %d, want 409", rec.Code)
	}
}

func TestDownloadFilenameUnicode(t *testing.T) {
	st, h := newTestServer(t)
	name := "σημείωση.txt"
	os.WriteFile(filepath.Join(st.Root(), name), []byte("hi"), 0o644)

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/files?path="+url.QueryEscape(name)+"&download=1", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	cd := rec.Header().Get("Content-Disposition")
	if !strings.HasPrefix(cd, "attachment") || strings.ContainsAny(cd, "\r\n") {
		t.Fatalf("bad Content-Disposition: %q", cd)
	}
}

func TestServiceWorkerServed(t *testing.T) {
	_, h := newTestServer(t)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/sw.js", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
}

func TestUIHeaders(t *testing.T) {
	_, h := newTestServer(t)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	if rec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("missing nosniff header")
	}
	if !strings.Contains(rec.Header().Get("Content-Security-Policy"), "object-src 'none'") {
		t.Fatalf("missing UI CSP header")
	}
}
