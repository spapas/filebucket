package main

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// rawPath joins path components without lexical cleaning, so ".." segments
// reach realPath intact (filepath.Join would collapse them first).
func rawPath(parts ...string) string {
	return strings.Join(parts, string(filepath.Separator))
}

// Review P2 (pathreal.go): a ".." after a symlink must pop the physically
// resolved target directory, matching the OS and filepath.EvalSymlinks.
func TestRealPathDotDotAfterSymlink(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "root")
	// a/dir -> ../b/c, so a/dir/../file.txt physically is b/file.txt.
	aDir := filepath.Join(root, "a")
	bc := filepath.Join(root, "b", "c")
	if err := os.MkdirAll(aDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(bc, 0o755); err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(root, "b", "file.txt")
	if err := os.WriteFile(want, []byte("physical"), 0o644); err != nil {
		t.Fatal(err)
	}
	// A decoy at the lexically-cleaned location (root/a/file.txt).
	if err := os.WriteFile(filepath.Join(aDir, "file.txt"), []byte("decoy"), 0o644); err != nil {
		t.Fatal(err)
	}
	linkTarget := filepath.Join("..", "b", "c")
	if runtime.GOOS == "windows" {
		// Windows junctions store absolute targets; createDirLink falls back to
		// mklink /J which resolves relative targets against the cwd.
		linkTarget = bc
	}
	createDirLink(t, linkTarget, filepath.Join(aDir, "dir"))

	dotdot := rawPath(aDir, "dir", "..", "file.txt")
	got, err := realPath(dotdot)
	if err != nil {
		t.Fatalf("realPath(%q): %v", dotdot, err)
	}
	if got != want {
		t.Fatalf("realPath(%q) = %q, want %q", dotdot, got, want)
	}

	// Where the platform lets EvalSymlinks resolve the link, match it exactly.
	if eval, err := filepath.EvalSymlinks(dotdot); err == nil {
		if eval == filepath.Join(aDir, "file.txt") && runtime.GOOS == "windows" {
			// Windows EvalSymlinks does not resolve junctions; the physical
			// expectation above already proved the result.
			t.Logf("EvalSymlinks did not resolve the link (%q); using physical expectation", eval)
		} else if eval != want {
			t.Fatalf("test setup: EvalSymlinks(%q) = %q, want %q", dotdot, eval, want)
		}
	}

	// Unix also gets the full file-symlink form: link.txt -> a/dir/../file.txt
	// (relative target containing ".." after a directory symlink).
	if runtime.GOOS != "windows" {
		link := filepath.Join(root, "link.txt")
		target := rawPath("a", "dir", "..", "file.txt")
		if err := os.Symlink(target, link); err != nil {
			t.Fatalf("symlink: %v", err)
		}
		got, err := realPath(link)
		if err != nil {
			t.Fatalf("realPath(%q): %v", link, err)
		}
		if got != want {
			t.Fatalf("realPath(%q) = %q, want %q", link, got, want)
		}
		eval, err := filepath.EvalSymlinks(link)
		if err != nil {
			t.Fatalf("EvalSymlinks(%q): %v", link, err)
		}
		if got != eval {
			t.Fatalf("realPath(%q) = %q, EvalSymlinks = %q", link, got, eval)
		}
	}
}

// Review P2 (pathreal.go): a link whose ".." after the link lands outside the
// root must still be rejected by the containment check.
func TestRealPathDotDotEscapeRejected(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "data")
	outside := filepath.Join(base, "outside")
	if err := os.MkdirAll(filepath.Join(root, "a"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(outside, "real"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outside, "secret.txt"), []byte("secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	escapeTarget := filepath.Join("..", "..", "outside", "real")
	if runtime.GOOS == "windows" {
		escapeTarget = filepath.Join(outside, "real")
	}
	createDirLink(t, escapeTarget, filepath.Join(root, "a", "dir"))

	escape := rawPath(root, "a", "dir", "..", "secret.txt")
	real, err := realPath(escape)
	if err != nil {
		t.Fatalf("realPath(%q): %v", escape, err)
	}
	if want := filepath.Join(outside, "secret.txt"); real != want {
		t.Fatalf("realPath(%q) = %q, want %q", escape, real, want)
	}
	st, err := NewStore(root, 64<<20)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.canonicalWithinRoot(real); !errors.Is(err, ErrBadPath) {
		t.Fatalf("canonicalWithinRoot(%q) = %v, want ErrBadPath", real, err)
	}
	if _, err := st.ResolveExisting("a/dir/../secret.txt"); err == nil {
		t.Fatal("ResolveExisting accepted a path with ..")
	}
}
