package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Category drives how the UI edits or opens a file and which files are searchable.
type Category int

const (
	CatOther Category = iota
	CatText
	CatMarkdown
	CatHTML
	CatImage
	CatPDF
	CatAudio
	CatVideo
	CatEPUB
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
	case CatPDF:
		return "pdf"
	case CatAudio:
		return "audio"
	case CatVideo:
		return "video"
	case CatEPUB:
		return "epub"
	default:
		return "other"
	}
}

const (
	maxTextBytes     = 2 << 20
	dirPerm          = 0o755
	filePerm         = 0o644
	hiddenPrefix     = ".fb-"
	tmpPrefix        = hiddenPrefix + "tmp-"
	trashDirName     = hiddenPrefix + "trash"
	trashMetaName    = "meta.json"
	trashDataName    = "data"
	historyDirName   = hiddenPrefix + "history"
	maxHistory       = 10
	defaultTrashDays = 30
)

var (
	ErrBadPath       = errors.New("bad path")
	ErrBadMultipart  = errors.New("upload is not multipart/form-data")
	ErrNotFound      = errors.New("not found")
	ErrExists        = errors.New("already exists")
	ErrTooBig        = errors.New("too big")
	ErrBadType       = errors.New("not a text file")
	ErrConflict      = errors.New("file changed")
	ErrReadOnly      = errors.New("read only")
	ErrShareDisabled = errors.New("sharing disabled")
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
	trashDays int64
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
	return &Store{root: abs, maxUpload: maxUpload, trashDays: defaultTrashDays}, nil
}

func (s *Store) Root() string     { return s.root }
func (s *Store) MaxUpload() int64 { return s.maxUpload }

func (s *Store) SetTrashDays(days int64) {
	if days > 0 {
		s.trashDays = days
	}
}

// resolve maps a slash-separated relative path to an absolute path inside root.
// Empty rel is the root. Leading and trailing slashes are ignored; a trailing
// slash is how some clients spell a directory. Rejects absolute paths,
// backslashes, empty segments and any "..".
func (s *Store) resolve(rel string) (string, error) {
	rel = strings.TrimPrefix(rel, "/")
	rel = strings.TrimRight(rel, "/")
	if rel == "" {
		return s.root, nil
	}
	if strings.ContainsRune(rel, 0) || strings.Contains(rel, "\\") {
		return "", ErrBadPath
	}
	for _, seg := range strings.Split(rel, "/") {
		if seg == "" || seg == "." || seg == ".." || strings.HasPrefix(seg, hiddenPrefix) {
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
	case ".pdf":
		return CatPDF
	case ".mp3", ".wav", ".ogg", ".m4a", ".flac", ".aac", ".opus":
		return CatAudio
	case ".mp4", ".webm", ".mov", ".mkv", ".m4v", ".ogv":
		return CatVideo
	case ".epub":
		return CatEPUB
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
		if strings.HasPrefix(name, hiddenPrefix) {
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

// TrashEntry is one item waiting in the trash.
type TrashEntry struct {
	ID      string `json:"id"`
	Path    string `json:"path"`
	Dir     bool   `json:"dir"`
	Size    int64  `json:"size"`
	Deleted int64  `json:"deleted"`
}

type trashMeta struct {
	Path    string `json:"path"`
	Deleted int64  `json:"deleted"`
}

// Delete moves an entry into the trash instead of removing it for good.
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
	return s.moveToTrash(rel, full)
}

func (s *Store) moveToTrash(rel, full string) error {
	trash := filepath.Join(s.root, trashDirName)
	if err := os.MkdirAll(trash, dirPerm); err != nil {
		return err
	}
	idDir, err := os.MkdirTemp(trash, "item-")
	if err != nil {
		return err
	}
	meta := trashMeta{Path: filepath.ToSlash(rel), Deleted: time.Now().Unix()}
	data, err := json.Marshal(meta)
	if err != nil {
		os.RemoveAll(idDir)
		return err
	}

	// Write metadata before the move so a crash never leaves orphans.
	if err := os.WriteFile(filepath.Join(idDir, trashMetaName), data, filePerm); err != nil {
		os.RemoveAll(idDir)
		return err
	}
	if err := moveEntry(full, filepath.Join(idDir, trashDataName)); err != nil {
		// If the copy into the trash succeeded but the source could not be
		// fully removed, the trash copy may be the only complete one: keep it.
		if !errors.Is(err, errSourceCleanup) {
			os.RemoveAll(idDir)
		}
		return err
	}
	return nil
}

func validTrashID(id string) bool {
	return id != "" && id != "." && id != ".." && filepath.Base(id) == id && !strings.ContainsAny(id, `/\`)
}

func readTrashMeta(dir string) (trashMeta, error) {
	var meta trashMeta
	b, err := os.ReadFile(filepath.Join(dir, trashMetaName))
	if err != nil {
		return meta, err
	}
	if err := json.Unmarshal(b, &meta); err != nil {
		return meta, err
	}
	if meta.Path == "" {
		return meta, ErrBadPath
	}
	return meta, nil
}

// FileInfoResult is the metadata shown by the file info action.
type FileInfoResult struct {
	Name string `json:"name"`
	Path string `json:"path"`
	Dir  bool   `json:"dir"`
	Size int64  `json:"size"`
	Mod  int64  `json:"mod"`
	Cat  string `json:"cat,omitempty"`
	Hash string `json:"hash,omitempty"`
}

func (s *Store) CreateText(rel string) error {
	if rel == "" {
		return ErrBadPath
	}
	cat := category(rel)
	if cat != CatText && cat != CatMarkdown {
		return ErrBadType
	}
	full, err := s.resolve(rel)
	if err != nil {
		return err
	}
	parentInfo, err := os.Stat(filepath.Dir(full))
	if err != nil {
		if os.IsNotExist(err) {
			return ErrNotFound
		}
		return err
	}
	if !parentInfo.IsDir() {
		return ErrBadPath
	}
	if _, err := os.Lstat(full); err == nil {
		return ErrExists
	}
	f, err := os.OpenFile(full, os.O_WRONLY|os.O_CREATE|os.O_EXCL, filePerm)
	if err != nil {
		if errors.Is(err, os.ErrExist) {
			return ErrExists
		}
		return err
	}
	return f.Close()
}

func (s *Store) Info(rel string) (FileInfoResult, error) {
	var out FileInfoResult
	if rel == "" {
		return out, ErrBadPath
	}
	full, err := s.ResolveExisting(rel)
	if err != nil {
		return out, err
	}
	info, err := os.Stat(full)
	if err != nil {
		return out, err
	}
	out = FileInfoResult{
		Name: info.Name(),
		Path: filepath.ToSlash(rel),
		Dir:  info.IsDir(),
		Size: info.Size(),
		Mod:  info.ModTime().Unix(),
	}
	if out.Dir {
		return out, nil
	}
	out.Cat = category(rel).String()
	out.Hash, err = hashFile(full)
	if err != nil {
		return FileInfoResult{}, err
	}
	return out, nil
}

func hashFile(full string) (string, error) {
	f, err := os.Open(full)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func (s *Store) purgeExpiredTrash(now time.Time) error {
	if s.trashDays <= 0 {
		return nil
	}
	cutoff := now.AddDate(0, 0, -int(s.trashDays)).Unix()
	trash := filepath.Join(s.root, trashDirName)
	dirs, err := os.ReadDir(trash)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, d := range dirs {
		if !d.IsDir() || !validTrashID(d.Name()) {
			continue
		}
		idDir := filepath.Join(trash, d.Name())
		meta, err := readTrashMeta(idDir)
		if err != nil {
			continue
		}
		deleted := meta.Deleted
		if deleted == 0 {
			if fi, err := d.Info(); err == nil {
				deleted = fi.ModTime().Unix()
			}
		}
		if deleted < cutoff {
			os.RemoveAll(idDir)
		}
	}
	return nil
}

func (s *Store) Trash() ([]TrashEntry, error) {
	trash := filepath.Join(s.root, trashDirName)
	if err := s.purgeExpiredTrash(time.Now()); err != nil {
		return nil, err
	}
	dirs, err := os.ReadDir(trash)
	if errors.Is(err, os.ErrNotExist) {
		return []TrashEntry{}, nil
	}
	if err != nil {
		return nil, err
	}
	out := make([]TrashEntry, 0, len(dirs))
	for _, d := range dirs {
		if !d.IsDir() || !validTrashID(d.Name()) {
			continue
		}
		idDir := filepath.Join(trash, d.Name())
		meta, err := readTrashMeta(idDir)
		if err != nil {
			continue
		}
		info, err := os.Stat(filepath.Join(idDir, trashDataName))
		if err != nil {
			continue
		}
		e := TrashEntry{ID: d.Name(), Path: meta.Path, Dir: info.IsDir(), Size: info.Size(), Deleted: meta.Deleted}
		if e.Deleted == 0 {
			if fi, err := d.Info(); err == nil {
				e.Deleted = fi.ModTime().Unix()
			}
		}
		if e.Dir {
			e.Size = 0
		}
		out = append(out, e)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Deleted > out[j].Deleted })
	return out, nil
}

func uniquePath(base string) (string, error) {
	if _, err := os.Lstat(base); os.IsNotExist(err) {
		return base, nil
	}
	dir := filepath.Dir(base)
	name := filepath.Base(base)
	ext := filepath.Ext(name)
	stem := strings.TrimSuffix(name, ext)
	for i := 1; i < 1000; i++ {
		cand := filepath.Join(dir, fmt.Sprintf("%s (%d)%s", stem, i, ext))
		if _, err := os.Lstat(cand); os.IsNotExist(err) {
			return cand, nil
		}
	}
	return "", ErrExists
}

func (s *Store) Restore(id string) error {
	if !validTrashID(id) {
		return ErrBadPath
	}
	idDir := filepath.Join(s.root, trashDirName, id)
	meta, err := readTrashMeta(idDir)
	if errors.Is(err, os.ErrNotExist) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	target, err := s.resolve(meta.Path)
	if err != nil {
		return err
	}
	target, err = uniquePath(target)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(target), dirPerm); err != nil {
		return err
	}
	if err := moveEntry(filepath.Join(idDir, trashDataName), target); err != nil {
		return err
	}
	return os.RemoveAll(idDir)
}

func (s *Store) Purge(id string) error {
	if !validTrashID(id) {
		return ErrBadPath
	}
	idDir := filepath.Join(s.root, trashDirName, id)
	if _, err := os.Stat(idDir); errors.Is(err, os.ErrNotExist) {
		return ErrNotFound
	}
	return os.RemoveAll(idDir)
}

func (s *Store) EmptyTrash() error {
	trash := filepath.Join(s.root, trashDirName)
	if _, err := os.Stat(trash); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return os.RemoveAll(trash)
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
	return moveEntry(src, dst)
}

func etagFor(info os.FileInfo) string {
	return strconv.FormatInt(info.ModTime().UnixNano(), 16) + "-" + strconv.FormatInt(info.Size(), 16)
}

// ReadText returns a small file for editing. Larger files go through /files.
func (s *Store) ReadText(rel string) (string, error) {
	text, _, err := s.ReadTextMeta(rel)
	return text, err
}

// ReadTextMeta also returns the ETag used to detect conflicting edits.
func (s *Store) ReadTextMeta(rel string) (string, string, error) {
	full, err := s.ResolveExisting(rel)
	if err != nil {
		return "", "", err
	}
	info, err := os.Stat(full)
	if err != nil {
		return "", "", err
	}
	if info.IsDir() {
		return "", "", ErrNotFound
	}
	if info.Size() > maxTextBytes {
		return "", "", ErrTooBig
	}
	b, err := os.ReadFile(full)
	if err != nil {
		return "", "", err
	}
	return string(b), etagFor(info), nil
}

// SaveText overwrites an existing text/markdown file only. No new files here.
func (s *Store) SaveText(rel, body string) error {
	_, err := s.SaveTextIf(rel, body, "")
	return err
}

// SaveTextIf saves only when etag still matches (when etag is non-empty).
func (s *Store) SaveTextIf(rel, body, etag string) (string, error) {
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
	cat := category(rel)
	if cat != CatText && cat != CatMarkdown {
		return "", ErrBadType
	}
	if len(body) > maxTextBytes {
		return "", ErrTooBig
	}
	if etag != "" && etag != etagFor(info) {
		return "", ErrConflict
	}
	if err := s.snapshotText(rel, full, info); err != nil {
		return "", err
	}
	if err := s.writeAtomic(full, strings.NewReader(body)); err != nil {
		return "", err
	}
	info, err = os.Stat(full)
	if err != nil {
		return "", err
	}
	return etagFor(info), nil
}

type HistoryEntry struct {
	ID   string `json:"id"`
	Mod  int64  `json:"mod"`
	Size int64  `json:"size"`
}

func (s *Store) snapshotText(rel, full string, info os.FileInfo) error {
	if info.Size() == 0 || info.Size() > maxTextBytes {
		return nil
	}
	old, err := os.ReadFile(full)
	if err != nil {
		return err
	}
	dir := filepath.Join(s.root, historyDirName, filepath.FromSlash(rel))
	if err := os.MkdirAll(dir, dirPerm); err != nil {
		return err
	}
	id := strconv.FormatInt(time.Now().UnixNano(), 10)
	if err := os.WriteFile(filepath.Join(dir, id), old, filePerm); err != nil {
		return err
	}
	pruneHistory(dir)
	return nil
}

func pruneHistory(dir string) {
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) <= maxHistory {
		return
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() > entries[j].Name() })
	for _, e := range entries[maxHistory:] {
		_ = os.Remove(filepath.Join(dir, e.Name()))
	}
}

func validHistoryID(id string) bool {
	if id == "" {
		return false
	}
	for _, c := range id {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

func (s *Store) History(rel string) ([]HistoryEntry, error) {
	if rel == "" {
		return nil, ErrBadPath
	}
	cat := category(rel)
	if cat != CatText && cat != CatMarkdown {
		return nil, ErrBadType
	}
	if _, err := s.resolve(rel); err != nil {
		return nil, err
	}
	dir := filepath.Join(s.root, historyDirName, filepath.FromSlash(rel))
	items, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return []HistoryEntry{}, nil
	}
	if err != nil {
		return nil, err
	}
	out := make([]HistoryEntry, 0, len(items))
	for _, it := range items {
		if it.IsDir() || !validHistoryID(it.Name()) {
			continue
		}
		info, err := it.Info()
		if err != nil {
			continue
		}
		out = append(out, HistoryEntry{ID: it.Name(), Mod: info.ModTime().Unix(), Size: info.Size()})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID > out[j].ID })
	return out, nil
}

func (s *Store) ReadHistory(rel, id string) (string, error) {
	if rel == "" || !validHistoryID(id) {
		return "", ErrBadPath
	}
	if _, err := s.resolve(rel); err != nil {
		return "", err
	}
	full := filepath.Join(s.root, historyDirName, filepath.FromSlash(rel), id)
	info, err := os.Stat(full)
	if errors.Is(err, os.ErrNotExist) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", err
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
	if name == "" || name == "." || name == ".." || name == "/" || strings.HasPrefix(name, hiddenPrefix) || strings.ContainsRune(name, 0) {
		return ""
	}
	return name
}
