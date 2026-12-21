package main

// The one place where a game name is matched to a file of an export tree without regard to case. The game's own names differ in case
// between a reference and the archive entry it points to ("levels/MP_006CQ" against "Levels/mp_006cq"), Windows and macOS file
// systems ignore that, Linux does not.
//
// What the exporter writes: safeRel (export.go) gives every directory of a written path in lower case, so one folder never exists in
// two cases and what is written and what is read back agree on every system. The file name keeps the case of the archive entry.
// What it reads by a reference: foldTree.resolve finds the file whatever the case of the reference. Two names that differ only in case
// are an error naming both, never a silent pick.

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// foldTree is the case-insensitive view of one export folder (cached directory listings).
type foldTree struct {
	root string
	mu   sync.Mutex
	dirs map[string][]string
}

var (
	foldTreesMu sync.Mutex
	foldTrees   = map[string]*foldTree{}
)

// foldTreeOf returns the shared view of a folder (one per folder per process).
func foldTreeOf(root string) *foldTree {
	root = filepath.ToSlash(strings.TrimRight(root, `/\`))
	foldTreesMu.Lock()
	defer foldTreesMu.Unlock()
	t := foldTrees[root]
	if t == nil {
		t = &foldTree{root: root, dirs: map[string][]string{}}
		foldTrees[root] = t
	}
	return t
}

// list is the cached listing of a directory; fresh = read it again (a name was not found: a step may have written it since).
func (t *foldTree) list(dir string, fresh bool) []string {
	t.mu.Lock()
	defer t.mu.Unlock()
	if v, ok := t.dirs[dir]; ok && !fresh {
		return v
	}
	ents, err := os.ReadDir(dir)
	if err != nil {
		t.dirs[dir] = nil
		return nil
	}
	names := make([]string, len(ents))
	for i, e := range ents {
		names[i] = e.Name()
	}
	t.dirs[dir] = names
	return names
}

// match finds the entry of dir named like comp: the exact name when it is there, else the entry that differs in case only.
// n counts those entries (more than one is a clash: hit and other name two of them).
func (t *foldTree) match(dir, comp string) (hit, other string, n int) {
	for pass := 0; pass < 2; pass++ {
		hit, other, n = "", "", 0
		for _, e := range t.list(dir, pass == 1) {
			if e == comp {
				return e, "", 1
			}
			if strings.EqualFold(e, comp) {
				if n == 0 {
					hit = e
				} else {
					other = e
				}
				n++
			}
		}
		if n > 0 {
			break
		}
	}
	return hit, other, n
}

// resolve returns the real path of rel (slash separated, below the root). A missing file is fs.ErrNotExist; two names that differ only
// in case are an error naming both.
func (t *foldTree) resolve(rel string) (string, error) {
	cur := t.root
	for _, comp := range strings.Split(rel, "/") {
		hit, other, n := t.match(cur, comp)
		if n == 0 {
			return "", fmt.Errorf("%s: %w", rel, fs.ErrNotExist)
		}
		if n > 1 {
			return "", fmt.Errorf("ambiguous case-insensitive path %s in %s: %q and %q", rel, cur, other, hit)
		}
		cur += "/" + hit
	}
	return cur, nil
}

// readFile reads rel whatever its case. A missing file is an error that wraps fs.ErrNotExist.
func (t *foldTree) readFile(rel string) ([]byte, error) {
	p, err := t.resolve(rel)
	if err != nil {
		return nil, err
	}
	return os.ReadFile(p)
}

// readFoldFile reads <root>/<rel> whatever the case of rel.
func readFoldFile(root, rel string) ([]byte, error) {
	return foldTreeOf(root).readFile(filepath.ToSlash(rel))
}

// foldMissing: the file is simply not there (not a clash, not a read error).
func foldMissing(err error) bool { return errors.Is(err, fs.ErrNotExist) }

// foldPath is the real path of <root>/<rel> whatever the case of rel, for a caller that opens or walks the path itself (a folder
// named by the game). What is not there, or is ambiguous, comes back as the plain join: the caller's open then fails and says so.
func foldPath(root, rel string) string {
	if p, err := foldTreeOf(root).resolve(filepath.ToSlash(rel)); err == nil {
		return p
	}
	return filepath.Join(root, filepath.FromSlash(rel))
}
