package main

// Step 2: materials.json (port of export_tools/export_materials.py). Reads the archive indexes of the game folder for
// names and types, and raw/ + dbx/ of the step-1 export for contents.

import (
	"fmt"
	"math"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"bc2export/internal/meshset"
	"bc2export/internal/shaderdb"
)

// ---- ordered counter

type counter struct {
	keys []string
	n    map[string]int
}

func newCounter() *counter { return &counter{n: map[string]int{}} }

func (c *counter) add(k string) {
	if _, ok := c.n[k]; !ok {
		c.keys = append(c.keys, k)
	}
	c.n[k]++
}

// mostCommon is Counter.most_common(): count descending, ties in insertion order.
func (c *counter) mostCommon() []string {
	out := append([]string(nil), c.keys...)
	sort.SliceStable(out, func(i, j int) bool { return c.n[out[i]] > c.n[out[j]] })
	return out
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func sortedInts(m map[int]bool) []int {
	out := make([]int, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Ints(out)
	return out
}

// cleanFloat is common.clean_float for a float32 value.
func cleanFloat(v float32) any {
	f := float64(v)
	switch {
	case math.IsNaN(f):
		return "NaN"
	case math.IsInf(f, 1):
		return "Inf"
	case math.IsInf(f, -1):
		return "-Inf"
	}
	g, _ := strconv.ParseFloat(strconv.FormatFloat(f, 'g', 9, 64), 64)
	return g
}

func valueKey(vals []any) string {
	var sb strings.Builder
	for _, v := range vals {
		switch x := v.(type) {
		case string:
			sb.WriteString(x)
		case float64:
			sb.WriteString(strconv.FormatFloat(x+0, 'g', -1, 64)) // -0 and 0 are one key, as Python tuples
		}
		sb.WriteByte(';')
	}
	return sb.String()
}

// ---- compiled materials

type regEntry struct {
	Reg        int
	Path       string
	Names      []string
	OtherPaths []string
	Flags      []int
}

// materialTextureOrder: db key -> the shader's textures keys in Python's insertion order (materials.json is written with sorted keys,
// the world objects tool needs the original order: it picks the first colour texture).
var materialTextureOrder = map[string][]string{}

type material struct {
	Name          string
	Textures      map[string]string
	TexOrder      []string // keys of Textures in insertion order (Python dict order: register ascending, label then its #alt entries)
	ByRegister    []regEntry
	Params        map[string]any
	Engine        []string
	Fragments     []string
	Solutions     int
	States        int
	PixelShaders  int
	VertexShaders int
	NoShader      []int
	Geometry      map[[16]byte]bool
}

func (m *material) texturesAny() map[string]any {
	out := make(map[string]any, len(m.Textures))
	for k, v := range m.Textures {
		out[k] = v
	}
	return out
}

func (m *material) json() map[string]any {
	by := map[string]any{}
	for _, r := range m.ByRegister {
		by[strconv.Itoa(r.Reg)] = map[string]any{"path": r.Path, "names": nz(r.Names), "other_paths": nz(r.OtherPaths), "flags": nzi(r.Flags)}
	}
	return map[string]any{
		"name": m.Name, "textures": m.texturesAny(), "textures_by_register": by, "params": m.Params,
		"engine_textures": nz(m.Engine), "fragments": nz(m.Fragments), "solutions": m.Solutions, "states": m.States,
		"pixel_shaders": m.PixelShaders, "vertex_shaders": m.VertexShaders, "registers_in_no_shader": nzi(m.NoShader),
	}
}

func nz(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

func nzi(s []int) []int {
	if s == nil {
		return []int{}
	}
	return s
}

type slotRec struct {
	paths, names *counter
	flags        map[int]bool
}

type constRow struct {
	width     int
	registers map[int]bool
	flag      int
	values    *counter
	vals      map[string][]any
}

type matRec struct {
	rows      int
	regs      map[int]*slotRec
	dyn       *counter
	fragments *counter
	consts    map[string]*constRow
	geometry  map[[16]byte]bool
	states    map[int]bool
	ps, vs    map[int]bool
}

func compileMaterials(db *shaderdb.DB, checks map[string]any) ([]*material, error) {
	names := map[[16]byte]string{}
	for _, n := range db.Materials {
		names[n.Hash] = n.Name
	}
	fragments := map[[16]byte]string{}
	for _, n := range db.Fragments {
		fragments[n.Hash] = n.Name
	}
	psCtab := make([]map[[2]int]shaderdb.CTabEntry, len(db.Ps))
	for i, s := range db.Ps {
		psCtab[i] = shaderdb.CTab(s.Code)
	}
	collected := map[string]*matRec{}
	var order []string
	texTotal, texNamed := 0, 0
	constFlag := map[[2]int]int{} // (pad, inside)
	for i, sol := range db.Solutions {
		key := db.Keys[i]
		name, ok := names[key.Material]
		if !ok {
			return nil, fmt.Errorf("solution %d: material hash without a name", i)
		}
		rec := collected[name]
		if rec == nil {
			rec = &matRec{regs: map[int]*slotRec{}, dyn: newCounter(), fragments: newCounter(), consts: map[string]*constRow{},
				geometry: map[[16]byte]bool{}, states: map[int]bool{}, ps: map[int]bool{}, vs: map[int]bool{}}
			collected[name] = rec
			order = append(order, name)
		}
		rec.rows++
		rec.geometry[key.Geometry] = true
		rec.states[sol.PsState] = true
		rec.ps[sol.Ps] = true
		rec.vs[sol.Vs] = true
		if fn, ok := fragments[key.Fragment]; ok {
			rec.fragments.add(fn)
		}
		state := &db.States[sol.PsState]
		table := psCtab[sol.Ps]
		type block struct{ reg, count int }
		var blocks []block
		for k, e := range table {
			if k[0] == 2 && e.Name == "constants" {
				blocks = append(blocks, block{k[1], e.Count})
			}
		}
		for _, t := range state.Textures {
			reg := int(t.Index & 0xFF)
			flag := int(t.Index >> 8)
			s := rec.regs[reg]
			if s == nil {
				s = &slotRec{paths: newCounter(), names: newCounter(), flags: map[int]bool{}}
				rec.regs[reg] = s
			}
			s.paths.add(t.Path)
			s.flags[flag] = true
			texTotal++
			if e, ok := table[[2]int{3, reg}]; ok {
				texNamed++
				s.names.add(e.Name)
			}
		}
		for _, d := range state.Dynamic {
			rec.dyn.add(d.Name)
		}
		for _, c := range state.Constants {
			inside := 0
			for _, b := range blocks {
				if b.reg <= int(c.Register) && int(c.Register) < b.reg+b.count {
					inside = 1
					break
				}
			}
			constFlag[[2]int{int(c.Pad), inside}]++
			vals := make([]any, 4)
			for j := range vals {
				vals[j] = cleanFloat(math.Float32frombits(uint32(c.Raw[4*j]) | uint32(c.Raw[4*j+1])<<8 | uint32(c.Raw[4*j+2])<<16 | uint32(c.Raw[4*j+3])<<24))
			}
			row := rec.consts[c.Name]
			if row == nil {
				row = &constRow{width: int(c.Width), registers: map[int]bool{}, flag: int(c.Pad), values: newCounter(), vals: map[string][]any{}}
				rec.consts[c.Name] = row
			}
			row.registers[int(c.Register)] = true
			k := valueKey(vals)
			if _, ok := row.vals[k]; !ok {
				row.vals[k] = vals
			}
			row.values.add(k)
		}
	}
	checks["texture_index_low_byte_is_ps_sampler_register"] = map[string]any{"named": texNamed, "total": texTotal}
	cf := map[string]any{}
	var cfKeys [][2]int
	for k := range constFlag {
		cfKeys = append(cfKeys, k)
	}
	sort.Slice(cfKeys, func(i, j int) bool {
		if cfKeys[i][0] != cfKeys[j][0] {
			return cfKeys[i][0] < cfKeys[j][0]
		}
		return cfKeys[i][1] < cfKeys[j][1]
	})
	for _, k := range cfKeys {
		in := "outside"
		if k[1] == 1 {
			in = "inside"
		}
		cf[fmt.Sprintf("flag%d_%s", k[0], in)] = constFlag[k]
	}
	checks["constant_register_inside_ps_constants_block"] = cf

	var out []*material
	conflictsReg, conflictsName := 0, 0
	for _, name := range order {
		rec := collected[name]
		m := &material{Name: name, Textures: map[string]string{}, Params: map[string]any{}, Geometry: rec.geometry}
		var uncompiled []int
		for _, reg := range sortedInts(intKeys(rec.regs)) {
			s := rec.regs[reg]
			paths := s.paths.mostCommon()
			if len(paths) > 1 {
				conflictsReg++
			}
			if len(s.names.keys) > 1 {
				conflictsName++
			}
			var label string
			if len(s.names.keys) > 0 {
				label = s.names.mostCommon()[0]
			} else {
				label = fmt.Sprintf("register_%d", reg)
				uncompiled = append(uncompiled, reg)
			}
			if _, ok := m.Textures[label]; ok {
				label = fmt.Sprintf("%s#%d", label, reg)
			}
			putTexture := func(k, v string) {
				if _, ok := m.Textures[k]; !ok {
					m.TexOrder = append(m.TexOrder, k)
				}
				m.Textures[k] = v
			}
			putTexture(label, paths[0])
			for n, other := range paths[1:] {
				putTexture(fmt.Sprintf("%s#alt%d", label, n+1), other)
			}
			e := regEntry{Reg: reg, Path: paths[0], Names: sortedKeys(s.names.n), OtherPaths: append([]string{}, paths[1:]...), Flags: sortedInts(s.flags)}
			m.ByRegister = append(m.ByRegister, e)
		}
		for _, cname := range sortedKeys(rec.consts) {
			row := rec.consts[cname]
			distinct := row.values.mostCommon()
			var others []any
			for _, k := range distinct[1:] {
				others = append(others, row.vals[k])
			}
			if others == nil {
				others = []any{}
			}
			m.Params[cname] = map[string]any{"values": row.vals[distinct[0]], "other_values": others, "width": row.width,
				"registers": sortedInts(row.registers), "flag": row.flag}
		}
		m.Engine = sortedKeys(rec.dyn.n)
		m.Fragments = sortedKeys(rec.fragments.n)
		m.Solutions = rec.rows
		m.States = len(rec.states)
		m.PixelShaders = len(rec.ps)
		m.VertexShaders = len(rec.vs)
		m.NoShader = uncompiled
		materialTextureOrder[name] = m.TexOrder
		out = append(out, m)
	}
	checks["material_register_with_several_paths"] = conflictsReg
	checks["material_register_with_several_sampler_names"] = conflictsName
	return out, nil
}

func intKeys[V any](m map[int]V) map[int]bool {
	out := make(map[int]bool, len(m))
	for k := range m {
		out[k] = true
	}
	return out
}

// compareDXBC is the DX10/11 cross-check (same material, same sampler name, same texture).
func compareDXBC(db9 *shaderdb.DB, mats []*material, byName map[string]*material, db *shaderdb.DB, checks map[string]any, label string) {
	names := map[[16]byte]string{}
	for _, n := range db.Materials {
		names[n.Hash] = n.Name
	}
	psRdef := make([][]shaderdb.Binding, len(db.Ps))
	for i, s := range db.Ps {
		psRdef[i] = shaderdb.RDef(s.Code)
	}
	same, differ, absent, bindOK, bindTotal := 0, 0, 0, 0, 0
	examples := []any{}
	for i, sol := range db.Solutions {
		material := byName[names[db.Keys[i].Material]]
		if material == nil {
			continue
		}
		bound := map[uint32]string{}
		for _, b := range psRdef[sol.Ps] {
			if b.Kind == 2 {
				bound[b.Bind] = b.Name
			}
		}
		for _, t := range db.States[sol.PsState].Textures {
			reg := t.Index & 0xFF
			bindTotal++
			bn, ok := bound[reg]
			if !ok {
				continue
			}
			bindOK++
			sampler := strings.Replace(bn, "texture_", "sampler_", 1)
			hit, found := material.Textures[sampler]
			if !found {
				for _, r := range material.ByRegister {
					if contains(r.Names, sampler) {
						hit, found = r.Path, true
						break
					}
				}
			}
			switch {
			case !found:
				absent++
			case hit == t.Path:
				same++
			default:
				okAlt := false
				for _, r := range material.ByRegister {
					if contains(r.Names, sampler) && (r.Path == t.Path || contains(r.OtherPaths, t.Path)) {
						okAlt = true
						break
					}
				}
				if okAlt {
					same++
				} else {
					differ++
					if len(examples) < 8 {
						examples = append(examples, []any{material.Name, sampler, t.Path, hit})
					}
				}
			}
		}
	}
	checks[label+"_vs_dx9_sampler_to_texture"] = map[string]any{"same": same, "differ": differ, "sampler_not_in_dx9": absent,
		"register_bound_in_rdef": bindOK, "texture_rows": bindTotal, "examples": examples}
	texSets := map[string]map[string]bool{}
	for i, sol := range db.Solutions {
		n := names[db.Keys[i].Material]
		if texSets[n] == nil {
			texSets[n] = map[string]bool{}
		}
		for _, t := range db.States[sol.PsState].Textures {
			texSets[n][t.Path] = true
		}
	}
	equal, unequal := 0, 0
	diffExamples := []any{}
	for _, m := range mats {
		mine := map[string]bool{}
		for _, r := range m.ByRegister {
			mine[r.Path] = true
			for _, p := range r.OtherPaths {
				mine[p] = true
			}
		}
		other := texSets[m.Name]
		var sym []string
		for p := range mine {
			if !other[p] {
				sym = append(sym, p)
			}
		}
		for p := range other {
			if !mine[p] {
				sym = append(sym, p)
			}
		}
		if len(sym) == 0 {
			equal++
		} else {
			unequal++
			if len(diffExamples) < 6 {
				sort.Strings(sym)
				diffExamples = append(diffExamples, []any{m.Name, sym})
			}
		}
	}
	checks[label+"_vs_dx9_material_texture_set"] = map[string]any{"equal": equal, "unequal": unequal, "examples": diffExamples}
}

func contains(l []string, s string) bool {
	for _, x := range l {
		if x == s {
			return true
		}
	}
	return false
}

// ---- placements

type prow struct {
	mesh, guid, blueprint, setRef string
}

var groupTypes = map[string]bool{
	"GameSharedResources.ForestEntityData":                 true,
	"GameSharedResources.MiddlegrowthModelGroupEntityData": true,
	"GameSharedResources.RigidModelGroupEntityData":        true,
	"GameSharedResources.StaticModelGroupEntityData":       true,
}

func field1(n *jnode, name string) *jnode {
	if n == nil {
		return nil
	}
	for _, c := range n.Children {
		if c.Attrs["name"] == name {
			return c
		}
	}
	return nil
}

func items(n *jnode, name string) []string {
	f := field1(n, name)
	var out []string
	if f != nil {
		for _, c := range f.Children {
			out = append(out, c.Attrs["ref"])
		}
	}
	return out
}

func (s *store) loadPlacements(level string) ([]*prow, error) {
	doc := s.loadTree("Levels/" + level + ".dbx")
	if doc == nil {
		return nil, fmt.Errorf("no JSON tree for Levels/%s.dbx", level)
	}
	var lvl *jnode
	for _, i := range doc.instances() {
		if i.Attrs["type"] == "GameSharedResources.LevelData" {
			lvl = i
			break
		}
	}
	if lvl == nil {
		return nil, fmt.Errorf("no LevelData")
	}
	var objects []*jnode
	for _, g := range items(lvl, "Objects") {
		objects = append(objects, doc.instance(g))
	}
	var rows []*prow
	for _, inst := range objects {
		if inst == nil || inst.Attrs["type"] != "Entity.ReferenceObjectData" {
			continue
		}
		tr := field1(inst, "Transform")
		target := refOf(field1(inst, "ReferencedObject"))
		if tr == nil || tr.Count != 16 || tr.Width != 4 || target == "" {
			continue
		}
		partition, guid := refPartition(target), refGUID(target)
		bpDoc := s.loadTree(partition + ".dbx")
		if bpDoc == nil {
			continue
		}
		bp := bpDoc.instance(guid)
		entity := bp
		if bp != nil {
			if o := refOf(field1(bp, "Object")); o != "" {
				entity = bpDoc.instance(refGUID(o))
			}
		}
		if entity == nil {
			continue
		}
		meshRef := refOf(field1(entity, "Mesh"))
		if meshRef == "" {
			continue
		}
		rows = append(rows, &prow{mesh: refPartition(meshRef), guid: inst.Attrs["guid"], blueprint: partition})
	}
	for _, group := range objects {
		if group == nil || !groupTypes[group.Attrs["type"]] {
			continue
		}
		for _, mg := range items(group, "MemberDatas") {
			member := doc.instance(mg)
			if member == nil {
				continue
			}
			me := doc.instance(refOf(field1(member, "MeshEntityType")))
			meshRef := refOf(field1(me, "Mesh"))
			if meshRef == "" {
				continue
			}
			bp := ""
			if mt := refOf(field1(member, "MemberType")); mt != "" {
				bp = refPartition(mt)
			}
			sp := field1(member, "SpawnDatas")
			if sp == nil {
				continue
			}
			for _, spawn := range sp.Children {
				en := field1(spawn, "Enumeration")
				if en == nil || len(en.Int32) == 0 {
					continue
				}
				rows = append(rows, &prow{mesh: refPartition(meshRef), guid: fmt.Sprintf("%s-%d", group.Attrs["guid"], en.Int32[0]), blueprint: bp})
			}
		}
	}
	// placement_sets: the MeshShaderSet of each placement, or of the entity in its blueprint
	byGUID := map[string]*jnode{}
	for _, i := range doc.instances() {
		byGUID[strings.ToLower(i.Attrs["guid"])] = i
	}
	spawnSets := map[string]string{}
	for _, group := range byGUID {
		f := fields(group)
		md, ok := f["MemberDatas"]
		if !ok {
			continue
		}
		for _, item := range md.Children {
			member := byGUID[strings.ToLower(refGUID(item.Attrs["ref"]))]
			if member == nil {
				continue
			}
			sd := fields(member)["SpawnDatas"]
			if sd == nil {
				continue
			}
			for _, spawn := range sd.Children {
				sf := fields(spawn)
				en := sf["Enumeration"]
				if en != nil && len(en.Int32) > 0 {
					spawnSets[strings.ToLower(fmt.Sprintf("%s-%d", group.Attrs["guid"], en.Int32[0]))] = refOf(sf["MeshShaderSet"])
				}
			}
		}
	}
	cache := map[[2]string]string{}
	entitySet := func(blueprint, mesh string) string {
		key := [2]string{blueprint, mesh}
		if v, ok := cache[key]; ok {
			return v
		}
		found := ""
		if blueprint != "" {
			if bt := s.loadTree(blueprint + ".dbx"); bt != nil {
				for _, inst := range bt.instances() {
					f := fields(inst)
					if strings.EqualFold(refPartition(refOf(f["Mesh"])), mesh) {
						found = refOf(f["MeshShaderSet"])
						break
					}
				}
			}
		}
		cache[key] = found
		return found
	}
	for _, r := range rows {
		guid := strings.ToLower(r.guid)
		direct := ""
		if g, ok := byGUID[guid]; ok {
			direct = refOf(fields(g)["MeshShaderSet"])
		} else if v, ok := spawnSets[guid]; ok {
			direct = v
		}
		r.setRef = direct
		if direct == "" {
			r.setRef = entitySet(r.blueprint, r.mesh)
		}
	}
	return rows, nil
}

// ---- mesh DBX sets

type label struct {
	name   any // string or nil
	shader any // string or nil
}

type dbxSet struct {
	id     string
	labels []label
	found  bool
}

type setsInfo struct {
	asset  any
	sets   []dbxSet
	direct []label
	fields map[string]*jnode
}

func labelsOf(f map[string]*jnode, key string) []label {
	var out []label
	sf := f[key]
	if sf == nil {
		return nil
	}
	for _, c := range sf.Children {
		cf := fields(c)
		var l label
		if t, ok := textOf(cf["Name"]); ok {
			l.name = t
		}
		if r := refOf(cf["Shader"]); r != "" {
			l.shader = refPartition(r)
		}
		out = append(out, l)
	}
	return out
}

func (s *store) dbxSets(mesh string) setsInfo {
	tree := s.loadTree(mesh + ".dbx")
	if tree == nil {
		return setsInfo{}
	}
	var asset *jnode
	for _, i := range tree.instances() {
		if strings.HasPrefix(i.Attrs["type"], "Render.") {
			if _, ok := fields(i)["ShaderSets"]; ok {
				asset = i
				break
			}
		}
	}
	if asset == nil {
		return setsInfo{}
	}
	f := fields(asset)
	var sets []dbxSet
	for _, item := range f["ShaderSets"].Children {
		ref := item.Attrs["ref"]
		if ref == "" || ref == "null" {
			continue
		}
		var inst *jnode
		var id string
		if strings.Contains(ref, "/") {
			if other := s.loadTree(refPartition(ref) + ".dbx"); other != nil {
				g := strings.ToLower(refGUID(ref))
				for _, i := range other.instances() {
					if strings.ToLower(i.Attrs["guid"]) == g {
						inst = i
						break
					}
				}
			}
			id = ref
		} else {
			inst = tree.instance(ref)
			id = mesh + "/" + ref
		}
		ds := dbxSet{id: id, found: inst != nil}
		if inst != nil {
			ds.labels = labelsOf(fields(inst), "SurfaceShaders")
		}
		sets = append(sets, ds)
	}
	return setsInfo{asset: asset.Attrs["type"], sets: sets, direct: labelsOf(f, "SurfaceShaders"), fields: f}
}

func nullable(s string, ok bool) any {
	if !ok {
		return nil
	}
	return s
}

// matchLabel finds the longest DBX label in the subset tail at a word boundary: (label index, leftover) or -1.
func matchLabel(tail string, labels []label) (int, string) {
	folded := strings.ToLower(tail)
	best := -1
	bestLen := 0
	leftover := ""
	for li, l := range labels {
		name, _ := l.name.(string)
		if name == "" {
			continue
		}
		needle := strings.ToLower(name)
		from := 0
		for {
			i := strings.Index(folded[from:], needle)
			if i < 0 {
				break
			}
			start := from + i
			end := start + len(needle)
			beforeOK := start == 0 || folded[start-1] == '_'
			afterOK := end == len(folded) || folded[end] == '_'
			if beforeOK && afterOK && (best < 0 || len(needle) > bestLen) {
				best, bestLen = li, len(needle)
				leftover = strings.TrimLeft(tail[end:], "_")
			}
			from = end
		}
	}
	return best, leftover
}

// ---- meshes

type meshRes struct {
	json      map[string]any
	occlusion string
	keys      map[string]bool
}

type stats map[string]int

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

type variant struct {
	set      string
	setIndex int
	shader   string
	dbKey    string
	placed   bool
}

func (c *ctxT) buildMeshes(db *shaderdb.DB, mats []*material, byName map[string]*material, rows []*prow, checks map[string]any) (map[string]*meshRes, []any, map[string]bool, [][2]string) {
	folded := map[string]string{}
	for _, m := range mats {
		folded[strings.ToLower(m.Name)] = m.Name
	}
	subsetGeometry := map[string][16]byte{}
	for _, n := range db.Subsets {
		k := strings.ToLower(n.Name)
		if _, ok := subsetGeometry[k]; !ok {
			subsetGeometry[k] = n.Hash
		}
	}
	placed := map[string][]*prow{}
	for _, r := range rows {
		placed[r.mesh] = append(placed[r.mesh], r)
	}
	meshes := map[string]*meshRes{}
	unmatched := []any{}
	st := stats{}
	suffixes := newCounter()
	missingShaders := map[string]bool{}
	var logFailed [][2]string
	var meshNames []string
	for m := range placed {
		meshNames = append(meshNames, m)
	}
	sort.Strings(meshNames)
	for _, mesh := range meshNames {
		func() {
			defer func() {
				if r := recover(); r != nil {
					logFailed = append(logFailed, [2]string{mesh, fmt.Sprint(r)})
					st["meshes_failed"]++
				}
			}()
			res, err := c.oneMesh(mesh, placed[mesh], db, byName, folded, subsetGeometry, st, suffixes, missingShaders, &unmatched)
			if err != nil {
				logFailed = append(logFailed, [2]string{mesh, err.Error()})
				st["meshes_failed"]++
				return
			}
			meshes[mesh] = res
			st["meshes_ok"]++
		}()
	}
	cm := map[string]any{}
	for k, v := range st {
		cm[k] = v
	}
	checks["meshes"] = cm
	lo := map[string]any{}
	keys := suffixes.mostCommon()
	for i, k := range keys {
		if i >= 30 {
			break
		}
		lo[k] = suffixes.n[k]
	}
	checks["subset_leftover_after_label"] = lo
	return meshes, unmatched, missingShaders, logFailed
}

func (c *ctxT) oneMesh(mesh string, prs []*prow, db *shaderdb.DB, byName map[string]*material, folded map[string]string,
	subsetGeometry map[string][16]byte, st stats, suffixes *counter, missingShaders map[string]bool, unmatched *[]any) (*meshRes, error) {
	s := c.st
	setdata, err := s.read(mesh + ".res")
	if err != nil {
		return nil, err
	}
	parsed, err := meshset.ParseSet(setdata)
	if err != nil {
		return nil, err
	}
	info := s.dbxSets(mesh)
	var assetPath any = mesh
	if len(info.fields) > 0 {
		t, ok := textOf(info.fields["Name"])
		assetPath = nullable(t, ok)
	}
	setsByID := map[string]int{}
	for _, lod := range parsed.Lods {
		for j, one := range lod.Sets {
			k := strings.ToLower(one.ID)
			if _, ok := setsByID[k]; !ok {
				setsByID[k] = j
			}
		}
	}
	uses := newCounter()
	for _, row := range prs {
		ref := row.setRef
		st["placements"]++
		switch {
		case ref == "":
			uses.add("<default>")
			st["placements_default_set"]++
		default:
			if _, ok := setsByID[strings.ToLower(ref)]; ok {
				uses.add(strings.ToLower(ref))
				st["placements_named_set_found_in_mesh_set"]++
			} else {
				uses.add("<not in mesh set> " + ref)
				st["placements_named_set_not_in_mesh_set"]++
			}
		}
	}
	usedIndexes := map[int]bool{}
	for _, k := range uses.keys {
		if j, ok := setsByID[k]; ok {
			usedIndexes[j] = true
		}
	}
	if uses.n["<default>"] > 0 {
		usedIndexes[0] = true
	}
	ap, _ := assetPath.(string)
	if ap == "" {
		ap = mesh
	}
	keyPrefix := strings.ToLower(ap) + "/"
	dbxSetByID := map[string]*dbxSet{}
	for i := range info.sets {
		dbxSetByID[strings.ToLower(info.sets[i].id)] = &info.sets[i]
	}
	subsets := map[string]any{}
	usedKeys := map[string]bool{}
	for k, lod := range parsed.Lods {
		dataName := fmt.Sprintf("%s_lod%d_data.res", mesh, k)
		if !s.has(dataName) {
			st["lod_blocks_without_data"]++
			continue
		}
		dd, err := s.read(dataName)
		if err != nil {
			return nil, err
		}
		names, err := meshset.SubsetNames(dd)
		if err != nil {
			return nil, err
		}
		st["lod_blocks"]++
		if len(names) != lod.Slots {
			st["lod_blocks_count_differs"]++
			for _, n := range names {
				*unmatched = append(*unmatched, map[string]any{"mesh": mesh, "subset": n,
					"reason": fmt.Sprintf("LOD %d: %d subsets, %d slots", k, len(names), lod.Slots)})
			}
			continue
		}
		st["lod_blocks_count_equal"]++
		for slot, name := range names {
			tail := name
			if i := strings.LastIndex(name, "|"); i >= 0 {
				tail = name[i+1:]
			}
			var variants []variant
			for j, one := range lod.Sets {
				shader := one.Shaders[slot]
				dbKey := folded[keyPrefix+strings.ToLower(shader)]
				variants = append(variants, variant{set: one.ID, setIndex: j, shader: shader, dbKey: dbKey, placed: usedIndexes[j]})
				st["slots_all_sets"]++
				st["slots_all_sets_in_db"] += b2i(dbKey != "")
				if usedIndexes[j] {
					st["slots_used_sets"]++
					st["slots_used_sets_in_db"] += b2i(dbKey != "")
					if dbKey == "" {
						missingShaders[fmt.Sprintf("%s/%s", ap, shader)] = true
					}
				} else {
					st["slots_unused_sets"]++
					st["slots_unused_sets_in_db"] += b2i(dbKey != "")
				}
				if dbKey != "" {
					geometry, ok := subsetGeometry[strings.ToLower(fmt.Sprintf("%s_lod%d/%s/standard", mesh, k, name))]
					switch {
					case !ok:
						st["geometry_test_no_subset_name_in_db"]++
					case byName[dbKey].Geometry[geometry]:
						st["geometry_test_pass"]++
					default:
						st["geometry_test_fail"]++
					}
					nextShader := one.Shaders[(slot+1)%lod.Slots]
					wrong := folded[keyPrefix+strings.ToLower(nextShader)]
					if ok && wrong != "" && strings.ToLower(nextShader) != strings.ToLower(shader) {
						if byName[wrong].Geometry[geometry] {
							st["geometry_control_next_slot_pass"]++
						} else {
							st["geometry_control_next_slot_fail"]++
						}
					}
				}
			}
			placedShaders := map[string]bool{}
			for _, v := range variants {
				if v.placed {
					placedShaders[strings.ToLower(v.shader)] = true
				}
			}
			for _, v := range variants {
				if !v.placed && !placedShaders[strings.ToLower(v.shader)] {
					st["slots_only_in_unplaced_sets"]++
					st["slots_only_in_unplaced_sets_in_db"] += b2i(v.dbKey != "")
				}
			}
			var chosen *variant
			for i := range variants {
				if variants[i].placed && variants[i].dbKey != "" {
					chosen = &variants[i]
					break
				}
			}
			if chosen == nil {
				for i := range variants {
					if variants[i].dbKey != "" {
						chosen = &variants[i]
						break
					}
				}
			}
			if chosen == nil {
				chosen = &variants[0]
			}
			labelCheck := "no_labels"
			var lab any
			first := lod.Sets[0]
			var labels []label
			if ds := dbxSetByID[strings.ToLower(first.ID)]; ds != nil {
				labels = ds.labels
			}
			if len(labels) == 0 {
				labels = info.direct
			}
			if len(labels) > 0 {
				li, leftover := matchLabel(tail, labels)
				if li < 0 {
					labelCheck = "no_label_in_name"
				} else {
					lab = labels[li].name
					hs, _ := labels[li].shader.(string)
					agree := strings.ToLower(hs) == strings.ToLower(first.Shaders[slot])
					labelCheck = "disagree"
					if agree {
						labelCheck = "agree"
					}
					nextShader := first.Shaders[(slot+1)%lod.Slots]
					if strings.ToLower(nextShader) != strings.ToLower(first.Shaders[slot]) {
						if strings.ToLower(hs) == strings.ToLower(nextShader) {
							st["label_control_next_slot_agree"]++
						} else {
							st["label_control_next_slot_disagree"]++
						}
					}
					suffixes.add(leftover)
				}
			}
			st["subsets"]++
			st["label_"+labelCheck]++
			var material *material
			if chosen.dbKey != "" {
				material = byName[chosen.dbKey]
			}
			entry := map[string]any{"lod": k, "slot": slot, "shader": chosen.shader, "shader_set": chosen.set,
				"db_key": nullable(chosen.dbKey, chosen.dbKey != ""), "source": "mesh_set_slot", "label": lab, "label_check": labelCheck,
				"textures": map[string]any{}, "params": map[string]any{}}
			if material != nil {
				entry["textures"] = material.texturesAny()
				entry["params"] = material.Params
			}
			distinct := map[string]bool{}
			for _, v := range variants {
				distinct[strings.ToLower(v.shader)] = true
			}
			if len(distinct) > 1 {
				vs := make([]any, 0, len(variants))
				for _, v := range variants {
					vs = append(vs, map[string]any{"set_index": v.setIndex, "shader": v.shader, "db_key": nullable(v.dbKey, v.dbKey != ""),
						"in_db": v.dbKey != "", "placed": v.placed})
				}
				entry["variants"] = vs
			}
			if material != nil {
				st["subsets_matched"]++
			} else {
				st["subsets_unmatched"]++
				*unmatched = append(*unmatched, map[string]any{"mesh": mesh, "subset": name, "shader": chosen.shader,
					"reason": "no set of this slot has its shader in the level shader database"})
			}
			if chosen.dbKey != "" {
				usedKeys[chosen.dbKey] = true
			}
			for _, v := range variants {
				if v.placed && v.dbKey != "" {
					usedKeys[v.dbKey] = true
				}
			}
			if _, dup := subsets[name]; dup {
				st["subset_name_repeated"]++
				name = fmt.Sprintf("%s#%d", name, slot)
			}
			subsets[name] = entry
		}
	}
	f := info.fields
	occ := ""
	if r := refOf(f["OcclusionTexture"]); r != "" {
		occ = refPartition(r)
	}
	mask := ""
	var maskV any
	if r := refOf(f["MaterialMaskingMesh"]); r != "" {
		mask = refPartition(r)
		maskV = mask
	}
	soot := []string{}
	for k := 0; k < parsed.LodCount; k++ {
		n := fmt.Sprintf("%s_lod%d_Soot", mesh, k)
		if s.has(n + ".res") {
			soot = append(soot, n)
		}
	}
	var irradiance any
	if s.has(mesh + "_Irradiance.res") {
		irradiance = mesh + "_Irradiance"
	}
	shaderSets := []any{}
	nsets := 0
	if len(parsed.Lods) > 0 {
		nsets = len(parsed.Lods[0].Sets)
	}
	for j := 0; j < nsets; j++ {
		id := parsed.Lods[0].Sets[j].ID
		n := uses.n[strings.ToLower(id)]
		if j == 0 {
			n += uses.n["<default>"]
		}
		lods := []any{}
		for _, lod := range parsed.Lods {
			if j < len(lod.Sets) {
				lods = append(lods, lod.Sets[j].Shaders)
			}
		}
		labelsOut := map[string]any{}
		dset := dbxSetByID[strings.ToLower(id)]
		if dset != nil {
			for _, l := range dset.labels {
				k := "null"
				if s, ok := l.name.(string); ok {
					k = s
				}
				labelsOut[k] = l.shader
			}
		}
		shaderSets = append(shaderSets, map[string]any{"index": j, "id": id, "placements": n, "lods": lods, "labels": labelsOut, "id_in_dbx_sets": dset != nil})
	}
	var notIn []string
	for _, k := range uses.keys {
		if strings.HasPrefix(k, "<not") {
			notIn = append(notIn, k)
		}
	}
	var occV any
	if occ != "" {
		if t, ok := s.textureName(occ); ok {
			occV = t
		} else {
			occV = occ
		}
	}
	_, occResolved := s.textureName(occ)
	if occ == "" {
		occResolved = false
	}
	e := s.info(mesh + ".res")
	out := map[string]any{"asset": assetPath, "asset_type": info.asset, "set_resource_type": e.Type, "lod_settings": parsed.LodSettings,
		"lod_count": parsed.LodCount, "placements": len(prs), "shader_sets": shaderSets, "subsets": subsets,
		"placements_with_set_not_in_mesh_set": nz(notIn), "occlusion_texture": occV, "occlusion_texture_resolved": occResolved,
		"material_mask": maskV, "material_mask_resolved": mask != "" && s.has(mask+".res"), "soot": soot, "irradiance": irradiance}
	occTex := ""
	if occV != nil {
		occTex = occV.(string)
	}
	return &meshRes{json: out, occlusion: occTex, keys: usedKeys}, nil
}

// ---- environment, unresolved references, usage

func allRefs(n *jnode, out *[]string) {
	if v := n.Attrs["ref"]; v != "" && v != "null" && strings.Contains(v, "/") {
		*out = append(*out, v)
	}
	for _, ch := range n.Children {
		allRefs(ch, out)
	}
}

func scanPrintable(data []byte, minLen int, f func(string)) {
	i := 0
	for i < len(data) {
		if data[i] < 0x20 || data[i] > 0x7e {
			i++
			continue
		}
		j := i
		for j < len(data) && data[j] >= 0x20 && data[j] <= 0x7e {
			j++
		}
		if j-i >= minLen {
			f(string(data[i:j]))
		}
		i = j
	}
}

func (c *ctxT) environment(mats []*material) map[string]any {
	s := c.st
	terrain := strings.ToLower("Terrains/" + c.m.Terrain + "/")
	sections := []struct {
		name     string
		prefix   string
		resTypes []string
		dbPref   []string
	}{
		{"terrain", terrain, []string{"VisualTerrain", "Terrain", "TerrainMaterialMap", "TerrainHeightfield"}, []string{terrain, "systems/terrain"}},
		{"sky", c.m.Weather, []string{"WeatherSystem"}, []string{"systems/weather", "weather/"}},
		{"water", terrain, []string{"VisualWater", "WaterMesh"}, []string{"shaders/water", "systems/water"}},
	}
	var allDbx []string
	for k := range s.index {
		if strings.HasSuffix(k, ".dbx") {
			allDbx = append(allDbx, k)
		}
	}
	sort.Strings(allDbx)
	out := map[string]any{}
	for _, sec := range sections {
		refsFound := map[string]bool{}
		unresolved := map[string]bool{}
		scanned := 0
		for _, name := range allDbx {
			if !strings.HasPrefix(name, sec.prefix) {
				continue
			}
			if sec.name != "sky" && (sec.name == "water") != strings.Contains(name, "water") {
				continue
			}
			tree := s.loadTree(name)
			if tree == nil {
				continue
			}
			scanned++
			var refs []string
			for _, part := range tree.Tree {
				allRefs(part, &refs)
			}
			for _, v := range refs {
				p := refPartition(v)
				if tex, ok := s.textureName(p); ok {
					refsFound[tex] = true
				} else if !s.has(p + ".dbx") {
					unresolved[p] = true
				}
			}
		}
		var mt []string
		for _, m := range mats {
			low := strings.ToLower(m.Name)
			for _, p := range sec.dbPref {
				if strings.HasPrefix(low, p) {
					mt = append(mt, m.Name)
					break
				}
			}
		}
		sort.Strings(mt)
		resTextures := map[string]bool{}
		var resEntries []string
		for _, e := range s.ofType(sec.resTypes...) {
			resEntries = append(resEntries, e.Name)
			data, err := s.read(e.Name)
			if err != nil {
				continue
			}
			scanPrintable(data, 6, func(str string) {
				if tex, ok := s.textureName(str); ok {
					resTextures[tex] = true
				}
			})
		}
		sort.Strings(resEntries)
		dbTex := map[string]bool{}
		byName := map[string]*material{}
		for _, m := range mats {
			byName[m.Name] = m
		}
		for _, n := range mt {
			for _, r := range byName[n].ByRegister {
				dbTex[r.Path] = true
			}
		}
		out[sec.name] = map[string]any{"dbx_scanned": scanned, "dbx_textures": nz(sortedKeys(refsFound)),
			"dbx_refs_without_dbx": nz(sortedKeys(unresolved)), "res_entries": nz(resEntries), "res_string_textures": nz(sortedKeys(resTextures)),
			"shader_db_materials": nz(mt), "shader_db_textures": nz(sortedKeys(dbTex))}
	}
	return out
}

type closureT struct {
	reached    []string
	unresolved []string
}

type unresolvedRes struct {
	total       int
	counts      map[string]any
	shadersNot  []string
	texturesNot []string
	other       []string
}

func (c *ctxT) classifyUnresolved(mats []*material) (*unresolvedRes, *closureT, error) {
	var raw struct {
		Reached    []string       `json:"reached"`
		Unresolved map[string]any `json:"unresolved"`
	}
	if err := readJSON(filepath.Join(c.root, "_status", "closure.json"), &raw); err != nil {
		return nil, nil, err
	}
	cl := &closureT{reached: raw.Reached, unresolved: sortedKeys(raw.Unresolved)}
	suffixes := map[string]bool{}
	for _, m := range mats {
		low := strings.ToLower(m.Name)
		suffixes[low] = true
		for i := 0; i < len(low); i++ {
			if low[i] == '/' {
				suffixes[low[i+1:]] = true
			}
		}
	}
	counts := map[string]int{}
	res := &unresolvedRes{total: len(cl.unresolved)}
	for _, p := range cl.unresolved {
		low := strings.ToLower(p)
		switch {
		case suffixes[low]:
			counts["shader_in_level_db"]++
		case func() bool { _, ok := c.st.textureName(p); return ok }():
			counts["texture_res_without_dbx"]++
		case strings.Contains(low, "/shader"):
			counts["shader_like_path_not_in_level_db"]++
			res.shadersNot = append(res.shadersNot, p)
		case strings.Contains(low, "/textures/") || strings.HasPrefix(low, "textures/"):
			counts["texture_like_path_not_in_archives"]++
			res.texturesNot = append(res.texturesNot, p)
		default:
			counts["other"]++
			res.other = append(res.other, p)
		}
	}
	res.counts = map[string]any{}
	for k, v := range counts {
		res.counts[k] = v
	}
	sort.Strings(res.shadersNot)
	sort.Strings(res.texturesNot)
	sort.Strings(res.other)
	return res, cl, nil
}

func (c *ctxT) textureUsage(mats []*material, byName map[string]*material, meshes map[string]*meshRes, env map[string]any, cl *closureT) map[string]map[string]bool {
	usage := map[string]map[string]bool{}
	add := func(path, reason string) {
		k := strings.ToLower(path)
		if usage[k] == nil {
			usage[k] = map[string]bool{}
		}
		usage[k][reason] = true
	}
	for _, m := range meshes {
		if m.occlusion != "" {
			add(m.occlusion, "placed_mesh")
		}
		for key := range m.keys {
			for _, r := range byName[key].ByRegister {
				add(r.Path, "placed_mesh")
			}
		}
	}
	for section, d := range env {
		dm := d.(map[string]any)
		for _, f := range []string{"dbx_textures", "shader_db_textures", "res_string_textures"} {
			for _, p := range dm[f].([]string) {
				add(p, section)
			}
		}
	}
	for _, m := range mats {
		for _, r := range m.ByRegister {
			add(r.Path, "level_shader_db")
			for _, p := range r.OtherPaths {
				add(p, "level_shader_db")
			}
		}
	}
	for _, p := range cl.reached {
		add(p, "closure")
	}
	for _, p := range cl.unresolved {
		add(p, "closure")
	}
	for _, e := range c.st.ofType("ITexture") {
		low := strings.ToLower(e.Name)
		for _, p := range c.m.MapFolders {
			if strings.HasPrefix(low, strings.ToLower(p)) {
				add(e.Name[:len(e.Name)-4], "map_folder")
				break
			}
		}
	}
	return usage
}

// ---- build

type ctxT struct {
	st   *store
	m    *mapDef
	root string
}

type matResult struct {
	doc    map[string]any
	usage  map[string]map[string]bool
	failed [][2]string
}

func (c *ctxT) build() (*matResult, error) {
	checks := map[string]any{}
	dbPaths := map[string]string{}
	dbs := map[string]*shaderdb.DB{}
	dbErrors := map[string]string{}
	for _, v := range []string{"Dx9", "Dx10", "Dx11"} {
		p := fmt.Sprintf("Levels/%s/Shaders/%s_Single.res", c.m.Level, v)
		dbPaths[v] = p
		data, err := c.st.read(p)
		if err == nil {
			var db *shaderdb.DB
			db, err = shaderdb.Parse(data)
			if err == nil {
				dbs[v] = db
			}
		}
		if err != nil {
			dbErrors[v] = err.Error()
		}
	}
	db := dbs["Dx9"]
	if db == nil {
		return nil, fmt.Errorf("Dx9 database failed: %v", dbErrors)
	}
	mats, err := compileMaterials(db, checks)
	if err != nil {
		return nil, err
	}
	byName := map[string]*material{}
	for _, m := range mats {
		byName[m.Name] = m
	}
	names := map[[16]byte]string{}
	for _, n := range db.Materials {
		names[n.Hash] = n.Name
	}
	byMaterial := map[[16]byte][]int{}
	for i, k := range db.Keys {
		byMaterial[k.Material] = append(byMaterial[k.Material], i)
	}
	eq := 0
	for h, l := range db.Lists {
		got := make([]int, len(l))
		for i, v := range l {
			got[i] = int(v)
		}
		sort.Ints(got)
		want := byMaterial[h]
		same := len(got) == len(want)
		for i := 0; same && i < len(got); i++ {
			same = got[i] == want[i]
		}
		if same {
			eq++
		}
	}
	checks["lists_equal_rows_with_that_material_hash"] = map[string]any{"equal": eq, "total": len(db.Lists)}
	named := 0
	for _, k := range db.Keys {
		if _, ok := names[k.Material]; ok {
			named++
		}
	}
	checks["material_hash_named"] = map[string]any{"named": named, "total": len(db.Keys)}
	for _, sh := range []struct {
		label string
		shift int
	}{{"keys_parallel_solutions", 0}, {"keys_parallel_control_shift_by_one", 1}} {
		bound := map[[16]byte]map[uint32]map[string]bool{}
		count := len(db.Solutions)
		for i, k := range db.Keys {
			state := &db.States[db.Solutions[(i+sh.shift)%count].PsState]
			for _, t := range state.Textures {
				if bound[k.Material] == nil {
					bound[k.Material] = map[uint32]map[string]bool{}
				}
				r := t.Index & 0xFF
				if bound[k.Material][r] == nil {
					bound[k.Material][r] = map[string]bool{}
				}
				bound[k.Material][r][t.Path] = true
			}
		}
		one := 0
		for _, regs := range bound {
			all := true
			for _, p := range regs {
				if len(p) != 1 {
					all = false
					break
				}
			}
			if all {
				one++
			}
		}
		checks[sh.label] = map[string]any{"materials_with_one_path_per_register": one, "materials_with_textures": len(bound)}
	}
	pathSet := map[string]bool{}
	for _, st := range db.States {
		for _, t := range st.Textures {
			pathSet[t.Path] = true
		}
	}
	paths := sortedKeys(pathSet)
	missing := []string{}
	for _, p := range paths {
		if _, ok := c.st.textureName(p); !ok {
			missing = append(missing, p)
		}
	}
	checks["dx9_texture_paths_resolve_to_itexture"] = map[string]any{"resolved": len(paths) - len(missing), "total": len(paths), "missing": missing}
	for _, v := range []string{"Dx10", "Dx11"} {
		other := dbs[v]
		if other == nil {
			continue
		}
		op := map[string]bool{}
		for _, st := range other.States {
			for _, t := range st.Textures {
				op[t.Path] = true
			}
		}
		res := 0
		miss := []string{}
		for _, p := range sortedKeys(op) {
			if _, ok := c.st.textureName(p); ok {
				res++
			} else {
				miss = append(miss, p)
			}
		}
		checks[v+"_texture_paths_resolve_to_itexture"] = map[string]any{"resolved": res, "total": len(op), "missing": miss}
		a, b := map[string]bool{}, map[string]bool{}
		for _, n := range other.Materials {
			a[n.Name] = true
		}
		for _, n := range db.Materials {
			b[n.Name] = true
		}
		same := len(a) == len(b)
		for k := range a {
			if !b[k] {
				same = false
			}
		}
		checks[v+"_material_names_equal_dx9"] = same
		compareDXBC(db, mats, byName, other, checks, v)
	}
	rows, err := c.st.loadPlacements(c.m.Level)
	if err != nil {
		return nil, err
	}
	meshes, unmatched, missingShaders, failed := c.buildMeshes(db, mats, byName, rows, checks)
	env := c.environment(mats)
	unres, cl, err := c.classifyUnresolved(mats)
	if err != nil {
		return nil, err
	}
	checks["closure_unresolved"] = map[string]any{"total": unres.total, "counts": unres.counts}
	usage := c.textureUsage(mats, byName, meshes, env, cl)

	shaders := map[string]any{}
	for _, m := range mats {
		shaders[m.Name] = m.json()
	}
	meshJSON := map[string]any{}
	for k, m := range meshes {
		meshJSON[k] = m.json
	}
	failedOut := []any{}
	for _, f := range failed {
		failedOut = append(failedOut, []any{f[0], f[1]})
	}
	doc := map[string]any{
		"about":            "Mesh subset to surface shader to textures, from cooked data. notes/materials_textures.md has the tests.",
		"primary_database": dbPaths["Dx9"], "checks": checks, "meshes": meshJSON, "shaders": shaders, "environment": env,
		"missing_shaders":                     map[string]any{"placed_sets": nz(sortedKeys(missingShaders)), "closure_refs_not_in_level_db": nz(unres.shadersNot)},
		"textures_referenced_not_in_archives": nz(unres.texturesNot), "unmatched": unmatched, "failed_meshes": failedOut,
		"closure_unresolved_other": nz(unres.other),
	}
	return &matResult{doc: doc, usage: usage, failed: failed}, nil
}

func runMaterials(game, mapName, out string) error {
	start := time.Now()
	c, err := newCtx(game, mapName, out)
	if err != nil {
		return err
	}
	res, err := c.build()
	if err != nil {
		return err
	}
	if err := writeJSON(filepath.Join(c.root, "materials.json"), res.doc); err != nil {
		return err
	}
	fmt.Printf("materials.json: %d shaders, %d meshes, %d failed meshes; %.1fs\n", len(res.doc["shaders"].(map[string]any)),
		len(res.doc["meshes"].(map[string]any)), len(res.failed), time.Since(start).Seconds())
	return nil
}

func newCtx(game, mapName, out string) (*ctxT, error) {
	m, err := loadMap(game, mapName)
	if err != nil {
		return nil, err
	}
	root, err := filepath.Abs(out)
	if err != nil {
		return nil, err
	}
	st, err := openStore(game, root, m)
	if err != nil {
		return nil, err
	}
	return &ctxT{st: st, m: m, root: root}, nil
}
