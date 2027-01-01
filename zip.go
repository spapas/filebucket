package main

import (
	"archive/zip"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// maxZipArchive bounds the temporary archive written before a download starts.
// It uses the store's upload limit so a download cannot fill the data volume.
func (s *Store) maxZipArchive() int64 {
	if s.maxUpload > 0 {
		return s.maxUpload
	}
	return 1 << 30
}

type zipItem struct {
	full string
	name string
	info os.FileInfo
}

// prepareZip validates every requested path before any response bytes are written.
func (s *Store) prepareZip(rels []string) ([]zipItem, error) {
	if len(rels) == 0 {
		return nil, ErrBadPath
	}
	var items []zipItem
	for _, rel := range rels {
		full, err := s.ResolveExisting(rel)
		if err != nil {
			return nil, err
		}
		info, err := os.Stat(full)
		if err != nil {
			return nil, err
		}
		if !info.IsDir() {
			name, err := filepath.Rel(s.root, full)
			if err != nil {
				return nil, ErrBadPath
			}
			if err := s.canonicalWithinRoot(full); err != nil {
				return nil, err
			}
			if name == "." || name == ".." || strings.HasPrefix(name, ".."+string(filepath.Separator)) {
				return nil, ErrBadPath
			}
			items = append(items, zipItem{full: full, name: filepath.ToSlash(name), info: info})
			continue
		}
		err = filepath.WalkDir(full, func(p string, d os.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if hasHiddenName(d.Name()) {
				if d.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
			if d.IsDir() || d.Type()&os.ModeSymlink != 0 {
				return nil
			}
			info, err := d.Info()
			if err != nil {
				return err
			}
			name, err := filepath.Rel(s.root, p)
			if err != nil {
				return err
			}
			if name == "." || name == ".." || strings.HasPrefix(name, ".."+string(filepath.Separator)) {
				return ErrBadPath
			}
			if hasHiddenSegments(name) {
				return nil
			}
			items = append(items, zipItem{full: p, name: filepath.ToSlash(name), info: info})
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	return items, nil
}

type capReader struct {
	r    io.Reader
	used *int64
	max  int64
}

func (c *capReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	*c.used += int64(n)
	if *c.used > c.max {
		return n, ErrTooBig
	}
	return n, err
}

func cleanZipName(raw string) (string, error) {
	raw = strings.TrimSuffix(raw, "/")
	if raw == "" || strings.HasPrefix(raw, "/") || strings.Contains(raw, "\\") || strings.ContainsRune(raw, 0) {
		return "", ErrBadPath
	}
	for _, seg := range strings.Split(raw, "/") {
		if seg == "" || seg == "." || seg == ".." || hasHiddenName(seg) {
			return "", ErrBadPath
		}
	}
	return raw, nil
}

// ExtractZip unpacks rel (a .zip file) into a sibling folder with the same
// base name. It refuses traversal, hidden entries, existing destinations and
// archives whose total uncompressed size exceeds the upload limit.
func (s *Store) ExtractZip(rel string) error {
	if rel == "" {
		return ErrBadPath
	}
	if strings.ToLower(path.Ext(rel)) != ".zip" {
		return ErrBadType
	}
	full, err := s.ResolveExisting(rel)
	if err != nil {
		return err
	}
	destRel := strings.TrimSuffix(filepath.ToSlash(rel), path.Ext(rel))
	destKey, err := s.resolve(destRel)
	if err != nil {
		return err
	}
	unlock := s.locks.lock(destKey)
	defer unlock()
	destFull, err := s.resolveWrite(destRel)
	if err != nil {
		return err
	}
	if _, err := os.Lstat(destFull); err == nil {
		return ErrExists
	} else if !os.IsNotExist(err) {
		return err
	}
	f, err := os.Open(full)
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || info.IsDir() {
		return ErrBadPath
	}
	zr, err := zip.NewReader(f, info.Size())
	if err != nil {
		return ErrBadType
	}
	var total int64
	for _, zf := range zr.File {
		if _, err := cleanZipName(zf.Name); err != nil {
			return ErrBadPath
		}
		if zf.FileInfo().IsDir() {
			continue
		}
		total += int64(zf.UncompressedSize64)
		if total > s.maxUpload {
			return ErrTooBig
		}
	}
	if err := os.MkdirAll(destFull, dirPerm); err != nil {
		return err
	}
	// Re-validate immediately after creating the destination directory.
	destFull, err = s.resolveWrite(destRel)
	if err != nil {
		return err
	}
	if err := s.canonicalWithinRoot(destFull); err != nil {
		return err
	}
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.RemoveAll(destFull)
		}
	}()
	var written int64
	for _, zf := range zr.File {
		name, _ := cleanZipName(zf.Name)
		target := filepath.Join(destFull, filepath.FromSlash(name))
		if !within(destFull, target) {
			return ErrBadPath
		}
		if zf.FileInfo().IsDir() {
			if err := s.mkdirValidated(target); err != nil {
				return err
			}
			continue
		}
		if err := s.mkdirValidated(filepath.Dir(target)); err != nil {
			return err
		}
		relTarget, err := s.relToRoot(target)
		if err != nil {
			return err
		}
		safeTarget, err := s.resolveWrite(relTarget)
		if err != nil {
			return err
		}
		rc, err := zf.Open()
		if err != nil {
			return err
		}
		err = s.writeAtomic(safeTarget, &capReader{r: rc, used: &written, max: s.maxUpload})
		rc.Close()
		if err != nil {
			return err
		}
	}
	cleanup = false
	return nil
}

// mkdirValidated re-resolves the deepest existing ancestor before creating a
// directory, so an extraction cannot follow a swapped symlink out of root.
func (s *Store) mkdirValidated(full string) error {
	rel, err := s.relToRoot(full)
	if err != nil {
		return err
	}
	safe, err := s.resolveWrite(rel)
	if err != nil {
		return err
	}
	return os.MkdirAll(safe, dirPerm)
}

// zipToTemp writes the complete archive to a hidden temp file in the system
// scratch directory (os.TempDir / TMPDIR), never inside the served data root:
// downloads must work when that volume is mounted read-only. Every preparation
// or read error is returned before any response bytes are sent, so clients
// never receive a truncated 200 response.
func (s *Store) zipToTemp(items []zipItem) (string, int64, error) {
	tmp, err := os.CreateTemp("", tmpPrefix+"zip-*")
	if err != nil {
		return "", 0, err
	}
	name := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(name)
		}
	}()
	cw := &capWriter{w: tmp, max: s.maxZipArchive()}
	if err := writeZip(cw, items); err != nil {
		tmp.Close()
		return "", 0, err
	}
	if err := tmp.Close(); err != nil {
		return "", 0, err
	}
	info, err := os.Stat(name)
	if err != nil {
		return "", 0, err
	}
	cleanup = false
	return name, info.Size(), nil
}

// buildZip validates rels, builds the whole archive and returns the temp file
// path and size. Callers must remove the file.
func (s *Store) buildZip(rels []string) (string, int64, error) {
	items, err := s.prepareZip(rels)
	if err != nil {
		return "", 0, err
	}
	return s.zipToTemp(items)
}

type capWriter struct {
	w    io.Writer
	used int64
	max  int64
}

func (c *capWriter) Write(p []byte) (int, error) {
	if c.used+int64(len(p)) > c.max {
		return 0, ErrTooBig
	}
	n, err := c.w.Write(p)
	c.used += int64(n)
	return n, err
}

func writeZip(w io.Writer, items []zipItem) error {
	zw := zip.NewWriter(w)
	for _, it := range items {
		h, err := zip.FileInfoHeader(it.info)
		if err != nil {
			zw.Close()
			return err
		}
		h.Name = it.name
		h.Method = zip.Deflate
		dst, err := zw.CreateHeader(h)
		if err != nil {
			zw.Close()
			return err
		}
		f, err := os.Open(it.full)
		if err != nil {
			zw.Close()
			return err
		}
		_, copyErr := io.Copy(dst, f)
		f.Close()
		if copyErr != nil {
			zw.Close()
			return copyErr
		}
	}
	return zw.Close()
}
