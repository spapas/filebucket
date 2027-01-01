package main

import (
	"path/filepath"
	"sort"
	"strings"
	"sync"
)

// stageRegistry tracks the canonical paths of active upload staging directories
// and the batch that owns each. The Store keeps it current whenever an
// operation moves or removes a directory: Rename rebases the paths of staging
// directories inside the renamed directory, Delete/Restore rebase staging
// directories that move with their destination into or out of the trash (a
// cross-device move whose source cleanup failed keeps both copies, so both
// paths are tracked), and Purge/EmptyTrash drop entries under what they removed.
// Cleanup and Add therefore work from explicit tracking instead of searching
// the tree: they are fast regardless of bucket size or depth, and they cannot
// miss staging that moved deep into the tree.
type stageRegistry struct {
	mu sync.Mutex
	m  map[string]*UploadBatch
}

// register records path as a valid location of b's staging directory.
func (r *stageRegistry) register(b *UploadBatch, path string) {
	path = filepath.Clean(path)
	if path == "" || path == "." {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.m == nil {
		r.m = make(map[string]*UploadBatch)
	}
	r.m[path] = b
}

// rebase moves every registration of a path at or below from so that it is
// recorded at the corresponding path below to (from itself is matched on a
// directory boundary, so a sibling sharing a name prefix is untouched). With
// keepSource the old below-from paths stay registered as well: a cross-device
// move keeps the source when its cleanup failed, so both copies are valid.
func (r *stageRegistry) rebase(from, to string, keepSource bool) {
	from = filepath.Clean(from)
	to = filepath.Clean(to)
	if from == "" || to == "" || from == to || from == "." || to == "." {
		return
	}
	prefix := from + string(filepath.Separator)
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.m) == 0 {
		return
	}
	type move struct {
		oldPath string
		newPath string
		b       *UploadBatch
	}
	var moves []move
	for p, b := range r.m {
		if p == from {
			moves = append(moves, move{oldPath: p, newPath: to, b: b})
		} else if strings.HasPrefix(p, prefix) {
			moves = append(moves, move{oldPath: p, newPath: filepath.Join(to, p[len(prefix):]), b: b})
		}
	}
	if len(moves) == 0 {
		return
	}
	if r.m == nil {
		r.m = make(map[string]*UploadBatch)
	}
	for _, mv := range moves {
		if !keepSource {
			delete(r.m, mv.oldPath)
		}
		// Never let a stale registration overwrite a live owner.
		if _, exists := r.m[mv.newPath]; !exists {
			r.m[mv.newPath] = mv.b
		}
	}
}

// pathsOf returns a snapshot of the registered paths of b's staging directory
// in sorted order. The caller may do filesystem work on the result without
// holding the registry lock.
func (r *stageRegistry) pathsOf(b *UploadBatch) []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []string
	for p, owner := range r.m {
		if owner == b {
			out = append(out, p)
		}
	}
	sort.Strings(out)
	return out
}

// remove forgets every registration of b's staging directory.
func (r *stageRegistry) remove(b *UploadBatch) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for p, owner := range r.m {
		if owner == b {
			delete(r.m, p)
		}
	}
}

// removeUnder forgets every registration at or below dir, which was just
// removed or moved away (a purged or emptied trash directory).
func (r *stageRegistry) removeUnder(dir string) {
	dir = filepath.Clean(dir)
	if dir == "" || dir == "." {
		return
	}
	prefix := dir + string(filepath.Separator)
	r.mu.Lock()
	defer r.mu.Unlock()
	for p := range r.m {
		if p == dir || strings.HasPrefix(p, prefix) {
			delete(r.m, p)
		}
	}
}
