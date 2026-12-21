package main

// Step 5, group 2: the world chain, game archives -> <data root>/<map>/world/. Each tool of the earlier browser prototype is one entry
// of worldTools; --only picks by name.

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type worldCtx struct {
	game, mapName, root string // root = <data root>/<map>/world
	st                  *store
	tmp                 string
	fe                  string // --fe: a finished export tree of this map, read only ("" = export into tmp)
	haveDbx, haveTerrain bool
	haveObjects          bool
	dbxCache            map[string]any
	stx                 *store
	pack                string // --world-pack: folder with the world.json / world.bin the game reads (objects-orig)
}

type worldTool struct {
	name string
	run  func(c *worldCtx) error
}

var worldTools = []worldTool{
	{"gadgets", worldGadgets},
	{"soldiers", worldSoldiers},
	{"terrain", worldTerrain},
	{"placement_sets", worldPlacementSets},
	{"effects", worldEffects},
	{"weapons", worldWeapons},
	{"objects", worldObjects},
	{"hand-models", worldHandModels},  // only when named in --only
	{"objects-orig", worldObjectsOrig}, // only when named in --only (needs --world-pack)
	{"visual-mods", worldVisualMods},   // only when named in --only (needs --fe; --world-pack for the coverage)
	{"irradiance", worldIrradiance},    // only when named in --only (needs --fe)
}

// worldNamedOnly are the tools a run without --only leaves out.
func worldNamedOnly(name string) bool {
	return name == "hand-models" || name == "objects-orig" || name == "visual-mods" || name == "irradiance"
}

func worldFolder(out, mapName string) string {
	return filepath.Join(out, strings.ToLower(mapName), "world")
}

func runWorld(game, mapName, out, only, fe, pack string) error {
	want := map[string]bool{}
	for _, n := range strings.Split(only, ",") {
		if n = strings.TrimSpace(n); n != "" {
			want[n] = true
		}
	}
	for n := range want {
		ok := false
		for _, t := range worldTools {
			ok = ok || t.name == n
		}
		if !ok {
			return fmt.Errorf("world: unknown tool %q", n)
		}
	}
	m, err := loadMap(game, mapName)
	if err != nil {
		return err
	}
	tmp, err := os.MkdirTemp("", "bc2world")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	st, err := openStore(game, tmp, m)
	if err != nil {
		return err
	}
	c := &worldCtx{game: game, mapName: mapName, root: worldFolder(out, mapName), st: st, tmp: tmp, pack: pack}
	if fe != "" {
		if miss := feTreeMissing(fe, feWorldMarkers); miss == "" {
			c.fe, c.haveDbx, c.haveTerrain, c.haveObjects = fe, true, true, true
			fmt.Printf("world: export tree %s reused\n", fe)
		} else {
			fmt.Printf("world: export tree %s has no %s, exporting into a scratch folder\n", fe, miss)
		}
	}
	if err := os.MkdirAll(c.root, 0o755); err != nil {
		return err
	}
	for _, t := range worldTools {
		if (len(want) > 0 && !want[t.name]) || (len(want) == 0 && worldNamedOnly(t.name)) {
			continue
		}
		began := time.Now()
		if err := t.run(c); err != nil {
			return fmt.Errorf("world %s: %w", t.name, err)
		}
		fmt.Printf("world %s: %.1fs\n", t.name, time.Since(began).Seconds())
	}
	return nil
}
