package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

// renameEntry and removeAllEntry are os.Rename and os.RemoveAll; tests replace
// them to simulate a cross-device move and a failing source cleanup.
var (
	renameEntry    = os.Rename
	removeAllEntry = os.RemoveAll
)

var (
	// errSourceCleanup means the entry reached dst intact, but removing the
	// source after the copy failed (or was only partial). Callers must keep
	// what was copied: it may be the only complete copy left.
	errSourceCleanup = errors.New("moved, but the source could not be fully removed")
	// errUnsupportedType means the copy fallback met a file it will not copy
	// (a FIFO, socket or device): opening those can block forever.
	errUnsupportedType = errors.New("unsupported file type")
	// tempDirPerm is added to a copied directory's permissions while its
	// children are written, so a read-only source directory (0555) can still
	// be recreated; the source's own mode is restored afterwards.
	tempDirPerm = os.FileMode(0o700)
)

// moveEntry moves src to dst. It renames when it can and falls back to copying
// the entry and removing the source when rename fails because the two paths
// live on different filesystems (EXDEV). That happens when a folder inside the
// bucket root is a mount point or bind mount of another volume, e.g. the trash
// at <root>/.fb-trash versus files under <root>/ebooks.
//
// dst must not exist, for the rename and the copy fallback alike. When the
// fallback copy succeeded but removing the source failed, moveEntry returns an
// error wrapping errSourceCleanup and leaves dst in place.
func moveEntry(src, dst string) error {
	err := renameEntry(src, dst)
	if err == nil || !isCrossDevice(err) {
		return err
	}
	created, err := copyEntry(src, dst)
	if err != nil {
		if created {
			removeAllEntry(dst)
		}
		return err
	}
	if err := removeAllEntry(src); err != nil {
		return fmt.Errorf("%w: %w", errSourceCleanup, err)
	}
	return nil
}

// copyEntry copies a symlink, a regular file or a whole directory tree from
// src to dst. dst is created exclusively: it must not exist. created reports
// whether dst (or any part of it) was created, so a failed fallback move only
// removes what it made and never a pre-existing destination. Other file types
// (FIFOs, sockets, devices) are refused instead of opened, because opening
// them can block.
func copyEntry(src, dst string) (created bool, err error) {
	info, err := os.Lstat(src)
	if err != nil {
		return false, err
	}
	return copyEntryInfo(src, dst, info)
}

// copyEntryInfo is copyEntry with the source's Lstat result already at hand,
// which also lets tests pass a file type that cannot be created portably.
func copyEntryInfo(src, dst string, info os.FileInfo) (created bool, err error) {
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
		perm := info.Mode().Perm()
		if err := os.Mkdir(dst, perm|tempDirPerm); err != nil {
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
		// Apply the source's real permissions only once the children exist.
		if err := os.Chmod(dst, perm); err != nil {
			return true, err
		}
		return true, nil
	case info.Mode().IsRegular():
		if err := copyFileExclusive(src, dst, info.Mode().Perm()); err != nil {
			return false, err
		}
		return true, nil
	default:
		return false, fmt.Errorf("%w: %s", errUnsupportedType, filepath.Base(src))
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
