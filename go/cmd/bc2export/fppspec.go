package main

// `bc2export fpp`: the first-person weapon packs (port of scripts/build-fpp-weapon.js + its embedded Python, group 3 of
// the step-5 plan). This file: the per-weapon facts. They come from weapons/fpp-weapon-pins.json (embedded copy
// of the engine's scripts/fpp-weapon-pins.json, 58 weapons + 28 zoom-clip sets; --repo reads the engine's file instead) and from fpp_hand.json (the 10 hand-pinned weapons of the
// JS table WEAPONS: M60, HK416, AKS-74u, Grach, knife, grenade, defibrillator, C4, detonator, motion sensor, copied
// from scripts/build-fpp-weapon.js). Paths in both start with $EXPORT/ (the old export tree; only the game path inside it
// is used) or $WEAPON_DIR/ (the archive file name). Nothing under $EXPORT is read, and the
// bytes / sha256 / payloadTotal / resources fields of the engine file are ignored (no game file is compared with a pin).
// The PKM base pack (ru_lmg_pkm) is an 11th row of fpp_hand.json: the engine's tables never had one (its pack was the hand-made
// T02b research conversion the JS builder was ported from, served from artifacts/), so the manifest row names no fpp archive.

import (
	"embed"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

//go:embed fpp_hand.json
var fppHandJSON []byte

// The engine's weapon tables (copies of the earlier browser prototype): rows, clip lists and texture lists.
// The bytes / sha256 / payloadTotal fields in them are not read.
//
//go:embed weapons/weapon-manifest.json weapons/fpp-weapon-pins.json weapons/weapon-source-pins.json
var weaponsFS embed.FS

// weaponsFile is <repo>/scripts/<name> when --repo is given (development override), else the embedded copy.
func weaponsFile(repo, name string) ([]byte, error) {
	if repo == "" {
		return weaponsFS.ReadFile("weapons/" + name)
	}
	b, err := os.ReadFile(filepath.Join(repo, "scripts", name))
	if err != nil {
		return nil, fmt.Errorf("%w (--repo names a folder with an older checkout; without --repo the embedded copy is used)", err)
	}
	return b, nil
}

// fppPin names an input of the old export tree ($EXPORT/...); only the path is used.
type fppPin struct {
	Path string `json:"path"`
}

type fppMeshRef struct {
	Set  string `json:"set"`
	Data string `json:"data"`
}

type fppJSONClip struct {
	Key  string `json:"key"`
	Path string `json:"path"`
}

type fppSpec struct {
	ID      string
	Archive struct {
		Path string `json:"path"`
	} `json:"archive"`
	MeshArchive  string       `json:"meshArchive"` // optional: Package/async/weapon archive file (a name) or Dist/win32 archive path (contains "/", Thompson mesh in levels/mp_common) adding the entries the main archive lacks
	DbxPins      []fppPin     `json:"dbxPins"`
	MeshGlb      *fppPin      `json:"meshGlb"`
	Arms         string       `json:"arms"`
	ClipDir      string       `json:"clipDir"`
	Clips        [][]string   `json:"clips"`
	Mesh         *fppMeshRef  `json:"mesh"`
	ExtraMeshes  []fppMeshRef `json:"extraMeshes"`
	ExpectWeapon *struct {
		TotalTriangles int `json:"total_triangles"`
		Subsets        int `json:"subsets"`
	} `json:"expectWeapon"`
	HipTolerance    float64       `json:"hipTolerance"`
	HipExempt       []string      `json:"hipExempt"`
	Gadget          bool          `json:"gadget"`
	ClipsOnly       bool          `json:"clipsOnly"`
	MultiBoneWeapon bool          `json:"multiBoneWeapon"`
	MaxFrames       int           `json:"maxFrames"`
	JSONClips       []fppJSONClip `json:"jsonClips"`
}

func fppBase(p string) string { return p[strings.LastIndex(p, "/")+1:] }

// archiveName is the archive file name ("ul_rif_hk416-00.fbrb").
func (w *fppSpec) archiveName() string { return fppBase(w.Archive.Path) }

// firingDbx is the game path (no .json) of the weapon's Firing dbx: the first pinned dbx whose name ends _firing / _firingauto.
func (w *fppSpec) firingDbx() string {
	for _, p := range w.DbxPins {
		l := strings.ToLower(p.Path)
		if strings.HasSuffix(l, "_firing.dbx.json") || strings.HasSuffix(l, "_firingauto.dbx.json") {
			return strings.TrimSuffix(strings.TrimPrefix(p.Path, "$EXPORT/dbx/"), ".json")
		}
	}
	return ""
}

// glbStem is the game path of the mesh set a meshGlb pin names ("Objects/.../Knife_Mesh").
func (w *fppSpec) glbStem() string {
	return strings.TrimSuffix(strings.TrimPrefix(w.MeshGlb.Path, "$EXPORT/meshes/"), ".glb")
}

// scopedBase is the base weapon id of a zoom-clip set ("bu_lmg_m60_scoped" -> "bu_lmg_m60").
func fppBaseID(id string) string { return strings.TrimSuffix(id, "_scoped") }

// outDir is the folder below the data root, provName the PROVENANCE file below common/.
func (w *fppSpec) outDir() string {
	if w.ClipsOnly {
		return "common/fpp-optics/scoped/" + fppBaseID(w.ID)
	}
	return "common/fpp/" + w.ID
}

func (w *fppSpec) provName() string {
	if w.ClipsOnly {
		return "PROVENANCE-fpp-optic-scoped-" + fppBaseID(w.ID) + ".md"
	}
	return "PROVENANCE-fpp-" + w.ID + ".md"
}

// loadFppSpecs reads the hand table and fpp-weapon-pins.json (embedded; <repo>/scripts/ when repo is given); ids sorted.
func loadFppSpecs(repo string) (map[string]*fppSpec, []string, error) {
	out := map[string]*fppSpec{}
	add := func(raw []byte, from string) error {
		var m map[string]json.RawMessage
		if err := json.Unmarshal(raw, &m); err != nil {
			return fmt.Errorf("%s: %w", from, err)
		}
		for id, r := range m {
			w := &fppSpec{ID: id}
			if err := json.Unmarshal(r, w); err != nil {
				return fmt.Errorf("%s %s: %w", from, id, err)
			}
			if w.MaxFrames == 0 {
				return fmt.Errorf("%s %s: no maxFrames", from, id)
			}
			out[id] = w
		}
		return nil
	}
	if err := add(fppHandJSON, "fpp_hand.json"); err != nil {
		return nil, nil, err
	}
	pins, err := weaponsFile(repo, "fpp-weapon-pins.json")
	if err != nil {
		return nil, nil, fmt.Errorf("weapon pins: %w", err)
	}
	if err := add(pins, "fpp-weapon-pins.json"); err != nil {
		return nil, nil, err
	}
	ids := make([]string, 0, len(out))
	for id := range out {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return out, ids, nil
}

var fppIDRe = regexp.MustCompile(`^[a-z0-9_\-]+$`)

// fppSelect resolves --weapon (comma list; empty = every spec).
func fppSelect(specs map[string]*fppSpec, all []string, want string) ([]string, error) {
	if strings.TrimSpace(want) == "" {
		return all, nil
	}
	var out []string
	for _, id := range strings.Split(want, ",") {
		id = strings.TrimSpace(id)
		if !fppIDRe.MatchString(id) || specs[id] == nil {
			return nil, fmt.Errorf("unknown weapon %q", id)
		}
		out = append(out, id)
	}
	return out, nil
}

// fppExtraIDs are the ids scripts/data-build.json adds to the manifest's rows (entry fppw-{{id}}: extraIds).
var fppExtraIDs = []string{"knife", "grenade", "defibrillator", "c4_explosives", "c4_detonator", "motionsensor", "mortarstrike", "ul_rgl_hk416", "bu_rgl_f2000", "ru_rgl_gp30", "mec_rgl_m203", "bu_rgl_an94abakan", "bu_rgl_m16a2", "ammobox", "medkit", "powertool", "at_mine", "us_rgl_xm320"}

// fppPkmID is the base weapon whose manifest row names no fpp archive (its spec is a row of fpp_hand.json).
const fppPkmID = "ru_lmg_pkm"

// fppDefaultIDs is what `fpp` without --weapon builds, the weapon-ids list of the data build: the PKM, every manifest row with an
// fpp archive + fppExtraIDs + the zoom-clip set of every scopedPair row.
// Pins of ids outside that list (stale entries such as bu_shg_usas12) are not built.
func fppDefaultIDs(repo string, specs map[string]*fppSpec) ([]string, error) {
	raw, err := weaponsFile(repo, "weapon-manifest.json")
	if err != nil {
		return nil, fmt.Errorf("weapon manifest: %w", err)
	}
	var m struct {
		Weapons []struct {
			ID  string `json:"id"`
			Fpp *struct {
				Archive    string `json:"archive"`
				ScopedPair bool   `json:"scopedPair"`
			} `json:"fpp"`
		} `json:"weapons"`
	}
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	var out []string
	add := func(id string) {
		if !seen[id] && specs[id] != nil {
			seen[id] = true
			out = append(out, id)
		}
	}
	for _, r := range m.Weapons {
		if r.Fpp != nil && r.Fpp.Archive != "" {
			add(r.ID)
		}
	}
	add(fppPkmID)
	for _, id := range fppExtraIDs {
		add(id)
	}
	for _, r := range m.Weapons {
		if r.Fpp != nil && r.Fpp.ScopedPair {
			add(r.ID + "_scoped")
		}
	}
	sort.Strings(out)
	return out, nil
}
