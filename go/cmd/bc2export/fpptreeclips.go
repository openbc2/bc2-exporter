package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Index the async weapon archives in game lookup order, including resources
// whose DBX is in the map store but whose payload is only in a weapon bundle.
func openAnimWeaponStore(game, root string) (*store, error) {
	var order []string
	for _, dir := range []string{"Dist/win32/async/weapon", "Package/async/weapon"} {
		entries, err := os.ReadDir(filepath.Join(game, filepath.FromSlash(dir)))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		for _, e := range entries {
			if !e.IsDir() && strings.HasSuffix(strings.ToLower(e.Name()), ".fbrb") {
				order = append(order, dir+"/"+e.Name())
			}
		}
	}
	return openStore(game, root, &mapDef{Order: order})
}

func fppClipPathKey(name string) string {
	return strings.TrimSuffix(strings.ToLower(strings.TrimPrefix(name, "?")), ".res")
}

// Match the normal player export's weapon and sprint packs by game path.
func fppPackedClipPaths(repo string) (map[string]bool, error) {
	specs, _, err := loadFppSpecs(repo)
	if err != nil {
		return nil, err
	}
	ids, err := fppDefaultIDs(repo, specs)
	if err != nil {
		return nil, err
	}
	have := map[string]bool{}
	for _, id := range ids {
		w := specs[id]
		for _, name := range fppClipNames(w) {
			have[fppClipPathKey(name)] = true
		}
		for _, clip := range w.JSONClips {
			name := strings.TrimSuffix(strings.TrimPrefix(clip.Path, "$EXPORT/anim/"), ".json")
			have[fppClipPathKey(name)] = true
		}
	}
	var sprint spData
	if err := json.Unmarshal(fppSprintJSON, &sprint); err != nil {
		return nil, err
	}
	for _, group := range [][]spRes{
		{sprint.Target}, sprint.Deltas, sprint.DeltasHgr, sprint.Moves,
		fppSprintCameraMoves, fppSprintJumpMoves, fppSprintRandomMoves,
	} {
		for _, clip := range group {
			have[fppClipPathKey(clip.Name)] = true
		}
	}
	return have, nil
}

func (a *arCtx) fppTrees() []*arTree {
	var trees []*arTree
	seen := map[string]bool{}
	for _, st := range []*store{a.ms, a.ws} {
		for _, e := range st.all {
			name := strings.TrimSuffix(e.Name, ".dbx")
			key := strings.ToLower(name)
			if arTreeWanted(e) && arKind(name) == "1p" && !seen[key] {
				seen[key] = true
				t, err := a.tree(name)
				if err != nil {
					// The catalogue omits these trees as well.
					fmt.Printf("  warning: fpp tree %s: %v\n", name, err)
					continue
				}
				trees = append(trees, t)
			}
		}
	}
	for _, t := range trees {
		key := strings.ToLower(t.base)
		if key != "" && !seen[key] {
			seen[key] = true
			if base, err := a.tree(t.base); err == nil {
				trees = append(trees, base)
			}
		}
	}
	return trees
}

// Include replacements and base controls named by the catalogue alongside the
// resolved controls. Keep the node numbers for the provenance table.
func fppTreeClipRefs(trees []*arTree) map[string]map[int]bool {
	refs := map[string]map[int]bool{}
	add := func(name string, node int) {
		key := fppClipPathKey(name)
		if key == "" {
			return
		}
		if refs[key] == nil {
			refs[key] = map[int]bool{}
		}
		if node >= 0 {
			refs[key][node] = true
		}
	}
	for _, t := range trees {
		for _, c := range t.controls {
			add(c.clip, c.node)
		}
		for _, c := range t.aim {
			name, _ := c["animation"].(string)
			add(name, -1)
		}
		for _, name := range t.replacement {
			add(name, -1)
		}
	}
	return refs
}

func fppAdditionalTreeClips(refs map[string]map[int]bool, have map[string]bool, info func(string) *entryInfo) (clips []zfRes, skipped []string) {
	paths := make([]string, 0, len(refs))
	for path := range refs {
		if !have[path] {
			paths = append(paths, path)
		}
	}
	sort.Strings(paths)
	for _, path := range paths {
		e := info(path + ".res")
		if e == nil {
			skipped = append(skipped, path+" (no resource in the map or weapon archives)")
			continue
		}
		if e.Type != "GrannyAnimation" && e.Type != "DeltaAnimation" {
			skipped = append(skipped, e.Name+" (unsupported pose resource type "+e.Type+")")
			continue
		}
		r := zfRes{Name: e.Name, Delta: e.Type == "DeltaAnimation"}
		for node := range refs[path] {
			r.Nodes = append(r.Nodes, node)
		}
		sort.Ints(r.Nodes)
		clips = append(clips, r)
	}
	return clips, skipped
}
