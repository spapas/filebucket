//go:build unix

package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A read-only bucket root with a writable child directory (a read-only parent
// volume with a writable nested mount) must still accept uploads: staging goes
// beside the destination, never in the root.
func TestUploadWithReadOnlyRoot(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("running as root: permission bits do not restrict access")
	}
	root := t.TempDir()
	docs := filepath.Join(root, "docs")
	if err := os.MkdirAll(docs, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(root, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(root, 0o755) })
	// The restriction must actually apply (some filesystems ignore modes).
	probe, err := os.MkdirTemp(root, tmpPrefix+"probe-*")
	if err == nil {
		os.RemoveAll(probe)
		t.Skip("permission bits do not restrict the root on this filesystem")
	}
	if !os.IsPermission(err) {
		t.Fatalf("create in read-only root = %v, want permission error", err)
	}

	st, err := NewStore(root, 2048)
	if err != nil {
		t.Fatal(err)
	}
	h := newRouter(st)
	upload := func(dir, filename, content string) *httptest.ResponseRecorder {
		t.Helper()
		body, ct := multipartBody(t, "file", filename, content)
		req := httptest.NewRequest("POST", "/api/upload?path="+dir, body)
		req.Header.Set("Content-Type", ct)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	// Replace upload into the writable child.
	if rec := upload("docs", "note.txt", "hello"); rec.Code != http.StatusOK {
		t.Fatalf("upload into writable child of read-only root = %d %s", rec.Code, rec.Body)
	}
	if b, err := os.ReadFile(filepath.Join(docs, "note.txt")); err != nil || string(b) != "hello" {
		t.Fatalf("uploaded content = %q, %v", b, err)
	}
	if left := findTmpEntries(t, root); len(left) != 0 {
		t.Fatalf("staging leftovers: %v", left)
	}

	// Destination directory does not exist yet: staged in its nearest existing
	// ancestor (docs), created at Commit.
	if rec := upload("docs/new/deeper", "deep.txt", "nested"); rec.Code != http.StatusOK {
		t.Fatalf("upload into new nested directory = %d %s", rec.Code, rec.Body)
	}
	if b, err := os.ReadFile(filepath.Join(docs, "new", "deeper", "deep.txt")); err != nil || string(b) != "nested" {
		t.Fatalf("nested content = %q, %v", b, err)
	}
	if left := findTmpEntries(t, root); len(left) != 0 {
		t.Fatalf("staging leftovers after nested upload: %v", left)
	}

	// Drop (noReplace) upload into the writable child.
	saved, err := st.UploadDrop("docs", "note.txt", strings.NewReader("second"))
	if err != nil {
		t.Fatalf("drop upload into writable child: %v", err)
	}
	if saved != "docs/note (1).txt" {
		t.Fatalf("drop saved = %q", saved)
	}
	if b, _ := os.ReadFile(filepath.Join(docs, "note.txt")); string(b) != "hello" {
		t.Fatalf("drop overwrote existing file: %q", b)
	}
	if left := findTmpEntries(t, root); len(left) != 0 {
		t.Fatalf("staging leftovers after drop: %v", left)
	}

	// Oversized multipart into the writable child commits nothing and leaves
	// no debris.
	parts := []uploadPart{{"small.txt", strings.Repeat("a", 10)}, {"big.txt", strings.Repeat("b", 4000)}}
	body, ct := multipartFiles(t, parts...)
	req := httptest.NewRequest("POST", "/api/upload?path=docs", body)
	req.Header.Set("Content-Type", ct)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized multipart = %d %s, want 413", rec.Code, rec.Body)
	}
	if _, err := os.Stat(filepath.Join(docs, "small.txt")); !os.IsNotExist(err) {
		t.Fatalf("part committed despite 413: %v", err)
	}
	if left := findTmpEntries(t, root); len(left) != 0 {
		t.Fatalf("staging leftovers after 413: %v", left)
	}

	// The root itself is still unwritable: an upload there fails, which shows
	// the restriction is real and staging did not quietly use the root.
	rec = upload("", "top.txt", "x")
	if rec.Code != http.StatusForbidden {
		t.Fatalf("upload into read-only root = %d %s, want 403", rec.Code, rec.Body)
	}
	if _, err := os.Stat(filepath.Join(root, "top.txt")); !os.IsNotExist(err) {
		t.Fatalf("file committed into read-only root: %v", err)
	}
	if left := findTmpEntries(t, root); len(left) != 0 {
		t.Fatalf("staging leftovers after rejected root upload: %v", left)
	}
}
