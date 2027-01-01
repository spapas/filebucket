package main

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

const (
	maxHits      = 200
	maxGrepBytes = 1 << 20
	maxScanned   = 32 << 20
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

type searchQuery struct {
	text    string
	exts    []string
	in      string
	minSize int64
	maxSize int64
}

func parseSearch(raw string) searchQuery {
	var sq searchQuery
	var words []string
	for _, tok := range strings.Fields(raw) {
		lower := strings.ToLower(tok)
		switch {
		case strings.HasPrefix(lower, "ext:"):
			val := lower[len("ext:"):]
			for _, ext := range strings.Split(val, ",") {
				ext = strings.TrimPrefix(strings.TrimSpace(ext), ".")
				if ext != "" {
					sq.exts = append(sq.exts, ext)
				}
			}
		case strings.HasPrefix(lower, "in:"):
			val := strings.Trim(strings.TrimSpace(lower[len("in:"):]), "/")
			if val != "" {
				sq.in = val
			}
		case strings.HasPrefix(lower, "size:>"):
			n, ok := parseSize(lower[len("size:>"):])
			if ok {
				sq.minSize = n
			} else {
				words = append(words, lower)
			}
		case strings.HasPrefix(lower, "size:<"):
			n, ok := parseSize(lower[len("size:<"):])
			if ok {
				sq.maxSize = n
			} else {
				words = append(words, lower)
			}
		default:
			if tok != "" {
				words = append(words, lower)
			}
		}
	}
	sq.text = strings.Join(words, " ")
	return sq
}

func parseSize(v string) (int64, bool) {
	v = strings.ToLower(strings.TrimSpace(v))
	factor := float64(1)
	suffixes := []struct {
		s string
		f float64
	}{
		{"gb", 1 << 30}, {"mb", 1 << 20}, {"kb", 1 << 10},
		{"g", 1 << 30}, {"m", 1 << 20}, {"k", 1 << 10}, {"b", 1},
	}
	for _, suf := range suffixes {
		if strings.HasSuffix(v, suf.s) {
			factor = suf.f
			v = strings.TrimSuffix(v, suf.s)
			break
		}
	}
	n, err := strconv.ParseFloat(v, 64)
	if err != nil || n < 0 {
		return 0, false
	}
	return int64(n * factor), true
}

func (sq searchQuery) empty() bool {
	return sq.text == "" && len(sq.exts) == 0 && sq.in == "" && sq.minSize == 0 && sq.maxSize == 0
}

func (sq searchQuery) matches(rel, name string, size int64) bool {
	if len(sq.exts) > 0 {
		ext := strings.TrimPrefix(strings.ToLower(filepath.Ext(name)), ".")
		found := false
		for _, want := range sq.exts {
			if ext == want {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	if sq.in != "" {
		rel = strings.ToLower(rel)
		if rel != sq.in && !strings.HasPrefix(rel, sq.in+"/") {
			return false
		}
	}
	if sq.minSize > 0 && size < sq.minSize {
		return false
	}
	if sq.maxSize > 0 && size > sq.maxSize {
		return false
	}
	return true
}

// Search walks the tree on every query. For a home-sized bucket this costs
// milliseconds and needs no index or database.
func (s *Store) Search(query string) []Hit {
	sq := parseSearch(query)
	if sq.empty() {
		return []Hit{}
	}
	hits := []Hit{}
	var scanned int64
	filepath.WalkDir(s.root, func(full string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		// Cap reads so a query on a big tree cannot burn CPU forever.
		if len(hits) >= maxHits || scanned >= maxScanned {
			return filepath.SkipAll
		}
		if hasHiddenName(d.Name()) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			return nil
		}
		// Never follow symlinks or Windows junctions: the target may live
		// outside the root.
		if _, isLink, _ := pathLink(full); isLink {
			return nil
		}
		rel, err := filepath.Rel(s.root, full)
		if err != nil {
			return nil
		}
		rel = filepath.ToSlash(rel)
		cat := category(d.Name())
		info, err := d.Info()
		if err != nil {
			return nil
		}
		if !sq.matches(rel, d.Name(), info.Size()) {
			return nil
		}
		lowerName := strings.ToLower(d.Name())
		if sq.text == "" || strings.Contains(lowerName, sq.text) {
			hits = append(hits, Hit{Path: rel, Cat: cat.String(), Kind: "name"})
		}
		if sq.text == "" || !searchable(cat) || info.Size() > maxGrepBytes {
			return nil
		}
		scanned += info.Size()
		if line, text, ok := grepFile(full, sq.text); ok {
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
		// Slice by rune so multi-byte characters stay valid UTF-8.
		runes := []rune(trimmed)
		if len(runes) > snippetLen {
			trimmed = string(runes[:snippetLen]) + "…"
		}
		return i + 1, trimmed, true
	}
	return 0, "", false
}
