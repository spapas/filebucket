package main

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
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
		oldStage := batch.stage
		moved := filepath.Join(root, batch.stageName)
		if err := os.Rename(oldStage, moved); err != nil {
			t.Fatal(err)
		}
		// Record the move the way Store.Rename would, and treat the root as
		// the original staging location, as it was before staging moved beside
		// the destination.
		st.stages.rebase(oldStage, moved, false)
		batch.stage = moved
		batch.stageOrig = moved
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

// If the destination directory is renamed through Store.Rename while a
// multipart upload is in progress, the staging directory moves with it.
// Abort must still find and remove it by its unique hidden name.
func TestStageAbortAfterDestinationRenamed(t *testing.T) {
	st := newTestStore(t)
	root := st.Root()
	docs := filepath.Join(root, "docs")
	if err := os.MkdirAll(docs, 0o755); err != nil {
		t.Fatal(err)
	}
	batch, err := st.NewUploadBatch("docs", false)
	if err != nil {
		t.Fatal(err)
	}
	if err := batch.Add("part-one.txt", strings.NewReader("staged data")); err != nil {
		t.Fatal(err)
	}
	stage := batch.stage
	if filepath.Dir(stage) != docs {
		t.Fatalf("staging directory = %q, want inside %q", stage, docs)
	}
	// Renaming docs to archive moves the staging directory with it.
	if err := st.Rename("docs", "archive"); err != nil {
		t.Fatalf("rename docs -> archive: %v", err)
	}
	moved := filepath.Join(root, "archive", filepath.Base(stage))
	if info, err := os.Stat(moved); err != nil || !info.IsDir() {
		t.Fatalf("staging directory did not move with the renamed destination: %v", err)
	}

	batch.Abort()
	if _, err := os.Stat(moved); !os.IsNotExist(err) {
		t.Fatalf("staging directory survived Abort after rename: %v", err)
	}
	if _, err := os.Stat(stage); !os.IsNotExist(err) {
		t.Fatalf("staging directory still at the old path after Abort: %v", err)
	}
	if left := findTmpEntries(t, root); len(left) != 0 {
		t.Fatalf("staging leftovers after Abort: %v", left)
	}
	entries, err := os.ReadDir(filepath.Join(root, "archive"))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("archive contents after Abort = %v, want empty", entries)
	}

	// Parts added after the rename still land in the moved staging directory
	// and are cleaned up on Abort too.
	batch2, err := st.NewUploadBatch("archive", false)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Rename("archive", "renamed-again"); err != nil {
		t.Fatalf("rename archive: %v", err)
	}
	if err := batch2.Add("part-two.txt", strings.NewReader("after rename")); err != nil {
		t.Fatalf("add after rename: %v", err)
	}
	if batch2.stage != filepath.Join(root, "renamed-again", batch2.stageName) {
		t.Fatalf("staging path after rename = %q", batch2.stage)
	}
	batch2.Abort()
	if left := findTmpEntries(t, root); len(left) != 0 {
		t.Fatalf("staging leftovers after second Abort: %v", left)
	}
}

// Commit after the destination was renamed mid-upload must fail cleanly and
// leave no staged debris, and must not silently recreate the old path.
func TestStageCommitAfterDestinationRenamed(t *testing.T) {
	st := newTestStore(t)
	root := st.Root()
	docs := filepath.Join(root, "docs")
	if err := os.MkdirAll(docs, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(docs, "keep.txt"), []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Staged directly in the destination directory, which is then renamed.
	batch, err := st.NewUploadBatch("docs", false)
	if err != nil {
		t.Fatal(err)
	}
	if err := batch.Add("late.txt", strings.NewReader("late content")); err != nil {
		t.Fatal(err)
	}
	if err := st.Rename("docs", "archive"); err != nil {
		t.Fatalf("rename docs -> archive: %v", err)
	}
	saved, err := batch.Commit()
	if !errors.Is(err, ErrConflict) {
		t.Fatalf("Commit after rename = %v (saved %v), want ErrConflict", err, saved)
	}
	if len(saved) != 0 {
		t.Fatalf("Commit after rename saved %v, want nothing", saved)
	}
	if _, err := os.Stat(filepath.Join(root, "docs")); !os.IsNotExist(err) {
		t.Fatalf("Commit recreated the renamed destination: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "archive", "late.txt")); !os.IsNotExist(err) {
		t.Fatalf("Commit wrote into the renamed directory: %v", err)
	}
	if b, err := os.ReadFile(filepath.Join(root, "archive", "keep.txt")); err != nil || string(b) != "keep" {
		t.Fatalf("existing file in renamed directory = %q, %v", b, err)
	}
	if left := findTmpEntries(t, root); len(left) != 0 {
		t.Fatalf("staging leftovers after Commit failure: %v", left)
	}

	// Same for a destination nested below the renamed ancestor: staging sits
	// in the nearest existing ancestor (docs) and moves with it.
	if err := st.Rename("archive", "docs"); err != nil {
		t.Fatalf("rename archive -> docs: %v", err)
	}
	batch, err = st.NewUploadBatch("docs/new", false)
	if err != nil {
		t.Fatal(err)
	}
	if err := batch.Add("nested.txt", strings.NewReader("nested content")); err != nil {
		t.Fatal(err)
	}
	if filepath.Dir(batch.stage) != docs {
		t.Fatalf("nested staging directory = %q, want inside %q", batch.stage, docs)
	}
	if err := st.Rename("docs", "archive"); err != nil {
		t.Fatalf("rename docs -> archive (nested): %v", err)
	}
	saved, err = batch.Commit()
	if !errors.Is(err, ErrConflict) {
		t.Fatalf("nested Commit after rename = %v (saved %v), want ErrConflict", err, saved)
	}
	if len(saved) != 0 {
		t.Fatalf("nested Commit after rename saved %v, want nothing", saved)
	}
	if _, err := os.Stat(filepath.Join(root, "docs")); !os.IsNotExist(err) {
		t.Fatalf("nested Commit recreated the renamed ancestor: %v", err)
	}
	if left := findTmpEntries(t, root); len(left) != 0 {
		t.Fatalf("staging leftovers after nested Commit failure: %v", left)
	}
}

// Cleanup removes exactly the directories the registry tracks for the batch:
// it never scans the tree, so an unrelated directory (even one with the very
// same hidden name elsewhere in the bucket) survives, and a registered path
// tampered with (a link or junction swapped in) is refused rather than
// followed out of the root.
func TestStageCleanupRefusesEscapingLinkAndPrefix(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "data")
	outside := filepath.Join(base, "outside")
	if err := os.MkdirAll(filepath.Join(root, "docs"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(outside, 0o755); err != nil {
		t.Fatal(err)
	}
	st, err := NewStore(root, 64<<20)
	if err != nil {
		t.Fatal(err)
	}

	// Only registered paths are removed.
	batch, err := st.NewUploadBatch("docs", false)
	if err != nil {
		t.Fatal(err)
	}
	if err := batch.Add("a.txt", strings.NewReader("x")); err != nil {
		t.Fatal(err)
	}
	stageName := batch.stageName
	stage := batch.stage
	// An unrelated directory with a similar (not exact) name must survive.
	similar := filepath.Join(root, "docs", stageName+"-other")
	if err := os.MkdirAll(similar, 0o755); err != nil {
		t.Fatal(err)
	}
	// A directory with the very same name elsewhere in the bucket does not
	// belong to this batch and must survive too.
	elsewhere := filepath.Join(root, "elsewhere", stageName)
	if err := os.MkdirAll(elsewhere, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(elsewhere, "keep.txt"), []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	if paths := st.stages.pathsOf(batch); len(paths) != 1 || paths[0] != stage {
		t.Fatalf("registered paths = %v, want [%s]", paths, stage)
	}
	batch.Abort()
	if _, err := os.Stat(stage); !os.IsNotExist(err) {
		t.Fatalf("registered staging directory survived Abort: %v", err)
	}
	if _, err := os.Stat(similar); err != nil {
		t.Fatalf("similar-named directory was removed: %v", err)
	}
	if b, err := os.ReadFile(filepath.Join(elsewhere, "keep.txt")); err != nil || string(b) != "keep" {
		t.Fatalf("same-named directory elsewhere was removed: %q, %v", b, err)
	}
	if paths := st.stages.pathsOf(batch); len(paths) != 0 {
		t.Fatalf("registry still tracks aborted batch: %v", paths)
	}

	// A registered path replaced by a link out of the root is refused, so the
	// outside directory it points at is untouched.
	tampered, err := st.NewUploadBatch("docs", false)
	if err != nil {
		t.Fatal(err)
	}
	if err := tampered.Add("b.txt", strings.NewReader("x")); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(tampered.stage); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outside, "keep.txt"), []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	createDirLink(t, outside, tampered.stage)
	tampered.Abort()
	if b, err := os.ReadFile(filepath.Join(outside, "keep.txt")); err != nil || string(b) != "keep" {
		t.Fatalf("cleanup followed a link out of root: outside keep.txt = %q, %v", b, err)
	}
}

// Staging is tracked explicitly by the Store's registry rather than found by
// searching the tree, so tracking and cleanup survive a rename to a directory
// far deeper than any search bound (70 levels) and are just as reliable at
// that depth as in the root.
func TestStageTrackingSurvivesDeepRename(t *testing.T) {
	st := newTestStore(t)
	root := st.Root()
	docs := filepath.Join(root, "docs")
	if err := os.MkdirAll(docs, 0o755); err != nil {
		t.Fatal(err)
	}
	deepRel := func(prefix string, levels int) string {
		parts := make([]string, 0, levels)
		for i := 1; i <= levels; i++ {
			parts = append(parts, fmt.Sprintf("%s%02d", prefix, i))
		}
		return strings.Join(parts, "/")
	}
	deep := deepRel("d", 70)

	batch, err := st.NewUploadBatch("docs", false)
	if err != nil {
		t.Fatal(err)
	}
	if err := batch.Add("deep.txt", strings.NewReader("deeply staged")); err != nil {
		t.Fatal(err)
	}
	stageName := batch.stageName
	deepAbs := filepath.Join(root, filepath.FromSlash(deep))
	// Rename needs the destination's parent chain to exist. Creating it also
	// shows the filesystem really supports this depth; where it cannot
	// (Windows without long paths), skip: TestStageRegistryRebaseBoundaries
	// and the unix test cover the same tracking without relying on depth.
	if err := os.MkdirAll(filepath.Dir(deepAbs), 0o755); err != nil {
		t.Skipf("filesystem cannot create a 70-level path here: %v", err)
	}
	if err := st.Rename("docs", deep); err != nil {
		t.Fatalf("rename docs to deep path: %v", err)
	}
	moved := filepath.Join(deepAbs, stageName)
	if info, err := os.Stat(moved); err != nil || !info.IsDir() {
		t.Fatalf("staging did not move with the deeply renamed directory: %v", err)
	}
	// The registry rebased the staging path with no searching involved.
	if paths := st.stages.pathsOf(batch); len(paths) != 1 || paths[0] != moved {
		t.Fatalf("registered paths after deep rename = %v, want [%s]", paths, moved)
	}
	if err := batch.Add("more.txt", strings.NewReader("still tracked")); err != nil {
		t.Fatalf("Add after deep rename: %v", err)
	}
	batch.Abort()
	if _, err := os.Stat(moved); !os.IsNotExist(err) {
		t.Fatalf("staging deep in the tree survived Abort: %v", err)
	}
	if left := findTmpEntries(t, root); len(left) != 0 {
		t.Fatalf("staging leftovers after deep Abort: %v", left)
	}

	// Commit after a deep rename fails cleanly like any other rename and
	// removes the staging directory at its deep registered path.
	if err := st.Rename(deep, "docs"); err != nil {
		t.Fatalf("rename deep path back to docs: %v", err)
	}
	batch, err = st.NewUploadBatch("docs", false)
	if err != nil {
		t.Fatal(err)
	}
	if err := batch.Add("late.txt", strings.NewReader("late")); err != nil {
		t.Fatal(err)
	}
	stageName = batch.stageName
	if err := st.Rename("docs", deep); err != nil {
		t.Fatalf("rename docs to deep path again: %v", err)
	}
	saved, err := batch.Commit()
	if !errors.Is(err, ErrConflict) {
		t.Fatalf("Commit after deep rename = %v (saved %v), want ErrConflict", err, saved)
	}
	if _, err := os.Stat(filepath.Join(deepAbs, stageName)); !os.IsNotExist(err) {
		t.Fatalf("staging survived failed Commit after deep rename: %v", err)
	}
	if _, err := os.Stat(filepath.Join(deepAbs, "late.txt")); !os.IsNotExist(err) {
		t.Fatalf("Commit wrote into the deeply renamed directory: %v", err)
	}
	if left := findTmpEntries(t, root); len(left) != 0 {
		t.Fatalf("staging leftovers after deep Commit failure: %v", left)
	}
	if paths := st.stages.pathsOf(batch); len(paths) != 0 {
		t.Fatalf("registry still tracks batch after failed Commit: %v", paths)
	}
}

// A cross-device rename whose source cleanup failed leaves the renamed copy
// and the source both on disk (moveEntry returns errSourceCleanup). The
// registry records both paths, so Abort removes both copies.
func TestStageAbortRemovesAllCopiesAfterPartialCrossDeviceRename(t *testing.T) {
	st := newTestStore(t)
	root := st.Root()
	docs := filepath.Join(root, "docs")
	if err := os.MkdirAll(docs, 0o755); err != nil {
		t.Fatal(err)
	}
	batch, err := st.NewUploadBatch("docs", false)
	if err != nil {
		t.Fatal(err)
	}
	if err := batch.Add("a.txt", strings.NewReader("staged")); err != nil {
		t.Fatal(err)
	}
	stageName := batch.stageName
	archive := filepath.Join(root, "archive")
	simulateCrossDevice(t, func(oldname, newname string) bool { return oldname == docs && newname == archive })
	simulateCleanupFailure(t, func(path string) bool { return path == docs })
	if err := st.Rename("docs", "archive"); !errors.Is(err, errSourceCleanup) {
		t.Fatalf("Rename = %v, want errSourceCleanup", err)
	}
	source := filepath.Join(docs, stageName)
	moved := filepath.Join(archive, stageName)
	for _, p := range []string{source, moved} {
		if info, err := os.Stat(p); err != nil || !info.IsDir() {
			t.Fatalf("staging copy %s missing after partial rename: %v", p, err)
		}
	}
	if paths := st.stages.pathsOf(batch); len(paths) != 2 {
		t.Fatalf("registered paths after partial rename = %v, want both copies", paths)
	}
	// Commit must refuse while the staging directory is in two places.
	if _, err := batch.Commit(); !errors.Is(err, ErrConflict) {
		t.Fatalf("Commit after partial rename = %v, want ErrConflict", err)
	}
	if left := findTmpEntries(t, root); len(left) != 0 {
		t.Fatalf("staging leftovers after failed Commit: %v", left)
	}
}

// trashItemID returns the ID of the single trash item after a Delete.
func trashItemID(t *testing.T, st *Store) string {
	t.Helper()
	entries, err := st.Trash()
	if err != nil {
		t.Fatalf("Trash: %v", err)
	}
	if len(entries) != 1 {
		t.Fatalf("trash entries = %+v, want exactly one", entries)
	}
	return entries[0].ID
}

// Deleting the destination directory while an upload is in progress carries
// the staging directory into the trash item's data tree. Abort must still find
// and remove it there, so a later Restore leaves no hidden staging debris.
func TestStageAbortAfterDestinationDeletedToTrash(t *testing.T) {
	st := newTestStore(t)
	root := st.Root()
	docs := filepath.Join(root, "docs")
	if err := os.MkdirAll(docs, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(docs, "keep.txt"), []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	batch, err := st.NewUploadBatch("docs", false)
	if err != nil {
		t.Fatal(err)
	}
	if err := batch.Add("late.txt", strings.NewReader(strings.Repeat("x", 1024))); err != nil {
		t.Fatal(err)
	}
	stageName := batch.stageName
	if err := st.Delete("docs"); err != nil {
		t.Fatalf("delete docs: %v", err)
	}
	id := trashItemID(t, st)
	inTrash := filepath.Join(root, trashDirName, id, trashDataName, stageName)
	if info, err := os.Stat(inTrash); err != nil || !info.IsDir() {
		t.Fatalf("staging directory did not move into trash: %v", err)
	}

	// Abort removes the staging directory from the trash item.
	batch.Abort()
	if _, err := os.Stat(inTrash); !os.IsNotExist(err) {
		t.Fatalf("staging directory survived Abort inside trash: %v", err)
	}
	if left := findTmpEntries(t, root); len(left) != 0 {
		t.Fatalf("staging leftovers after Abort in trash: %v", left)
	}

	// Restoring the deleted directory brings back only its real contents.
	if err := st.Restore(id); err != nil {
		t.Fatalf("restore: %v", err)
	}
	if b, err := os.ReadFile(filepath.Join(docs, "keep.txt")); err != nil || string(b) != "keep" {
		t.Fatalf("restored keep.txt = %q, %v", b, err)
	}
	if _, err := os.Stat(filepath.Join(docs, "late.txt")); !os.IsNotExist(err) {
		t.Fatalf("aborted part was restored: %v", err)
	}
	if left := findTmpEntries(t, root); len(left) != 0 {
		t.Fatalf("staging leftovers after Restore: %v", left)
	}
	entries, err := os.ReadDir(docs)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != "keep.txt" {
		names := make([]string, 0, len(entries))
		for _, e := range entries {
			names = append(names, e.Name())
		}
		t.Fatalf("restored docs contents = %v, want [keep.txt]", names)
	}
}

// Reverse order: the deleted directory is restored before Abort, so the
// staging directory is back in the served tree and must be removed from there.
func TestStageAbortAfterTrashRestore(t *testing.T) {
	st := newTestStore(t)
	root := st.Root()
	docs := filepath.Join(root, "docs")
	if err := os.MkdirAll(docs, 0o755); err != nil {
		t.Fatal(err)
	}
	batch, err := st.NewUploadBatch("docs", false)
	if err != nil {
		t.Fatal(err)
	}
	if err := batch.Add("late.txt", strings.NewReader("staged")); err != nil {
		t.Fatal(err)
	}
	stageName := batch.stageName
	if err := st.Delete("docs"); err != nil {
		t.Fatalf("delete docs: %v", err)
	}
	id := trashItemID(t, st)
	if err := st.Restore(id); err != nil {
		t.Fatalf("restore: %v", err)
	}
	restored := filepath.Join(docs, stageName)
	if info, err := os.Stat(restored); err != nil || !info.IsDir() {
		t.Fatalf("staging directory was not restored with its directory: %v", err)
	}
	batch.Abort()
	if _, err := os.Stat(restored); !os.IsNotExist(err) {
		t.Fatalf("staging directory survived Abort after Restore: %v", err)
	}
	if left := findTmpEntries(t, root); len(left) != 0 {
		t.Fatalf("staging leftovers after restore then abort: %v", left)
	}
}

// Purging the trash item removes the staged files with it; Abort afterwards
// must be a harmless no-op.
func TestStageAbortAfterTrashPurge(t *testing.T) {
	st := newTestStore(t)
	root := st.Root()
	docs := filepath.Join(root, "docs")
	if err := os.MkdirAll(docs, 0o755); err != nil {
		t.Fatal(err)
	}
	batch, err := st.NewUploadBatch("docs", false)
	if err != nil {
		t.Fatal(err)
	}
	if err := batch.Add("a.txt", strings.NewReader("staged")); err != nil {
		t.Fatal(err)
	}
	if err := st.Delete("docs"); err != nil {
		t.Fatalf("delete docs: %v", err)
	}
	id := trashItemID(t, st)
	if err := st.Purge(id); err != nil {
		t.Fatalf("purge: %v", err)
	}
	batch.Abort()
	if left := findTmpEntries(t, root); len(left) != 0 {
		t.Fatalf("staging leftovers after purge: %v", left)
	}
	if _, err := os.Stat(filepath.Join(root, "docs")); !os.IsNotExist(err) {
		t.Fatalf("purged directory came back: %v", err)
	}
}

// A destination deleted mid-upload must make Commit fail cleanly (the staging
// directory moved into trash) without creating the deleted path or leaving
// staged debris in the trash item, which Restore later brings back clean.
func TestStageCommitAfterDestinationDeletedToTrash(t *testing.T) {
	st := newTestStore(t)
	root := st.Root()
	docs := filepath.Join(root, "docs")
	if err := os.MkdirAll(docs, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(docs, "keep.txt"), []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	batch, err := st.NewUploadBatch("docs", false)
	if err != nil {
		t.Fatal(err)
	}
	if err := batch.Add("late.txt", strings.NewReader("late")); err != nil {
		t.Fatal(err)
	}
	if err := st.Delete("docs"); err != nil {
		t.Fatalf("delete docs: %v", err)
	}
	id := trashItemID(t, st)
	saved, err := batch.Commit()
	if !errors.Is(err, ErrConflict) {
		t.Fatalf("Commit after delete = %v (saved %v), want ErrConflict", err, saved)
	}
	if len(saved) != 0 {
		t.Fatalf("Commit after delete saved %v", saved)
	}
	if _, err := os.Stat(docs); !os.IsNotExist(err) {
		t.Fatalf("Commit recreated the deleted destination: %v", err)
	}
	if left := findTmpEntries(t, root); len(left) != 0 {
		t.Fatalf("staging leftovers after failed Commit: %v", left)
	}
	if err := st.Restore(id); err != nil {
		t.Fatalf("restore: %v", err)
	}
	if left := findTmpEntries(t, root); len(left) != 0 {
		t.Fatalf("staging leftovers after Restore: %v", left)
	}
	entries, err := os.ReadDir(docs)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != "keep.txt" {
		t.Fatalf("restored docs contents = %d entries, want [keep.txt]", len(entries))
	}
}

// Trash cleanup must not be tricked into following a link out of the root:
// a same-named link inside a trash item's data tree is ignored, and the
// outside directory it points at is left untouched.
func TestStageTrashCleanupRefusesLinkEscape(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "data")
	outside := filepath.Join(base, "outside")
	docs := filepath.Join(root, "docs")
	if err := os.MkdirAll(docs, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(outside, 0o755); err != nil {
		t.Fatal(err)
	}
	st, err := NewStore(root, 64<<20)
	if err != nil {
		t.Fatal(err)
	}
	batch, err := st.NewUploadBatch("docs", false)
	if err != nil {
		t.Fatal(err)
	}
	if err := batch.Add("a.txt", strings.NewReader("x")); err != nil {
		t.Fatal(err)
	}
	stageName := batch.stageName
	if err := st.Delete("docs"); err != nil {
		t.Fatalf("delete docs: %v", err)
	}
	id := trashItemID(t, st)
	data := filepath.Join(root, trashDirName, id, trashDataName)
	// Replace the real staging directory with a link to an outside decoy of
	// the same name that holds a sentinel file.
	if err := os.RemoveAll(filepath.Join(data, stageName)); err != nil {
		t.Fatal(err)
	}
	decoy := filepath.Join(outside, stageName)
	if err := os.MkdirAll(decoy, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(decoy, "keep.txt"), []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	createDirLink(t, outside, filepath.Join(data, stageName))

	batch.Abort()
	if _, err := os.Stat(filepath.Join(decoy, "keep.txt")); err != nil {
		t.Fatalf("cleanup followed the link out of root: %v", err)
	}
	if b, err := os.ReadFile(filepath.Join(decoy, "keep.txt")); err != nil || string(b) != "keep" {
		t.Fatalf("outside decoy content = %q, %v", b, err)
	}
}

// nonDecoyTmp returns staged temp entries left under root other than a
// look-alike directory this test planted for an unrelated batch.
func nonDecoyTmp(t *testing.T, root, decoyName string) []string {
	t.Helper()
	var left []string
	for _, p := range findTmpEntries(t, root) {
		if filepath.Base(p) != decoyName {
			left = append(left, p)
		}
	}
	return left
}

// A cross-device trash move whose source cleanup failed keeps both the source
// directory and the trash copy (moveEntry), so the batch's staging directory
// exists in two places at once. Abort must remove every validated copy, not
// stop at the first one, so a later Restore brings back a clean tree.
func TestStageAbortRemovesAllCopiesAfterPartialCrossDeviceTrashMove(t *testing.T) {
	st := newTestStore(t)
	root := st.Root()
	docs := filepath.Join(root, "docs")
	if err := os.MkdirAll(docs, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(docs, "note.txt"), []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	// An unrelated hidden directory with a similar (not exact) name: both
	// copies of it (source and trash) must survive cleanup.
	decoyName := tmpPrefix + "stage-decoy"
	if err := os.MkdirAll(filepath.Join(docs, decoyName), 0o755); err != nil {
		t.Fatal(err)
	}
	batch, err := st.NewUploadBatch("docs", false)
	if err != nil {
		t.Fatal(err)
	}
	if err := batch.Add("late.txt", strings.NewReader(strings.Repeat("p", 4096))); err != nil {
		t.Fatal(err)
	}
	stageName := batch.stageName

	// The trash move falls back to a cross-device copy and removing the
	// source fails, so moveEntry deliberately keeps both copies.
	simulateCrossDevice(t, func(oldname, newname string) bool {
		return oldname == docs && filepath.Base(newname) == trashDataName
	})
	simulateCleanupFailure(t, func(path string) bool { return path == docs })
	if err := st.Delete("docs"); !errors.Is(err, errSourceCleanup) {
		t.Fatalf("Delete = %v, want errSourceCleanup", err)
	}
	id := trashItemID(t, st)
	trashData := filepath.Join(root, trashDirName, id, trashDataName)
	source := filepath.Join(docs, stageName)
	inTrash := filepath.Join(trashData, stageName)
	for _, p := range []string{source, inTrash} {
		if info, err := os.Stat(p); err != nil || !info.IsDir() {
			t.Fatalf("staging copy %s missing after partial move: %v", p, err)
		}
	}

	batch.Abort()
	if left := nonDecoyTmp(t, root, decoyName); len(left) != 0 {
		t.Fatalf("staging leftovers after Abort: %v", left)
	}
	for _, p := range []string{source, inTrash} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Fatalf("staging copy %s survived Abort: %v", p, err)
		}
	}
	for _, p := range []string{filepath.Join(docs, decoyName), filepath.Join(trashData, decoyName)} {
		if info, err := os.Stat(p); err != nil || !info.IsDir() {
			t.Fatalf("unrelated hidden directory %s was removed: %v", p, err)
		}
	}

	// Restoring the trash copy brings back a clean directory: only the real
	// contents, no staging debris and no aborted part. The source directory
	// still exists, so Restore picks a unique name for the restored copy.
	if err := st.Restore(id); err != nil {
		t.Fatalf("restore: %v", err)
	}
	if left := nonDecoyTmp(t, root, decoyName); len(left) != 0 {
		t.Fatalf("staging leftovers after Restore: %v", left)
	}
	restored := filepath.Join(root, "docs (1)")
	if b, err := os.ReadFile(filepath.Join(restored, "note.txt")); err != nil || string(b) != "keep" {
		t.Fatalf("restored note.txt = %q, %v", b, err)
	}
	if _, err := os.Stat(filepath.Join(restored, "late.txt")); !os.IsNotExist(err) {
		t.Fatalf("aborted part was restored: %v", err)
	}
}

// With two copies present, cleanup removes the real one and still refuses a
// same-named link inside the trash data tree, so a directory outside the root
// that the link points at is never touched.
func TestStageAbortRemovesValidCopiesButRefusesTrashLink(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "data")
	outside := filepath.Join(base, "outside")
	docs := filepath.Join(root, "docs")
	if err := os.MkdirAll(docs, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(outside, 0o755); err != nil {
		t.Fatal(err)
	}
	st, err := NewStore(root, 64<<20)
	if err != nil {
		t.Fatal(err)
	}
	batch, err := st.NewUploadBatch("docs", false)
	if err != nil {
		t.Fatal(err)
	}
	if err := batch.Add("a.txt", strings.NewReader("staged")); err != nil {
		t.Fatal(err)
	}
	stageName := batch.stageName

	simulateCrossDevice(t, func(oldname, newname string) bool {
		return oldname == docs && filepath.Base(newname) == trashDataName
	})
	simulateCleanupFailure(t, func(path string) bool { return path == docs })
	if err := st.Delete("docs"); !errors.Is(err, errSourceCleanup) {
		t.Fatalf("Delete = %v, want errSourceCleanup", err)
	}
	id := trashItemID(t, st)
	trashData := filepath.Join(root, trashDirName, id, trashDataName)
	source := filepath.Join(docs, stageName)
	inTrash := filepath.Join(trashData, stageName)
	if err := os.WriteFile(filepath.Join(outside, "keep.txt"), []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Replace the trash copy with a link named exactly like the staging
	// directory that points outside the root.
	if err := os.RemoveAll(inTrash); err != nil {
		t.Fatal(err)
	}
	createDirLink(t, outside, inTrash)

	batch.Abort()
	if _, err := os.Stat(source); !os.IsNotExist(err) {
		t.Fatalf("real staging copy survived Abort: %v", err)
	}
	if b, err := os.ReadFile(filepath.Join(outside, "keep.txt")); err != nil || string(b) != "keep" {
		t.Fatalf("cleanup followed a link out of root: outside keep.txt = %q, %v", b, err)
	}
}
