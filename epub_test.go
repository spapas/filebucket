package main

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// minimalEPUB builds a small but structurally valid EPUB 3 archive.
func minimalEPUB(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	add := func(name, body string, store bool) {
		t.Helper()
		h := &zip.FileHeader{Name: name}
		if store {
			h.Method = zip.Store
		} else {
			h.Method = zip.Deflate
		}
		w, err := zw.CreateHeader(h)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	add("mimetype", "application/epub+zip", true)
	add("META-INF/container.xml", `<?xml version="1.0"?>
<container version="1.0" xmlns="urn:oasis:names:tc:opendocument:xmlns:container">
  <rootfiles>
    <rootfile full-path="OEBPS/content.opf" media-type="application/oebps-package+xml"/>
  </rootfiles>
</container>`, false)
	add("OEBPS/content.opf", `<?xml version="1.0" encoding="utf-8"?>
<package xmlns="http://www.idpf.org/2007/opf" version="3.0" unique-identifier="id">
  <metadata xmlns:dc="http://purl.org/dc/elements/1.1/">
    <dc:identifier id="id">urn:test:minimal</dc:identifier>
    <dc:title>Minimal Book</dc:title>
    <dc:language>en</dc:language>
    <meta property="dcterms:modified">2024-01-01T00:00:00Z</meta>
  </metadata>
  <manifest>
    <item id="nav" href="nav.xhtml" media-type="application/xhtml+xml" properties="nav"/>
    <item id="ch1" href="chapter1.xhtml" media-type="application/xhtml+xml"/>
  </manifest>
  <spine>
    <itemref idref="ch1"/>
  </spine>
</package>`, false)
	add("OEBPS/nav.xhtml", `<?xml version="1.0" encoding="utf-8"?>
<html xmlns="http://www.w3.org/1999/xhtml" xmlns:epub="http://www.idpf.org/2007/ops">
<head><title>Contents</title></head>
<body>
<nav epub:type="toc"><ol><li><a href="chapter1.xhtml">Chapter One</a></li></ol></nav>
</body>
</html>`, false)
	add("OEBPS/chapter1.xhtml", `<?xml version="1.0" encoding="utf-8"?>
<html xmlns="http://www.w3.org/1999/xhtml">
<head><title>Chapter One</title></head>
<body><h1>Chapter One</h1><p>Hello from the minimal EPUB.</p></body>
</html>`, false)
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestCategoryEPUB(t *testing.T) {
	for _, name := range []string{"book.epub", "BOOK.EPUB", "dir/book.epub"} {
		if got := category(name); got != CatEPUB {
			t.Errorf("category(%q) = %v, want CatEPUB", name, got)
		}
	}
	if got := CatEPUB.String(); got != "epub" {
		t.Errorf("CatEPUB.String() = %q, want epub", got)
	}
	if category("book.pdf") == CatEPUB {
		t.Error("category(book.pdf) must not be epub")
	}
}

func TestEPUBListingAndInfo(t *testing.T) {
	st, h := newTestServer(t)
	if err := os.WriteFile(filepath.Join(st.Root(), "book.epub"), minimalEPUB(t), 0o644); err != nil {
		t.Fatal(err)
	}

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/api/list", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("list status = %d, body=%s", rec.Code, rec.Body)
	}
	var entries []Entry
	if err := json.Unmarshal(rec.Body.Bytes(), &entries); err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Cat != "epub" {
		t.Fatalf("entries = %+v", entries)
	}

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/api/info?path=book.epub", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("info status = %d, body=%s", rec.Code, rec.Body)
	}
	var info FileInfoResult
	if err := json.Unmarshal(rec.Body.Bytes(), &info); err != nil {
		t.Fatal(err)
	}
	if info.Cat != "epub" {
		t.Fatalf("info cat = %q, want epub", info.Cat)
	}
}

func TestEPUBFileContentType(t *testing.T) {
	st, h := newTestServer(t)
	if err := os.WriteFile(filepath.Join(st.Root(), "book.epub"), minimalEPUB(t), 0o644); err != nil {
		t.Fatal(err)
	}

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/files?path=book.epub", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/epub+zip" {
		t.Fatalf("Content-Type = %q, want application/epub+zip", ct)
	}
	if csp := rec.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "sandbox") {
		t.Fatalf("CSP = %q, want sandbox", csp)
	}

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/files?path=book.epub&download=1", nil))
	if cd := rec.Header().Get("Content-Disposition"); !strings.Contains(cd, "attachment") {
		t.Fatalf("Content-Disposition = %q, want attachment", cd)
	}
}

func TestReaderPage(t *testing.T) {
	st, h := newTestServer(t)
	if err := os.WriteFile(filepath.Join(st.Root(), "book.epub"), minimalEPUB(t), 0o644); err != nil {
		t.Fatal(err)
	}

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/read?path="+url.QueryEscape("book.epub"), nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body=%s", rec.Code, rec.Body)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
		t.Fatalf("Content-Type = %q, want text/html", ct)
	}
	csp := rec.Header().Get("Content-Security-Policy")
	for _, want := range []string{
		"default-src 'self'",
		"script-src 'self'",
		"frame-src 'self' blob: about:",
		"img-src 'self' data: blob:",
		"object-src 'none'",
		"base-uri 'self'",
		"form-action 'none'",
	} {
		if !strings.Contains(csp, want) {
			t.Errorf("reader CSP %q missing %q", csp, want)
		}
	}
	if strings.Contains(csp, "sandbox") {
		t.Errorf("reader CSP must not be the sandbox policy: %q", csp)
	}
	if rec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Error("missing nosniff header")
	}
	if rec.Header().Get("Cache-Control") != "no-cache" {
		t.Error("missing no-cache header")
	}
	body := rec.Body.String()
	for _, want := range []string{
		"reader.js?v=", "reader.css?v=", "vendor/epub.min.js?v=",
		"vendor/jszip.min.js?v=", "i18n.js?v=", `data-i18n="back"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("reader page missing %q", want)
		}
	}
}

func TestReaderRejectsNonEPUBAndMissing(t *testing.T) {
	st, h := newTestServer(t)
	if err := os.Mkdir(filepath.Join(st.Root(), "folder.epub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(st.Root(), "notes.txt"), []byte("hi"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(st.Root(), "book.epub"), minimalEPUB(t), 0o644); err != nil {
		t.Fatal(err)
	}

	cases := []string{
		"",
		"missing.epub",
		"notes.txt",
		"folder.epub",
		"../book.epub",
		"sub/../../book.epub",
	}
	for _, p := range cases {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("GET", "/read?path="+url.QueryEscape(p), nil))
		if rec.Code != http.StatusNotFound {
			t.Errorf("GET /read?path=%q status = %d, want 404", p, rec.Code)
		}
		if strings.Contains(rec.Body.String(), "epub.min.js") {
			t.Errorf("GET /read?path=%q leaked reader page on error", p)
		}
	}
}

func TestReaderAssetsAreServed(t *testing.T) {
	_, h := newTestServer(t)
	for _, p := range []string{"/reader.js", "/reader.css", "/vendor/epub.min.js", "/vendor/jszip.min.js", "/i18n.js"} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("GET", p, nil))
		if rec.Code != http.StatusOK {
			t.Errorf("GET %s status = %d, want 200", p, rec.Code)
			continue
		}
		if rec.Body.Len() == 0 {
			t.Errorf("GET %s returned empty body", p)
		}
	}
}

// The app page keeps its stricter CSP: no blob: sources and no reader scripts.
func TestAppPageCSPUnchanged(t *testing.T) {
	_, h := newTestServer(t)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/", nil))
	csp := rec.Header().Get("Content-Security-Policy")
	if strings.Contains(csp, "blob:") {
		t.Errorf("app CSP should not allow blob sources: %q", csp)
	}
	if strings.Contains(csp, "frame-src 'self' about: blob:") {
		t.Errorf("app CSP unexpectedly loosened: %q", csp)
	}
}
