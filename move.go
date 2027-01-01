package main

import (
	"io"
	"os"
	"path/filepath"
)

// renameEntry is os.Rename; tests replace it to simulate a cross-device move.
var renameEntry = os.Rename

// moveEntry moves src to dst. It renames when it can and falls back to copying
// the entry and removing the source when rename fails because the two paths
// live on different filesystems (EXDEV). That happens when a folder inside the
// bucket root is a mount point or bind mount of another volume, e.g. the trash
// at <root>/.fb-trash versus files under <root>/ebooks.
//
// dst must not exist, for the rename and the copy fallback alike.
func moveEntry(src, dst string) error {
	err := renameEntry(src, dst)
	if err == nil || !isCrossDevice(err) {
		return err
	}
	created, err := copyEntry(src, dst)
	if err != nil {
		if created {
			os.RemoveAll(dst)
		}
		return err
	}
	return os.RemoveAll(src)
}

// copyEntry copies a symlink, a file or a whole directory tree from src to dst.
// dst is created exclusively: it must not exist. created reports whether dst
// (or any part of it) was created, so a failed fallback move only removes what
// it made and never a pre-existing destination.
func copyEntry(src, dst string) (created bool, err error) {
	info, err := os.Lstat(src)
	if err != nil {
		return false, err
	}
	switch {
	case info.Mode()&os.ModeSymlink != 0:
		target, err := os.Readlink(src)
		if err != nil {
			return false, err
		}
		if err := os.Symlink(target, dst); err != nil {
			return false, err
		}
		return true, nil
	case info.IsDir():
		if err := os.Mkdir(dst, info.Mode().Perm()); err != nil {
			return false, err
		}
		entries, err := os.ReadDir(src)
		if err != nil {
			return true, err
		}
		for _, e := range entries {
			if _, err := copyEntry(filepath.Join(src, e.Name()), filepath.Join(dst, e.Name())); err != nil {
				return true, err
			}
		}
		return true, nil
	default:
		if err := copyFileExclusive(src, dst, info.Mode().Perm()); err != nil {
			return false, err
		}
		return true, nil
	}
}

func copyFileExclusive(src, dst string, perm os.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		os.Remove(dst)
		return err
	}
	if err := out.Close(); err != nil {
		os.Remove(dst)
		return err
	}
	return nil
}
