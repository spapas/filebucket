package main

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// simulateCrossDevice makes renames between different directories fail with
// the cross-device error, the way a mount point inside the root does.
func simulateCrossDevice(t *testing.T, fail func(oldname, newname string) bool) {
	t.Helper()
	orig := renameEntry
	renameEntry = func(oldname, newname string) error {
		if fail(oldname, newname) {
			return &os.LinkError{Op: "rename", Old: oldname, New: newname, Err: errCrossDevice}
		}
		return orig(oldname, newname)
	}
	t.Cleanup(func() { renameEntry = orig })
}

// simulateCleanupFailure makes os.RemoveAll fail when it is called on a path.
func simulateCleanupFailure(t *testing.T, fail func(path string) bool) {
	t.Helper()
	orig := removeAllEntry
	removeAllEntry = func(path string) error {
		if fail(path) {
			return &os.PathError{Op: "removeall", Path: path, Err: os.ErrPermission}
		}
		return orig(path)
	}
	t.Cleanup(func() { removeAllEntry = orig })
}

func TestMoveEntryFallbackCopiesFileAndRemovesSource(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "a.md")
	dst := filepath.Join(dir, "b.md")
	if err := os.WriteFile(src, []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	simulateCrossDevice(t, func(oldname, newname string) bool { return oldname == src })

	if err := moveEntry(src, dst); err != nil {
		t.Fatalf("moveEntry: %v", err)
	}
	if _, err := os.Stat(src); !os.IsNotExist(err) {
		t.Fatalf("source still exists: %v", err)
	}
	got, err := os.ReadFile(dst)
	if err != nil || string(got) != "hello" {
		t.Fatalf("dst = %q, %v", got, err)
	}
}

func TestMoveEntryFallbackCopiesDirectoryTree(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "folder")
	dst := filepath.Join(dir, "moved")
	if err := os.MkdirAll(filepath.Join(src, "sub", "deep"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "sub", "deep", "x.txt"), []byte("deep"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "top.txt"), []byte("top"), 0o644); err != nil {
		t.Fatal(err)
	}
	simulateCrossDevice(t, func(oldname, newname string) bool { return oldname == src })

	if err := moveEntry(src, dst); err != nil {
		t.Fatalf("moveEntry: %v", err)
	}
	if _, err := os.Stat(src); !os.IsNotExist(err) {
		t.Fatalf("source still exists: %v", err)
	}
	got, err := os.ReadFile(filepath.Join(dst, "sub", "deep", "x.txt"))
	if err != nil || string(got) != "deep" {
		t.Fatalf("nested file = %q, %v", got, err)
	}
	if got, err := os.ReadFile(filepath.Join(dst, "top.txt")); err != nil || string(got) != "top" {
		t.Fatalf("top file = %q, %v", got, err)
	}
}

func TestMoveEntryFallbackRefusesExistingDestination(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "a.md")
	dst := filepath.Join(dir, "b.md")
	if err := os.WriteFile(src, []byte("new"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dst, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	simulateCrossDevice(t, func(oldname, newname string) bool { return oldname == src })

	if err := moveEntry(src, dst); err == nil {
		t.Fatal("moveEntry over an existing file succeeded, want error")
	}
	if got, err := os.ReadFile(dst); err != nil || string(got) != "old" {
		t.Fatalf("dst was modified: %q, %v", got, err)
	}
	if got, err := os.ReadFile(src); err != nil || string(got) != "new" {
		t.Fatalf("src was removed or modified: %q, %v", got, err)
	}
}

func TestDeleteAndRestoreAcrossFilesystems(t *testing.T) {
	st := newTestStore(t)
	if err := os.MkdirAll(filepath.Join(st.Root(), "ebooks", "books"), 0o755); err != nil {
		t.Fatal(err)
	}
	rel := "ebooks/books/book.md"
	if err := os.WriteFile(filepath.Join(st.Root(), "ebooks", "books", "book.md"), []byte("chapter"), 0o644); err != nil {
		t.Fatal(err)
	}
	simulateCrossDevice(t, func(oldname, newname string) bool {
		// Only moves between the books folder and the trash are cross-device.
		return filepath.Dir(oldname) == filepath.Join(st.Root(), "ebooks", "books") &&
			filepath.Base(filepath.Dir(filepath.Dir(newname))) == trashDirName
	})

	if err := st.Delete(rel); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, err := os.Stat(filepath.Join(st.Root(), "ebooks", "books", "book.md")); !os.IsNotExist(err) {
		t.Fatalf("file still in place after delete: %v", err)
	}
	entries, err := st.Trash()
	if err != nil || len(entries) != 1 {
		t.Fatalf("Trash = %v, %v", entries, err)
	}
	if entries[0].Path != rel || entries[0].Size != int64(len("chapter")) {
		t.Fatalf("trash entry = %+v", entries[0])
	}

	simulateCrossDevice(t, func(oldname, newname string) bool {
		return filepath.Base(oldname) == trashDataName
	})
	if err := st.Restore(entries[0].ID); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	got, err := os.ReadFile(filepath.Join(st.Root(), "ebooks", "books", "book.md"))
	if err != nil || string(got) != "chapter" {
		t.Fatalf("restored file = %q, %v", got, err)
	}
	if entries, err := st.Trash(); err != nil || len(entries) != 0 {
		t.Fatalf("trash not empty after restore: %v, %v", entries, err)
	}
}

func TestMoveEntrySourceCleanupFailureIsReported(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "a.md")
	dst := filepath.Join(dir, "b.md")
	if err := os.WriteFile(src, []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	simulateCrossDevice(t, func(oldname, newname string) bool { return oldname == src })
	simulateCleanupFailure(t, func(path string) bool { return path == src })

	err := moveEntry(src, dst)
	if !errors.Is(err, errSourceCleanup) {
		t.Fatalf("moveEntry = %v, want errSourceCleanup", err)
	}
	if got, err := os.ReadFile(dst); err != nil || string(got) != "hello" {
		t.Fatalf("dst = %q, %v; the copy must be kept", got, err)
	}
}

func TestDeleteKeepsTrashCopyWhenSourceCleanupFails(t *testing.T) {
	st := newTestStore(t)
	if err := os.MkdirAll(filepath.Join(st.Root(), "ebooks", "books"), 0o755); err != nil {
		t.Fatal(err)
	}
	rel := "ebooks/books/book.md"
	full := filepath.Join(st.Root(), "ebooks", "books", "book.md")
	if err := os.WriteFile(full, []byte("chapter"), 0o644); err != nil {
		t.Fatal(err)
	}
	simulateCrossDevice(t, func(oldname, newname string) bool { return filepath.Dir(oldname) == filepath.Dir(full) })
	// The copy into the trash works, but removing the source does not.
	simulateCleanupFailure(t, func(path string) bool { return path == full })

	if err := st.Delete(rel); !errors.Is(err, errSourceCleanup) {
		t.Fatalf("Delete = %v, want errSourceCleanup", err)
	}
	entries, err := st.Trash()
	if err != nil || len(entries) != 1 {
		t.Fatalf("trash copy was lost: %v, %v", entries, err)
	}
	if entries[0].Path != rel {
		t.Fatalf("trash entry = %+v", entries[0])
	}
	got, err := os.ReadFile(filepath.Join(st.Root(), trashDirName, entries[0].ID, trashDataName))
	if err != nil || string(got) != "chapter" {
		t.Fatalf("trash data = %q, %v", got, err)
	}
}

type fakeInfo struct {
	os.FileInfo
	mode os.FileMode
}

func (f fakeInfo) Mode() os.FileMode { return f.mode }
func (f fakeInfo) IsDir() bool       { return f.mode.IsDir() }

func TestCopyEntryInfoRejectsSpecialFiles(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "pipe")
	dst := filepath.Join(dir, "copy")
	if err := os.WriteFile(src, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, mode := range []os.FileMode{os.ModeNamedPipe | 0o600, os.ModeSocket | 0o600, os.ModeDevice | 0o600} {
		created, err := copyEntryInfo(src, dst, fakeInfo{mode: mode})
		if !errors.Is(err, errUnsupportedType) {
			t.Fatalf("copyEntryInfo(%v) error = %v, want errUnsupportedType", mode, err)
		}
		if created {
			t.Fatalf("copyEntryInfo(%v) created a destination for an unsupported type", mode)
		}
		if _, err := os.Lstat(dst); !os.IsNotExist(err) {
			t.Fatalf("copyEntryInfo(%v) left a file behind: %v", mode, err)
		}
	}
}
