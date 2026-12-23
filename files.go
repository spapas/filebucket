package main

import (
	"errors"
	"io"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
)

// Category drives how the UI edits or opens a file and which files are searchable.
type Category int

const (
	CatOther Category = iota
	CatText
	CatMarkdown
	CatHTML
	CatImage
)

func (c Category) String() string {
	switch c {
	case CatText:
		return "text"
	case CatMarkdown:
		return "markdown"
	case CatHTML:
		return "html"
	case CatImage:
		return "image"
	default:
		return "other"
	}
}

const (
	maxTextBytes = 2 << 20
	dirPerm      = 0o755
	filePerm     = 0o644
	tmpPrefix    = ".fb-tmp-"
)

var (
	ErrBadPath  = errors.New("bad path")
	ErrNotFound = errors.New("not found")
	ErrExists   = errors.New("already exists")
	ErrTooBig   = errors.New("too big")
	ErrBadType  = errors.New("not a text file")
)

// Entry is one row of a directory listing.
type Entry struct {
	Name string `json:"name"`
	Path string `json:"path"`
	Dir  bool   `json:"dir"`
	Size int64  `json:"size"`
	Mod  int64  `json:"mod"`
	Cat  string `json:"cat,omitempty"`
}

type Store struct {
	root      string
	maxUpload int64
}

func NewStore(root string, maxUpload int64) (*Store, error) {
	abs, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	// Canonicalize so symlinked roots still compare correctly in within().
	if real, err := filepath.EvalSymlinks(abs); err == nil {
		abs = real
	}
	return &Store{root: abs, maxUpload: maxUpload}, nil
}

func (s *Store) Root() string     { return s.root }
func (s *Store) MaxUpload() int64 { return s.maxUpload }

// resolve maps a slash-separated relative path to an absolute path inside root.
// Empty rel is the root. Rejects absolute paths, backslashes and any "..".
func (s *Store) resolve(rel string) (string, error) {
	rel = strings.TrimPrefix(rel, "/")
	if rel == "" {
		return s.root, nil
	}
	if strings.ContainsRune(rel, 0) || strings.Contains(rel, "\\") {
		return "", ErrBadPath
	}
	for _, seg := range strings.Split(rel, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return "", ErrBadPath
		}
	}
	full := filepath.Join(s.root, filepath.FromSlash(rel))
	if !within(s.root, full) {
		return "", ErrBadPath
	}
	return full, nil
}

// ResolveExisting is resolve plus symlink escape check and existence check.
func (s *Store) ResolveExisting(rel string) (string, error) {
	full, err := s.resolve(rel)
	if err != nil {
		return "", err
	}
	real, err := filepath.EvalSymlinks(full)
	if err != nil {
		if os.IsNotExist(err) {
			return "", ErrNotFound
		}
		return "", err
	}
	if !within(s.root, real) {
		return "", ErrBadPath
	}
	return real, nil
}

func within(base, target string) bool {
	rel, err := filepath.Rel(base, target)
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func category(name string) Category {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".md", ".markdown":
		return CatMarkdown
	case ".html", ".htm":
		return CatHTML
	case ".png", ".jpg", ".jpeg", ".gif", ".webp", ".bmp", ".svg", ".ico", ".avif":
		return CatImage
	case ".txt", ".text", ".log", ".csv", ".tsv", ".json", ".xml", ".yaml", ".yml",
		".toml", ".ini", ".cfg", ".conf", ".go", ".py", ".js", ".ts", ".css",
		".sh", ".bat", ".ps1", ".sql", ".c", ".h", ".rs", ".java", ".kt",
		".php", ".rb", ".lua", ".lisp", ".dart", ".env":
		return CatText
	default:
		return CatOther
	}
}

func (s *Store) List(rel string) ([]Entry, error) {
	dir, err := s.ResolveExisting(rel)
	if err != nil {
		return nil, err
	}
	info, err := os.Stat(dir)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, ErrBadPath
	}
	items, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	out := make([]Entry, 0, len(items))
	for _, it := range items {
		name := it.Name()
		if strings.HasPrefix(name, tmpPrefix) {
			continue
		}
		info, err := it.Info()
		if err != nil {
			continue
		}
		e := Entry{
			Name: name,
			Path: path.Join(rel, name),
			Dir:  info.IsDir(),
			Size: info.Size(),
			Mod:  info.ModTime().Unix(),
		}
		if !e.Dir {
			e.Cat = category(name).String()
		}
		out = append(out, e)
	}
	// Folders first, then case-insensitive name.
	sort.Slice(out, func(i, j int) bool {
		if out[i].Dir != out[j].Dir {
			return out[i].Dir
		}
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	return out, nil
}

func (s *Store) Mkdir(rel string) error {
	if rel == "" {
		return ErrBadPath
	}
	full, err := s.resolve(rel)
	if err != nil {
		return err
	}
	// A file with the same name blocks the folder; report it as a conflict.
	if info, err := os.Stat(full); err == nil && !info.IsDir() {
		return ErrExists
	}
	return os.MkdirAll(full, dirPerm)
}

func (s *Store) Delete(rel string) error {
	if rel == "" {
		return ErrBadPath
	}
	full, err := s.ResolveExisting(rel)
	if err != nil {
		return err
	}
	if full == s.root {
		return ErrBadPath
	}
	return os.RemoveAll(full)
}

func (s *Store) Rename(from, to string) error {
	if from == "" || to == "" {
		return ErrBadPath
	}
	src, err := s.ResolveExisting(from)
	if err != nil {
		return err
	}
	dst, err := s.resolve(to)
	if err != nil {
		return err
	}
	if _, err := os.Lstat(dst); err == nil {
		return ErrExists
	}
	return os.Rename(src, dst)
}

// ReadText returns a small file for editing. Larger files go through /files.
func (s *Store) ReadText(rel string) (string, error) {
	full, err := s.ResolveExisting(rel)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(full)
	if err != nil {
		return "", err
	}
	if info.IsDir() {
		return "", ErrNotFound
	}
	if info.Size() > maxTextBytes {
		return "", ErrTooBig
	}
	b, err := os.ReadFile(full)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

// SaveText overwrites an existing text/markdown file only. No new files here.
func (s *Store) SaveText(rel, body string) error {
	full, err := s.ResolveExisting(rel)
	if err != nil {
		return err
	}
	info, err := os.Stat(full)
	if err != nil {
		return err
	}
	if info.IsDir() {
		return ErrNotFound
	}
	cat := category(rel)
	if cat != CatText && cat != CatMarkdown {
		return ErrBadType
	}
	if len(body) > maxTextBytes {
		return ErrTooBig
	}
	return s.writeAtomic(full, strings.NewReader(body))
}

func (s *Store) Upload(relDir, filename string, r io.Reader) (string, error) {
	name := sanitizeName(filename)
	if name == "" {
		return "", ErrBadPath
	}
	dir, err := s.resolve(relDir)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(dir, dirPerm); err != nil {
		return "", err
	}
	if err := s.writeAtomic(filepath.Join(dir, name), r); err != nil {
		return "", err
	}
	return path.Join(relDir, name), nil
}

// writeAtomic writes via temp file + rename so readers never see a partial file.
func (s *Store) writeAtomic(full string, r io.Reader) error {
	tmp, err := os.CreateTemp(filepath.Dir(full), tmpPrefix+"*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName) // no-op after successful rename
	if _, err := io.Copy(tmp, r); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(filePerm); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, full)
}

func sanitizeName(name string) string {
	name = strings.ReplaceAll(name, "\\", "/")
	name = strings.TrimSpace(path.Base(name))
	if name == "" || name == "." || name == ".." || name == "/" || strings.HasPrefix(name, tmpPrefix) || strings.ContainsRune(name, 0) {
		return ""
	}
	return name
}
