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
	"sync"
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
	ErrBadPath              = errors.New("bad path")
	ErrBadMultipart         = errors.New("upload is not multipart/form-data")
	ErrNotFound             = errors.New("not found")
	ErrExists               = errors.New("already exists")
	ErrTooBig               = errors.New("too big")
	ErrBadType              = errors.New("not a text file")
	ErrConflict             = errors.New("file changed")
	ErrReadOnly             = errors.New("read only")
	ErrShareDisabled        = errors.New("sharing disabled")
	ErrUnsupportedMediaType = errors.New("content type must be application/json")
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
	locks     pathLocks
}

// pathLocks serializes conflict-sensitive operations on the same path
// (compare-and-save, rename destination, restore destination, extraction).
type pathLocks struct {
	mu sync.Mutex
	m  map[string]*pathLock
}

type pathLock struct {
	mu   sync.Mutex
	refs int
}

// lock acquires all keys in sorted order (lower-cased so case-insensitive
// filesystems and differently-cased spellings share one lock) and returns an
// unlock function. Duplicate keys are locked once.
func (p *pathLocks) lock(keys ...string) func() {
	uniq := make([]string, 0, len(keys))
	seen := make(map[string]bool, len(keys))
	for _, k := range keys {
		k = strings.ToLower(filepath.Clean(k))
		if k == "" || seen[k] {
			continue
		}
		seen[k] = true
		uniq = append(uniq, k)
	}
	sort.Strings(uniq)
	locks := make([]*pathLock, 0, len(uniq))
	for _, k := range uniq {
		p.mu.Lock()
		if p.m == nil {
			p.m = make(map[string]*pathLock)
		}
		l := p.m[k]
		if l == nil {
			l = &pathLock{}
			p.m[k] = l
		}
		l.refs++
		p.mu.Unlock()
		l.mu.Lock()
		locks = append(locks, l)
	}
	return func() {
		for i := len(locks) - 1; i >= 0; i-- {
			l := locks[i]
			l.mu.Unlock()
			p.mu.Lock()
			l.refs--
			if l.refs == 0 {
				for k, v := range p.m {
					if v == l {
						delete(p.m, k)
						break
					}
				}
			}
			p.mu.Unlock()
		}
	}
}

func NewStore(root string, maxUpload int64) (*Store, error) {
	abs, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	// Canonicalize so symlinked roots still compare correctly in within().
	if real, err := realPath(abs); err == nil {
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
		if seg == "" || seg == "." || seg == ".." || hasHiddenName(seg) {
			return "", ErrBadPath
		}
	}
	full := filepath.Join(s.root, filepath.FromSlash(rel))
	if !within(s.root, full) {
		return "", ErrBadPath
	}
	return full, nil
}

// hasHiddenName reports whether a path component is an internal .fb- entry.
// The check is case-insensitive because Windows and default macOS volumes
// treat .FB-shares.json and .fb-shares.json as the same file.
func hasHiddenName(name string) bool {
	return strings.HasPrefix(strings.ToLower(name), hiddenPrefix)
}

func hasHiddenSegments(rel string) bool {
	for _, seg := range strings.Split(filepath.ToSlash(rel), "/") {
		if seg != "" && hasHiddenName(seg) {
			return true
		}
	}
	return false
}

// canonicalWithinRoot verifies that a symlink-resolved path stays inside root
// and does not alias hidden internals through a symlink or case folding.
func (s *Store) canonicalWithinRoot(real string) error {
	if !within(s.root, real) {
		return ErrBadPath
	}
	rel, err := filepath.Rel(s.root, real)
	if err != nil {
		return ErrBadPath
	}
	if rel == "." {
		return nil
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return ErrBadPath
	}
	if hasHiddenSegments(rel) {
		return ErrBadPath
	}
	return nil
}

// ResolveExisting is resolve plus symlink/junction escape check and existence
// check.
func (s *Store) ResolveExisting(rel string) (string, error) {
	full, err := s.resolve(rel)
	if err != nil {
		return "", err
	}
	real, err := realPath(full)
	if err != nil {
		return "", err
	}
	if err := s.canonicalWithinRoot(real); err != nil {
		return "", err
	}
	if _, err := os.Stat(real); err != nil {
		if os.IsNotExist(err) {
			return "", ErrNotFound
		}
		return "", err
	}
	return real, nil
}

// resolveWrite maps rel to a canonical absolute destination path for a
// mutation. It rejects hidden components (case-insensitive), a final path
// component that is a symlink (including dangling), and any existing ancestor
// whose canonical path leaves the root or aliases hidden internals.
func (s *Store) resolveWrite(rel string) (string, error) {
	full, err := s.resolve(rel)
	if err != nil {
		return "", err
	}
	// A final path component that is a link (symbolic link or Windows
	// junction/mount point, including a dangling one) is never written
	// through: the write would land on its target instead of the file named.
	_, isLink, err := pathLink(full)
	if err != nil {
		return "", err
	}
	if isLink {
		return "", ErrBadPath
	}
	real, err := realPath(full)
	if err != nil {
		return "", err
	}
	if err := s.canonicalWithinRoot(real); err != nil {
		return "", err
	}
	return real, nil
}

// relToRoot converts an absolute path already under root to a slash path.
func (s *Store) relToRoot(full string) (string, error) {
	rel, err := filepath.Rel(s.root, full)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", ErrBadPath
	}
	return filepath.ToSlash(rel), nil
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
		if hasHiddenName(name) {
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
	key, err := s.resolve(rel)
	if err != nil {
		return err
	}
	unlock := s.locks.lock(key)
	defer unlock()
	full, err := s.resolveWrite(rel)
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
	key, err := s.resolve(rel)
	if err != nil {
		return err
	}
	unlock := s.locks.lock(key)
	defer unlock()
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
	key, err := s.resolve(rel)
	if err != nil {
		return err
	}
	unlock := s.locks.lock(key)
	defer unlock()
	full, err := s.resolveWrite(rel)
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
	targetKey, err := s.resolve(meta.Path)
	if err != nil {
		return err
	}
	unlock := s.locks.lock(targetKey, filepath.Join(idDir, trashDataName))
	defer unlock()
	target, err := s.resolveWrite(meta.Path)
	if err != nil {
		return err
	}
	target, err = uniquePath(target)
	if err != nil {
		return err
	}
	parent := filepath.Dir(target)
	if err := os.MkdirAll(parent, dirPerm); err != nil {
		return err
	}
	rel, err := s.relToRoot(target)
	if err != nil {
		return err
	}
	target, err = s.resolveWrite(rel)
	if err != nil {
		return err
	}
	if err := moveEntry(filepath.Join(idDir, trashDataName), target); err != nil {
		if os.IsNotExist(err) {
			return ErrNotFound
		}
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
	fromKey, err := s.resolve(from)
	if err != nil {
		return err
	}
	toKey, err := s.resolve(to)
	if err != nil {
		return err
	}
	unlock := s.locks.lock(fromKey, toKey)
	defer unlock()
	src, err := s.ResolveExisting(from)
	if err != nil {
		return err
	}
	dst, err := s.resolveWrite(to)
	if err != nil {
		return err
	}
	if _, err := os.Lstat(dst); err == nil {
		return ErrExists
	} else if !os.IsNotExist(err) {
		return err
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
	key, err := s.resolve(rel)
	if err != nil {
		return "", err
	}
	unlock := s.locks.lock(key)
	defer unlock()
	full, err := s.resolveWrite(rel)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(full)
	if err != nil {
		if os.IsNotExist(err) {
			return "", ErrNotFound
		}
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

// Upload stores one file in relDir, replacing an existing file of the same
// name. The data is staged to disk before the destination is touched.
func (s *Store) Upload(relDir, filename string, r io.Reader) (string, error) {
	batch, err := s.NewUploadBatch(relDir, false)
	if err != nil {
		return "", err
	}
	defer batch.Abort()
	if err := batch.Add(filename, r); err != nil {
		return "", err
	}
	saved, err := batch.Commit()
	if err != nil {
		return "", err
	}
	if len(saved) != 1 {
		return "", ErrBadPath
	}
	return saved[0], nil
}

// UploadDrop stores one file without replacing an existing file: a clash is
// saved under a unique name such as "file (1).txt".
func (s *Store) UploadDrop(relDir, filename string, r io.Reader) (string, error) {
	batch, err := s.NewUploadBatch(relDir, true)
	if err != nil {
		return "", err
	}
	defer batch.Abort()
	if err := batch.Add(filename, r); err != nil {
		return "", err
	}
	saved, err := batch.Commit()
	if err != nil {
		return "", err
	}
	if len(saved) != 1 {
		return "", ErrBadPath
	}
	return saved[0], nil
}

// canonicalDir validates relDir and returns its canonical absolute path. The
// directory itself may not exist yet; commit creates it only after every part
// of a multipart upload has been staged successfully. Only the directory path
// is resolved and validated: a link named like some probe file inside it must
// not block uploads into that directory.
func (s *Store) canonicalDir(relDir string) (string, error) {
	full, err := s.resolve(relDir)
	if err != nil {
		return "", err
	}
	dir, err := realPath(full)
	if err != nil {
		return "", err
	}
	if err := s.canonicalWithinRoot(dir); err != nil {
		return "", err
	}
	if info, err := os.Stat(dir); err == nil {
		if !info.IsDir() {
			return "", ErrBadPath
		}
	} else if !os.IsNotExist(err) {
		return "", err
	}
	return dir, nil
}

// UploadBatch stages multipart files in a hidden temp directory beside the
// destination and only moves them into place once the whole request was
// parsed, so a failed or oversized request cannot leave partially saved files
// behind.
type UploadBatch struct {
	s         *Store
	relDir    string
	dir       string
	noReplace bool
	// stage is the staging directory's current path, stageOrig the path where
	// it was created and stageName its unique hidden base name. Cleanup finds
	// the directory by stageName if stageOrig was moved with a renamed
	// destination directory, and Commit refuses to commit after such a move.
	stage     string
	stageOrig string
	stageName string
	entries   []stagedUpload
}

type stagedUpload struct {
	part string
	name string
}

// NewUploadBatch validates relDir and opens the batch's staging directory in
// the destination directory itself, or in its nearest existing ancestor while
// the destination does not exist yet. Staging therefore sits on the
// destination's filesystem and never needs the bucket root to be writable: a
// read-only root with a writable mounted or nested destination still accepts
// uploads. The staging directory is a hidden .fb-tmp-stage-* entry in a served
// directory, which listings, search, shares and zip archives filter out; Commit
// and Abort remove it.
func (s *Store) NewUploadBatch(relDir string, noReplace bool) (*UploadBatch, error) {
	dir, err := s.canonicalDir(relDir)
	if err != nil {
		return nil, err
	}
	base, err := s.stageBase(dir)
	if err != nil {
		return nil, err
	}
	stage, err := mkdirStageTemp(base, tmpPrefix+"stage-*")
	if err != nil {
		return nil, err
	}
	// The staging directory must be a fresh, hidden direct child of the
	// validated base directory; anything else is not ours to use.
	name := filepath.Base(stage)
	if filepath.Dir(filepath.Clean(stage)) != base || !hasHiddenName(name) {
		os.RemoveAll(stage)
		return nil, ErrBadPath
	}
	return &UploadBatch{s: s, relDir: relDir, dir: dir, noReplace: noReplace, stage: stage, stageOrig: stage, stageName: name}, nil
}

// stageBase returns the existing directory an upload batch stages in: dir
// itself when it exists, otherwise its nearest existing ancestor. The result
// is canonical (no symlink or junction left) and validated to stay inside the
// root and out of the hidden internals, so staging never follows a link out of
// the root. The nearest existing ancestor must be writable anyway: Commit
// creates the destination directory below it.
func (s *Store) stageBase(dir string) (string, error) {
	for {
		if err := s.canonicalWithinRoot(dir); err != nil {
			return "", err
		}
		info, err := os.Stat(dir)
		if err == nil {
			if !info.IsDir() {
				return "", ErrBadPath
			}
			real, err := realPath(dir)
			if err != nil {
				return "", err
			}
			if err := s.canonicalWithinRoot(real); err != nil {
				return "", err
			}
			return real, nil
		}
		if !os.IsNotExist(err) {
			return "", err
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", ErrBadPath
		}
		dir = parent
	}
}

// Add streams one part to the staging directory. Nothing is committed yet.
func (b *UploadBatch) Add(filename string, r io.Reader) error {
	name := sanitizeName(filename)
	if name == "" {
		return ErrBadPath
	}
	if b.stage == "" || b.stageName == "" {
		return ErrBadPath
	}
	cur := b.currentStage()
	if cur == "" {
		return ErrNotFound
	}
	tmp, err := os.CreateTemp(cur, "part-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	if _, err := io.Copy(tmp, r); err != nil {
		tmp.Close()
		os.Remove(tmpName)
		return err
	}
	if err := tmp.Chmod(filePerm); err != nil {
		tmp.Close()
		os.Remove(tmpName)
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmpName)
		return err
	}
	b.entries = append(b.entries, stagedUpload{part: filepath.Base(tmpName), name: name})
	return nil
}

// currentStage resolves the staging directory's present location, which may
// differ from where it was created if the destination directory (or one of its
// ancestors) was renamed through Store.Rename while the upload was in
// progress. It returns "" when the directory cannot be found.
func (b *UploadBatch) currentStage() string {
	if b.stageName == "" {
		return ""
	}
	cur := b.s.findStage(b.stage, b.stageName)
	if cur != "" {
		b.stage = cur
	}
	return cur
}

// Abort discards all staged files. Safe to call more than once.
func (b *UploadBatch) Abort() {
	if b.stageName != "" {
		b.s.removeStage(b.stage, b.stageName)
		b.stage = ""
		b.stageName = ""
		b.stageOrig = ""
	}
}

// stageParentAllowed reports whether realParent is an acceptable place for a
// batch's staging directory: an ordinary directory inside the root with no
// hidden components, or a directory inside the data tree of a trash item
// (.fb-trash/<id>/data[/...]). Staging legitimately ends up in trash when the
// destination directory (or an ancestor) is deleted while an upload is in
// progress, because the staging directory moves with it. Trash internals are
// validated structurally instead: the trash directory, the item directory
// and the item's data directory must all be real directories, not symbolic
// links or junctions, the item ID must be a plain trash ID, and the rest of
// the path must not contain hidden internal components.
func (s *Store) stageParentAllowed(realParent string) bool {
	if realParent == "" || !within(s.root, realParent) {
		return false
	}
	if err := s.canonicalWithinRoot(realParent); err == nil {
		return true
	}
	trash := filepath.Join(s.root, trashDirName)
	rel, err := filepath.Rel(trash, realParent)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return false
	}
	segs := strings.Split(filepath.ToSlash(rel), "/")
	if len(segs) < 2 || !validTrashID(segs[0]) || segs[1] != trashDataName {
		return false
	}
	for _, seg := range segs[2:] {
		if seg == "" || seg == "." || seg == ".." || hasHiddenName(seg) {
			return false
		}
	}
	idDir := filepath.Join(trash, segs[0])
	dataDir := filepath.Join(idDir, trashDataName)
	for _, p := range []string{trash, idDir, dataDir} {
		if _, isLink, err := pathLink(p); err != nil || isLink {
			return false
		}
		real, err := realPath(p)
		if err != nil || real != p {
			return false
		}
		info, err := os.Lstat(p)
		if err != nil || !info.IsDir() {
			return false
		}
	}
	return true
}

// stageAt returns the path of the hidden directory name directly inside the
// canonical directory parent, or "" when no such real directory exists there.
// The parent must be a real directory in an allowed location (inside the root,
// or inside a validated trash item's data tree) and the entry itself must not
// be a symbolic link or junction.
func (s *Store) stageAt(parent, name string) string {
	if name == "" || !hasHiddenName(name) || filepath.Base(name) != name {
		return ""
	}
	realParent, err := realPath(parent)
	if err != nil {
		return ""
	}
	if realParent != parent || !s.stageParentAllowed(realParent) {
		return ""
	}
	cand := filepath.Join(realParent, name)
	if _, isLink, err := pathLink(cand); err != nil || isLink {
		return ""
	}
	info, err := os.Lstat(cand)
	if err != nil || !info.IsDir() {
		return ""
	}
	realCand, err := realPath(cand)
	if err != nil || realCand != cand {
		return ""
	}
	return cand
}

const (
	maxStageWalkDepth = 64
	maxStageWalkDirs  = 10000
	// maxStageCleanupPasses bounds how many times removeStage re-collects
	// staging copies; more than one pass catches a copy taken concurrently
	// with cleanup, e.g. by a trash move copying a tree that still contained
	// the staging directory.
	maxStageCleanupPasses = 4
)

// walkForStage searches start (inclusive) and its subdirectories for direct
// child directories named exactly name. It is a bounded breadth-first walk
// that never follows symbolic links or junctions and only descends into real
// directories in allowed locations. visit is called with each validated
// directory found; returning false stops the walk early. It returns the number
// of directories visited.
func (s *Store) walkForStage(start, name string, visit func(string) bool) int {
	type walkItem struct {
		dir   string
		depth int
	}
	queue := []walkItem{{dir: start}}
	visited := 0
	for len(queue) > 0 {
		it := queue[0]
		queue = queue[1:]
		if it.depth > maxStageWalkDepth || visited >= maxStageWalkDirs {
			continue
		}
		entries, err := os.ReadDir(it.dir)
		if err != nil {
			continue
		}
		visited++
		for _, e := range entries {
			ename := e.Name()
			if ename == name {
				if p := s.stageAt(it.dir, name); p != "" && !visit(p) {
					return visited
				}
				continue
			}
			if hasHiddenName(ename) || !e.IsDir() {
				continue
			}
			full := filepath.Join(it.dir, ename)
			if _, isLink, err := pathLink(full); err != nil || isLink {
				continue
			}
			real, err := realPath(full)
			if err != nil {
				continue
			}
			if !s.stageParentAllowed(real) {
				continue
			}
			queue = append(queue, walkItem{dir: real, depth: it.depth + 1})
		}
	}
	return visited
}

// eachTrashData calls fn with the data directory of every validated trash item
// and stops when fn returns false. The trash directory, each item directory and
// its data directory must be real directories, not symbolic links or
// junctions, and the item ID must be a plain trash ID.
func (s *Store) eachTrashData(fn func(data string) bool) {
	trash := filepath.Join(s.root, trashDirName)
	if _, isLink, err := pathLink(trash); err != nil || isLink {
		return
	}
	realTrash, err := realPath(trash)
	if err != nil || realTrash != trash {
		return
	}
	info, err := os.Lstat(trash)
	if err != nil || !info.IsDir() {
		return
	}
	items, err := os.ReadDir(trash)
	if err != nil {
		return
	}
	for _, it := range items {
		if !it.IsDir() || !validTrashID(it.Name()) {
			continue
		}
		idDir := filepath.Join(trash, it.Name())
		if _, isLink, err := pathLink(idDir); err != nil || isLink {
			continue
		}
		data := filepath.Join(idDir, trashDataName)
		if _, isLink, err := pathLink(data); err != nil || isLink {
			continue
		}
		if dinfo, err := os.Lstat(data); err != nil || !dinfo.IsDir() {
			continue
		}
		if !fn(data) {
			return
		}
	}
}

// findStage locates a batch's staging directory. The recorded path is tried
// first; if it is gone, the root is searched with a bounded walk that never
// follows symbolic links or junctions and skips hidden internals, and then
// each trash item's data tree is searched the same way. The staging directory
// moves with its destination when that directory is renamed (it is then still
// under the root) or deleted into trash. Only a directory whose exact hidden
// name matches the batch's unique token is accepted.
func (s *Store) findStage(stage, name string) string {
	if name == "" || !hasHiddenName(name) || filepath.Base(name) != name {
		return ""
	}
	if stage != "" && filepath.Base(stage) == name {
		if p := s.stageAt(filepath.Dir(stage), name); p != "" {
			return p
		}
	}
	found := ""
	s.walkForStage(s.root, name, func(p string) bool { found = p; return false })
	if found != "" {
		return found
	}
	s.eachTrashData(func(data string) bool {
		s.walkForStage(data, name, func(p string) bool { found = p; return false })
		return found == ""
	})
	return found
}

// findAllStages returns every validated directory carrying the batch's unique
// staging name: the recorded path, anything the root walk finds, and anything
// found in the trash items' data trees. A cross-device trash move whose source
// cleanup failed keeps both copies on purpose (see moveEntry), so more than one
// copy can exist. Paths are de-duplicated and only exact hidden-name matches in
// allowed locations are returned.
func (s *Store) findAllStages(stage, name string) []string {
	if name == "" || !hasHiddenName(name) || filepath.Base(name) != name {
		return nil
	}
	var out []string
	seen := make(map[string]bool)
	add := func(p string) bool {
		if p != "" && !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
		return true
	}
	if stage != "" && filepath.Base(stage) == name {
		add(s.stageAt(filepath.Dir(stage), name))
	}
	s.walkForStage(s.root, name, add)
	s.eachTrashData(func(data string) bool {
		s.walkForStage(data, name, add)
		return true
	})
	return out
}

// removeStageAt deletes one staging directory after re-validating that it is
// still the exact hidden directory name inside a real parent in an allowed
// location (inside the root, or inside a validated trash item's data tree) and
// that the entry is a real directory and not a symbolic link or junction.
func (s *Store) removeStageAt(target, name string) bool {
	if target == "" || filepath.Base(target) != name {
		return false
	}
	parent := filepath.Dir(target)
	if real, err := realPath(parent); err != nil || real != parent {
		return false
	}
	if !s.stageParentAllowed(parent) {
		return false
	}
	if filepath.Join(parent, name) != target {
		return false
	}
	if _, isLink, err := pathLink(target); err != nil || isLink {
		return false
	}
	if info, err := os.Lstat(target); err != nil || !info.IsDir() {
		return false
	}
	return os.RemoveAll(target) == nil
}

// removeStage deletes every copy of a batch's hidden staging directory wherever
// it now lives, and returns only once none remain (or a pass removes nothing).
// Each copy is located and validated first, so cleanup never follows a symlink
// or junction out of the root and never deletes anything that is not this
// batch's staging directory.
func (s *Store) removeStage(stage, name string) {
	for pass := 0; pass < maxStageCleanupPasses; pass++ {
		removed := 0
		for _, target := range s.findAllStages(stage, name) {
			if s.removeStageAt(target, name) {
				removed++
			}
		}
		if removed == 0 {
			return
		}
		// The recorded path is only a hint; once a pass ran, look by name.
		stage = ""
	}
}

// Commit moves every staged file into the destination directory and returns
// its root-relative path. Drop batches never replace existing files.
func (b *UploadBatch) Commit() ([]string, error) {
	if b.stage == "" || b.stageName == "" {
		return nil, ErrBadPath
	}
	defer b.Abort()
	if len(b.entries) == 0 {
		return []string{}, nil
	}
	// Staging moves with its directory when the destination (or an ancestor
	// of it) is renamed mid-upload. Committing into the old logical path
	// would silently recreate the renamed directory, so the request fails
	// cleanly instead; Abort still removes the staging directory wherever it
	// went.
	cur := b.currentStage()
	if cur == "" {
		return nil, ErrNotFound
	}
	if cur != b.stageOrig {
		return nil, ErrConflict
	}
	if err := os.MkdirAll(b.dir, dirPerm); err != nil {
		return nil, err
	}
	// Re-validate after creating the directory in case a component was
	// swapped for a symlink in the meantime.
	dir, err := b.s.canonicalDir(b.relDir)
	if err != nil {
		return nil, err
	}
	b.dir = dir
	if err := b.s.canonicalWithinRoot(b.dir); err != nil {
		return nil, err
	}
	saved := make([]string, 0, len(b.entries))
	for _, ent := range b.entries {
		cur := b.currentStage()
		if cur == "" {
			return saved, ErrNotFound
		}
		if cur != b.stageOrig {
			return saved, ErrConflict
		}
		tmp := filepath.Join(cur, ent.part)
		var dest string
		var err error
		if b.noReplace {
			dest, err = b.commitUnique(tmp, ent.name)
		} else {
			dest, err = b.commitReplace(tmp, ent.name)
		}
		if err != nil {
			return saved, err
		}
		rel, err := b.s.relToRoot(dest)
		if err != nil {
			return saved, err
		}
		saved = append(saved, rel)
	}
	return saved, nil
}

// renameFile, linkFile and mkdirStageTemp are variables so tests can simulate
// a destination directory that lives on a different filesystem and a bucket
// root that cannot be written.
var (
	renameFile     = os.Rename
	linkFile       = os.Link
	mkdirStageTemp = os.MkdirTemp
)

func (b *UploadBatch) commitReplace(tmp, name string) (string, error) {
	rel := path.Join(b.relDir, name)
	dest, err := b.s.resolveWrite(rel)
	if err != nil {
		return "", err
	}
	unlock := b.s.locks.lock(dest)
	defer unlock()
	// Re-check immediately before the rename.
	dest, err = b.s.resolveWrite(rel)
	if err != nil {
		return "", err
	}
	if err := renameFile(tmp, dest); err != nil {
		// Staging normally sits on the destination's filesystem, but a mount
		// boundary can still lie between them (EXDEV). Copy into a hidden
		// temp file beside the destination first, then rename locally.
		local, cerr := copyBeside(tmp, filepath.Dir(dest))
		if cerr != nil {
			return "", err
		}
		defer os.Remove(local)
		if rerr := renameFile(local, dest); rerr != nil {
			return "", rerr
		}
	}
	return dest, nil
}

func (b *UploadBatch) commitUnique(tmp, name string) (string, error) {
	ext := path.Ext(name)
	stem := strings.TrimSuffix(name, ext)
	for i := 0; i < 1000; i++ {
		cand := name
		if i > 0 {
			cand = fmt.Sprintf("%s (%d)%s", stem, i, ext)
		}
		rel := path.Join(b.relDir, cand)
		dest, err := b.s.resolveWrite(rel)
		if err != nil {
			return "", err
		}
		unlock := b.s.locks.lock(dest)
		dest, err = b.s.resolveWrite(rel)
		if err != nil {
			unlock()
			return "", err
		}
		err = commitExclusive(tmp, dest)
		unlock()
		if errors.Is(err, ErrExists) {
			continue
		}
		if err != nil {
			return "", err
		}
		return dest, nil
	}
	return "", ErrExists
}

// commitExclusive moves tmp to dst only if dst does not already exist. A hard
// link is atomic and no-replace; filesystems without links fall back to an
// exclusive placeholder that is then replaced by our own rename. When tmp and
// dst live on different filesystems (EXDEV) the data is first copied to a
// hidden temp file beside dst so the placement itself stays local.
func commitExclusive(tmp, dst string) error {
	if err := linkFile(tmp, dst); err == nil {
		return os.Remove(tmp)
	} else if os.IsExist(err) {
		return ErrExists
	}
	f, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, filePerm)
	if err != nil {
		if os.IsExist(err) {
			return ErrExists
		}
		return err
	}
	if err := f.Close(); err != nil {
		os.Remove(dst)
		return err
	}
	if err := renameFile(tmp, dst); err != nil {
		local, cerr := copyBeside(tmp, filepath.Dir(dst))
		if cerr != nil {
			os.Remove(dst)
			return err
		}
		defer os.Remove(local)
		if rerr := renameFile(local, dst); rerr != nil {
			os.Remove(dst)
			return rerr
		}
	}
	return nil
}

// copyBeside copies src into a hidden temp file in dir (same filesystem as
// dir) and returns its path. The caller owns the temp file.
func copyBeside(src, dir string) (string, error) {
	in, err := os.Open(src)
	if err != nil {
		return "", err
	}
	defer in.Close()
	out, err := os.CreateTemp(dir, tmpPrefix+"*")
	if err != nil {
		return "", err
	}
	name := out.Name()
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		os.Remove(name)
		return "", err
	}
	if err := out.Chmod(filePerm); err != nil {
		out.Close()
		os.Remove(name)
		return "", err
	}
	if err := out.Close(); err != nil {
		os.Remove(name)
		return "", err
	}
	return name, nil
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
	if name == "" || name == "." || name == ".." || name == "/" || hasHiddenName(name) || strings.ContainsRune(name, 0) {
		return ""
	}
	return name
}
