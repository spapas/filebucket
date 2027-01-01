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

// realPath resolves every symbolic link or reparse point along p. Components
// are walked left to right and ".." is applied to the already-resolved path,
// so a ".." after a link pops the physical target directory (matching the OS
// and filepath.EvalSymlinks) rather than being collapsed lexically first.
// Missing trailing components are kept lexically, so the deepest existing
// ancestor is canonicalized and the rest is appended unchanged. This is the
// canonical form used by all root containment checks.
func realPath(p string) (string, error) {
	return realPathDepth(p, 0)
}

const maxLinkDepth = 255

func realPathDepth(p string, depth int) (string, error) {
	if depth > maxLinkDepth {
		return "", ErrBadPath
	}
	vol := filepath.VolumeName(p)
	rest := p[len(vol):]
	resolved := vol
	if strings.HasPrefix(rest, string(filepath.Separator)) || strings.HasPrefix(rest, "/") {
		resolved = vol + string(filepath.Separator)
	}
	comps := strings.FieldsFunc(rest, func(r rune) bool {
		return r == '/' || r == filepath.Separator
	})
	for i, comp := range comps {
		switch comp {
		case "", ".":
			continue
		case "..":
			// Applied to the physically resolved path.
			resolved = filepath.Dir(resolved)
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
			// Join without lexical cleaning: a ".." in the link target must
			// be applied to the resolved parent, not collapsed away.
			target = filepath.Dir(resolved) + string(filepath.Separator) + target
		}
		next, err := realPathDepth(target, depth+1)
		if err != nil {
			return "", err
		}
		resolved = next
		// Carry the remaining components onto the resolved link target and
		// resolve those too, so ".." after the link still applies physically.
		// The remainder is appended as raw components (never cleaned here).
		if i+1 < len(comps) {
			remainder := strings.Join(comps[i+1:], string(filepath.Separator))
			return realPathDepth(resolved+string(filepath.Separator)+remainder, depth+1)
		}
	}
	return resolved, nil
}
