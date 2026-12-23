package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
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
