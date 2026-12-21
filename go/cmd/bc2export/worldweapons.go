package main

// Port of the earlier browser prototype: third-person weapon models -> common/weapons.json, common/weapons.bin, common/weapon_textures/.
// The README invocation reads three exports (arica, oasis, mp_004); here each one is made in a scratch folder from the game archives
// (dbx, anim, materials.json by the in-process steps; meshes and textures per use, from the archives).
// Inputs that are not in the game folder: weaponmat.json (flag --t2-weapons, optional override), the shader dump folders (--shader-dump, optional override), the replays (--replay).

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"

	"bc2export/internal/itexture"
)

var weaponMaps = []string{"arica", "oasis", "mp_004"}

const (
	wAttachBone = "jntWpn_1"
	wSkeleton1  = "anim/Characters/Skeletons/ske01.json"
	wWeaponDir  = "Objects/Weapons"
	wPoseDir    = "anim/Animations/Weapons/Handheld"
)

var (
	wNotHeld       = map[string]bool{"wcMortarStrike": true, "wcC4": true, "wcATMine": true, "wcHgr": true, "wcKnife": true, "wcNone": true, "wcUgl": true}
	wAnimSets      = map[string]string{"wabsRif": "Rif", "wabsShg": "Rif", "wabsHg": "Hg", "wabsAT": "AT", "wabsHgr": "Hgr"}
	wAnimChosen    = map[string]string{"mec_at_carlgustaf": "Rif"}
	wGripSets      = map[string]bool{"Rif": true, "Hg": true, "AT": true}
	wElbowFromClip = map[string]bool{"Hg": true, "AT": true}
	wVariantFile   = regexp.MustCompile(`(?i)_(Kobra|Scoped?|Assault|FRAG|Slug)(_|$)`)
	wPoseRef       = regexp.MustCompile(`(?i)animations/weapons/handheld/([a-z0-9_/\-]+?)/3p/handsikpose/`)
	wTreeFile      = regexp.MustCompile(`(?i)animtree_?3p\.dbx\.json$`)
)

type wHandMesh struct {
	slot                           int
	name, mesh, folder, clipSet string
}

var wHandMeshes = []wHandMesh{
	{7, "knife", "Objects/Weapons/Handheld/Knife/Knife_Mesh", "knife/3p", "Hgr"},
	{8, "handgrenade", "Objects/Weapons/Handheld/HandGrenade/HandGrenade_Mesh", "handgrenade/3p", "Hgr"},
}

// ---- one export (a map's scratch export folder and its archives)

type wTexEntry struct {
	game   string // entry name without .res
	once   sync.Once
	kind   string
	dds    []byte
	failed bool
}

type wExport struct {
	name    string
	st      *store
	dir     string
	meshDir string // where glb() writes its meshes: dir, or a scratch folder when dir is a reused export tree ("" = dir)
	stems   map[string]string // casefold stem -> stem
	lods    map[string]map[int]string
	shaders map[string]any
	tex     map[string]*wTexEntry // casefold game path -> entry
	poses   map[string]string
}

var errWKey = fmt.Errorf("KeyError")

func (c *worldCtx) weaponExport(name string) (*wExport, error) {
	m, err := loadMap(c.game, name)
	if err != nil {
		return nil, err
	}
	e := &wExport{name: name}
	if mapFolder(name) == mapFolder(c.mapName) {
		if e.dir, err = c.ensureExport(false); err != nil {
			return nil, err
		}
		if e.dir == c.fe {
			e.meshDir = filepath.Join(c.tmp, "export")
		}
		e.st = c.st
	} else {
		e.dir = filepath.Join(c.tmp, "export-"+mapFolder(name))
		if err = runExport(c.game, name, e.dir, 0); err != nil {
			return nil, err
		}
		if e.st, err = openStore(c.game, e.dir, m); err != nil {
			return nil, err
		}
	}
	if _, err = os.Stat(foldPath(e.dir, wSkeleton1)); err != nil && e.dir != c.fe {
		if err = runAnim(c.game, name, e.dir); err != nil {
			return nil, err
		}
	}
	if _, err = os.Stat(filepath.Join(e.dir, "materials.json")); err != nil && e.dir != c.fe {
		if err = runMaterials(c.game, name, e.dir); err != nil {
			return nil, err
		}
	}
	doc, err := readPyJSON(filepath.Join(e.dir, "materials.json"))
	if err != nil {
		return nil, err
	}
	e.shaders = asMap(asMap(doc)["shaders"])
	e.stems, e.lods = map[string]string{}, map[string]map[int]string{}
	for _, en := range e.st.ofType("MeshData") {
		mt := lodFile.FindStringSubmatch(en.Name)
		if mt == nil {
			continue
		}
		key := strings.ToLower(mt[1])
		if e.lods[key] == nil {
			e.lods[key] = map[int]string{}
			e.stems[key] = mt[1]
		}
		n, _ := strconv.Atoi(mt[2])
		e.lods[key][n] = en.Name
	}
	e.tex = map[string]*wTexEntry{}
	for _, en := range e.st.ofType("ITexture") {
		g := strings.TrimSuffix(en.Name, ".res")
		e.tex[strings.ToLower(g)] = &wTexEntry{game: g}
	}
	e.poses = map[string]string{}
	root := foldPath(e.dir, wPoseDir)
	filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.EqualFold(d.Name(), "handsikpose.json") {
			rel, _ := filepath.Rel(root, filepath.Dir(p))
			e.poses[strings.ToLower(filepath.ToSlash(rel))] = p
		}
		return nil
	})
	return e, nil
}

// load decodes the texture once: the DDS and its format kind (the textures step's row).
func (e *wExport) texture(key string) *wTexEntry {
	t := e.tex[key]
	if t == nil {
		return nil
	}
	t.once.Do(func() {
		data, err := e.st.read(t.game + ".res")
		if err != nil {
			t.failed = true
			return
		}
		info, err := itexture.ReadHeader(data)
		fi, known := itexture.Formats[info.Format]
		if err != nil || info.Version != 3 || !known {
			t.failed = true
			return
		}
		t.kind, t.dds = fi.Kind, itexture.ToDDS(data, info)
	})
	return t
}

func (e *wExport) meshRoot() string {
	if e.meshDir != "" {
		return e.meshDir
	}
	return e.dir
}

// glb exports one mesh stem with the meshes step's code and reads the file back.
func (e *wExport) glb(stem string) (*wGLB, error) {
	lods := e.lods[strings.ToLower(stem)]
	if len(lods) == 0 {
		return nil, fmt.Errorf("no mesh %s", stem)
	}
	job := &meshJob{stem: stem, lods: lods}
	if set := e.st.info(stem + ".res"); set != nil {
		job.kind, job.hasKind = set.Type, true
	}
	mc := &meshCtx{out: e.dir, w: &writer{root: e.meshRoot(), dirs: map[string]bool{}}, raw: true} // raw: the original draws (worldweaponsmain.go)
	if res := mc.exportStem(e.st, job); res.failed {
		return nil, fmt.Errorf("mesh %s: export failed (%s)", stem, res.status)
	}
	data, err := os.ReadFile(filepath.Join(e.meshRoot(), "meshes", filepath.FromSlash(treeRel(stem))+".glb"))
	if err != nil {
		return nil, err
	}
	return wParseGLB(data)
}

// ---- weapon DBX

type wInstance struct {
	file        string
	refs        []string
	class       string
	hasClass    bool
	animBase    string
}

func wCollectMeshes(node any, out *[]string) {
	for _, ch := range wlList(asMap(node)["children"]) {
		c := asMap(ch)
		if c["tag"] == "array" && asStr(asMap(c["attrs"])["name"]) == "Meshes3p" {
			for _, it := range wlList(c["children"]) {
				ref := asStr(asMap(asMap(it)["attrs"])["ref"])
				*out = append(*out, ref[:strings.LastIndex(ref, "/")])
			}
		}
		wCollectMeshes(c, out)
	}
}

// wReadInstances is read_instances: every SoldierWeaponData under the weapon DBX folder by its Name.
func (e *wExport) readInstances() (map[string][]wInstance, error) {
	found := map[string][]wInstance{}
	root := foldPath(e.dir, "dbx/"+wWeaponDir)
	var files []string
	err := filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.HasSuffix(strings.ToLower(d.Name()), ".dbx.json") {
			files = append(files, p)
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	for _, p := range files {
		b, err := os.ReadFile(p)
		if err != nil {
			return nil, err
		}
		if !strings.Contains(string(b), "SoldierWeaponData") {
			continue
		}
		doc, err := decodePy(b)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", p, err)
		}
		rel, _ := filepath.Rel(root, p)
		for _, part := range dbxTree(doc) {
			for _, in := range wlList(asMap(part)["children"]) {
				inst := asMap(in)
				if asStr(asMap(inst["attrs"])["type"]) != "GameSharedResources.SoldierWeaponData" {
					continue
				}
				fields := map[string]map[string]any{}
				for _, ch := range wlList(inst["children"]) {
					c := asMap(ch)
					if c["tag"] == "field" || c["tag"] == "array" {
						fields[asStr(asMap(c["attrs"])["name"])] = c
					}
				}
				var refs []string
				wCollectMeshes(inst, &refs)
				name := asStr(fields["Name"]["text"])
				wi := wInstance{file: filepath.ToSlash(rel), refs: refs}
				if f, ok := fields["WeaponClass"]; ok {
					wi.class, wi.hasClass = asStr(f["text"]), true
				}
				if f, ok := fields["AnimBaseSet"]; ok {
					wi.animBase = asStr(f["text"])
				}
				found[name] = append(found[name], wi)
			}
		}
	}
	return found, nil
}

type wEntry struct {
	mesh        string // "" none
	class       string
	hasClass    bool
	instances   int
	variants    int
	files       []string
	animBases   []string
	reason      string
}

func wSortedSet(vals []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, v := range vals {
		if !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	sort.Strings(out)
	return out
}

// wMapKeys is map_keys.
func wMapKeys(keys []string, instances map[string][]wInstance, meshPaths map[string]string) map[string]*wEntry {
	result := map[string]*wEntry{}
	for _, key := range keys {
		everything := instances[key]
		var cands []wInstance
		for _, c := range everything {
			base := strings.TrimSuffix(filepath.Base(c.file), ".dbx.json")
			if !wVariantFile.MatchString(base) {
				cands = append(cands, c)
			}
		}
		var meshRefs, classes, files, bases []string
		classNone := false
		for _, c := range cands {
			meshRefs = append(meshRefs, c.refs...)
			if c.hasClass {
				classes = append(classes, c.class)
			} else {
				classNone = true
			}
			files = append(files, c.file)
			if c.animBase != "" {
				bases = append(bases, c.animBase)
			}
		}
		meshes := wSortedSet(meshRefs)
		classes = wSortedSet(classes)
		en := &wEntry{instances: len(cands), variants: len(everything) - len(cands), files: wSortedSet(files), animBases: wSortedSet(bases)}
		if len(en.files) > 3 {
			en.files = en.files[:3]
		}
		if len(classes) == 1 && !classNone {
			en.class, en.hasClass = classes[0], true
		}
		resolved, resolvedOK := "", false
		if len(meshes) == 1 {
			resolved, resolvedOK = meshPaths[meshes[0]]
		}
		last := func(s string) string { return s[strings.LastIndex(s, "/")+1:] }
		switch {
		case len(cands) == 0:
			en.reason = "no weapon DBX with this Name"
		case len(meshes) != 1:
			if len(meshes) > 0 {
				en.reason = fmt.Sprintf("%d different Meshes3p across %d main DBX instances", len(meshes), len(cands))
			} else {
				en.reason = "no Meshes3p"
			}
		case !resolvedOK:
			en.reason = fmt.Sprintf("Meshes3p ref %s not in the mesh index", meshes[0])
		case !strings.HasSuffix(resolved, "_Mesh3p") && wSharedMesh[key] != last(resolved):
			en.reason = fmt.Sprintf("Meshes3p points at %s, not a *_Mesh3p", last(resolved))
		case en.hasClass && wNotHeld[en.class]:
			en.reason = fmt.Sprintf("gadget class %s, mesh %s not drawn", en.class, last(resolved))
		default:
			en.mesh = resolved
		}
		result[key] = en
	}
	return result
}

// wPoseOf is pose_of: the weapon DBX folder's AnimTree3p files name the weapon's 3P HandsIkPose; all must name the same one.
func (e *wExport) poseOf(files []string) (string, bool) {
	refs := map[string]bool{}
	for _, name := range files {
		folder := filepath.Dir(filepath.Join(foldPath(e.dir, "dbx/"+wWeaponDir), filepath.FromSlash(name)))
		entries, _ := os.ReadDir(folder)
		for _, en := range entries {
			if wTreeFile.MatchString(en.Name()) {
				b, _ := os.ReadFile(filepath.Join(folder, en.Name()))
				for _, m := range wPoseRef.FindAllStringSubmatch(string(b), -1) {
					refs[strings.ToLower(m[1])+"/3p"] = true
				}
			}
		}
	}
	if len(refs) != 1 {
		return "", false
	}
	for ref := range refs {
		p, ok := e.poses[ref]
		return p, ok
	}
	return "", false
}

// ---- textures (UnionTextures)

type wLib struct {
	exports []*wExport
	found   map[string][]*wExport
	used    map[string]int
	listed  []any
	files   [][]byte
}

func newWLib(exports []*wExport) *wLib {
	l := &wLib{exports: exports, found: map[string][]*wExport{}, used: map[string]int{}}
	for _, e := range exports {
		for key := range e.tex {
			l.found[key] = append(l.found[key], e)
		}
	}
	return l
}

func (l *wLib) has(path string) bool { return len(l.found[strings.ToLower(path)]) > 0 }

// loadable is loadable(): KeyError when no export lists the path (or its row has no format).
func (l *wLib) loadable(path string) (bool, error) {
	key := strings.ToLower(path)
	list := l.found[key]
	if len(list) == 0 {
		return false, errWKey
	}
	t := list[0].texture(key)
	if t.failed {
		return false, errWKey
	}
	return t.kind == "DXT1" || t.kind == "DXT3" || t.kind == "DXT5", nil
}

func wSaturation(dds []byte) float64 {
	colour := int(dds[len(dds)-8]) | int(dds[len(dds)-7])<<8
	r, g, b := float64(colour>>11&31)/31, float64(colour>>5&63)/63, float64(colour&31)/31
	hi, lo := max(r, g, b), min(r, g, b)
	return hi - lo
}

// use numbers a texture in order of first use; the bytes of the first export that lists it, checked against the others.
func (l *wLib) use(path string) (int, error) {
	key := strings.ToLower(path)
	if n, ok := l.used[key]; ok {
		return n, nil
	}
	list := l.found[key]
	t := list[0].texture(key)
	if t.failed {
		return 0, errWKey
	}
	for _, o := range list[1:] {
		ot := o.texture(key)
		if ot.failed || ot.kind != t.kind || string(ot.dds) != string(t.dds) {
			return 0, fmt.Errorf("texture %s: %s has other bytes than %s", path, o.name, list[0].name)
		}
	}
	n := len(l.listed)
	l.used[key] = n
	l.files = append(l.files, t.dds)
	l.listed = append(l.listed, om("file", fmt.Sprintf("%d.dds", n), "path", path, "format", t.kind, "grey", wSaturation(t.dds) > wMaxColourSaturation))
	return n, nil
}

// ---- weapon materials (world/common/weaponmat.json)

type wMaterials struct {
	doc        any
	lib        *wLib
	programs   map[string]int
	materials  map[string]int
	programOut []any
	materialOut []any
	keyOf       map[string]string
}

func (w *wMaterials) of(dbKey string, offsets []int, normal int) (int, *omap, error) {
	sorted := append([]int(nil), offsets...)
	sort.Ints(sorted)
	parts := make([]string, len(sorted))
	for i, o := range sorted {
		parts[i] = strconv.Itoa(o)
	}
	entry := oGet(oGet(w.doc, "keys"), fmt.Sprintf("%s#%s#%d", dbKey, strings.Join(parts, ","), normal))
	if eo, _ := entry.(*omap); eo == nil || !eo.has("material") {
		return -1, nil, nil
	}
	matName := oStr(oGet(entry, "material"))
	material := oGet(oGet(w.doc, "materials"), matName)
	progName := oStr(oGet(material, "program"))
	program, _ := oGet(oGet(w.doc, "programs"), progName).(*omap)
	if program == nil || !wTruthy(oGet(program, "validated")) {
		return -1, nil, nil
	}
	textures, _ := oGet(material, "textures").(*omap)
	for _, p := range textures.vals {
		if !w.lib.has(oStr(p)) {
			return -1, nil, nil
		}
		ok, err := w.lib.loadable(oStr(p))
		if err != nil || !ok {
			return -1, nil, nil
		}
	}
	if _, ok := w.materials[matName]; !ok {
		if _, ok := w.programs[progName]; !ok {
			w.programs[progName] = len(w.programOut)
			rec := om("id", progName, "statements", oGet(program, "statements"), "outputs", oGet(program, "outputs"), "slots", oGet(program, "slots"),
				"world", oGet(program, "world"), "registers", oGet(program, "registers"))
			if wTruthy(oGet(program, "normal")) {
				rec.set("normal", true)
			}
			w.programOut = append(w.programOut, rec)
		}
		w.materials[matName] = len(w.materialOut)
		tex := newOmap()
		for i, r := range textures.keys {
			n, err := w.lib.use(oStr(textures.vals[i]))
			if err != nil {
				return -1, nil, err
			}
			tex.set(r, n)
		}
		w.materialOut = append(w.materialOut, om("id", matName, "key", w.matKey(matName), "program", w.programs[progName], "textures", tex, "srgb", oGet(material, "srgb")))
	}
	return w.materials[matName], program, nil
}

func wTruthy(v any) bool {
	switch x := v.(type) {
	case nil:
		return false
	case bool:
		return x
	case int:
		return x != 0
	case float64:
		return x != 0
	case string:
		return x != ""
	case []any:
		return len(x) > 0
	case *omap:
		return len(x.keys) > 0
	}
	return true
}

func (w *wMaterials) matKey(id string) string {
	if k, ok := w.keyOf[id]; ok {
		return k
	}
	return id
}

// wSharedMesh: weapon key -> the one non-*_Mesh3p mesh its 3P model may use (the weapon has a single mesh shared by 1P and 3P;
// lod 0 only and no arms: the mesh is the bare weapon). Explicit rows only, no blanket rule.
var wSharedMesh = map[string]string{"M1A1 Thompson": "thompson_Mesh"}

// wModelName is the weapons.json model name of a mesh: the stem without _Mesh3p, or without _Mesh for a wSharedMesh row.
func wModelName(mesh string) string {
	s := mesh[strings.LastIndex(mesh, "/")+1:]
	if strings.HasSuffix(s, "_Mesh3p") {
		return strings.ToLower(strings.TrimSuffix(s, "_Mesh3p"))
	}
	for _, m := range wSharedMesh {
		if m == s {
			return strings.ToLower(strings.TrimSuffix(s, "_Mesh"))
		}
	}
	return strings.ToLower(s)
}
