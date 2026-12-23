package main

import (
	"os"
	"path/filepath"
	"strings"
)

const (
	maxHits      = 200
	maxGrepBytes = 1 << 20
	snippetLen   = 160
)

// Hit is one search match: either a filename match or a content line.
type Hit struct {
	Path string `json:"path"`
	Cat  string `json:"cat"`
	Line int    `json:"line,omitempty"`
	Text string `json:"text,omitempty"`
	Kind string `json:"kind"` // "name" or "content"
}

// Search walks the tree on every query. For a home-sized bucket this costs
// milliseconds and needs no index or database.
func (s *Store) Search(query string) []Hit {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return []Hit{}
	}
	hits := []Hit{}
	filepath.WalkDir(s.root, func(full string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if len(hits) >= maxHits {
			return filepath.SkipAll
		}
		if strings.HasPrefix(d.Name(), tmpPrefix) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(s.root, full)
		if err != nil {
			return nil
		}
		rel = filepath.ToSlash(rel)
		cat := category(d.Name())
		if strings.Contains(strings.ToLower(d.Name()), q) {
			hits = append(hits, Hit{Path: rel, Cat: cat.String(), Kind: "name"})
		}
		if !searchable(cat) {
			return nil
		}
		info, err := d.Info()
		if err != nil || info.Size() > maxGrepBytes {
			return nil
		}
		if line, text, ok := grepFile(full, q); ok {
			hits = append(hits, Hit{Path: rel, Cat: cat.String(), Kind: "content", Line: line, Text: text})
		}
		return nil
	})
	return hits
}

func searchable(cat Category) bool {
	return cat == CatText || cat == CatMarkdown || cat == CatHTML
}

func grepFile(full, q string) (int, string, bool) {
	b, err := os.ReadFile(full)
	if err != nil {
		return 0, "", false
	}
	for i, line := range strings.Split(string(b), "\n") {
		trimmed := strings.TrimSpace(line)
		if !strings.Contains(strings.ToLower(trimmed), q) {
			continue
		}
		if len(trimmed) > snippetLen {
			trimmed = trimmed[:snippetLen] + "…"
		}
		return i + 1, trimmed, true
	}
	return 0, "", false
}
