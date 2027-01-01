package main

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"fmt"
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

// jsonReq builds a POST/PUT request with a JSON body and the Content-Type the
// API requires for JSON endpoints.
func jsonReq(method, target, body string) *http.Request {
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	return req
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

func TestTextConflictHandler(t *testing.T) {
	st, h := newTestServer(t)
	os.WriteFile(filepath.Join(st.Root(), "a.txt"), []byte("old"), 0o644)

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/api/text?path=a.txt", nil))
	var got struct{ Text, ETag string }
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.ETag == "" {
		t.Fatal("missing etag")
	}

	req := httptest.NewRequest("PUT", "/api/text?path=a.txt", strings.NewReader("new"))
	req.Header.Set("If-Match", "stale")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusConflict {
		t.Fatalf("stale save = %d, want 409", rec.Code)
	}

	req = httptest.NewRequest("PUT", "/api/text?path=a.txt", strings.NewReader("new"))
	req.Header.Set("If-Match", got.ETag)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("fresh save = %d, body=%s", rec.Code, rec.Body)
	}
}

func TestTrashHandlers(t *testing.T) {
	st, h := newTestServer(t)
	os.WriteFile(filepath.Join(st.Root(), "a.txt"), []byte("hi"), 0o644)

	post := func(path, body string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, jsonReq("POST", path, body))
		return rec
	}
	if rec := post("/api/delete", `{"path":"a.txt"}`); rec.Code != http.StatusOK {
		t.Fatalf("delete = %d", rec.Code)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/api/trash", nil))
	var entries []TrashEntry
	if err := json.Unmarshal(rec.Body.Bytes(), &entries); err != nil || len(entries) != 1 {
		t.Fatalf("trash = %+v, %v", entries, err)
	}
	if rec := post("/api/restore", `{"id":"`+entries[0].ID+`"}`); rec.Code != http.StatusOK {
		t.Fatalf("restore = %d", rec.Code)
	}
	if _, err := os.Stat(filepath.Join(st.Root(), "a.txt")); err != nil {
		t.Fatalf("restored file missing: %v", err)
	}
	if rec := post("/api/delete", `{"path":"a.txt"}`); rec.Code != http.StatusOK {
		t.Fatalf("delete again = %d", rec.Code)
	}
	if rec := post("/api/trash/empty", ``); rec.Code != http.StatusOK {
		t.Fatalf("empty trash = %d", rec.Code)
	}
}

func TestZipHandler(t *testing.T) {
	st, h := newTestServer(t)
	os.MkdirAll(filepath.Join(st.Root(), "docs", "sub"), 0o755)
	os.WriteFile(filepath.Join(st.Root(), "docs", "a.md"), []byte("hello"), 0o644)
	os.WriteFile(filepath.Join(st.Root(), "docs", "sub", "b.txt"), []byte("world"), 0o644)
	os.WriteFile(filepath.Join(st.Root(), "docs", ".fb-secret"), []byte("nope"), 0o644)

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/api/zip?path=docs", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("zip status = %d, body=%s", rec.Code, rec.Body)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/zip" {
		t.Fatalf("content-type = %q", ct)
	}
	if !strings.Contains(rec.Header().Get("Content-Disposition"), "attachment") {
		t.Fatalf("content-disposition = %q", rec.Header().Get("Content-Disposition"))
	}
	zr, err := zip.NewReader(bytes.NewReader(rec.Body.Bytes()), int64(rec.Body.Len()))
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, f := range zr.File {
		names[f.Name] = true
	}
	if !names["docs/a.md"] || !names["docs/sub/b.txt"] || names["docs/.fb-secret"] {
		t.Fatalf("zip names = %+v", names)
	}

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/api/zip?path=..%2F..", nil))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("bad zip path = %d, want 400", rec.Code)
	}
}

func TestHealthz(t *testing.T) {
	_, h := newTestServer(t)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/healthz", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("health status = %d", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), `"status":"ok"`) {
		t.Fatalf("health body = %s", rec.Body)
	}
}

func TestReadOnlyMode(t *testing.T) {
	st := newTestStore(t)
	h := newRouterCfg(st, routerConfig{ReadOnly: true})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("PUT", "/api/text?path=a.txt", strings.NewReader("x")))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("write in read-only = %d, want 403", rec.Code)
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("POST", "/api/render", strings.NewReader("# hi")))
	if rec.Code != http.StatusOK {
		t.Fatalf("render in read-only = %d, want 200", rec.Code)
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/api/list", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("list in read-only = %d, want 200", rec.Code)
	}
}

func TestNewFileAndInfoHandlers(t *testing.T) {
	st, h := newTestServer(t)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, jsonReq("POST", "/api/newfile", `{"path":"note.md"}`))
	if rec.Code != http.StatusOK {
		t.Fatalf("newfile = %d, body=%s", rec.Code, rec.Body)
	}
	if info, err := os.Stat(filepath.Join(st.Root(), "note.md")); err != nil || info.Size() != 0 {
		t.Fatalf("new file = %v, %v", info, err)
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, jsonReq("POST", "/api/newfile", `{"path":"note.md"}`))
	if rec.Code != http.StatusConflict {
		t.Fatalf("duplicate newfile = %d, want 409", rec.Code)
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, jsonReq("POST", "/api/newfile", `{"path":"x.bin"}`))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("bad newfile type = %d, want 400", rec.Code)
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/api/info?path=note.md", nil))
	var info FileInfoResult
	if err := json.Unmarshal(rec.Body.Bytes(), &info); err != nil || rec.Code != http.StatusOK {
		t.Fatalf("info = %d %s err=%v", rec.Code, rec.Body, err)
	}
	const emptyHash = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"
	if info.Path != "note.md" || info.Cat != "markdown" || info.Hash != emptyHash || info.Dir {
		t.Fatalf("info body = %+v", info)
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/api/info?path=missing.md", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("missing info = %d, want 404", rec.Code)
	}
}

func TestReadOnlyBlocksNewFile(t *testing.T) {
	st := newTestStore(t)
	os.WriteFile(filepath.Join(st.Root(), "a.txt"), []byte("hi"), 0o644)
	h := newRouterCfg(st, routerConfig{ReadOnly: true, ShareSecret: "s"})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, jsonReq("POST", "/api/newfile", `{"path":"a.md"}`))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("newfile in read-only = %d, want 403", rec.Code)
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, jsonReq("POST", "/api/share", `{"path":"a.txt"}`))
	if rec.Code != http.StatusOK {
		t.Fatalf("share in read-only = %d, want 200", rec.Code)
	}
}

func TestRenderDropsDangerousURLs(t *testing.T) {
	_, h := newTestServer(t)
	body := "[click](&#106;avascript:alert(1))\n\n" +
		"<javascript:alert(2)>\n\n" +
		"![alt](javascript:alert(3))"
	req := httptest.NewRequest("POST", "/api/render", strings.NewReader(body))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("render status = %d", rec.Code)
	}
	lower := strings.ToLower(rec.Body.String())
	if strings.Contains(lower, `href="javascript:`) || strings.Contains(lower, `src="javascript:`) {
		t.Fatalf("dangerous URL rendered: %s", rec.Body)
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

func TestUploadAcceptsTrailingSlashDir(t *testing.T) {
	st, h := newTestServer(t)
	if err := os.MkdirAll(filepath.Join(st.Root(), "ebooks", "books", "Winslow, Don"), 0o755); err != nil {
		t.Fatal(err)
	}
	for i, dir := range []string{"ebooks/books/Winslow, Don/", "ebooks/books/Winslow, Don///", "/ebooks/books/Winslow, Don/"} {
		body := &bytes.Buffer{}
		mw := multipart.NewWriter(body)
		fw, _ := mw.CreateFormFile("file", fmt.Sprintf("book%d.epub", i))
		fw.Write([]byte("hello"))
		mw.Close()
		req := httptest.NewRequest("POST", "/api/upload?path="+url.QueryEscape(dir), body)
		req.Header.Set("Content-Type", mw.FormDataContentType())
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("dir %q: status = %d %s, want 200", dir, rec.Code, rec.Body)
		}
		if _, err := os.Stat(filepath.Join(st.Root(), "ebooks", "books", "Winslow, Don", fmt.Sprintf("book%d.epub", i))); err != nil {
			t.Fatalf("dir %q: file missing: %v", dir, err)
		}
	}
}

func TestUploadRejectsNonMultipartWithClear400(t *testing.T) {
	_, h := newTestServer(t)
	for _, ct := range []string{"", "application/octet-stream", "multipart/form-data"} {
		req := httptest.NewRequest("POST", "/api/upload?path=", strings.NewReader("not multipart"))
		if ct != "" {
			req.Header.Set("Content-Type", ct)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("content-type %q: status = %d, want 400", ct, rec.Code)
		}
		if got := strings.TrimSpace(rec.Body.String()); got != ErrBadMultipart.Error() {
			t.Fatalf("content-type %q: body = %q, want %q", ct, got, ErrBadMultipart.Error())
		}
	}
}

func TestUploadRejectedPathLogsReason(t *testing.T) {
	_, h := newTestServer(t)
	body := &bytes.Buffer{}
	mw := multipart.NewWriter(body)
	fw, _ := mw.CreateFormFile("file", "a.txt")
	fw.Write([]byte("x"))
	mw.Close()
	req := httptest.NewRequest("POST", "/api/upload?path=..%2Fescape", body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rec.Code)
	}
	if got := strings.TrimSpace(rec.Body.String()); got != ErrBadPath.Error() {
		t.Fatalf("body = %q, want %q", got, ErrBadPath.Error())
	}
}

func TestOversizedJSONReturns413(t *testing.T) {
	_, h := newTestServer(t)
	big := strings.Repeat("x", maxJSONBytes+1)
	req := jsonReq("POST", "/api/mkdir", `{"path":"`+big+`"}`)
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
	req := jsonReq("POST", "/api/rename", `{"from":"a.txt","to":"b.txt"}`)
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
	if !strings.Contains(rec.Header().Get("Content-Security-Policy"), "default-src 'self'") {
		t.Fatalf("missing default-src in UI CSP header")
	}
	if rec.Header().Get("Cache-Control") != "no-cache" {
		t.Fatalf("missing no-cache header")
	}
	if !strings.Contains(rec.Body.String(), `src="/app.js?v=`) || !strings.Contains(rec.Body.String(), `href="/style.css?v=`) {
		t.Fatalf("assets are not versioned: %s", rec.Body.String())
	}
}
