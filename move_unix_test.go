//go:build unix

package main

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

// A read-only directory (0555) is readable but not writable, so a destination
// directory created with the same mode could never receive its children.
// The fallback must create it writable, copy the children, then apply 0555.
func TestMoveEntryCopiesReadOnlyDirectory(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "ro")
	dst := filepath.Join(dir, "ro-copy")
	if err := os.Mkdir(src, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "file.txt"), []byte("data"), 0o444); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(src, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		os.Chmod(src, 0o755)
		os.Chmod(dst, 0o755)
	})
	simulateCrossDevice(t, func(oldname, newname string) bool { return oldname == src })

	if err := moveEntry(src, dst); err != nil {
		t.Fatalf("moveEntry: %v", err)
	}
	got, err := os.ReadFile(filepath.Join(dst, "file.txt"))
	if err != nil || string(got) != "data" {
		t.Fatalf("copied file = %q, %v", got, err)
	}
	info, err := os.Stat(dst)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o555 {
		t.Fatalf("dst mode = %v, want 0555", info.Mode().Perm())
	}
	if _, err := os.Stat(src); !os.IsNotExist(err) {
		t.Fatalf("source still exists: %v", err)
	}
}

// A FIFO inside a directory must fail the fallback move outright instead of
// blocking the request on open(2).
func TestMoveEntryRefusesFIFO(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "withfifo")
	dst := filepath.Join(dir, "moved")
	if err := os.Mkdir(src, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(filepath.Join(src, "pipe"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "file.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	simulateCrossDevice(t, func(oldname, newname string) bool { return oldname == src })

	err := moveEntry(src, dst)
	if !errors.Is(err, errUnsupportedType) {
		t.Fatalf("moveEntry = %v, want errUnsupportedType", err)
	}
	if _, err := os.Stat(dst); !os.IsNotExist(err) {
		t.Fatalf("failed move left a partial destination: %v", err)
	}
	if _, err := os.Stat(filepath.Join(src, "file.txt")); err != nil {
		t.Fatalf("source was touched by a failed move: %v", err)
	}
}
