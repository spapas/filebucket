package main

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// pathLink reports whether p itself is a symbolic link or a Windows reparse
// point (junction/mount point) and returns its target. filepath.EvalSymlinks
// does not resolve junctions on Windows, and os.Lstat there does not set
// ModeSymlink for them, but os.Readlink does return the junction target.
func pathLink(p string) (target string, isLink bool, err error) {
	info, lerr := os.Lstat(p)
	if lerr != nil {
		if os.IsNotExist(lerr) {
			return "", false, nil
		}
		return "", false, lerr
	}
	if info.Mode()&os.ModeSymlink != 0 {
		t, rerr := os.Readlink(p)
		if rerr != nil {
			return "", false, rerr
		}
		return t, true, nil
	}
	if runtime.GOOS == "windows" {
		if t, rerr := os.Readlink(p); rerr == nil {
			return t, true, nil
		}
	}
	return "", false, nil
}

// realPath resolves every symbolic link or reparse point along p. Missing
// trailing components are kept lexically, so the deepest existing ancestor is
// canonicalized and the rest is appended unchanged. This is the canonical form
// used by all root containment checks.
func realPath(p string) (string, error) {
	return realPathDepth(p, 0)
}

const maxLinkDepth = 255

func realPathDepth(p string, depth int) (string, error) {
	if depth > maxLinkDepth {
		return "", ErrBadPath
	}
	p = filepath.Clean(p)
	vol := filepath.VolumeName(p)
	rest := p[len(vol):]
	resolved := vol
	if strings.HasPrefix(rest, string(filepath.Separator)) || strings.HasPrefix(rest, "/") {
		resolved = vol + string(filepath.Separator)
		if vol == "" && runtime.GOOS != "windows" {
			resolved = string(filepath.Separator)
		}
	}
	for _, comp := range strings.FieldsFunc(rest, func(r rune) bool {
		return r == '/' || r == filepath.Separator
	}) {
		if comp == "" || comp == "." {
			continue
		}
		resolved = filepath.Join(resolved, comp)
		target, isLink, err := pathLink(resolved)
		if err != nil {
			return "", err
		}
		if !isLink {
			continue
		}
		if depth >= maxLinkDepth {
			return "", ErrBadPath
		}
		if !filepath.IsAbs(target) {
			target = filepath.Join(filepath.Dir(resolved), target)
		}
		next, err := realPathDepth(target, depth+1)
		if err != nil {
			return "", err
		}
		resolved = next
	}
	return resolved, nil
}
