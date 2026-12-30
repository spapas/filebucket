package main

import (
	"archive/zip"
	"io"
	"os"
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
