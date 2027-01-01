package main

import (
	"path/filepath"
	"testing"
)

// The registry rebases only paths at or below the moved directory, matched on
// a directory boundary, so a sibling sharing a name prefix is untouched.
func TestStageRegistryRebaseBoundaries(t *testing.T) {
	base := t.TempDir()
	docs := filepath.Join(base, "docs")
	docs2 := filepath.Join(base, "docs2")
	archive := filepath.Join(base, "archive")

	var r stageRegistry
	b1 := &UploadBatch{}
	b2 := &UploadBatch{}
	stageA := filepath.Join(docs, ".fb-tmp-stage-a")
	stageA2 := filepath.Join(docs, "sub", ".fb-tmp-stage-a2")
	stageB := filepath.Join(docs2, ".fb-tmp-stage-b")
	r.register(b1, stageA+"//") // cleaned
	r.register(b1, stageA2)
	r.register(b2, stageB)
	if got := r.pathsOf(b1); len(got) != 2 || got[0] != stageA || got[1] != stageA2 {
		t.Fatalf("b1 paths = %v, want [%s %s]", got, stageA, stageA2)
	}

	r.rebase(docs, archive, false)
	wantB1 := []string{
		filepath.Join(archive, ".fb-tmp-stage-a"),
		filepath.Join(archive, "sub", ".fb-tmp-stage-a2"),
	}
	if got := r.pathsOf(b1); len(got) != len(wantB1) || got[0] != wantB1[0] || got[1] != wantB1[1] {
		t.Fatalf("b1 paths after rebase = %v, want %v", got, wantB1)
	}
	if got := r.pathsOf(b2); len(got) != 1 || got[0] != stageB {
		t.Fatalf("sibling batch paths = %v, want [%s]", got, stageB)
	}

	// keepSource records both copies (cross-device move that kept its source).
	trashData := filepath.Join(base, ".fb-trash", "item-1", "data")
	r.rebase(archive, trashData, true)
	wantB1 = append(wantB1, filepath.Join(trashData, ".fb-tmp-stage-a"), filepath.Join(trashData, "sub", ".fb-tmp-stage-a2"))
	got := r.pathsOf(b1)
	if len(got) != len(wantB1) {
		t.Fatalf("b1 paths after keepSource rebase = %v, want %v", got, wantB1)
	}
	for _, w := range wantB1 {
		found := false
		for _, p := range got {
			if p == w {
				found = true
			}
		}
		if !found {
			t.Fatalf("b1 paths after keepSource rebase = %v, missing %s", got, w)
		}
	}

	// Removing one batch leaves the other alone.
	r.remove(b1)
	if got := r.pathsOf(b1); len(got) != 0 {
		t.Fatalf("b1 paths after remove = %v, want none", got)
	}
	if got := r.pathsOf(b2); len(got) != 1 || got[0] != stageB {
		t.Fatalf("b2 paths after removing b1 = %v, want [%s]", got, stageB)
	}

	// removeUnder drops only entries at or below the removed directory.
	r.register(b1, filepath.Join(trashData, "inner", ".fb-tmp-stage-x"))
	sibling := filepath.Join(base, ".fb-trash", "item-1", "data2", ".fb-tmp-stage-y")
	r.register(b1, sibling)
	r.removeUnder(trashData)
	if got := r.pathsOf(b1); len(got) != 1 || got[0] != sibling {
		t.Fatalf("b1 paths after removeUnder = %v, want only %s", got, sibling)
	}
}
