package main

// After a full player run the export tree <out>/fe/<map> is working material: the steps read it, the game does not. The game page
// reads three places of it (the earlier browser prototype's data-route rules with root 'export'):
//   /map/world/normals/<f>  -> textures/Textures/_ATLAS/<f>
//   /map/decals/<f>         -> textures/Textures/Decals/<f>
//   /map/sounds/extra/<f>   -> sound/wav/Sound/<dir>/<f>   (four reload folders + the glass breaks)
// playerTrim deletes everything else below fe/<map> (Arica: 1.5 GB of the 2.0 GB a player would keep). The Rust game / server
// readers below the first block are kept too (list at the end of playerKeepExport). Not done with --dev, --only,
// --from or --keep-export: our own data folder keeps the whole tree (the Node fact tools and later partial runs read it).

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// playerKeepExport: path prefixes below fe/<map> the game page reads (lower case, forward slashes).
var playerKeepExport = []string{
	"textures/textures/_atlas/",
	"textures/textures/decals/",
	"sound/wav/sound/weapons/handheld/ru_lmg_pkm/",
	"sound/wav/sound/weapons/handheld/bu_lmg_m60/",
	"sound/wav/sound/weapons/handheld/ul_rif_hk416/",
	"sound/wav/sound/weapons/handheld/ru_hg_mp443grach/",
	"sound/wav/sound/maoism/generic_materials/glass/",
	// what the Rust game and server read (OpenBC2, docs/wip/w159-release-data-map.md set A table):
	"dbx/",                                  // cameras.rs:94,143, fx.rs:1639, spawn_points.rs:41, game_tips.rs:39, screen_fx.rs:206,497
	"textures/menu/",                        // apt.rs:732,735,1343 (the menu movies' textures)
	"textures/textures/ui/",                 // screen_fx.rs:504
	"textures/textures/terrainquadbrushes/", // craters.rs:51
	"misc/swf/menu/",                        // apt.rs:1343
	"terrain/heights/",                      // map.rs:155
}

func playerKept(rel string) bool {
	rel = strings.ToLower(filepath.ToSlash(rel))
	for _, p := range playerKeepExport {
		if strings.HasPrefix(rel, p) {
			return true
		}
	}
	return false
}

// trimPath holds the path as passed to the exporter and through any symlinks or junctions.
type trimPath struct{ abs, real string }

func resolveTrimPath(dir string) (trimPath, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return trimPath{}, err
	}
	real, err := playerRealPath(abs)
	if os.IsNotExist(err) {
		real = abs
	} else if err != nil {
		return trimPath{}, err
	}
	return trimPath{abs, real}, nil
}

func trimContains(parent, child string) bool {
	if runtime.GOOS == "darwin" {
		// Treat case variants conservatively on case-insensitive macOS volumes.
		parent, child = strings.ToLower(parent), strings.ToLower(child)
	}
	rel, err := filepath.Rel(parent, child)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func (p trimPath) contains(other trimPath) bool {
	return trimContains(p.abs, other.abs) || trimContains(p.real, other.real)
}

// playerTrim removes unused files and empty folders below fe/<map>, skipping set B. Returns files and bytes removed.
func playerTrim(out, mapID string, rust trimPath, keep func(string) bool) (int, int64, error) {
	root := filepath.Join(out, "fe", mapID)
	if _, err := os.Stat(root); err != nil {
		return 0, 0, nil
	}
	resolved, err := resolveTrimPath(root)
	if err != nil {
		return 0, 0, err
	}
	var n int
	var bytes int64
	var dirs []string
	err = filepath.WalkDir(resolved.abs, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(resolved.abs, p)
		if err != nil {
			return err
		}
		entry := trimPath{p, filepath.Join(resolved.real, rel)}
		if rust.contains(entry) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			dirs = append(dirs, p)
			return nil
		}
		// WalkDir does not follow directory symlinks. Keep one if set B is reached through it.
		if entry.contains(rust) || keep(rel) {
			return nil
		}
		if info, e := d.Info(); e == nil {
			bytes += info.Size()
		}
		n++
		return os.Remove(p)
	})
	if err != nil {
		return n, bytes, err
	}
	for i := len(dirs) - 1; i > 0; i-- { // deepest first; a folder that still holds a kept file stays (Remove fails on it)
		os.Remove(dirs[i])
	}
	return n, bytes, nil
}

func playerTrimAll(out, rustOut string, sel []playerStep) error {
	rust, err := resolveTrimPath(rustOut)
	if err != nil {
		return fmt.Errorf("player: resolving set B folder: %w", err)
	}
	seen := map[string]bool{}
	for _, s := range sel {
		if s.mapID == "common" || seen[s.mapID] {
			continue
		}
		seen[s.mapID] = true
		n, b, err := playerTrim(out, s.mapID, rust, playerKept)
		if err != nil {
			return fmt.Errorf("player: trimming fe/%s: %w", s.mapID, err)
		}
		if n > 0 {
			fmt.Printf("== trimmed fe/%s: %d working files, %.0f MB (the game reads only normals, decals and a few sounds from it; --keep-export keeps them)\n", s.mapID, n, float64(b)/1e6)
		}
	}
	return nil
}

// Keep the level DBX and its blueprint dependencies for a later standalone
// Rush run. Shader/material output in this helper tree is working data.
func playerTrimHelpers(out, rustOut string) error {
	rust, err := resolveTrimPath(rustOut)
	if err != nil {
		return fmt.Errorf("player: resolving set B folder: %w", err)
	}
	n, _, err := playerTrim(out, "mp_006", rust, func(rel string) bool {
		return strings.HasPrefix(strings.ToLower(filepath.ToSlash(rel)), "dbx/")
	})
	if err != nil {
		return fmt.Errorf("player: trimming fe/mp_006: %w", err)
	}
	if n > 0 {
		fmt.Printf("== trimmed fe/mp_006: %d working files, kept DBX for Rush\n", n)
	}
	return nil
}
