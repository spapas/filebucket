package main

import (
	"archive/zip"
	"bytes"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// simulateMount makes paths under mnt behave as if they were on a different
// filesystem: os.Rename and os.Link across the boundary fail like EXDEV.
func simulateMount(t *testing.T, mnt string) {
	t.Helper()
	oldRename, oldLink := renameFile, linkFile
	crossDevice := errors.New("simulated cross-device link")
	renameFile = func(oldpath, newpath string) error {
		if within(mnt, oldpath) != within(mnt, newpath) {
			return &os.LinkError{Op: "rename", Old: oldpath, New: newpath, Err: crossDevice}
		}
		return oldRename(oldpath, newpath)
	}
	linkFile = func(oldpath, newpath string) error {
		if within(mnt, oldpath) != within(mnt, newpath) {
			return &os.LinkError{Op: "link", Old: oldpath, New: newpath, Err: crossDevice}
		}
		return oldLink(oldpath, newpath)
	}
	t.Cleanup(func() {
		renameFile, linkFile = oldRename, oldLink
	})
}

// Review P2 #1: uploads into a directory on a mounted filesystem must commit
// by copying to a destination-local temp file, not by a cross-device rename.
func TestUploadAcrossFilesystemBoundary(t *testing.T) {
	st := newTestStore(t)
	mnt := filepath.Join(st.Root(), "mnt")
	if err := os.MkdirAll(mnt, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(mnt, "existing.txt"), []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	simulateMount(t, mnt)
	h := newRouter(st)

	// Multipart upload (replace) into the simulated mount.
	body, ct := multipartBody(t, "file", "existing.txt", "new content")
	req := httptest.NewRequest("POST", "/api/upload?path=mnt", body)
	req.Header.Set("Content-Type", ct)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("cross-device upload = %d %s", rec.Code, rec.Body)
	}
	if b, _ := os.ReadFile(filepath.Join(mnt, "existing.txt")); string(b) != "new content" {
		t.Fatalf("uploaded content = %q", b)
	}
	leftovers, _ := filepath.Glob(filepath.Join(mnt, tmpPrefix+"*"))
	if len(leftovers) != 0 {
		t.Fatalf("destination temp leftovers: %v", leftovers)
	}

	// New file in a nested folder on the simulated mount (created at commit).
	body, ct = multipartBody(t, "file", "fresh.txt", "hello")
	req = httptest.NewRequest("POST", "/api/upload?path=mnt/sub", body)
	req.Header.Set("Content-Type", ct)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("cross-device nested upload = %d %s", rec.Code, rec.Body)
	}
	if b, err := os.ReadFile(filepath.Join(mnt, "sub", "fresh.txt")); err != nil || string(b) != "hello" {
		t.Fatalf("nested upload = %q, %v", b, err)
	}

	// Drop upload: exclusive commit across the boundary must not overwrite.
	saved, err := st.UploadDrop("mnt", "existing.txt", strings.NewReader("dropped"))
	if err != nil {
		t.Fatalf("cross-device drop upload: %v", err)
	}
	if saved != "mnt/existing (1).txt" {
		t.Fatalf("drop saved = %q", saved)
	}
	if b, _ := os.ReadFile(filepath.Join(mnt, "existing.txt")); string(b) != "new content" {
		t.Fatalf("drop overwrote existing: %q", b)
	}
	if b, err := os.ReadFile(filepath.Join(mnt, "existing (1).txt")); err != nil || string(b) != "dropped" {
		t.Fatalf("drop content = %q, %v", b, err)
	}
	leftovers, _ = filepath.Glob(filepath.Join(mnt, tmpPrefix+"*"))
	if len(leftovers) != 0 {
		t.Fatalf("destination temp leftovers after drop: %v", leftovers)
	}
}

// Review P2 #2: ZIP archives are built in the system scratch directory, never
// inside the served data root, so read-only bucket volumes can still download.
func TestZipTempOutsideRoot(t *testing.T) {
	scratch := t.TempDir()
	for _, k := range []string{"TMPDIR", "TMP", "TEMP"} {
		t.Setenv(k, scratch)
	}
	st := newTestStore(t)
	os.MkdirAll(filepath.Join(st.Root(), "docs"), 0o755)
	os.WriteFile(filepath.Join(st.Root(), "docs", "a.txt"), []byte("hello"), 0o644)

	temp, size, err := st.buildZip([]string{"docs"})
	if err != nil {
		t.Fatal(err)
	}
	if size <= 0 {
		t.Fatalf("empty archive size = %d", size)
	}
	if within(st.Root(), temp) {
		t.Fatalf("zip temp %q is inside the served root", temp)
	}
	if !within(scratch, temp) {
		t.Fatalf("zip temp %q is not in the scratch dir %q", temp, scratch)
	}
	os.Remove(temp)

	entries, _ := os.ReadDir(scratch)
	if len(entries) != 0 {
		t.Fatalf("scratch leftovers after direct build: %v", entries)
	}

	h := newShareRouter(t, st)
	shareURL, _ := postShare(t, h, "docs")
	token := shareTokenFromURL(t, shareURL)
	rec := shareGET(t, h, "http://share.test/s/"+token+"?zip=1")
	if rec.Code != http.StatusOK {
		t.Fatalf("share zip = %d %s", rec.Code, rec.Body)
	}
	if _, err := zip.NewReader(bytes.NewReader(rec.Body.Bytes()), int64(rec.Body.Len())); err != nil {
		t.Fatalf("share zip unreadable: %v", err)
	}

	rec = httptest.NewRecorder()
	newRouter(st).ServeHTTP(rec, httptest.NewRequest("GET", "/api/zip?path=docs", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("api zip = %d %s", rec.Code, rec.Body)
	}
	if _, err := zip.NewReader(bytes.NewReader(rec.Body.Bytes()), int64(rec.Body.Len())); err != nil {
		t.Fatalf("api zip unreadable: %v", err)
	}
	if rec.Header().Get("Content-Length") != strconvItoa(rec.Body.Len()) {
		t.Fatalf("Content-Length = %q, body = %d", rec.Header().Get("Content-Length"), rec.Body.Len())
	}

	entries, _ = os.ReadDir(scratch)
	if len(entries) != 0 {
		t.Fatalf("scratch leftovers after downloads: %v", entries)
	}
	// Nothing hidden was written inside the data root either.
	rootLeftovers, _ := filepath.Glob(filepath.Join(st.Root(), tmpPrefix+"*"))
	if len(rootLeftovers) != 0 {
		t.Fatalf("zip left temp files in root: %v", rootLeftovers)
	}
}

// Review P2 #3: a link named "x" inside a destination directory must not
// block uploads into that directory.
func TestUploadIntoDirWithLinkChild(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "data")
	outside := filepath.Join(base, "outside")
	os.MkdirAll(filepath.Join(root, "docs"), 0o755)
	os.MkdirAll(outside, 0o755)
	createDirLink(t, outside, filepath.Join(root, "docs", "x"))
	st, err := NewStore(root, 64<<20)
	if err != nil {
		t.Fatal(err)
	}
	h := newRouter(st)

	body, ct := multipartBody(t, "file", "note.txt", "into docs")
	req := httptest.NewRequest("POST", "/api/upload?path=docs", body)
	req.Header.Set("Content-Type", ct)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("upload into dir with link child = %d %s", rec.Code, rec.Body)
	}
	if b, err := os.ReadFile(filepath.Join(root, "docs", "note.txt")); err != nil || string(b) != "into docs" {
		t.Fatalf("uploaded content = %q, %v", b, err)
	}

	// Naming the link itself still refuses to write through it.
	body, ct = multipartBody(t, "file", "x", "through link")
	req = httptest.NewRequest("POST", "/api/upload?path=docs", body)
	req.Header.Set("Content-Type", ct)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("upload named like link child = %d %s, want 400", rec.Code, rec.Body)
	}
	if entries, _ := os.ReadDir(outside); len(entries) != 0 {
		t.Fatalf("write escaped through link child: %v", entries)
	}

	// Creating a subfolder under the same directory still works.
	if rec := serveJSON(t, h, "POST", "/api/mkdir", `{"path":"docs/sub"}`); rec.Code != http.StatusOK {
		t.Fatalf("mkdir under dir with link child = %d %s", rec.Code, rec.Body)
	}
}
