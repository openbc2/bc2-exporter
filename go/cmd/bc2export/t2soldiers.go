package main

// bc2export t2-soldiers: port of the earlier browser prototype (+ the kit part of soldier_kits.py): the GLSL surface programs
// of the soldier meshes' pixel shaders (soldiermat.json). Inputs come from the game folder only: the kit DBX files and mesh GLBs
// through the world context (worldsoldiers) and the DX9 shader text dump; the programs are made by internal/shsurvey (the
// soldier subclass of surface.Material is its hooks: no fade input, the neutral-light decomposition) and validated in
// t2soldiersval.go. What soldier_materials.py does with --controls (mutants, the face report) only fills the validation file and
// is not ported.
//
// t2SoldiersBuild is the in-process entry point the soldiers part of `world` can call.

import (
	"crypto/sha1"
	"encoding/hex"
	"flag"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"bc2export/internal/shaderdb"
	"bc2export/internal/shsurvey"
)

const (
	t2sTolerance = 1e-9
	t2sGapFloor  = 0.05
)

var (
	t2sDataTexture = regexp.MustCompile(`(?i)(^nm_|_nm$|_n$|^msk_|mask|(^|_)oc($|_|rgb|rgg|\d)|occlusion|skyoc|testnoise|shadow|^dirtmap_\d+$|_s$|_spec)`)
	t2sOcclusion   = regexp.MustCompile(`(?i)(^|_)(oc|occlusion)($|_|rgb|rgg|\d)`)
	t2sTexLine     = regexp.MustCompile(`texture\[\d+\] index=0x\w+ reg\(low byte\)=(\d+) .*?path=(.+?)\s+ctab_sampler=(\S+)`)
	t2sRowHead     = regexp.MustCompile(`^(\d+)\s+variant=(\w+)`)
	t2sRowFlags    = regexp.MustCompile(`flags40=([0-9a-f]+)`)
	t2sRowPS       = regexp.MustCompile(`PS db\.ps\[(\d+)\] -> unique file (ps_\d+\.txt)`)
	t2sRowGeo      = regexp.MustCompile(`geometry16=([0-9a-f]{32})`)
	t2sRowVS       = regexp.MustCompile(`VS db\.vs\[(\d+)\] -> unique file (vs_\d+\.txt)`)
)

func t2sIsSrgb(path string) bool { return !t2sDataTexture.MatchString(t2Basename(path)) }

// ---- primitives (soldier_kits.kit_primitives)

type t2sPrim struct {
	dbKey   string
	uv      []int // sorted, distinct
	normal  int
	uvKey   string
	sortKey string
	geos    []t2sGeoReq // the mesh subsets drawn with this entry (rowByGeometry)
}

func t2sKitPrimitives(c *worldCtx) ([]t2sPrim, error) {
	e := newSolExport(c)
	meshPaths := map[string]string{}
	for _, en := range c.st.ofType("MeshData") {
		if mt := lodFile.FindStringSubmatch(en.Name); mt != nil {
			if _, ok := meshPaths[strings.ToLower(mt[1])]; !ok {
				meshPaths[strings.ToLower(mt[1])] = mt[1]
			}
		}
	}
	var stems []string
	seen := map[string]bool{}
	for _, team := range solTeams {
		for _, kit := range solKits {
			for _, up := range []bool{false, true} {
				name := solKitFiles[kit]
				if up {
					name = "UPG_" + name
				}
				k, err := e.readKit(team, name, meshPaths)
				if err != nil {
					return nil, err
				}
				for _, m := range k.meshes {
					if !seen[m] {
						seen[m] = true
						stems = append(stems, m)
					}
				}
			}
		}
	}
	sort.Strings(stems)
	var found []t2sPrim
	set := map[string]int{}
	stats := 0
	for _, stem := range stems {
		prims, err := e.loadPrimitives(stem, &stats)
		if err != nil {
			return nil, err
		}
		for _, p := range prims {
			dbKey := p.stem + "/" + p.shader
			uv := append([]int(nil), p.uvOffsets...)
			sort.Ints(uv)
			key := t2sEntryKey(dbKey, uv, p.normalOffset)
			if at, ok := set[key]; ok {
				found[at].geos = append(found[at].geos, p.geo)
				continue
			}
			set[key] = len(found)
			found = append(found, t2sPrim{dbKey: dbKey, uv: uv, normal: p.normalOffset, uvKey: key, geos: []t2sGeoReq{p.geo}})
		}
	}
	sort.Slice(found, func(i, j int) bool {
		a, b := found[i], found[j]
		if a.dbKey != b.dbKey {
			return a.dbKey < b.dbKey
		}
		for k := 0; k < len(a.uv) && k < len(b.uv); k++ {
			if a.uv[k] != b.uv[k] {
				return a.uv[k] < b.uv[k]
			}
		}
		if len(a.uv) != len(b.uv) {
			return len(a.uv) < len(b.uv)
		}
		return a.normal < b.normal
	})
	return found, nil
}

func t2sEntryKey(dbKey string, uv []int, normal int) string {
	p := make([]string, len(uv))
	for i, o := range uv {
		p[i] = strconv.Itoa(o)
	}
	return fmt.Sprintf("%s#%s#%d", dbKey, strings.Join(p, ","), normal)
}

// ---- dump readers: rows, vertex declarations, the normal input of a vertex shader

type t2sRow struct {
	variant, ps, vs string
	flags           string // the row's flags40 (first byte 00 = the colour pass, 05 = another pass of the same material)
	vsDB            int    // db.vs index (material-programs `vs`)
	tex             map[int]shsurvey.TexEntry
	row             int      // db solution / key index (the dump's "=== row N")
	geo             string   // the key's geometry16 (hex)
	decl            []t2Decl // stream-0 declaration of db.Vs[vsDB] (set by rowByGeometry)
	state           *shaderdb.RenderState
}

// t2sGeoReq is the mesh subset a (db key, uv, normal) entry is drawn for: the name-table key `<mesh>_lod<N>/<subset>/Standard` and
// the subset's bones per vertex (MeshData Subset.FieldU8, 0 for a static mesh).
type t2sGeoReq struct {
	subsetKey string
	bones     int
}

type t2sCtx struct {
	survey   *shsurvey.Survey
	dump     *shsurvey.Dump
	index    map[string]shsurvey.IndexEntry
	rows     map[string][]t2sRow
	decls    map[string][][]t2Decl
	normals  map[string]int // -1: None
	psText   map[string]string
	defs     map[string]*shsurvey.Prog
	pairs    map[string]*t2sPair
	zeroCh   map[[2]int]bool
	zeroSets map[string][][]t2sZero
	w        *t2wState // t2-weapons: the patches weapon_materials.py puts on this module (nil for the soldiers)
	// the level shader database the dump was made from (attachDB): declarations, geometry name table, solution state
	db        *shaderdb.DB
	subsetGeo map[string]string      // casefold name-table key -> geometry16 (hex)
	geoOf     map[string][]t2sGeoReq // entry key (t2sEntryKey) -> the subsets drawn with it, first registered first
	chosen    map[string]*t2sRow     // entry key -> rowByGeometry result (nil = none)
	chosenWhy map[string]string      // entry key -> why no row
}

// attachDB gives the context its level shader database (the .res the dump was made from).
func (c *t2sCtx) attachDB(db *shaderdb.DB) {
	c.db = db
	c.subsetGeo = map[string]string{}
	for _, s := range db.Subsets {
		c.subsetGeo[shsurvey.Casefold(s.Name)] = hex.EncodeToString(s.Hash[:])
	}
	c.geoOf = map[string][]t2sGeoReq{}
	c.chosen = map[string]*t2sRow{}
	c.chosenWhy = map[string]string{}
}

// noteGeometry registers the mesh subset an entry (db key, uv offsets, normal offset) is drawn for; chooseRow then picks the row the
// client draws that subset with (rowByGeometry). Registered again with another subset, the entry keeps the first and the other is checked
// for the same declaration (geometryConflicts).
func (c *t2sCtx) noteGeometry(dbKey string, uv []int, normal int, req t2sGeoReq) {
	if c.geoOf == nil {
		return
	}
	key := t2sEntryKey(dbKey, distinctSorted(uv), normal)
	for _, r := range c.geoOf[key] {
		if r.subsetKey == req.subsetKey {
			return
		}
	}
	c.geoOf[key] = append(c.geoOf[key], req)
}

// t2sGeoOf is the geometry request of a GLB primitive: `<stem>_lod<lod>/<subset>/Standard` from its extras (meshes.go: subset, lod,
// influences_field).
func t2sGeoOf(stem string, extras *omap) t2sGeoReq {
	lod := 0
	if v := omGet(extras, "lod"); v != nil {
		lod = omInt(v)
	}
	bones := 0
	if v := omGet(extras, "influences_field"); v != nil {
		bones = omInt(v)
	}
	return t2sGeoReq{subsetKey: fmt.Sprintf("%s_lod%d/%s/Standard", stem, lod, asStr(omGet(extras, "subset"))), bones: bones}
}

// d3dDeclTypes: D3DDECLTYPE names by value.
var d3dDeclTypes = []string{"FLOAT1", "FLOAT2", "FLOAT3", "FLOAT4", "D3DCOLOR", "UBYTE4", "SHORT2", "SHORT4", "UBYTE4N", "SHORT2N", "SHORT4N",
	"USHORT2N", "USHORT4N", "UDEC3", "DEC3N", "FLOAT16_2", "FLOAT16_4"}

// d3dDeclUsages: D3DDECLUSAGE names by value.
var d3dDeclUsages = []string{"POSITION", "BLENDWEIGHT", "BLENDINDICES", "NORMAL", "PSIZE", "TEXCOORD", "TANGENT", "BINORMAL", "TESSFACTOR",
	"POSITIONT", "COLOR", "FOG", "DEPTH", "SAMPLE"}

// dbDecl is the stream-0 part of a database vertex shader's stored declaration in the t2Decl form.
func dbDecl(sh shaderdb.Shader) ([]t2Decl, error) {
	var out []t2Decl
	for _, e := range sh.Decl {
		if e.Stream != 0 {
			continue
		}
		if int(e.Type) >= len(d3dDeclTypes) || int(e.Usage) >= len(d3dDeclUsages) {
			return nil, fmt.Errorf("declaration element type %d usage %d out of range", e.Type, e.Usage)
		}
		out = append(out, t2Decl{offset: int(e.Offset), typ: d3dDeclTypes[e.Type], index: int(e.UsageIndex), usage: d3dDeclUsages[e.Usage]})
	}
	return out, nil
}

func sameDecl(a, b []t2Decl) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// rowByGeometry is the row the client draws a mesh subset with (re:S2629): the material's rows whose key
// geometry is the subset's (name table `<mesh>_lod<N>/<subset>/Standard`), with flag bytes 0, 8, 14 = 00 and byte 39 = 02 (the colour
// pass; the filter of the Rust resolver, soldiers.rs). Rows with different declarations are told apart by flag byte 3 = bones per
// vertex (the subset's FieldU8); rows with one declaration (pixel shader permutations) by the old score: no pointLight, no texldp, then
// the file names. The declaration is the row VS's stored one. Returns nil and why when the subset or the row is missing.
func (c *t2sCtx) rowByGeometry(dbKey string, req t2sGeoReq) (*t2sRow, string, error) {
	geo, ok := c.subsetGeo[shsurvey.Casefold(req.subsetKey)]
	if !ok {
		return nil, "subset " + req.subsetKey + " not in the geometry name table", nil
	}
	rows, err := c.parseRows(dbKey)
	if err != nil {
		return nil, "", err
	}
	var cands []t2sRow
	for _, r := range rows {
		if r.geo != geo || r.ps == "" || r.vs == "" {
			continue
		}
		fl, err := hex.DecodeString(r.flags)
		if err != nil || len(fl) != 40 {
			return nil, "", fmt.Errorf("%s row %d: flags40 %q", dbKey, r.row, r.flags)
		}
		if fl[0] != 0 || fl[8] != 0 || fl[14] != 0 || fl[39] != 2 {
			continue
		}
		if r.vsDB < 0 || r.vsDB >= len(c.db.Vs) || r.row < 0 || r.row >= len(c.db.Solutions) {
			return nil, "", fmt.Errorf("%s row %d: vs %d out of the database", dbKey, r.row, r.vsDB)
		}
		if r.decl, err = dbDecl(c.db.Vs[r.vsDB]); err != nil {
			return nil, "", fmt.Errorf("%s row %d: %w", dbKey, r.row, err)
		}
		r.state = nil
		cands = append(cands, r)
	}
	if len(cands) == 0 {
		return nil, "no colour-pass row of geometry " + geo + " (" + req.subsetKey + ")", nil
	}
	distinct := func(rs []t2sRow) int {
		var seen [][]t2Decl
		for _, r := range rs {
			found := false
			for _, d := range seen {
				if sameDecl(d, r.decl) {
					found = true
				}
			}
			if !found {
				seen = append(seen, r.decl)
			}
		}
		return len(seen)
	}
	if distinct(cands) > 1 {
		var byBones []t2sRow
		for _, r := range cands {
			fl, _ := hex.DecodeString(r.flags)
			if int(fl[3]) == req.bones {
				byBones = append(byBones, r)
			}
		}
		if len(byBones) == 0 || distinct(byBones) > 1 {
			return nil, fmt.Sprintf("%d rows with %d declarations for geometry %s, none told apart by bones per vertex %d", len(cands), distinct(cands), geo, req.bones), nil
		}
		cands = byBones
	}
	type scored struct {
		point, noP bool
		row        t2sRow
	}
	var all []scored
	for _, r := range cands {
		text, err := c.dump.ReadShader(r.ps)
		if err != nil {
			return nil, "", err
		}
		head, _, _ := strings.Cut(text, "---- disassembly")
		all = append(all, scored{strings.Contains(head, "pointLight"), !strings.Contains(text, "texldp"), r})
	}
	sort.SliceStable(all, func(i, j int) bool {
		a, b := all[i], all[j]
		if a.point != b.point {
			return !a.point
		}
		if a.noP != b.noP {
			return !a.noP
		}
		if a.row.ps != b.row.ps {
			return a.row.ps < b.row.ps
		}
		return a.row.vs < b.row.vs
	})
	r := all[0].row
	sol := c.db.Solutions[r.row]
	st, err := shaderdb.DecodeState(sol.Flags, sol.AlphaRef)
	if err != nil {
		return nil, "", fmt.Errorf("%s row %d: %w", dbKey, r.row, err)
	}
	r.state = &st
	return &r, "", nil
}

func newT2sCtx(survey *shsurvey.Survey) (*t2sCtx, error) {
	idx, err := survey.Dump.Index()
	if err != nil {
		return nil, err
	}
	return &t2sCtx{survey: survey, dump: survey.Dump, index: idx, rows: map[string][]t2sRow{}, decls: map[string][][]t2Decl{},
		normals: map[string]int{}, psText: map[string]string{}, defs: map[string]*shsurvey.Prog{}, pairs: map[string]*t2sPair{},
		zeroCh: map[[2]int]bool{}, zeroSets: map[string][][]t2sZero{}}, nil
}

func (c *t2sCtx) parseRows(dbKey string) ([]t2sRow, error) {
	ent, ok := c.index[shsurvey.Casefold(dbKey)]
	if !ok {
		return nil, fmt.Errorf("KeyError: %s", pyStrRepr(shsurvey.Casefold(dbKey)))
	}
	if r, ok := c.rows[ent.File]; ok {
		return r, nil
	}
	text, err := c.dump.ReadFile(ent.File)
	if err != nil {
		return nil, err
	}
	var rows []t2sRow
	for _, block := range shsurvey.SplitRows(text) {
		if t2sRowHead.FindStringSubmatch(block) == nil {
			return nil, fmt.Errorf("AttributeError: row header not found")
		}
		head := t2sRowHead.FindStringSubmatch(block)
		r := t2sRow{variant: head[2], tex: map[int]shsurvey.TexEntry{}}
		r.row, _ = strconv.Atoi(head[1])
		if m := t2sRowGeo.FindStringSubmatch(block); m != nil {
			r.geo = m[1]
		}
		if m := t2sRowFlags.FindStringSubmatch(block); m != nil {
			r.flags = m[1]
		}
		if m := t2sRowPS.FindStringSubmatch(block); m != nil {
			r.ps = m[2]
		}
		if m := t2sRowVS.FindStringSubmatch(block); m != nil {
			r.vs = m[2]
			r.vsDB, _ = strconv.Atoi(m[1])
		}
		for _, m := range t2sTexLine.FindAllStringSubmatch(block, -1) {
			reg, _ := strconv.Atoi(m[1])
			r.tex[reg] = shsurvey.TexEntry{Path: m[2], Ctab: m[3]}
		}
		rows = append(rows, r)
	}
	c.rows[ent.File] = rows
	return rows, nil
}

func pyStrRepr(s string) string {
	if strings.Contains(s, "'") && !strings.Contains(s, `"`) {
		return `"` + s + `"`
	}
	return "'" + strings.ReplaceAll(s, "'", `\'`) + "'"
}

func (c *t2sCtx) standardRows(dbKey string) ([]t2sRow, error) {
	rows, err := c.parseRows(dbKey)
	if err != nil {
		return nil, err
	}
	var out []t2sRow
	for _, r := range rows {
		if r.variant == "Standard" && r.ps != "" && r.vs != "" && r.ps != "ps_0162.txt" {
			out = append(out, r)
		}
	}
	return out, nil
}

func (c *t2sCtx) declBlocks(vs string) ([][]t2Decl, error) {
	if b, ok := c.decls[vs]; ok {
		return b, nil
	}
	text, err := c.dump.ReadShader(vs)
	if err != nil {
		return nil, err
	}
	head, _, _ := strings.Cut(text, "CTAB")
	var blocks [][]t2Decl
	for _, m := range t2DeclRe.FindAllStringSubmatch(head, -1) {
		idx0, _ := strconv.Atoi(m[1])
		stream, _ := strconv.Atoi(m[2])
		off, _ := strconv.Atoi(m[3])
		uidx, _ := strconv.Atoi(m[6])
		if idx0 == 0 {
			blocks = append(blocks, nil)
		}
		if stream == 0 {
			if len(blocks) == 0 {
				return nil, fmt.Errorf("IndexError: list index out of range")
			}
			blocks[len(blocks)-1] = append(blocks[len(blocks)-1], t2Decl{off, m[4], uidx, m[5]})
		}
	}
	c.decls[vs] = blocks
	return blocks, nil
}

func t2sOffsetsOf(block []t2Decl) map[int]bool {
	out := map[int]bool{}
	for _, e := range block {
		out[e.offset] = true
		if e.typ == "FLOAT16_4" {
			out[e.offset+4] = true
		}
	}
	return out
}

// normalInput is vs_normal_input: the usage index of the vertex input the tangent frame (texcoord2) is built from; -1 for None.
func (c *t2sCtx) normalInput(vs string) (int, error) {
	if n, ok := c.normals[vs]; ok {
		return n, nil
	}
	text, err := c.dump.ReadShader(vs)
	if err != nil {
		return 0, err
	}
	g := shsurvey.NewGraph()
	machine, outs, _, err := shsurvey.LoadVSText(g, text)
	if err != nil {
		return 0, err
	}
	found := -1
	if register, ok := outs[2]; ok {
		if lanes, ok := machine.Reg[register]; ok {
			seen := map[int]bool{}
			for _, lane := range lanes[:3] {
				stack := []int{lane}
				for len(stack) > 0 {
					n := stack[len(stack)-1]
					stack = stack[:len(stack)-1]
					if seen[n] {
						continue
					}
					seen[n] = true
					t := g.List[n]
					switch {
					case t.Kind == "in" && t.Sem.IsInt && t.Sem.N > 2:
						if found < 0 || t.Sem.N < found {
							found = t.Sem.N
						}
					case t.Kind != "lit" && t.Kind != "cst" && t.Kind != "unk" && t.Kind != "tex" && t.Kind != "in":
						stack = append(stack, t.A...)
					}
				}
			}
		}
	}
	c.normals[vs] = found
	return found, nil
}

func equalInts(a, b []int) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// uvOf is uv_of: the UV offsets one declaration reads from a primitive, nil for None.
func (c *t2sCtx) uvOf(block []t2Decl, uvOffsets []int, normalOffset int, vs string) ([]int, error) {
	wanted, err := c.normalInput(vs)
	if err != nil {
		return nil, err
	}
	if wanted < 0 {
		return nil, nil
	}
	first := -1
	for _, e := range block {
		if e.index == wanted {
			first = e.offset
			break
		}
	}
	if first != normalOffset {
		return nil, nil
	}
	lo := uvOffsets[0]
	have := map[int]bool{}
	for _, o := range uvOffsets {
		have[o] = true
	}
	var uv []int
	for o := range t2sOffsetsOf(block) {
		if o >= lo {
			uv = append(uv, o)
		}
	}
	if len(uv) == 0 {
		return nil, nil
	}
	sort.Ints(uv)
	for _, o := range uv {
		if !have[o] {
			return nil, nil
		}
	}
	return uv, nil
}

// reads is reads(): the largest UV offset set a declaration of the vertex shader reads from this primitive, nil for None.
func (c *t2sCtx) reads(vs string, uvOffsets []int, normalOffset int) ([]int, error) {
	blocks, err := c.declBlocks(vs)
	if err != nil {
		return nil, err
	}
	var best []int
	for _, b := range blocks {
		uv, err := c.uvOf(b, uvOffsets, normalOffset, vs)
		if err != nil {
			return nil, err
		}
		if uv != nil && (best == nil || len(uv) > len(best)) {
			best = uv
		}
	}
	return best, nil
}

// readBlock is the vertex declaration reads() picks (first block with the largest UV set), nil for None.
func (c *t2sCtx) readBlock(vs string, uvOffsets []int, normalOffset int) ([]t2Decl, error) {
	blocks, err := c.declBlocks(vs)
	if err != nil {
		return nil, err
	}
	var best []int
	var block []t2Decl
	for _, b := range blocks {
		uv, err := c.uvOf(b, uvOffsets, normalOffset, vs)
		if err != nil {
			return nil, err
		}
		if uv != nil && (best == nil || len(uv) > len(best)) {
			best, block = uv, b
		}
	}
	return block, nil
}

// chooseRow is the row of an entry: with a shader database attached, the row the client draws the entry's registered mesh subset with
// (rowByGeometry; nil when no subset is registered or no row fits, the reason in chooseWhy); without one, the old layout matcher.
func (c *t2sCtx) chooseRow(dbKey string, uvOffsets []int, normalOffset int) (*t2sRow, error) {
	r, _, err := c.chooseRowWhy(dbKey, uvOffsets, normalOffset)
	return r, err
}

// chooseRowWhy is chooseRow with the reason of a nil row.
func (c *t2sCtx) chooseRowWhy(dbKey string, uvOffsets []int, normalOffset int) (*t2sRow, string, error) {
	if c.db == nil {
		r, err := c.chooseRowByLayout(dbKey, uvOffsets, normalOffset)
		if r == nil && err == nil {
			return nil, "no vertex shader reads this vertex layout", nil
		}
		return r, "", err
	}
	key := t2sEntryKey(dbKey, distinctSorted(uvOffsets), normalOffset)
	if r, ok := c.chosen[key]; ok {
		return r, c.chosenWhy[key], nil
	}
	reqs := c.geoOf[key]
	if len(reqs) == 0 {
		c.chosen[key], c.chosenWhy[key] = nil, "no mesh subset registered for "+key
		return nil, c.chosenWhy[key], nil
	}
	r, why, err := c.rowByGeometry(dbKey, reqs[0])
	if err != nil {
		return nil, "", err
	}
	// the other subsets drawn with the same entry must take the same declaration (the element block is per entry)
	for _, other := range reqs[1:] {
		if r == nil {
			break
		}
		o, _, err := c.rowByGeometry(dbKey, other)
		if err != nil {
			return nil, "", err
		}
		if o != nil && !sameDecl(o.decl, r.decl) {
			fmt.Printf("  orig: %s: subsets %s and %s share the entry but not the declaration (rows %d / %d)\n", key, reqs[0].subsetKey, other.subsetKey, r.row, o.row)
		}
	}
	c.chosen[key], c.chosenWhy[key] = r, why
	return r, why, nil
}

// chooseRowByLayout is choose_row: the layout matcher, used only without a shader database (tests on a dump folder alone).
func (c *t2sCtx) chooseRowByLayout(dbKey string, uvOffsets []int, normalOffset int) (*t2sRow, error) {
	rows, err := c.standardRows(dbKey)
	if err != nil {
		return nil, err
	}
	type scored struct {
		n          int
		point, noP bool
		row        t2sRow
	}
	var all []scored
	for _, r := range rows {
		uv, err := c.reads(r.vs, uvOffsets, normalOffset)
		if err != nil {
			return nil, err
		}
		if uv == nil {
			continue
		}
		text, err := c.dump.ReadShader(r.ps)
		if err != nil {
			return nil, err
		}
		head, _, _ := strings.Cut(text, "---- disassembly")
		all = append(all, scored{-len(uv), strings.Contains(head, "pointLight"), !strings.Contains(text, "texldp"), r})
	}
	sort.SliceStable(all, func(i, j int) bool {
		a, b := all[i], all[j]
		if a.n != b.n {
			return a.n < b.n
		}
		if a.point != b.point {
			return !a.point
		}
		if a.noP != b.noP {
			return !a.noP
		}
		if a.row.ps != b.row.ps {
			return a.row.ps < b.row.ps
		}
		return a.row.vs < b.row.vs
	})
	if len(all) == 0 {
		return nil, nil
	}
	r := all[0].row
	return &r, nil
}

// permutations is permutations(): every Standard (pixel, vertex) pair that reads the same UV slots as the chosen row.
func (c *t2sCtx) permutations(dbKey string, uvOffsets []int, normalOffset int) ([][2]string, error) {
	chosen, err := c.chooseRow(dbKey, uvOffsets, normalOffset)
	if err != nil {
		return nil, err
	}
	if chosen == nil {
		return nil, fmt.Errorf("TypeError: 'NoneType' object is not subscriptable")
	}
	if c.db != nil {
		return c.permutationsByDecl(dbKey, chosen)
	}
	target, err := c.reads(chosen.vs, uvOffsets, normalOffset)
	if err != nil {
		return nil, err
	}
	rows, err := c.standardRows(dbKey)
	if err != nil {
		return nil, err
	}
	set := map[[2]string]bool{}
	for _, r := range rows {
		uv, err := c.reads(r.vs, uvOffsets, normalOffset)
		if err != nil {
			return nil, err
		}
		if equalInts(uv, target) && (uv != nil) == (target != nil) {
			set[[2]string{r.ps, r.vs}] = true
		}
	}
	var out [][2]string
	for p := range set {
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i][0] != out[j][0] {
			return out[i][0] < out[j][0]
		}
		return out[i][1] < out[j][1]
	})
	return out, nil
}

// permutationsByDecl is permutations with a shader database: every colour-pass (pixel, vertex) pair of the material whose VS's stored
// declaration equals the chosen row's (the same vertex inputs; rowByGeometry's flag filter).
func (c *t2sCtx) permutationsByDecl(dbKey string, chosen *t2sRow) ([][2]string, error) {
	rows, err := c.parseRows(dbKey)
	if err != nil {
		return nil, err
	}
	set := map[[2]string]bool{}
	for _, r := range rows {
		if r.ps == "" || r.vs == "" || r.vsDB < 0 || r.vsDB >= len(c.db.Vs) {
			continue
		}
		fl, err := hex.DecodeString(r.flags)
		if err != nil || len(fl) != 40 || fl[0] != 0 || fl[8] != 0 || fl[14] != 0 || fl[39] != 2 {
			continue
		}
		decl, err := dbDecl(c.db.Vs[r.vsDB])
		if err != nil {
			return nil, err
		}
		if sameDecl(decl, chosen.decl) {
			set[[2]string{r.ps, r.vs}] = true
		}
	}
	var out [][2]string
	for p := range set {
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i][0] != out[j][0] {
			return out[i][0] < out[j][0]
		}
		return out[i][1] < out[j][1]
	})
	return out, nil
}

// ---- symbolic rewriting (neutral light, front face, canonical form)

type t2sBuilder struct {
	g      *shsurvey.Graph
	system map[int]bool
	weapon bool // weapon_materials.py: cube maps read 0, `constants` is 0, sums collect like terms
}

func neutralValue(name string, comp int) (float64, bool) {
	if strings.HasPrefix(name, "pointLight") {
		return 0.0, true
	}
	switch name {
	case "outdoorLightTopColor", "outdoorLightBottomColor":
		return 1.0, true
	case "outdoorLightKeyColor":
		return 0.0, true
	case "outdoorLightKeySpecularColorAndHemisphereVisibility":
		return [4]float64{0, 0, 0, 1}[comp], true
	}
	return 0, false
}

// fold is UNARY_FOLD: ok false when Python's function gave None.
func t2sFold(op string, x float64) (float64, bool) {
	switch op {
	case "abs":
		return math.Abs(x), true
	case "sat":
		return shsurvey.PyMin(1.0, shsurvey.PyMax(0.0, x)), true
	case "frc":
		return x - shsurvey.PyFloor(x), true
	case "exp":
		return shsurvey.PyPow(2.0, x), true
	case "log":
		if x > 0 {
			return shsurvey.PyLog2(x), true
		}
		return 0, false
	case "rcp":
		if x != 0 {
			return shsurvey.PyDiv(1.0, x), true
		}
		return 0, false
	case "rsq":
		if x != 0 {
			return shsurvey.PyDiv(1.0, shsurvey.PySqrt(math.Abs(x))), true
		}
		return 0, false
	case "cos":
		return shsurvey.PyCos(x), true
	case "sin":
		return shsurvey.PySin(x), true
	}
	return 0, false
}

var t2sUnary = map[string]bool{"abs": true, "sat": true, "frc": true, "exp": true, "log": true, "rcp": true, "rsq": true, "cos": true, "sin": true}

func (b *t2sBuilder) rebuild(n int, memo map[int]int) int {
	if r, ok := memo[n]; ok {
		return r
	}
	g := b.g
	t := g.List[n]
	var r int
	switch t.Kind {
	case "lit", "unk":
		r = n
	case "in":
		if !t.Sem.IsInt && t.Sem.S == "vFace" {
			r = g.Lit(1.0)
		} else {
			r = n
		}
	case "cst":
		if v, ok := neutralValue(t.Name, t.Comp); ok {
			r = g.Lit(v)
		} else if b.weapon && t.Name == "constants" {
			r = g.Lit(0.0)
		} else {
			r = n
		}
	case "tex":
		if b.system[t.Sampler] {
			if t.Sampler == 0 {
				r = g.Lit(1.0)
			} else if b.weapon {
				r = g.Zero
			} else {
				r = g.Lit(0.3)
			}
		} else {
			r = n
		}
	default:
		args := make([]int, len(t.A))
		for i, c := range t.A {
			args[i] = b.rebuild(c, memo)
		}
		lits := make([]bool, len(args))
		value := make([]float64, len(args))
		for i, a := range args {
			if g.IsL(a) {
				lits[i], value[i] = true, g.LV(a)
			}
		}
		all := func() bool {
			for _, l := range lits {
				if !l {
					return false
				}
			}
			return true
		}
		r = -1
		k := t.Kind
		switch {
		case k == "neg":
			r = g.Neg(args[0])
		case k == "add":
			r = g.Add(args[0], args[1])
		case k == "mul":
			r = g.Mul(args[0], args[1])
		case t2sUnary[k] && lits[0]:
			if folded, ok := t2sFold(k, value[0]); ok {
				r = g.Lit(folded)
			} else {
				r = g.Mk(k, args[0])
			}
		case k == "pow" && all():
			r = g.Lit(shsurvey.PyPow(math.Abs(value[0]), value[1]))
		case (k == "max" || k == "min") && all():
			if k == "max" {
				r = g.Lit(shsurvey.PyMax(value[0], value[1]))
			} else {
				r = g.Lit(shsurvey.PyMin(value[0], value[1]))
			}
		case k == "slt" && all():
			if value[0] < value[1] {
				r = g.Lit(1.0)
			} else {
				r = g.Lit(0.0)
			}
		case k == "sge" && all():
			if value[0] >= value[1] {
				r = g.Lit(1.0)
			} else {
				r = g.Lit(0.0)
			}
		case k == "cmp" && lits[0]:
			if value[0] >= 0 {
				r = args[1]
			} else {
				r = args[2]
			}
		case k == "lrp" && lits[0]:
			m1 := g.Mul(args[0], args[1])
			l := g.Lit(1.0 - value[0])
			m2 := g.Mul(l, args[2])
			r = g.Add(m1, m2)
		}
		if r < 0 {
			r = g.Mk(k, args...)
		}
		r = b.canonical(r)
	}
	memo[n] = r
	return r
}

func (b *t2sBuilder) flatten(n int, kind string) []int {
	var out []int
	stack := []int{n}
	for len(stack) > 0 {
		x := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if b.g.List[x].Kind == kind {
			stack = append(stack, b.g.List[x].A...)
		} else {
			out = append(out, x)
		}
	}
	return out
}

func (b *t2sBuilder) canonical(n int) int {
	switch b.g.List[n].Kind {
	case "mul":
		coef, factors := b.splitTerm(n)
		return b.product(coef, factors)
	case "add":
		if b.weapon {
			return b.collectSum(n)
		}
		result := b.g.Zero
		items := b.flatten(n, "add")
		sort.Ints(items)
		for _, a := range items {
			result = b.g.Add(result, a)
		}
		return result
	}
	return n
}

// splitTerm is split_term: the coefficient and the factor counts of one addend.
func (b *t2sBuilder) splitTerm(n int) (float64, map[int]int) {
	g := b.g
	coef, factors := 1.0, map[int]int{}
	for _, x := range b.flatten(n, "mul") {
		for g.List[x].Kind == "neg" {
			coef, x = -coef, g.List[x].A[0]
		}
		if g.IsL(x) {
			coef *= g.LV(x)
		} else if g.List[x].Kind == "mul" {
			subCoef, sub := b.splitTerm(x)
			coef *= subCoef
			for k, v := range sub {
				factors[k] += v
			}
		} else {
			factors[x]++
		}
	}
	return coef, factors
}

func t2sIntKeys(m map[int]int) []int {
	out := make([]int, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Ints(out)
	return out
}

func (b *t2sBuilder) product(coef float64, factors map[int]int) int {
	result := b.g.Lit(coef)
	for _, node := range t2sIntKeys(factors) {
		for i := 0; i < factors[node]; i++ {
			result = b.g.Mul(result, node)
		}
	}
	return result
}

// ---- the soldier material: decomposition and the zero candidates of the dropped terms

type t2sZero struct {
	kind     string // def, tex, texreg, set
	value    float64
	register int
	channel  int
	items    []t2sZero
	defs     []float64 // kind cube (t2-weapons): the `def` literals read as 0 as well
}

func (z *t2sZero) obj() any {
	if z == nil {
		return nil
	}
	switch z.kind {
	case "def":
		return om("kind", "def", "value", z.value)
	case "tex":
		return om("kind", "tex", "register", z.register, "channel", z.channel)
	case "texreg":
		return om("kind", "texreg", "register", z.register)
	case "cube":
		o := om("kind", "cube")
		if z.defs != nil {
			o.set("def", z.defs)
		}
		return o
	}
	items := make([]any, len(z.items))
	for i := range z.items {
		items[i] = z.items[i].obj()
	}
	return om("kind", "set", "items", items)
}

type t2sMaterial struct {
	ctx     *t2sCtx
	m       *shsurvey.Material
	g       *shsurvey.Graph
	b       *t2sBuilder
	dropped [][]int
}

func (s *t2sMaterial) textureName(register int) string {
	n, _ := s.m.TextureName(register)
	return n
}

func (s *t2sMaterial) occluded(n int) bool {
	return s.m.BareTexture(n) && t2sOcclusion.MatchString(s.textureName(s.g.List[n].Sampler))
}

func (s *t2sMaterial) sumOf(nodes []int) int {
	total := s.g.Zero
	for _, n := range nodes {
		total = s.g.Add(total, n)
	}
	return total
}

func containsInt(l []int, x int) bool {
	for _, v := range l {
		if v == x {
			return true
		}
	}
	return false
}

func (s *t2sMaterial) decompose(m *shsurvey.Material) (*shsurvey.Terms, error) {
	g := s.g
	t := &shsurvey.Terms{SkyNone: true}
	memo := map[int]int{}
	s.dropped = nil
	for lane := 0; lane < 3; lane++ {
		top := s.b.rebuild(m.Out[lane], memo)
		if g.List[top].Kind == "lit" {
			return nil, &shsurvey.Unsupported{Msg: "lane folded to a literal"}
		}
		coef, factors := s.b.splitTerm(top)
		var surfaceFactors, light []int
		if coef != 1.0 {
			surfaceFactors = append(surfaceFactors, g.Lit(coef))
		}
		for _, node := range t2sIntKeys(factors) {
			for i := 0; i < factors[node]; i++ {
				if m.IsSurface(node) {
					surfaceFactors = append(surfaceFactors, node)
					continue
				}
				var addends []int
				if g.List[node].Kind == "add" {
					addends = s.b.flatten(node, "add")
				}
				var kept, others []int
				for _, a := range addends {
					if m.IsSurface(a) {
						kept = append(kept, a)
					}
				}
				if len(kept) > 0 {
					total := g.Zero
					for _, a := range kept {
						total = g.Add(total, a)
					}
					surfaceFactors = append(surfaceFactors, total)
					for _, a := range addends {
						if !m.IsSurface(a) {
							others = append(others, a)
						}
					}
					light = append(light, s.sumOf(others))
				} else {
					light = append(light, node)
				}
			}
		}
		var occlusion, rest []int
		for _, f := range surfaceFactors {
			if s.occluded(f) {
				occlusion = append(occlusion, f)
			}
		}
		for _, f := range surfaceFactors {
			if !containsInt(occlusion, f) {
				rest = append(rest, f)
			}
		}
		t.Ao = append(t.Ao, m.Product(occlusion))
		t.Albedo = append(t.Albedo, m.Product(rest))
		s.dropped = append(s.dropped, light)
	}
	return t, nil
}

func (s *t2sMaterial) droppedDescription() []string {
	set := map[string]bool{}
	for _, lane := range s.dropped {
		for _, n := range lane {
			text := []rune(s.g.Show(n))
			if len(text) > 300 {
				text = text[:300]
			}
			set[string(text)] = true
		}
	}
	out := make([]string, 0, len(set))
	for k := range set {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

type t2sKey struct {
	kind    string // def, tex, texreg
	value   float64
	reg, ch int
}

func (s *t2sMaterial) bareNonOcclusion(n int) bool {
	return s.m.BareTexture(n) && !t2sOcclusion.MatchString(s.textureName(s.g.List[n].Sampler))
}

func (s *t2sMaterial) stripNeg(n int) int {
	for s.g.List[n].Kind == "neg" {
		n = s.g.List[n].A[0]
	}
	return n
}

func notZeroOne(v float64) bool { return !(v == 0.0 || v == 1.0) }

func (s *t2sMaterial) zeroCandidates() []t2sZero {
	g := s.g
	var literals, textures []t2sZero
	for _, lane := range s.dropped {
		for _, node := range lane {
			for _, addend := range s.b.flatten(node, "add") {
				if g.IsL(addend) {
					continue
				}
				for _, factor := range s.b.flatten(addend, "mul") {
					factor = s.stripNeg(factor)
					if g.IsL(factor) && notZeroOne(math.Abs(g.LV(factor))) {
						literals = append(literals, t2sZero{kind: "def", value: math.Abs(g.LV(factor))})
					} else if s.bareNonOcclusion(factor) {
						textures = append(textures, t2sZero{kind: "tex", register: g.List[factor].Sampler, channel: g.List[factor].Comp})
					}
				}
			}
		}
	}
	out := append(literals, textures...)
	return append(out, s.nestedZeroCandidates()...)
}

// zeroes is Material.zeroes: keys of inputs that make node 0 by its structure.
func (s *t2sMaterial) zeroes(node int) map[t2sKey]bool {
	g := s.g
	node = s.stripNeg(node)
	out := map[t2sKey]bool{}
	if g.IsL(node) {
		return out
	}
	if s.m.BareTexture(node) {
		if !t2sOcclusion.MatchString(s.textureName(g.List[node].Sampler)) {
			out[t2sKey{kind: "tex", reg: g.List[node].Sampler, ch: g.List[node].Comp}] = true
		}
		return out
	}
	switch g.List[node].Kind {
	case "add":
		addends := s.b.flatten(node, "add")
		if len(addends) == 0 {
			return out
		}
		var shared map[t2sKey]bool
		for i, a := range addends {
			z := s.zeroes(a)
			if i == 0 {
				shared = z
				continue
			}
			for k := range shared {
				if !z[k] {
					delete(shared, k)
				}
			}
		}
		return shared
	case "mul":
		for _, factor := range s.b.flatten(node, "mul") {
			if g.IsL(factor) {
				if notZeroOne(math.Abs(g.LV(factor))) {
					out[t2sKey{kind: "def", value: math.Abs(g.LV(factor))}] = true
				}
			} else {
				for k := range s.zeroes(factor) {
					out[k] = true
				}
			}
		}
	}
	return out
}

func (s *t2sMaterial) nestedZeroCandidates() []t2sZero {
	var nodes []int
	for _, lane := range s.dropped {
		nodes = append(nodes, lane...)
	}
	if len(nodes) == 0 {
		return nil
	}
	var shared map[t2sKey]bool
	for i, n := range nodes {
		z := s.zeroes(n)
		if i == 0 {
			shared = z
			continue
		}
		for k := range shared {
			if !z[k] {
				delete(shared, k)
			}
		}
	}
	keys := make([]t2sKey, 0, len(shared))
	for k := range shared {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		a, b := keys[i], keys[j]
		if (a.kind != "tex") != (b.kind != "tex") {
			return a.kind == "tex"
		}
		if a.kind == "tex" {
			if a.reg != b.reg {
				return a.reg < b.reg
			}
			return a.ch < b.ch
		}
		return a.value < b.value
	})
	var out []t2sZero
	for _, k := range keys {
		if k.kind == "tex" {
			out = append(out, t2sZero{kind: "tex", register: k.reg, channel: k.ch})
		} else {
			out = append(out, t2sZero{kind: "def", value: k.value})
		}
	}
	return out
}

func (c *t2sCtx) psProg(ps string) (*shsurvey.Prog, error) {
	if p, ok := c.defs[ps]; ok {
		return p, nil
	}
	text, err := c.dump.ReadShader(ps)
	if err != nil {
		return nil, err
	}
	p, err := shsurvey.NewProg(text)
	if err != nil {
		return nil, err
	}
	c.defs[ps] = p
	return p, nil
}

// defsWithValue is defs_with_value: whether a `def` constant of the pixel shader holds value.
func (c *t2sCtx) defsWithValue(ps string, value float64) (bool, error) {
	p, err := c.psProg(ps)
	if err != nil {
		return false, err
	}
	for _, values := range p.Defs {
		for _, v := range values {
			if math.Abs(v-value) < 1e-6*shsurvey.PyMax(1, math.Abs(value)) {
				return true, nil
			}
		}
	}
	return false, nil
}

func (s *t2sMaterial) zeroOptions(ps string) ([]t2sZero, error) {
	seen := map[string]bool{}
	var options []t2sZero
	for _, cand := range s.zeroCandidates() {
		sig := fmt.Sprint(cand.kind, cand.value, cand.register, cand.channel)
		if seen[sig] {
			continue
		}
		if cand.kind == "def" {
			ok, err := s.ctx.defsWithValue(ps, cand.value)
			if err != nil {
				return nil, err
			}
			if !ok {
				continue
			}
		}
		seen[sig] = true
		options = append(options, cand)
	}
	return options, nil
}

type t2sAtom struct {
	kind    string // def, tex, texreg
	value   float64
	reg, ch int
}

// zeroSets is Material.zero_sets.
func (s *t2sMaterial) zeroSets(ps string, readRegisters map[int]bool) ([][]t2sZero, error) {
	g := s.g
	var nodes []int
	for _, lane := range s.dropped {
		nodes = append(nodes, lane...)
	}
	if len(nodes) == 0 {
		return nil, nil
	}
	atoms := map[t2sAtom]bool{}
	stack, seen := append([]int(nil), nodes...), map[int]bool{}
	for len(stack) > 0 {
		node := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if seen[node] {
			continue
		}
		seen[node] = true
		t := g.List[node]
		if t.Kind == "mul" {
			for _, f := range s.b.flatten(node, "mul") {
				if g.IsL(f) && notZeroOne(math.Abs(g.LV(f))) {
					atoms[t2sAtom{kind: "def", value: math.Abs(g.LV(f))}] = true
				}
			}
		}
		if s.bareNonOcclusion(node) {
			atoms[t2sAtom{kind: "tex", reg: t.Sampler, ch: t.Comp}] = true
			if !readRegisters[t.Sampler] {
				atoms[t2sAtom{kind: "texreg", reg: t.Sampler}] = true
			}
		} else if t.Kind != "lit" && t.Kind != "cst" && t.Kind != "unk" && t.Kind != "in" && t.Kind != "tex" {
			stack = append(stack, t.A...)
		}
	}
	var list []t2sAtom
	for a := range atoms {
		if a.kind == "def" {
			ok, err := s.ctx.defsWithValue(ps, a.value)
			if err != nil {
				return nil, err
			}
			if !ok {
				continue
			}
		}
		list = append(list, a)
	}
	rank := map[string]int{"def": 0, "texreg": 1, "tex": 2}
	sort.Slice(list, func(i, j int) bool {
		a, b := list[i], list[j]
		if rank[a.kind] != rank[b.kind] {
			return rank[a.kind] < rank[b.kind]
		}
		ra := a.kind == "tex" && readRegisters[a.reg]
		rb := b.kind == "tex" && readRegisters[b.reg]
		if ra != rb {
			return !ra
		}
		switch a.kind {
		case "def":
			return a.value < b.value
		case "tex":
			if a.reg != b.reg {
				return a.reg < b.reg
			}
			return a.ch < b.ch
		}
		return a.reg < b.reg
	})

	var zeroed func(node int, chosen map[t2sAtom]bool, memo map[int]bool) bool
	zeroed = func(node int, chosen map[t2sAtom]bool, memo map[int]bool) bool {
		if v, ok := memo[node]; ok {
			return v
		}
		t := g.List[node]
		var result bool
		switch {
		case t.Kind == "neg" || t.Kind == "sat" || t.Kind == "abs":
			result = zeroed(t.A[0], chosen, memo)
		case g.IsL(node):
			result = g.LV(node) == 0.0
		case s.m.BareTexture(node):
			result = chosen[t2sAtom{kind: "tex", reg: t.Sampler, ch: t.Comp}] || chosen[t2sAtom{kind: "texreg", reg: t.Sampler}]
		case t.Kind == "add":
			result = true
			for _, a := range s.b.flatten(node, "add") {
				if !zeroed(a, chosen, memo) {
					result = false
					break
				}
			}
		case t.Kind == "mul":
			for _, f := range s.b.flatten(node, "mul") {
				if (g.IsL(f) && chosen[t2sAtom{kind: "def", value: math.Abs(g.LV(f))}]) || (!g.IsL(f) && zeroed(f, chosen, memo)) {
					result = true
					break
				}
			}
		case t.Kind == "lrp":
			result = zeroed(t.A[1], chosen, memo) && zeroed(t.A[2], chosen, memo)
		}
		memo[node] = result
		return result
	}

	const largest, limit = 3, 12
	var found [][]t2sAtom
	subsetOfAny := func(chosen []t2sAtom) bool {
		for _, earlier := range found {
			all := true
			for _, e := range earlier {
				in := false
				for _, c := range chosen {
					if c == e {
						in = true
						break
					}
				}
				if !in {
					all = false
					break
				}
			}
			if all {
				return true
			}
		}
		return false
	}
	done := false
	for size := 1; size <= largest && !done; size++ {
		idx := make([]int, size)
		for i := range idx {
			idx[i] = i
		}
		if size > len(list) {
			break
		}
		for {
			chosen := make([]t2sAtom, size)
			set := map[t2sAtom]bool{}
			for i, ix := range idx {
				chosen[i] = list[ix]
				set[list[ix]] = true
			}
			skip := subsetOfAny(chosen)
			if !skip {
				for r := range readRegisters {
					if set[t2sAtom{kind: "tex", reg: r, ch: 0}] && set[t2sAtom{kind: "tex", reg: r, ch: 1}] && set[t2sAtom{kind: "tex", reg: r, ch: 2}] {
						skip = true
						break
					}
				}
			}
			if !skip {
				memo := map[int]bool{}
				all := true
				for _, n := range nodes {
					if !zeroed(n, set, memo) {
						all = false
						break
					}
				}
				if all {
					found = append(found, chosen)
					if len(found) >= limit {
						done = true
						break
					}
				}
			}
			// next combination
			i := size - 1
			for i >= 0 && idx[i] == len(list)-size+i {
				i--
			}
			if i < 0 {
				break
			}
			idx[i]++
			for j := i + 1; j < size; j++ {
				idx[j] = idx[j-1] + 1
			}
		}
	}
	var out [][]t2sZero
	for _, chosen := range found {
		var set []t2sZero
		for _, a := range chosen {
			switch a.kind {
			case "def":
				set = append(set, t2sZero{kind: "def", value: a.value})
			case "texreg":
				set = append(set, t2sZero{kind: "texreg", register: a.reg})
			default:
				set = append(set, t2sZero{kind: "tex", register: a.reg, channel: a.ch})
			}
		}
		out = append(out, set)
	}
	return out, nil
}

// ---- the table (transpile_all)

type t2sProgram struct {
	id          string
	statements  []string
	outputs     []shsurvey.Output
	slots       []int
	world       bool
	registers   []int
	ps, vs      string
	dropped     []string
	zeroOptions []t2sZero
	zero        *t2sZero
	settled     bool
	validated   bool
	hasResult   bool
	maxError    float64 // NaN: None
	sheen       float64
}

type t2sEntry struct {
	key, dbKey      string
	uv              []int
	normal          int
	material        string
	ps, vs          string
	unsupported     string
	validationError string
	vsDB            int      // -1: no row
	decl            []t2Decl // the stream-0 declaration of the chosen row's VS
	state           *shaderdb.RenderState
}

// stateJSON is a row's decoded render state as the exports write it (w104 E3): alpha fields only when the alpha mode differs.
func stateJSON(s *shaderdb.RenderState) *omap {
	o := om("flags", s.Flags, "alpha_ref", s.AlphaRef, "blend", s.Blend, "blend_op", s.BlendOp, "src_blend", s.SrcBlend, "dst_blend", s.DstBlend)
	if s.SeparateAlpha {
		o.set("blend_op_alpha", s.BlendOpAlpha)
		o.set("src_blend_alpha", s.SrcBlendAlpha)
		o.set("dst_blend_alpha", s.DstBlendAlpha)
	}
	o.set("alpha_test", s.AlphaTest)
	o.set("alpha_ref_used", s.AlphaRefUsed)
	o.set("alpha_func", "greater")
	o.set("cull_none", s.CullNone)
	o.set("depth_test", s.DepthTest)
	o.set("depth_write", s.DepthWrite)
	o.set("transparent", s.Transparent)
	o.set("decal", s.Decal)
	return o
}

// geometryJSON is a geometry record as the exports write it: stream-0 stride and the elements (format, usage, offset, stream).
func geometryJSON(g shaderdb.GeoRec) *omap {
	els := []any{}
	for _, e := range g.Elements {
		els = append(els, om("format", int(e.Format), "usage", int(e.Usage), "offset", int(e.Offset), "stream", int(e.Stream)))
	}
	return om("stride", int(g.Strides[0]), "elements", els)
}

type t2sResult struct {
	programs     map[string]*t2sProgram
	programOrder []string
	materials    *omap
	matProgram   map[string]string
	entries      []*t2sEntry
	byKey        map[string]*t2sEntry
	reasons      map[string]int
}

func t2sProgramID(g *shsurvey.Generated) string {
	outs := make([]shsurvey.Output, len(g.Outputs))
	copy(outs, g.Outputs)
	sort.Slice(outs, func(i, j int) bool { return outs[i].Name < outs[j].Name })
	parts := make([]string, len(outs))
	for i, o := range outs {
		v := "null"
		if !o.Null {
			v = t2StrList(o.Lanes)
		}
		parts[i] = t2ASCII(o.Name) + ": " + v
	}
	text := "[" + t2StrList(g.Statements) + ", {" + strings.Join(parts, ", ") + "}]"
	h := sha1.Sum([]byte(text))
	return "p" + hex.EncodeToString(h[:])[:10]
}

func t2sMaterialID(pid string, g *shsurvey.Generated) string {
	return "m" + t2SHA10Of(t2MaterialIDText(pid, g.Samplers))
}

func t2SHA10Of(text string) string {
	h := sha1.Sum([]byte(text))
	return hex.EncodeToString(h[:])[:10]
}

func t2MaterialIDText(pid string, textures []shsurvey.SamplerRef) string {
	type kv struct{ k, v string }
	var items []kv
	for _, s := range textures {
		items = append(items, kv{fmt.Sprint(s.Register), s.Texture})
	}
	sort.Slice(items, func(i, j int) bool { return items[i].k < items[j].k })
	parts := make([]string, len(items))
	for i, it := range items {
		parts[i] = t2ASCII(it.k) + ": " + t2ASCII(it.v)
	}
	return `[` + t2ASCII(pid) + `, {` + strings.Join(parts, ", ") + `}]`
}

// makeMaterial is SoldierMaterial.__init__ for one chosen row.
func (c *t2sCtx) makeMaterial(dbKey string, row *t2sRow) (*t2sMaterial, error) {
	g := shsurvey.NewGraph()
	text, err := c.dump.ReadShader(row.ps)
	if err != nil {
		return nil, err
	}
	machine, samp, err := shsurvey.LoadPSText(g, text)
	if err != nil {
		return nil, err
	}
	g.SetSystemSamplers(samp)
	out, ok := machine.Reg["oC0"]
	if !ok {
		return nil, &shsurvey.Unsupported{Msg: "no oC0"}
	}
	m := shsurvey.NewBareMaterial(g)
	m.Survey = c.survey
	m.DBKey = dbKey
	m.Analysed = &shsurvey.Analysed{G: g, DB: dbKey, PS: row.ps, VS: row.vs, Tex: row.tex, Samp: samp, M: machine, Out: out}
	m.Out = out
	m.Textures = row.tex
	if m.VS, err = c.survey.VSMap(g, row.vs); err != nil {
		return nil, err
	}
	m.System = map[int]bool{}
	for k := range g.SystemSamplers {
		m.System[k] = true
	}
	s := &t2sMaterial{ctx: c, m: m, g: g, b: &t2sBuilder{g: g, system: m.System}}
	m.FadeInputHook = func(*shsurvey.Material, shsurvey.Node) bool { return false }
	m.DecomposeHook = s.decompose
	return s, nil
}

func t2sErrText(err error) string {
	if shsurvey.IsUnsupported(err) {
		return err.Error()
	}
	return err.Error()
}

func (c *t2sCtx) transpileAll(prims []t2sPrim) (*t2sResult, error) {
	res := &t2sResult{programs: map[string]*t2sProgram{}, materials: newOmap(), matProgram: map[string]string{}, byKey: map[string]*t2sEntry{},
		reasons: map[string]int{}}
	for _, p := range prims {
		e := &t2sEntry{key: p.uvKey, dbKey: p.dbKey, uv: p.uv, normal: p.normal, vsDB: -1}
		for _, g := range p.geos {
			c.noteGeometry(p.dbKey, p.uv, p.normal, g)
		}
		err := func() error {
			row, why, err := c.chooseRowWhy(p.dbKey, p.uv, p.normal)
			if err != nil {
				return err
			}
			if row == nil {
				return &shsurvey.Unsupported{Msg: why}
			}
			e.decl, e.state = row.decl, row.state
			if c.db == nil {
				if e.decl, err = c.readBlock(row.vs, p.uv, p.normal); err != nil {
					return err
				}
			}
			e.vsDB = row.vsDB
			mat, err := c.makeMaterial(p.dbKey, row)
			if err != nil {
				return err
			}
			gen, err := mat.m.Generate(false)
			if err != nil {
				return err
			}
			pid := t2sProgramID(gen)
			texts := mat.droppedDescription()
			options, err := mat.zeroOptions(row.ps)
			if err != nil {
				return err
			}
			read := map[int]bool{}
			for _, s := range gen.Samplers {
				read[s.Register] = true
			}
			zs, err := mat.zeroSets(row.ps, read)
			if err != nil {
				return err
			}
			c.zeroSets[p.uvKey] = zs
			if _, ok := res.programs[pid]; !ok {
				registers := make([]int, len(gen.Samplers))
				for i, s := range gen.Samplers {
					registers[i] = s.Register
				}
				res.programs[pid] = &t2sProgram{id: pid, statements: gen.Statements, outputs: gen.Outputs, slots: gen.Slots, world: gen.UsesWorld,
					registers: registers, ps: row.ps, vs: row.vs, dropped: texts, zeroOptions: options, maxError: math.NaN()}
				res.programOrder = append(res.programOrder, pid)
			}
			mid := t2sMaterialID(pid, gen)
			if !res.materials.has(mid) {
				textures, srgb := newOmap(), newOmap()
				for _, s := range gen.Samplers {
					textures.set(strconv.Itoa(s.Register), s.Texture)
				}
				for i, k := range textures.keys {
					srgb.set(k, t2sIsSrgb(textures.vals[i].(string)))
				}
				res.materials.set(mid, om("program", pid, "textures", textures, "srgb", srgb))
				res.matProgram[mid] = pid
			}
			e.material, e.ps, e.vs = mid, row.ps, row.vs
			return nil
		}()
		if err != nil {
			e.unsupported = t2sErrText(err)
			name := e.unsupported
			if len(name) > 70 {
				name = name[:70]
			}
			if !shsurvey.IsUnsupported(err) {
				name = "error: " + name
			}
			res.reasons[name]++
		}
		res.entries = append(res.entries, e)
		res.byKey[e.key] = e
	}
	return res, nil
}

// ---- the document

func (r *t2sResult) doc() *omap {
	programs := newOmap()
	for _, pid := range r.programOrder {
		p := r.programs[pid]
		outs := newOmap()
		for _, o := range p.outputs {
			if o.Null {
				outs.set(o.Name, nil)
			} else {
				outs.set(o.Name, o.Lanes)
			}
		}
		opts := make([]any, len(p.zeroOptions))
		for i := range p.zeroOptions {
			opts[i] = p.zeroOptions[i].obj()
		}
		dropped := p.dropped
		if dropped == nil {
			dropped = []string{}
		}
		o := om("statements", p.statements, "outputs", outs, "slots", nzi(p.slots), "world", p.world, "registers", nzi(p.registers),
			"ps", p.ps, "vs", p.vs, "dropped", dropped, "zero_options", opts, "zero", p.zero.obj())
		if p.settled {
			o.set("zero_settled", true)
		}
		if p.hasResult {
			o.set("validated", p.validated)
			if math.IsNaN(p.maxError) || math.IsInf(p.maxError, 0) {
				o.set("max_error", nil)
			} else {
				o.set("max_error", p.maxError)
			}
			o.set("sheen_max_relative", p.sheen)
		}
		programs.set(pid, o)
	}
	keys := newOmap()
	for _, e := range r.entries {
		o := om("db_key", e.dbKey, "uv_offsets", nzi(e.uv), "normal_offset", e.normal)
		if e.unsupported != "" {
			o.set("unsupported", e.unsupported)
		} else {
			o.set("material", e.material)
			o.set("ps", e.ps)
			o.set("vs", e.vs)
		}
		if e.validationError != "" {
			o.set("validation_error", e.validationError)
		}
		if e.vsDB >= 0 && e.decl != nil {
			decl := make([]any, len(e.decl))
			for i, d := range e.decl {
				decl[i] = om("offset", d.offset, "type", d.typ, "usage", d.usage, "index", d.index)
			}
			o.set("vs_db", e.vsDB)
			o.set("decl", decl)
			if e.state != nil {
				o.set("state", stateJSON(e.state))
			}
		}
		keys.set(e.key, o)
	}
	return om("prelude", shsurvey.GLSLPrelude, "programs", programs, "materials", r.materials, "keys", keys)
}

// t2SoldiersOut is what t2SoldiersBuild returns: soldiermat.json and the validation summary as bytes.
type t2SoldiersOut struct {
	MatJSON, ValidationJSON []byte
	Programs, Materials     int
	Keys, Unsupported       int
	Validated, NotValidated int
}

// t2SoldiersBuild is the in-process entry point: kits and meshes of the world context, the shader dump in survey.
func t2SoldiersBuild(c *worldCtx, survey *shsurvey.Survey, trials int) (*t2SoldiersOut, error) {
	t0 := time.Now()
	prims, err := t2sKitPrimitives(c)
	if err != nil {
		return nil, err
	}
	ctx, err := newT2sCtx(survey)
	if err != nil {
		return nil, err
	}
	db, err := levelShaderDB(c.st)
	if err != nil {
		return nil, err
	}
	ctx.attachDB(db)
	saved := shsurvey.OcclusionName
	shsurvey.OcclusionName = t2sOcclusion
	defer func() { shsurvey.OcclusionName = saved }()
	res, err := ctx.transpileAll(prims)
	if err != nil {
		return nil, err
	}
	fmt.Printf("t2-soldiers: %d (shader, layout) pairs, %d programs, %d materials, %.0fs\n", len(prims), len(res.programs), len(res.materials.keys), time.Since(t0).Seconds())
	var reasons []string
	for k, v := range res.reasons {
		reasons = append(reasons, fmt.Sprintf("%s: %d", k, v))
	}
	sort.Strings(reasons)
	fmt.Println("t2-soldiers: unsupported:", reasons)
	val, err := ctx.validate(res, trials)
	if err != nil {
		return nil, err
	}
	doc := res.doc()
	out := &t2SoldiersOut{MatJSON: t2Escape(pyDump(doc, false)), ValidationJSON: t2Escape(pyDump(val.doc, true)),
		Programs: len(res.programs), Materials: len(res.materials.keys), Keys: len(res.entries), Validated: val.good, NotValidated: val.bad}
	for _, e := range res.entries {
		if e.unsupported != "" {
			out.Unsupported++
		}
	}
	return out, nil
}

func runT2Soldiers(args []string) error {
	fs := flag.NewFlagSet("t2-soldiers", flag.ExitOnError)
	game := fs.String("game", defaultGame, "game folder")
	mapName := fs.String("map", "arica", "map definition")
	out := fs.String("out", "", "soldiermat.json to write")
	validation := fs.String("validation", "", "soldiermat_validation.json to write (optional)")
	trials := fs.Int("trials", 30, "validation trials per permutation")
	fs.Parse(args)
	if *out == "" {
		usage()
	}
	t0 := time.Now()
	tmp, err := os.MkdirTemp("", "bc2t2sol")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	dumpDir := filepath.Join(tmp, "dump")
	if err := runShaderDump([]string{"--game", *game, "--map", *mapName, "--out", dumpDir, "--material", "/"}); err != nil {
		return err
	}
	m, err := loadMap(*game, *mapName)
	if err != nil {
		return err
	}
	st, err := openStore(*game, tmp, m)
	if err != nil {
		return err
	}
	c := &worldCtx{game: *game, mapName: *mapName, root: tmp, st: st, tmp: tmp}
	survey := shsurvey.NewSurvey(shsurvey.NewDump(os.DirFS(dumpDir)))
	fmt.Printf("t2-soldiers: inputs ready %.1fs\n", time.Since(t0).Seconds())
	res, err := t2SoldiersBuild(c, survey, *trials)
	if err != nil {
		return err
	}
	fmt.Printf("t2-soldiers: %d programs checked, %d within %g, %d not, %.1fs\n", res.Validated+res.NotValidated, res.Validated, t2sTolerance, res.NotValidated, time.Since(t0).Seconds())
	if err := os.MkdirAll(filepath.Dir(*out), 0o755); err != nil && filepath.Dir(*out) != "." {
		return err
	}
	if err := os.WriteFile(*out, res.MatJSON, 0o644); err != nil {
		return err
	}
	if *validation != "" {
		if err := os.WriteFile(*validation, res.ValidationJSON, 0o644); err != nil {
			return err
		}
	}
	fmt.Printf("t2-soldiers: %s written, %.1fs\n", *out, time.Since(t0).Seconds())
	return nil
}
