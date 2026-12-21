package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"bc2export/internal/dbx"
	"bc2export/internal/fbrb"
)

var (
	badChars = regexp.MustCompile(`[<>:"|?*\x00-\x1f]`)
	reserved = regexp.MustCompile(`(?i)^(con|prn|aux|nul|com\d|lpt\d)(\..*)?$`)
)

// safeRel turns a game path into a relative path usable on Windows (common.safe_rel).
func safeRel(gamePath string) string {
	var parts []string
	for _, p := range strings.Split(strings.ReplaceAll(gamePath, "\\", "/"), "/") {
		if p == "" {
			continue
		}
		p = strings.TrimRight(badChars.ReplaceAllString(p, "_"), " .")
		if p == "" {
			p = "_"
		}
		if reserved.MatchString(p) {
			p += "_"
		}
		parts = append(parts, p)
	}
	return strings.Join(parts, "/")
}

// treeRel is safeRel for the files of an export tree (raw/, dbx/, textures/, meshes/, anim/, physics/, misc/, ...): every directory
// of the path is in lower case, the file name keeps the case of the archive entry. The game names one folder in several cases
// ("Levels" and "levels"); without this the tree holds both on a case-sensitive file system (Linux) and which one a file lands in
// depends on the write order on Windows. What is written and what is read back by an archive name go through here and agree on every
// system; a reference of the game by its own case is looked up with foldtree.go. Names that carry meaning in the output (the
// sound/wav/Sound/ prefix the sound packs cut off) use safeRel.
func treeRel(gamePath string) string {
	parts := strings.Split(safeRel(gamePath), "/")
	for i := 0; i < len(parts)-1; i++ {
		parts[i] = strings.ToLower(parts[i])
	}
	return strings.Join(parts, "/")
}

type writer struct {
	root string
	mu   sync.Mutex
	dirs map[string]bool
}

func (w *writer) write(rel string, data []byte) error {
	path := filepath.Join(w.root, filepath.FromSlash(rel))
	dir := filepath.Dir(path)
	w.mu.Lock()
	made := w.dirs[dir]
	w.mu.Unlock()
	if !made {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
		w.mu.Lock()
		w.dirs[dir] = true
		w.mu.Unlock()
	}
	return os.WriteFile(path, data, 0o644)
}

type winner struct {
	arc   int
	entry int
}

func runExport(game, mapName, out string, workers int) error {
	start := time.Now()
	m, err := loadMap(game, mapName)
	if err != nil {
		return err
	}
	if workers <= 0 {
		workers = runtime.NumCPU()
	}
	outAbs, err := filepath.Abs(out)
	if err != nil {
		return err
	}
	all := append(append([]string{}, m.Order...), m.SoundExtra...)
	archives := make([]*fbrb.Archive, len(all))
	errs := make([]error, len(all))
	var wg sync.WaitGroup
	for i, rel := range all {
		wg.Add(1)
		go func() {
			defer wg.Done()
			archives[i], errs[i] = fbrb.Open(filepath.Join(game, filepath.FromSlash(rel)))
		}()
	}
	wg.Wait()
	for _, e := range errs {
		if e != nil {
			return e
		}
	}
	// First live entry in archive order wins (casefolded name).
	win := map[string]winner{}
	tomb := 0
	for ai, a := range archives {
		for ei := range a.Entries {
			e := &a.Entries[ei]
			if !e.Live() {
				tomb++
				continue
			}
			k := strings.ToLower(e.Name)
			if _, ok := win[k]; !ok {
				win[k] = winner{ai, ei}
			}
		}
	}
	perArc := make([][]int, len(archives))
	for _, w := range win {
		perArc[w.arc] = append(perArc[w.arc], w.entry)
	}

	wr := &writer{root: outAbs, dirs: map[string]bool{}}
	// per entry of every archive: bit 1 = written to raw/, bit 2 = a dbx/ JSON written (read by the catalogue)
	flags := make([][]uint8, len(archives))
	for i, a := range archives {
		flags[i] = make([]uint8, len(a.Entries))
	}
	var (
		copied, failed, dbxOK, dbxFail atomic.Int64
		refMu                          sync.Mutex
		refs                           = map[string][]string{}
		errMu                          sync.Mutex
		errList                        []string
	)
	logErr := func(s string) {
		errMu.Lock()
		if len(errList) < 50 {
			errList = append(errList, s)
		}
		errMu.Unlock()
	}
	for ai, a := range archives {
		list := perArc[ai]
		if len(list) == 0 {
			continue
		}
		sort.Slice(list, func(i, j int) bool { return a.Entries[list[i]].Offset < a.Entries[list[j]].Offset })
		// Partial mode: the archives of the map are opened through the shared pool, which keeps them for the later steps within its budget (rawpool.go).
		pooled := !fullMode && ai < len(m.Order)
		var pl *fbrb.Payload
		var err error
		if pooled {
			pl, err = pool.get(a)
		} else {
			pl, err = a.OpenPayload()
		}
		if err != nil {
			return err
		}
		next := atomic.Int64{}
		var wg sync.WaitGroup
		for w := 0; w < workers; w++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				var buf []byte
				for {
					i := int(next.Add(1)) - 1
					if i >= len(list) {
						return
					}
					e := &a.Entries[list[i]]
					data, err := pl.Read(e)
					if err != nil {
						failed.Add(1)
						logErr(fmt.Sprintf("%s %s: %v", all[ai], e.Name, err))
						continue
					}
					if fullMode || rawKept(m, e.Name, e.Type, data) {
						if err := wr.write("raw/"+treeRel(e.Name), data); err != nil {
							failed.Add(1)
							logErr(fmt.Sprintf("%s %s: %v", all[ai], e.Name, err))
							continue
						}
						flags[ai][list[i]] |= 1
						copied.Add(1)
					}
					if len(data) < 8 || string(data[:8]) != "{binary}" {
						continue
					}
					root, err := dbx.Parse(data)
					if err != nil {
						dbxFail.Add(1)
						logErr(fmt.Sprintf("%s %s: DBX parse: %v", all[ai], e.Name, err))
						continue
					}
					buf = dbx.AppendJSON(buf[:0], root, e.Name, all[ai])
					if err := wr.write("dbx/"+treeRel(e.Name)+".json", buf); err != nil {
						dbxFail.Add(1)
						logErr(fmt.Sprintf("%s %s: %v", all[ai], e.Name, err))
						continue
					}
					flags[ai][list[i]] |= 2
					dbxOK.Add(1)
					r := dbx.References(root)
					refMu.Lock()
					refs[strings.ToLower(e.Name)] = r
					refMu.Unlock()
				}
			}()
		}
		wg.Wait()
		if !pooled {
			pl.Close()
		}
		fmt.Printf("  %-60s %6d winners\n", all[ai], len(list))
	}

	if err := writeCatalogue(wr, m, all, archives, win, flags); err != nil {
		return err
	}

	// Reachability from the level file through DBX references (_status/closure.json).
	startName := strings.ToLower("Levels/" + m.Level)
	seen := map[string]bool{}
	missing := map[string]string{}
	todo := []string{startName}
	for len(todo) > 0 {
		p := todo[len(todo)-1]
		todo = todo[:len(todo)-1]
		if seen[p] {
			continue
		}
		seen[p] = true
		r, ok := refs[p+".dbx"]
		if !ok {
			missing[p] = "no binary DBX with this name in the export's archives"
			continue
		}
		todo = append(todo, r...)
	}
	reached := []string{}
	for p := range seen {
		if _, miss := missing[p]; !miss {
			reached = append(reached, p)
		}
	}
	sort.Strings(reached)
	cl, _ := json.Marshal(map[string]any{"start": startName, "reached": reached, "unresolved": missing})
	if err := wr.write("_status/closure.json", cl); err != nil {
		return err
	}
	fmt.Printf("raw copied %d winners, %d tombstones skipped, %d failed; dbx %d ok, %d failed; reachable %d, unresolved %d; %.1fs\n",
		copied.Load(), tomb, failed.Load(), dbxOK.Load(), dbxFail.Load(), len(reached), len(missing), time.Since(start).Seconds())
	for _, s := range errList {
		fmt.Println("  FAIL", s)
	}
	if failed.Load() > 0 || dbxFail.Load() > 0 {
		return fmt.Errorf("some entries failed")
	}
	return nil
}
