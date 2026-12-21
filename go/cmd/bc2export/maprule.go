package main

// The map definition, derived by rule from the game folder (bc2export all --level <folder>).
//
// Archive order: the load chain of the level's bundles comes from Dist/win32/package.mft. Each "BundleSource game:levels/<L>/<kind>-00.fbrb"
// is followed by its "BundleTarget" lines, in load order (package: = Package/, game: = Dist/win32/), for kind = level, terrain, ingame
// and loader. The order is
//
//	level chain, [extras before the overlay], overlay trio, [extras after the overlay], terrain chain, ingame chain, loader chain,
//	Package/vo, Dist/vo, vo/en of every layer of the level chain, streaming_sounds, then the sound-only archives (streaming_vo_en,
//	async/ondemand_sounds).
//
// The manifest names mp1_common/vo for the multiplayer maps while the Python export (and so the reference outputs) read
// Dist/win32/levels/mp_common/vo/en; the vo archives follow the Python choice: vo/en of each layer of the level chain.
// Names (level, terrain, weather prefix) are read from the level's own DBX references. maps/<folder>.json holds only real
// exceptions: archives the manifest does not name (Oasis) and the terrain layer -> decal names that cannot be matched by rule.

import (
	"embed"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"

	"bc2export/internal/dbx"
	"bc2export/internal/fbrb"
)

//go:embed maps/*.json
var mapFiles embed.FS

// layerDef is one source of archives: a levels/<name> folder (Package and Dist), or one of the shared singletons
// (overlay, vo, startup, streaming).
type layerDef struct {
	Name     string
	Archives []string // game-relative paths, in the map's archive order
}

type mapDef struct {
	Name       string // the level folder, lower case (also the name of the map's own layer)
	Level      string // e.g. MP_006CQ (case of the Levels/<L>.dbx entry)
	Terrain    string // e.g. MP_006
	Weather    string // e.g. weather/r_mp_06/
	MapFolders []string
	Order      []string
	SoundExtra []string
	Layers     []layerDef
	layerOf    map[string]string // archive path -> layer name

	// Exceptions (maps/<folder>.json); empty = rule / generic defaults.
	LayerDecals   map[string]string
	ControlLayers []string
	// Kept only so the step code compiles; the Python research values are gone, so these stay empty / nil.
	Expect          map[string]int
	SectionAMeaning string
	JoiningNote     string
	ContactExpected string
	WeatherNote     string
}

type mapExc struct {
	OrderExtra struct {
		BeforeOverlay []string `json:"before_overlay"`
		AfterOverlay  []string `json:"after_overlay"`
	} `json:"order_extra"`
	LayerDecals   map[string]string `json:"terrain_layer_decals"`
	ControlLayers []string          `json:"terrain_control_layers"`
}

// mapAliases are the old short names.
var mapAliases = map[string]string{"arica": "mp_006cq", "oasis": "bc1_oasis_cq"}

// mapFolder is the level folder a --level / --map argument names, lower case.
func mapFolder(arg string) string {
	a := strings.ToLower(arg)
	if f, ok := mapAliases[a]; ok {
		return f
	}
	return a
}

// parseManifest reads package.mft: bundle source (game-relative, lower case, e.g. levels/mp_006cq/level-00.fbrb) -> targets in order
// (game-relative paths of the archive files).
func parseManifest(b []byte) map[string][]string {
	out := map[string][]string{}
	re := regexp.MustCompile(`(?m)^(BundleSource|BundleTarget) +(game|package):(\S+)\s*$`)
	cur := ""
	for _, m := range re.FindAllStringSubmatch(string(b), -1) {
		if m[1] == "BundleSource" {
			if m[2] != "game" {
				cur = ""
				continue
			}
			cur = strings.ToLower(m[3])
			out[cur] = nil
			continue
		}
		if cur == "" {
			continue
		}
		pre := "Dist/win32/"
		if m[2] == "package" {
			pre = "Package/"
		}
		out[cur] = append(out[cur], pre+m[3])
	}
	return out
}

var layerRe = regexp.MustCompile(`^(?:Package|Dist/win32)/levels/([^/]+)/`)

// archiveLayer names the layer an archive belongs to.
func archiveLayer(rel string) string {
	if m := layerRe.FindStringSubmatch(rel); m != nil {
		return strings.ToLower(m[1])
	}
	base := rel[strings.LastIndex(rel, "/")+1:]
	switch {
	case strings.Contains(rel, "async/startup"):
		return "startup"
	case strings.Contains(rel, "ondemand_sounds") || strings.HasPrefix(base, "streaming_"):
		return "streaming"
	case strings.HasPrefix(base, "vo-"):
		return "vo"
	case strings.Contains(base, "overlay"):
		return "overlay"
	}
	return strings.TrimSuffix(base, ".fbrb")
}

// buildOrder derives the archive order of a level folder (see the file comment). exists says whether a game-relative file exists.
func buildOrder(folder string, mft map[string][]string, exists func(string) bool, exc *mapExc) (order, soundExtra []string, err error) {
	chain := func(kind string) []string {
		var out []string
		for _, t := range mft["levels/"+folder+"/"+kind+"-00.fbrb"] {
			if exists(t) {
				out = append(out, t)
			}
		}
		return out
	}
	level := chain("level")
	if len(level) == 0 {
		return nil, nil, fmt.Errorf("level folder %q: no level archive named by package.mft exists", folder)
	}
	keep := func(l []string) []string {
		var out []string
		for _, p := range l {
			if exists(p) {
				out = append(out, p)
			}
		}
		return out
	}
	order = append(order, level...)
	order = append(order, keep(exc.OrderExtra.BeforeOverlay)...)
	order = append(order, keep([]string{"Package/build_overlay-00.fbrb", "Dist/win32/overlay-00.fbrb", "Dist/win32/build_overlay-00.fbrb"})...)
	order = append(order, keep(exc.OrderExtra.AfterOverlay)...)
	for _, k := range []string{"terrain", "ingame", "loader"} {
		order = append(order, chain(k)...)
	}
	order = append(order, keep([]string{"Package/vo-00.fbrb", "Dist/win32/vo-00.fbrb"})...)
	seen := map[string]bool{}
	for _, p := range level {
		l := archiveLayer(p)
		if seen[l] {
			continue
		}
		seen[l] = true
		order = append(order, keep([]string{"Package/levels/" + l + "/vo/en-00.fbrb", "Dist/win32/levels/" + l + "/vo/en-00.fbrb"})...)
	}
	order = append(order, keep([]string{"Package/streaming_sounds-00.fbrb", "Dist/win32/streaming_sounds-00.fbrb"})...)
	soundExtra = keep([]string{"Package/streaming_vo_en-00.fbrb", "Dist/win32/streaming_vo_en-00.fbrb", "Package/async/ondemand_sounds-00.fbrb", "Dist/win32/async/ondemand_sounds-00.fbrb"})
	return order, soundExtra, nil
}

// groupLayers splits the archives (order, then sound extras) into layers, keeping the relative order inside each layer.
func groupLayers(all []string) ([]layerDef, map[string]string) {
	idx := map[string]int{}
	var layers []layerDef
	of := map[string]string{}
	for _, p := range all {
		l := archiveLayer(p)
		of[p] = l
		i, ok := idx[l]
		if !ok {
			i = len(layers)
			idx[l] = i
			layers = append(layers, layerDef{Name: l})
		}
		layers[i].Archives = append(layers[i].Archives, p)
	}
	return layers, of
}

var (
	mapCacheMu sync.Mutex
	mapCache   = map[string]*mapDef{}
	// theMap is the map of this process (the first one loaded); resolvers that have no store at hand use it.
	theMap *mapDef
)

// loadMap derives the definition of a level folder (or an alias); cached per process.
func loadMap(game, name string) (*mapDef, error) {
	folder := mapFolder(name)
	mapCacheMu.Lock()
	defer mapCacheMu.Unlock()
	if m, ok := mapCache[game+"|"+folder]; ok {
		return m, nil
	}
	mb, err := os.ReadFile(filepath.Join(game, "Dist", "win32", "package.mft"))
	if err != nil {
		return nil, err
	}
	exc := &mapExc{}
	if b, err := mapFiles.ReadFile("maps/" + folder + ".json"); err == nil {
		if err := json.Unmarshal(b, exc); err != nil {
			return nil, fmt.Errorf("maps/%s.json: %w", folder, err)
		}
	}
	exists := func(rel string) bool {
		_, err := os.Stat(filepath.Join(game, filepath.FromSlash(rel)))
		return err == nil
	}
	order, extra, err := buildOrder(folder, parseManifest(mb), exists, exc)
	if err != nil {
		return nil, err
	}
	m := &mapDef{Name: folder, Order: order, SoundExtra: extra, LayerDecals: exc.LayerDecals, ControlLayers: exc.ControlLayers}
	m.Layers, m.layerOf = groupLayers(append(append([]string{}, order...), extra...))
	if err := deriveNames(game, m); err != nil {
		return nil, err
	}
	mapCache[game+"|"+folder] = m
	if theMap == nil {
		theMap = m
	}
	return m, nil
}

// deriveNames reads the level's own DBX: Levels/<L>.dbx names the terrain (Terrains/<T>/...) and the weather (Weather/<w>/...)
// through its references; the case comes from the archive entry names.
func deriveNames(game string, m *mapDef) error {
	want := "levels/" + m.Name + ".dbx"
	terrainDirs := map[string]string{} // lower -> case of the Terrains/<T>/ folder in the archives
	var levelData []byte
	for _, rel := range m.Order {
		a, err := fbrb.Open(filepath.Join(game, filepath.FromSlash(rel)))
		if err != nil {
			return err
		}
		for i := range a.Entries {
			e := &a.Entries[i]
			if !e.Live() {
				continue
			}
			low := strings.ToLower(e.Name)
			if low == want && levelData == nil {
				m.Level = e.Name[len("Levels/") : len(e.Name)-len(".dbx")]
				d, err := pool.read(a, e)
				if err != nil {
					return err
				}
				levelData = d
			}
			if strings.HasPrefix(low, "terrains/") && strings.HasSuffix(low, ".dbx") { // the terrain partition Terrains/<T>/<T>.dbx
				if p := strings.Split(e.Name, "/"); len(p) == 3 && strings.EqualFold(p[1], p[2][:len(p[2])-4]) {
					if _, ok := terrainDirs[strings.ToLower(p[1])]; !ok {
						terrainDirs[strings.ToLower(p[1])] = p[1]
					}
				}
			}
		}
	}
	if levelData == nil {
		return fmt.Errorf("%s: no entry in the archives", want)
	}
	root, err := dbx.Parse(levelData)
	if err != nil {
		return fmt.Errorf("%s: %w", want, err)
	}
	var terrains, weathers []string
	for _, r := range dbx.References(root) {
		switch {
		case strings.HasPrefix(r, "terrains/"):
			// the terrain itself is the partition Terrains/<T>/<T> (props of other terrains are referenced too)
			if p := strings.Split(r[9:], "/"); len(p) == 2 && p[0] == p[1] && terrainDirs[p[0]] != "" {
				terrains = appendUnique(terrains, terrainDirs[p[0]])
			}
		case strings.HasPrefix(r, "weather/"):
			if parts := strings.SplitN(r, "/", 3); len(parts) == 3 {
				weathers = appendUnique(weathers, parts[0]+"/"+parts[1]+"/")
			}
		}
	}
	sort.Strings(terrains)
	switch len(terrains) {
	case 0:
		return fmt.Errorf("%s names no terrain that exists in the archives", want)
	case 1:
	default:
		fmt.Printf("map %s: the level names several terrains %v, using %s\n", m.Name, terrains, terrains[0])
	}
	m.Terrain = terrains[0]
	if len(weathers) > 0 {
		if len(weathers) > 1 {
			fmt.Printf("map %s: the level names several weather folders %v, using %s\n", m.Name, weathers, weathers[0])
		}
		m.Weather = weathers[0]
	}
	m.MapFolders = []string{"levels/" + strings.ToLower(m.Level) + "/", "terrains/" + strings.ToLower(m.Terrain) + "/"}
	return nil
}

func appendUnique(l []string, s string) []string {
	for _, x := range l {
		if x == s {
			return l
		}
	}
	return append(l, s)
}
