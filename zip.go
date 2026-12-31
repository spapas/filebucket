package main

import (
	"archive/zip"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
)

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
			items = append(items, zipItem{full: full, name: filepath.ToSlash(name), info: info})
			continue
		}
		err = filepath.WalkDir(full, func(p string, d os.DirEntry, walkErr error) error {
			if walkErr != nil {
				return nil
			}
			if strings.HasPrefix(d.Name(), hiddenPrefix) {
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
				return nil
			}
			name, err := filepath.Rel(s.root, p)
			if err != nil {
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
		if seg == "" || seg == "." || seg == ".." || strings.HasPrefix(seg, hiddenPrefix) {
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
	destFull, err := s.resolve(destRel)
	if err != nil {
		return err
	}
	if _, err := os.Lstat(destFull); err == nil {
		return ErrExists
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
			if err := os.MkdirAll(target, dirPerm); err != nil {
				return err
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(target), dirPerm); err != nil {
			return err
		}
		rc, err := zf.Open()
		if err != nil {
			return err
		}
		err = s.writeAtomic(target, &capReader{r: rc, used: &written, max: s.maxUpload})
		rc.Close()
		if err != nil {
			return err
		}
	}
	cleanup = false
	return nil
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
