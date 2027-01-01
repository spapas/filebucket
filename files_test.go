package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func newTestStore(t *testing.T) *Store {
	t.Helper()
	st, err := NewStore(t.TempDir(), 64<<20)
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	return st
}

func TestResolveRejectsEscape(t *testing.T) {
	st := newTestStore(t)
	bad := []string{"../x", "a/../../x", "a//b", "a/./b", "a\\b", "/../x", "a\x00b"}
	for _, p := range bad {
		if _, err := st.resolve(p); !errors.Is(err, ErrBadPath) {
			t.Errorf("resolve(%q) = %v, want ErrBadPath", p, err)
		}
	}
	if _, err := st.resolve("a/b.txt"); err != nil {
		t.Errorf("resolve valid path: %v", err)
	}
	for _, p := range []string{"a/", "a/b///", "/a/b/"} {
		if _, err := st.resolve(p); err != nil {
			t.Errorf("resolve(%q) = %v, want ok", p, err)
		}
	}
	if _, err := st.resolve("a/../"); !errors.Is(err, ErrBadPath) {
		t.Errorf("resolve(a/../) = %v, want ErrBadPath", err)
	}
}

func TestMkdirListRenameDelete(t *testing.T) {
	st := newTestStore(t)
	if err := st.Mkdir("docs"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(st.Root(), "docs", "a.md"), []byte("# hi"), 0o644); err != nil {
		t.Fatal(err)
	}

	entries, err := st.List("docs")
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name != "a.md" || entries[0].Cat != "markdown" {
		t.Fatalf("unexpected entries: %+v", entries)
	}

	if err := st.Rename("docs/a.md", "docs/b.md"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(st.Root(), "docs", "b.md")); err != nil {
		t.Fatalf("renamed file missing: %v", err)
	}

	if err := st.Delete("docs"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(st.Root(), "docs")); !os.IsNotExist(err) {
		t.Fatalf("folder still exists")
	}
	if err := st.Delete(""); !errors.Is(err, ErrBadPath) {
		t.Fatalf("delete root = %v, want ErrBadPath", err)
	}
}

func TestSaveTextOnlyTextFiles(t *testing.T) {
	st := newTestStore(t)
	if err := os.WriteFile(filepath.Join(st.Root(), "note.txt"), []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(st.Root(), "bin.dat"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := st.SaveText("note.txt", "new"); err != nil {
		t.Fatal(err)
	}
	got, err := st.ReadText("note.txt")
	if err != nil || got != "new" {
		t.Fatalf("ReadText = %q, %v", got, err)
	}
	if err := st.SaveText("bin.dat", "nope"); !errors.Is(err, ErrBadType) {
		t.Fatalf("SaveText(bin) = %v, want ErrBadType", err)
	}
	if err := st.SaveText("missing.txt", "x"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("SaveText(missing) = %v, want ErrNotFound", err)
	}
}

func TestListFileIsBadPath(t *testing.T) {
	st := newTestStore(t)
	os.WriteFile(filepath.Join(st.Root(), "a.txt"), []byte("x"), 0o644)
	if _, err := st.List("a.txt"); !errors.Is(err, ErrBadPath) {
		t.Fatalf("List(file) = %v, want ErrBadPath", err)
	}
}

func TestMkdirOverFileConflicts(t *testing.T) {
	st := newTestStore(t)
	os.WriteFile(filepath.Join(st.Root(), "a.txt"), []byte("x"), 0o644)
	if err := st.Mkdir("a.txt"); !errors.Is(err, ErrExists) {
		t.Fatalf("Mkdir(file) = %v, want ErrExists", err)
	}
}

func TestRenameIntoMissingParent(t *testing.T) {
	st := newTestStore(t)
	os.WriteFile(filepath.Join(st.Root(), "a.txt"), []byte("x"), 0o644)
	if err := st.Rename("a.txt", "nope/b.txt"); err == nil {
		t.Fatalf("rename into missing parent succeeded")
	}
}

func TestSearchSkipsSymlinkOutsideRoot(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "data")
	outside := filepath.Join(base, "outside.txt")
	os.Mkdir(root, 0o755)
	os.WriteFile(outside, []byte("needle\n"), 0o644)
	if err := os.Symlink(outside, filepath.Join(root, "leak.txt")); err != nil {
		t.Skipf("symlink not permitted: %v", err)
	}
	st, err := NewStore(root, 64<<20)
	if err != nil {
		t.Fatal(err)
	}
	if hits := st.Search("needle"); len(hits) != 0 {
		t.Fatalf("search followed symlink: %+v", hits)
	}
}

func TestUploadSanitizesName(t *testing.T) {
	st := newTestStore(t)
	p, err := st.Upload("sub", "../../evil.txt", strings.NewReader("data"))
	if err != nil {
		t.Fatal(err)
	}
	if p != "sub/evil.txt" {
		t.Fatalf("path = %q, want sub/evil.txt", p)
	}
	if _, err := st.Upload("", "..", strings.NewReader("x")); !errors.Is(err, ErrBadPath) {
		t.Fatalf("upload bad name = %v, want ErrBadPath", err)
	}
}

func TestSearchNameAndContent(t *testing.T) {
	st := newTestStore(t)
	os.WriteFile(filepath.Join(st.Root(), "alpha.md"), []byte("line one\nNeedle here\n"), 0o644)
	os.WriteFile(filepath.Join(st.Root(), "other.bin"), []byte("needle"), 0o644)

	hits := st.Search("needle")
	if len(hits) != 1 {
		t.Fatalf("hits = %+v, want 1 content hit", hits)
	}
	if hits[0].Path != "alpha.md" || hits[0].Kind != "content" || hits[0].Line != 2 {
		t.Fatalf("unexpected hit: %+v", hits[0])
	}

	nameHits := st.Search("ALPHA")
	if len(nameHits) != 1 || nameHits[0].Kind != "name" {
		t.Fatalf("unexpected name hits: %+v", nameHits)
	}
}

func TestSearchSnippetMultibyte(t *testing.T) {
	st := newTestStore(t)
	line := "needle " + strings.Repeat("α", 100)
	os.WriteFile(filepath.Join(st.Root(), "note.md"), []byte(line+"\n"), 0o644)

	hits := st.Search("needle")
	if len(hits) != 1 {
		t.Fatalf("hits = %+v, want 1", hits)
	}
	if !utf8.ValidString(hits[0].Text) || !strings.Contains(hits[0].Text, "needle") {
		t.Fatalf("bad snippet: %q", hits[0].Text)
	}

	longLine := "needle " + strings.Repeat("x", 300)
	os.WriteFile(filepath.Join(st.Root(), "long.txt"), []byte(longLine+"\n"), 0o644)
	hits = st.Search("needle")
	if len(hits) != 2 {
		t.Fatalf("hits = %+v, want 2", hits)
	}
	for _, h := range hits {
		if h.Path == "long.txt" {
			if !strings.HasSuffix(h.Text, "…") || len([]rune(h.Text)) != snippetLen+1 {
				t.Fatalf("snippet: %q", h.Text)
			}
		}
	}
}

func TestSearchFilters(t *testing.T) {
	st := newTestStore(t)
	os.MkdirAll(filepath.Join(st.Root(), "docs"), 0o755)
	os.WriteFile(filepath.Join(st.Root(), "docs", "a.md"), []byte("hello world\n"), 0o644)
	os.WriteFile(filepath.Join(st.Root(), "docs", "b.txt"), []byte(strings.Repeat("x", 2048)), 0o644)
	os.MkdirAll(filepath.Join(st.Root(), "other"), 0o755)
	os.WriteFile(filepath.Join(st.Root(), "other", "c.md"), []byte("hello world\n"), 0o644)

	hits := st.Search("ext:md in:DOCS hello")
	if len(hits) != 1 || hits[0].Path != "docs/a.md" {
		t.Fatalf("filtered hits = %+v", hits)
	}
	hits = st.Search("ext:txt size:>1kb")
	if len(hits) != 1 || hits[0].Path != "docs/b.txt" || hits[0].Kind != "name" {
		t.Fatalf("size hits = %+v", hits)
	}
	hits = st.Search("ext:md,html")
	if len(hits) != 2 {
		t.Fatalf("multi-ext hits = %+v", hits)
	}
	if hits := st.Search("ext:md size:>1tb"); len(hits) != 0 {
		t.Fatalf("big size hits = %+v", hits)
	}
}

func TestDeleteTrashRestorePurge(t *testing.T) {
	st := newTestStore(t)
	os.MkdirAll(filepath.Join(st.Root(), "docs"), 0o755)
	os.WriteFile(filepath.Join(st.Root(), "docs", "a.md"), []byte("needle\n"), 0o644)

	if err := st.Delete("docs"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(st.Root(), "docs")); !os.IsNotExist(err) {
		t.Fatalf("docs still exists")
	}
	if _, err := st.List(".fb-trash"); !errors.Is(err, ErrBadPath) {
		t.Fatalf("trash list = %v, want ErrBadPath", err)
	}
	if _, err := st.List(""); err != nil {
		t.Fatal(err)
	}
	entries, err := st.Trash()
	if err != nil || len(entries) != 1 {
		t.Fatalf("trash = %+v, %v", entries, err)
	}
	if entries[0].Path != "docs" || !entries[0].Dir || entries[0].Deleted == 0 {
		t.Fatalf("trash entry = %+v", entries[0])
	}
	if hits := st.Search("needle"); len(hits) != 0 {
		t.Fatalf("search found trashed file: %+v", hits)
	}

	if err := st.Restore(entries[0].ID); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(filepath.Join(st.Root(), "docs", "a.md")); err != nil || string(b) != "needle\n" {
		t.Fatalf("restored file = %q, %v", b, err)
	}
	if left, err := st.Trash(); err != nil || len(left) != 0 {
		t.Fatalf("trash after restore = %+v, %v", left, err)
	}

	if err := st.Delete("docs"); err != nil {
		t.Fatal(err)
	}
	entries, _ = st.Trash()
	if err := st.Purge(entries[0].ID); err != nil {
		t.Fatal(err)
	}
	if left, _ := st.Trash(); len(left) != 0 {
		t.Fatalf("trash after purge = %+v", left)
	}

	os.MkdirAll(filepath.Join(st.Root(), "docs"), 0o755)
	if err := st.Delete("docs"); err != nil {
		t.Fatal(err)
	}
	if err := st.EmptyTrash(); err != nil {
		t.Fatal(err)
	}
	if left, _ := st.Trash(); len(left) != 0 {
		t.Fatalf("trash after empty = %+v", left)
	}
}

func TestSaveTextIfConflict(t *testing.T) {
	st := newTestStore(t)
	os.WriteFile(filepath.Join(st.Root(), "note.txt"), []byte("old"), 0o644)

	_, etag, err := st.ReadTextMeta("note.txt")
	if err != nil || etag == "" {
		t.Fatalf("meta etag = %q, %v", etag, err)
	}
	if _, err := st.SaveTextIf("note.txt", "newer", "stale"); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale save = %v, want ErrConflict", err)
	}
	next, err := st.SaveTextIf("note.txt", "newer", etag)
	if err != nil || next == "" || next == etag {
		t.Fatalf("fresh save = %q, %v", next, err)
	}
	if _, err := st.SaveTextIf("note.txt", "again", etag); !errors.Is(err, ErrConflict) {
		t.Fatalf("old etag save = %v, want ErrConflict", err)
	}
}

func TestCategoryMedia(t *testing.T) {
	cases := map[string]string{"a.pdf": "pdf", "b.mp3": "audio", "c.mp4": "video"}
	for name, want := range cases {
		if got := category(name).String(); got != want {
			t.Errorf("category(%q) = %q, want %q", name, got, want)
		}
	}
}

func TestCreateText(t *testing.T) {
	st := newTestStore(t)
	if err := st.Mkdir("docs"); err != nil {
		t.Fatal(err)
	}
	if err := st.CreateText("docs/note.md"); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(filepath.Join(st.Root(), "docs", "note.md")); err != nil || info.Size() != 0 {
		t.Fatalf("new file = %v, %v", info, err)
	}
	if err := st.CreateText("docs/note.md"); !errors.Is(err, ErrExists) {
		t.Fatalf("create existing = %v, want ErrExists", err)
	}
	if err := st.CreateText("docs/note.bin"); !errors.Is(err, ErrBadType) {
		t.Fatalf("create binary = %v, want ErrBadType", err)
	}
	if err := st.CreateText("missing/note.txt"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("create missing parent = %v, want ErrNotFound", err)
	}
	if err := st.CreateText("../evil.txt"); !errors.Is(err, ErrBadPath) {
		t.Fatalf("create escape = %v, want ErrBadPath", err)
	}
	if err := st.CreateText(".fb-hidden.md"); !errors.Is(err, ErrBadPath) {
		t.Fatalf("create hidden = %v, want ErrBadPath", err)
	}
	if err := os.WriteFile(filepath.Join(st.Root(), "docs", "note.md"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := st.CreateText("docs/note.md"); !errors.Is(err, ErrExists) {
		t.Fatalf("create existing after write = %v, want ErrExists", err)
	}
}

func TestInfoAndHash(t *testing.T) {
	st := newTestStore(t)
	os.WriteFile(filepath.Join(st.Root(), "hello.txt"), []byte("hello"), 0o644)
	info, err := st.Info("hello.txt")
	if err != nil {
		t.Fatal(err)
	}
	if info.Name != "hello.txt" || info.Path != "hello.txt" || info.Dir || info.Size != 5 || info.Cat != "text" {
		t.Fatalf("info = %+v", info)
	}
	want := "2cf24dba5fb0a30e26e83b2ac5b9e29e1b161e5c1fa7425e73043362938b9824"
	if info.Hash != want {
		t.Fatalf("hash = %q, want %q", info.Hash, want)
	}
	if err := st.Mkdir("docs"); err != nil {
		t.Fatal(err)
	}
	dirInfo, err := st.Info("docs")
	if err != nil || !dirInfo.Dir || dirInfo.Hash != "" {
		t.Fatalf("dir info = %+v, %v", dirInfo, err)
	}
	if _, err := st.Info("missing.txt"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing info = %v, want ErrNotFound", err)
	}
}

func TestTrashAutoPurge(t *testing.T) {
	st := newTestStore(t)
	os.WriteFile(filepath.Join(st.Root(), "old.txt"), []byte("old"), 0o644)
	os.WriteFile(filepath.Join(st.Root(), "new.txt"), []byte("new"), 0o644)
	if err := st.Delete("old.txt"); err != nil {
		t.Fatal(err)
	}
	entries, err := st.Trash()
	if err != nil || len(entries) != 1 {
		t.Fatalf("trash = %+v, %v", entries, err)
	}
	oldMeta := trashMeta{Path: "old.txt", Deleted: time.Now().AddDate(0, 0, -31).Unix()}
	b, _ := json.Marshal(oldMeta)
	if err := os.WriteFile(filepath.Join(st.Root(), trashDirName, entries[0].ID, trashMetaName), b, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := st.Delete("new.txt"); err != nil {
		t.Fatal(err)
	}
	left, err := st.Trash()
	if err != nil || len(left) != 1 || left[0].Path != "new.txt" {
		t.Fatalf("after purge = %+v, %v", left, err)
	}
}
