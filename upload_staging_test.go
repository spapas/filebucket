package main

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/iotest"
	"time"
)

// findTmpEntries returns every staged temp entry (file or directory) left
// anywhere under dir.
func findTmpEntries(t *testing.T, dir string) []string {
	t.Helper()
	var found []string
	err := filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if strings.HasPrefix(strings.ToLower(d.Name()), tmpPrefix) {
			found = append(found, p)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk %s: %v", dir, err)
	}
	return found
}

// listNames returns the visible entry names of a directory as ordered by List.
func listNames(t *testing.T, st *Store, rel string) []string {
	t.Helper()
	entries, err := st.List(rel)
	if err != nil {
		t.Fatalf("List(%q): %v", rel, err)
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name)
	}
	return names
}

func zipNames(t *testing.T, body []byte) []string {
	t.Helper()
	zr, err := zip.NewReader(bytes.NewReader(body), int64(len(body)))
	if err != nil {
		t.Fatalf("unreadable zip: %v", err)
	}
	names := make([]string, 0, len(zr.File))
	for _, f := range zr.File {
		names = append(names, f.Name)
	}
	return names
}

// Uploads stage in the destination directory itself, or in its nearest
// existing ancestor while the destination does not exist yet, and never need
// the bucket root to be writable. mkdirStageTemp makes the root failure
// reproducible on platforms where chmod does not restrict access.
func TestStageBesideDestinationNotRoot(t *testing.T) {
	st := newTestStore(t)
	root := st.Root()
	docs := filepath.Join(root, "docs")
	if err := os.MkdirAll(docs, 0o755); err != nil {
		t.Fatal(err)
	}

	// Simulate a read-only bucket root: only staging directly in the root
	// fails, exactly the deployment with a read-only parent volume and a
	// writable nested mount.
	old := mkdirStageTemp
	var bases, stages []string
	mkdirStageTemp = func(dir, pattern string) (string, error) {
		bases = append(bases, dir)
		if dir == root {
			return "", &os.PathError{Op: "mkdir", Path: dir, Err: fs.ErrPermission}
		}
		if pattern != tmpPrefix+"stage-*" {
			t.Errorf("staging pattern = %q, want %q", pattern, tmpPrefix+"stage-*")
		}
		stage, err := old(dir, pattern)
		if err == nil {
			stages = append(stages, stage)
		}
		return stage, err
	}
	t.Cleanup(func() { mkdirStageTemp = old })

	// Upload into an existing destination directory: staged there, not root.
	saved, err := st.Upload("docs", "note.txt", strings.NewReader("hello"))
	if err != nil {
		t.Fatalf("upload into writable child of read-only root: %v", err)
	}
	if saved != "docs/note.txt" {
		t.Fatalf("saved = %q", saved)
	}
	if got := bases[len(bases)-1]; got != docs {
		t.Fatalf("stage base = %q, want destination %q", got, docs)
	}
	if b, err := os.ReadFile(filepath.Join(docs, "note.txt")); err != nil || string(b) != "hello" {
		t.Fatalf("uploaded content = %q, %v", b, err)
	}

	// Destination directory does not exist yet: staged in the nearest
	// existing ancestor (docs), which Commit needs writable regardless.
	saved, err = st.Upload("docs/new/deeper", "deep.txt", strings.NewReader("nested"))
	if err != nil {
		t.Fatalf("upload into new nested directory: %v", err)
	}
	if saved != "docs/new/deeper/deep.txt" {
		t.Fatalf("saved = %q", saved)
	}
	if got := bases[len(bases)-1]; got != docs {
		t.Fatalf("nested stage base = %q, want nearest existing ancestor %q", got, docs)
	}
	if b, err := os.ReadFile(filepath.Join(docs, "new", "deeper", "deep.txt")); err != nil || string(b) != "nested" {
		t.Fatalf("nested content = %q, %v", b, err)
	}

	// Drop (noReplace) uploads stage in the destination too and never replace.
	saved, err = st.UploadDrop("docs", "note.txt", strings.NewReader("second"))
	if err != nil {
		t.Fatalf("drop upload: %v", err)
	}
	if saved != "docs/note (1).txt" {
		t.Fatalf("drop saved = %q", saved)
	}
	if b, _ := os.ReadFile(filepath.Join(docs, "note.txt")); string(b) != "hello" {
		t.Fatalf("drop overwrote the original: %q", b)
	}
	if got := bases[len(bases)-1]; got != docs {
		t.Fatalf("drop stage base = %q, want %q", got, docs)
	}

	// Every staging directory created was a hidden direct child of the
	// destination and is gone once the batch finished.
	if len(stages) != 3 {
		t.Fatalf("created %d staging directories, want 3", len(stages))
	}
	for _, stage := range stages {
		if filepath.Dir(stage) != docs {
			t.Errorf("staging directory %q is not inside %q", stage, docs)
		}
		if base := filepath.Base(stage); !hasHiddenName(base) || !strings.HasPrefix(base, tmpPrefix) {
			t.Errorf("staging directory %q is not hidden with prefix %q", base, tmpPrefix)
		}
		if _, err := os.Stat(stage); !os.IsNotExist(err) {
			t.Errorf("staging directory %q survived commit: %v", stage, err)
		}
	}
	if left := findTmpEntries(t, root); len(left) != 0 {
		t.Fatalf("staging leftovers: %v", left)
	}

	// An upload whose destination is the read-only root itself still fails,
	// and fails cleanly: nothing committed, nothing staged.
	if _, err := st.Upload("", "top.txt", strings.NewReader("x")); !os.IsPermission(err) {
		t.Fatalf("upload into read-only root = %v, want permission error", err)
	}
	if _, err := os.Stat(filepath.Join(root, "top.txt")); !os.IsNotExist(err) {
		t.Fatalf("file committed into read-only root: %v", err)
	}
	if left := findTmpEntries(t, root); len(left) != 0 {
		t.Fatalf("staging leftovers after failed upload: %v", left)
	}
}

// Even when staging does land on another filesystem than the destination
// (EXDEV), Commit still copies beside the destination and lands correctly.
func TestStageCrossDeviceStillCommits(t *testing.T) {
	st := newTestStore(t)
	root := st.Root()
	mnt := filepath.Join(root, "mnt")
	if err := os.MkdirAll(mnt, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(mnt, "existing.txt"), []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	simulateMount(t, mnt)

	// startBatch opens a batch for relDir and then moves its staging directory
	// out of the simulated mount onto the bucket root, so commits cross the
	// mount boundary (EXDEV) exactly as they did when staging lived in the
	// root and the destination was a separate volume.
	startBatch := func(t *testing.T, relDir string, noReplace bool) *UploadBatch {
		t.Helper()
		batch, err := st.NewUploadBatch(relDir, noReplace)
		if err != nil {
			t.Fatal(err)
		}
		moved := filepath.Join(root, filepath.Base(batch.stage))
		if err := os.Rename(batch.stage, moved); err != nil {
			t.Fatal(err)
		}
		batch.stage = moved
		return batch
	}

	// Replace upload across the boundary.
	batch := startBatch(t, "mnt", false)
	if err := batch.Add("existing.txt", strings.NewReader("new content")); err != nil {
		t.Fatal(err)
	}
	saved, err := batch.Commit()
	if err != nil {
		t.Fatalf("cross-device upload: %v", err)
	}
	if len(saved) != 1 || saved[0] != "mnt/existing.txt" {
		t.Fatalf("saved = %v", saved)
	}
	if b, _ := os.ReadFile(filepath.Join(mnt, "existing.txt")); string(b) != "new content" {
		t.Fatalf("cross-device content = %q", b)
	}
	if left := findTmpEntries(t, root); len(left) != 0 {
		t.Fatalf("cross-device leftovers: %v", left)
	}

	// New file in a nested folder on the simulated mount (created at commit).
	batch = startBatch(t, "mnt/sub", false)
	if err := batch.Add("fresh.txt", strings.NewReader("hello")); err != nil {
		t.Fatal(err)
	}
	saved, err = batch.Commit()
	if err != nil {
		t.Fatalf("cross-device nested upload: %v", err)
	}
	if len(saved) != 1 || saved[0] != "mnt/sub/fresh.txt" {
		t.Fatalf("nested saved = %v", saved)
	}
	if b, err := os.ReadFile(filepath.Join(mnt, "sub", "fresh.txt")); err != nil || string(b) != "hello" {
		t.Fatalf("nested content = %q, %v", b, err)
	}
	if left := findTmpEntries(t, root); len(left) != 0 {
		t.Fatalf("cross-device nested leftovers: %v", left)
	}

	// Drop (exclusive) upload across the boundary must not overwrite.
	batch = startBatch(t, "mnt", true)
	if err := batch.Add("existing.txt", strings.NewReader("dropped")); err != nil {
		t.Fatal(err)
	}
	saved, err = batch.Commit()
	if err != nil {
		t.Fatalf("cross-device drop upload: %v", err)
	}
	if len(saved) != 1 || saved[0] != "mnt/existing (1).txt" {
		t.Fatalf("drop saved = %v", saved)
	}
	if b, _ := os.ReadFile(filepath.Join(mnt, "existing.txt")); string(b) != "new content" {
		t.Fatalf("drop overwrote existing: %q", b)
	}
	if b, err := os.ReadFile(filepath.Join(mnt, "existing (1).txt")); err != nil || string(b) != "dropped" {
		t.Fatalf("drop content = %q, %v", b, err)
	}
	if left := findTmpEntries(t, root); len(left) != 0 {
		t.Fatalf("cross-device leftovers after drop: %v", left)
	}
}

// A staging directory inside a served directory must never show up in
// listings, search, zip downloads or shares, and must be removed on Abort.
func TestStageInServedDirIsHidden(t *testing.T) {
	st := newTestStore(t)
	root := st.Root()
	docs := filepath.Join(root, "docs")
	if err := os.MkdirAll(docs, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(docs, "a.txt"), []byte("visible"), 0o644); err != nil {
		t.Fatal(err)
	}
	batch, err := st.NewUploadBatch("docs", false)
	if err != nil {
		t.Fatal(err)
	}
	stage := batch.stage
	if filepath.Dir(stage) != docs {
		t.Fatalf("staging directory = %q, want inside %q", stage, docs)
	}
	if base := filepath.Base(stage); !hasHiddenName(base) || !strings.HasPrefix(base, tmpPrefix) {
		t.Fatalf("staging directory name %q is not hidden with prefix %q", base, tmpPrefix)
	}
	if err := batch.Add("staged.txt", strings.NewReader("staged secret marker")); err != nil {
		t.Fatal(err)
	}
	if left := findTmpEntries(t, root); len(left) != 1 || left[0] != stage {
		t.Fatalf("staging entries = %v, want [%s]", left, stage)
	}

	// Directory listings skip it.
	if names := listNames(t, st, "docs"); len(names) != 1 || names[0] != "a.txt" {
		t.Fatalf("listing = %v, want [a.txt]", names)
	}

	// Search skips it by name and by content.
	for _, q := range []string{"staged", "secret", "fb-tmp", "part"} {
		if hits := st.Search(q); len(hits) != 0 {
			t.Fatalf("search %q leaked staged data: %+v", q, hits)
		}
	}

	// Zip downloads skip it.
	h := newRouter(st)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/api/zip?path=docs", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("api zip = %d %s", rec.Code, rec.Body)
	}
	if names := zipNames(t, rec.Body.Bytes()); len(names) != 1 || names[0] != "docs/a.txt" {
		t.Fatalf("api zip entries = %v, want [docs/a.txt]", names)
	}

	// Share listings and share zips skip it too.
	sh := newShareRouter(t, st)
	shareURL, _ := postShare(t, sh, "docs")
	token := shareTokenFromURL(t, shareURL)
	page := shareGET(t, sh, "http://share.test/s/"+token)
	if page.Code != http.StatusOK {
		t.Fatalf("share page = %d %s", page.Code, page.Body)
	}
	if body := page.Body.String(); strings.Contains(body, filepath.Base(stage)) || strings.Contains(body, tmpPrefix) || strings.Contains(body, "staged.txt") {
		t.Fatalf("share page leaked staging: %s", body)
	}
	rec = shareGET(t, sh, "http://share.test/s/"+token+"?zip=1")
	if rec.Code != http.StatusOK {
		t.Fatalf("share zip = %d %s", rec.Code, rec.Body)
	}
	if names := zipNames(t, rec.Body.Bytes()); len(names) != 1 || names[0] != "docs/a.txt" {
		t.Fatalf("share zip entries = %v, want [docs/a.txt]", names)
	}

	// Abort removes the staging directory and commits nothing.
	batch.Abort()
	if _, err := os.Stat(stage); !os.IsNotExist(err) {
		t.Fatalf("staging directory survived Abort: %v", err)
	}
	batch.Abort() // safe to repeat
	if left := findTmpEntries(t, root); len(left) != 0 {
		t.Fatalf("staging leftovers after Abort: %v", left)
	}
	if names := listNames(t, st, "docs"); len(names) != 1 || names[0] != "a.txt" {
		t.Fatalf("listing after Abort = %v, want [a.txt]", names)
	}
}

// Staging directories are removed on Commit, on Abort and on every error path,
// and failed requests commit nothing.
func TestStageCleanupOnCommitAbortAndErrors(t *testing.T) {
	root := t.TempDir()
	st, err := NewStore(root, 2048)
	if err != nil {
		t.Fatal(err)
	}
	docs := filepath.Join(root, "docs")
	if err := os.MkdirAll(docs, 0o755); err != nil {
		t.Fatal(err)
	}
	drop := filepath.Join(root, "drop")
	if err := os.MkdirAll(drop, 0o755); err != nil {
		t.Fatal(err)
	}
	h := newRouter(st)

	// Commit removes the staging directory created beside the destination.
	if _, err := st.Upload("docs", "ok.txt", strings.NewReader("fine")); err != nil {
		t.Fatal(err)
	}
	if left := findTmpEntries(t, root); len(left) != 0 {
		t.Fatalf("staging leftovers after Commit: %v", left)
	}

	// Abort removes it and commits nothing.
	batch, err := st.NewUploadBatch("docs", false)
	if err != nil {
		t.Fatal(err)
	}
	if err := batch.Add("gone.txt", strings.NewReader("discard me")); err != nil {
		t.Fatal(err)
	}
	if left := findTmpEntries(t, root); len(left) != 1 {
		t.Fatalf("no staging directory while staging: %v", left)
	}
	batch.Abort()
	if _, err := os.Stat(filepath.Join(docs, "gone.txt")); !os.IsNotExist(err) {
		t.Fatalf("aborted part was committed: %v", err)
	}
	if left := findTmpEntries(t, root); len(left) != 0 {
		t.Fatalf("staging leftovers after Abort: %v", left)
	}

	// An oversized multipart upload into an existing destination directory
	// commits none of its parts and leaves no debris in that directory.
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
		t.Fatalf("first part committed despite 413: %v", err)
	}
	if left := findTmpEntries(t, root); len(left) != 0 {
		t.Fatalf("staging leftovers after 413: %v", left)
	}

	// Same for an oversized share drop upload (noReplace) into an existing
	// directory.
	sh := newRouterCfg(st, routerConfig{
		ShareSecret: "test-secret",
		ShareHost:   "share.test",
		ShareTTL:    time.Hour,
	})
	rec = serveJSON(t, sh, "POST", "http://files.test/api/share", `{"path":"drop","drop":true}`)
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
	body, ct = multipartFiles(t, parts...)
	req = httptest.NewRequest("POST", "http://share.test/s/"+token, body)
	req.Header.Set("Content-Type", ct)
	rec = httptest.NewRecorder()
	sh.ServeHTTP(rec, req)
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized drop = %d %s, want 413", rec.Code, rec.Body)
	}
	if _, err := os.Stat(filepath.Join(drop, "small.txt")); !os.IsNotExist(err) {
		t.Fatalf("drop first part committed despite 413: %v", err)
	}
	if left := findTmpEntries(t, root); len(left) != 0 {
		t.Fatalf("staging leftovers after drop 413: %v", left)
	}

	// A read error while streaming a part aborts the batch and leaves nothing.
	if _, err := st.Upload("docs", "broken.txt", io.MultiReader(strings.NewReader("partial"), iotest.ErrReader(errors.New("boom")))); err == nil {
		t.Fatal("upload with a failing reader succeeded")
	}
	if _, err := os.Stat(filepath.Join(docs, "broken.txt")); !os.IsNotExist(err) {
		t.Fatalf("failed part was committed: %v", err)
	}
	if left := findTmpEntries(t, root); len(left) != 0 {
		t.Fatalf("staging leftovers after read error: %v", left)
	}

	// A staging directory that cannot be created fails the upload before any
	// part is read, commits nothing and leaves no debris.
	old := mkdirStageTemp
	mkdirStageTemp = func(dir, pattern string) (string, error) {
		return "", &os.PathError{Op: "mkdir", Path: dir, Err: fs.ErrPermission}
	}
	if _, err := st.Upload("docs", "nope.txt", strings.NewReader("x")); !os.IsPermission(err) {
		t.Fatalf("upload without staging dir = %v, want permission error", err)
	}
	mkdirStageTemp = old
	if _, err := os.Stat(filepath.Join(docs, "nope.txt")); !os.IsNotExist(err) {
		t.Fatalf("file committed without staging: %v", err)
	}
	if left := findTmpEntries(t, root); len(left) != 0 {
		t.Fatalf("staging leftovers after staging failure: %v", left)
	}
	if names := listNames(t, st, "docs"); len(names) != 1 || names[0] != "ok.txt" {
		t.Fatalf("docs listing = %v, want [ok.txt]", names)
	}
}
