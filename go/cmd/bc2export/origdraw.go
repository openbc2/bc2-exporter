package main

// Original DX9 draws of the first-person packs for the Rust port (`fpp --orig <shader dump dir>`): per pack <dir>/orig.json + orig.bin,
// the textures in one shared folder <dir>/../orig_textures (orig.json `texture_dir`, files named by content). A subset's draw is the Standard row chooseRow (t2soldiers.go) picks in the level's shader database for its db key
// (<mesh stem>/<shader>) and vertex layout, `vs` = that row's db.vs index (material_programs.json `variants[].vs` of the same level),
// its vertex records expanded by the row's stream-0 declaration (readBlock) into solElemSlots float4 per vertex by TEXCOORD usage index
// (solDecodeElement, as the world soldiers step), and the textures of the row's ps_state with the .res sRGB bit (solTextures).

import (
	"encoding/binary"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"

	"bc2export/internal/shaderdb"
	"bc2export/internal/shsurvey"
)

type origDraws struct {
	mu     sync.Mutex
	c      *t2sCtx
	st     *store
	rows   *solTextures           // texture decode cache (row / loadable only; never writes)
	shared map[string]*origTexDir // shared texture folder -> files written in this run
	// primitives wOrigDraws left without an original draw: {model, subset, shader, why} (weapons.json / weapons-extra.json `skipped`)
	skipped []any
}

// skippedList is the `skipped` array of a weapons export (never null).
func (o *origDraws) skippedList() []any {
	if o.skipped == nil {
		return []any{}
	}
	return o.skipped
}

// origTexDir is the one texture folder of all packs (<out>/common/fpp/orig_textures): a file is named by the sha256 of its DDS bytes
// and sRGB bit (first 16 hex digits), so a texture several packs draw is written once; existing files are kept (additive, idempotent).
type origTexDir struct {
	dir     string
	written map[string]bool
	refs    int
}

// origPackTex is one pack's texture list in register order of first use (orig.json `textures`).
type origPackTex struct {
	o      *origDraws
	sh     *origTexDir
	used   map[string]bool
	listed []any
}

func (t *origPackTex) use(path string) error {
	key := strings.ToLower(path)
	if t.used[key] {
		return nil
	}
	row := t.o.rows.row(path)
	if row == nil {
		return fmt.Errorf("texture %s not in the archives", path)
	}
	srgb := byte(0)
	if row.srgb {
		srgb = 1
	}
	name := sha256Of(append(append([]byte{}, row.dds...), srgb))[:16]
	data := row.dds
	file := name + ".dds"
	var grey bool
	if row.kind == "L8" || row.kind == "BGRA8" {
		png, sat := solRawDDSToPNG(row.dds)
		data, file, grey = png, name+".png", sat > 0.4
	} else {
		grey = solAverageSaturation(row.dds) > 0.4
	}
	if !t.sh.written[file] {
		if err := writeFileMk(filepath.Join(t.sh.dir, file), data); err != nil {
			return err
		}
		t.sh.written[file] = true
	}
	t.sh.refs++
	t.used[key] = true
	t.listed = append(t.listed, om("file", file, "path", path, "format", row.kind, "grey", grey, "srgb", row.srgb))
	return nil
}

// TexSummary is the shared-folder line of a run (empty without `--orig`).
func (o *origDraws) TexSummary() string {
	if o == nil {
		return ""
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	var s []string
	for _, sh := range o.shared {
		s = append(s, fmt.Sprintf("[fpp] orig textures %s | shared %d unique of %d refs", sh.dir, len(sh.written), sh.refs))
	}
	sort.Strings(s)
	return strings.Join(s, "\n")
}

var levelShaderDBName = regexp.MustCompile(`(?i)^levels/[^/]+/shaders/dx9_single\.res$`)

// levelShaderDB parses the level's DX9 shader database (Levels/<L>/Shaders/Dx9_Single.res, the file the dump is made from) from the
// map's archives: the one Levels/*/Shaders/Dx9_Single.res entry of the store.
func levelShaderDB(st *store) (*shaderdb.DB, error) {
	var paths []string
	for _, e := range st.all {
		if levelShaderDBName.MatchString(e.Name) {
			paths = append(paths, e.Name)
		}
	}
	if len(paths) != 1 {
		return nil, fmt.Errorf("level shader database: %d candidates %v in the map's archives", len(paths), paths)
	}
	path := paths[0]
	data, err := st.read(path)
	if err != nil {
		return nil, fmt.Errorf("shader database %s: %w", path, err)
	}
	return shaderdb.Parse(data)
}

// newOrigDraws reads the shader dump in dumpDir, written first when the folder is empty.
func newOrigDraws(game, mapName, dumpDir string, st *store) (*origDraws, error) {
	if ents, err := os.ReadDir(dumpDir); err != nil || len(ents) == 0 {
		if err := runShaderDump([]string{"--game", game, "--map", mapName, "--out", dumpDir, "--material", "/"}); err != nil {
			return nil, err
		}
	}
	c, err := newT2sCtx(shsurvey.NewSurvey(shsurvey.NewDump(os.DirFS(dumpDir))))
	if err != nil {
		return nil, err
	}
	db, err := levelShaderDB(st)
	if err != nil {
		return nil, err
	}
	c.attachDB(db)
	rows := &solTextures{st: st, rows: map[string]*solTexRow{}, used: map[string]int{}}
	return &origDraws{c: c, st: st, rows: rows, shared: map[string]*origTexDir{}}, nil
}

// row is the draw of a primitive: db key, chosen row and its declaration; row nil when the database has no such material or no row
// fits the primitive's mesh subset (geo).
func (o *origDraws) row(stem, shader string, uv []int, normal int, geo t2sGeoReq) (string, *t2sRow, []t2Decl) {
	k, r, d, why := o.rowWhy(stem, shader, uv, normal, geo)
	if why != "" {
		fmt.Printf("  orig: no draw for %s/%s (uv %v, normal %d): %s\n", stem, shader, uv, normal, why)
	}
	return k, r, d
}

// rowWhy is row with the reason of a miss: the row the client draws the subset with (t2sCtx.rowByGeometry), its VS's declaration.
func (o *origDraws) rowWhy(stem, shader string, uv []int, normal int, geo t2sGeoReq) (string, *t2sRow, []t2Decl, string) {
	ent, ok := o.c.index[shsurvey.Casefold(stem+"/"+shader)]
	if !ok {
		return "", nil, nil, "not in the shader database"
	}
	r, why, err := o.c.rowByGeometry(ent.Material, geo)
	if err != nil {
		return "", nil, nil, err.Error()
	}
	if r == nil {
		return "", nil, nil, why
	}
	return ent.Material, r, r.decl, ""
}

// origElements expands stride-byte records by decl into slots float4 per vertex (solElemSlots in the soldiers / weapons / fpp / capture
// point formats, ooSlots in the world objects'); false when an element is not TEXCOORD, past the record or the slots, or of an unknown type.
func origElements(raw []byte, stride int, decl []t2Decl, slots int) ([]float32, bool) {
	if stride <= 0 || len(raw)%stride != 0 {
		return nil, false
	}
	n := len(raw) / stride
	el := make([]float32, n*slots*4)
	for _, d := range decl {
		sz := solElemBytes[d.typ]
		if d.usage != "TEXCOORD" || d.index < 0 || d.index >= slots || sz == 0 || d.offset+sz > stride {
			return nil, false
		}
		for v := 0; v < n; v++ {
			x, err := solDecodeElement(raw, v*stride+d.offset, d.typ)
			if err != nil {
				return nil, false
			}
			for k := 0; k < 4; k++ {
				el[(v*slots+d.index)*4+k] = float32(x[k])
			}
		}
	}
	return el, true
}

// origTextures adds the ps_state textures of a row to lib in register order (world weapons step).
func origTextures(lib *solTextures, row *t2sRow) error {
	for _, r := range origRegs(row) {
		if p := row.tex[r].Path; lib.loadable(p) {
			if _, err := lib.use(p); err != nil {
				return err
			}
		}
	}
	return nil
}

// origPackTextures is origTextures into a pack's list over the shared folder.
func origPackTextures(lib *origPackTex, row *t2sRow) error {
	for _, r := range origRegs(row) {
		if p := row.tex[r].Path; lib.o.rows.loadable(p) {
			if err := lib.use(p); err != nil {
				return err
			}
		}
	}
	return nil
}

func origRegs(row *t2sRow) []int {
	var regs []int
	for r := range row.tex {
		regs = append(regs, r)
	}
	sort.Ints(regs)
	return regs
}

// origTexDirName is the shared texture folder relative to a pack folder (orig.json `texture_dir`).
const origTexDirName = "../orig_textures"

// writePack writes the sidecar of one pack (subsets in geometry.json order); returns (drawn subsets, subsets). Textures go to the shared
// folder next to the pack folders; a per-pack orig_textures/ of an older export is removed.
func (o *origDraws) writePack(dir string, subs []*fppSub) (int, int, error) {
	return o.writePackTex(dir, subs, origTexDirName)
}

// writePackTex is writePack with the shared texture folder given relative to the pack folder (the sight packs in common/fpp-optics/<id>
// share the weapon packs' common/fpp/orig_textures: "../../fpp/orig_textures").
func (o *origDraws) writePackTex(dir string, subs []*fppSub, texDirRel string) (int, int, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if err := os.RemoveAll(filepath.Join(dir, "orig_textures")); err != nil {
		return 0, 0, err
	}
	shDir := filepath.Clean(filepath.Join(dir, filepath.FromSlash(texDirRel)))
	sh := o.shared[shDir]
	if sh == nil {
		sh = &origTexDir{dir: shDir, written: map[string]bool{}}
		o.shared[shDir] = sh
	}
	lib := &origPackTex{o: o, sh: sh, used: map[string]bool{}}
	var bin []byte
	rows := []any{}
	drawn := 0
	for _, s := range subs {
		n := len(s.pos) / 3
		m := om("name", s.name, "vertices", n)
		var dbKey string
		var row *t2sRow
		var decl []t2Decl
		if s.sight {
			var why string
			dbKey, row, decl, why = o.sightRow(s.stem, s.shader, s.uvOffs, s.normalOff)
			if why != "" {
				fmt.Printf("  orig: no draw for sight %s/%s: %s\n", s.stem, s.shader, why)
			}
		} else {
			dbKey, row, decl = o.row(s.stem, s.shader, s.uvOffs, s.normalOff, t2sGeoReq{subsetKey: s.stem + "_lod0/" + s.name + "/Standard", bones: s.bones})
		}
		if row != nil && s.rawStride > 0 && len(s.raw) == s.rawStride*n {
			if el, ok := origElements(s.raw, s.rawStride, decl, solElemSlots); ok {
				if err := origPackTextures(lib, row); err != nil {
					return 0, 0, err
				}
				m.set("db_key", dbKey)
				m.set("vs", row.vsDB)
				m.set("elements", len(bin))
				for _, f := range el {
					bin = binary.LittleEndian.AppendUint32(bin, math.Float32bits(f))
				}
				drawn++
			} else {
				fmt.Printf("  orig: %s %s: vertex records do not decode by the row's declaration\n", s.stem, s.name)
			}
		} else if row != nil {
			fmt.Printf("  orig: %s %s: no vertex records\n", s.stem, s.name)
		}
		rows = append(rows, m)
	}
	doc := om("format", "bc2-fpp-orig-2", "slots", solElemSlots, "binary", "orig.bin", "subsets", rows, "texture_dir", texDirRel, "textures", lib.listed)
	if err := os.WriteFile(filepath.Join(dir, "orig.bin"), bin, 0o644); err != nil {
		return 0, 0, err
	}
	if lib.listed == nil {
		doc.set("textures", []any{})
	}
	return drawn, len(subs), os.WriteFile(filepath.Join(dir, "orig.json"), pyDump(doc, true), 0o644)
}

// sightRowEligible is the row filter of the Rust resolver (bc2-data soldiers.rs `Resolver::row`): flags40 bytes 0, 8 and 14 are 00 and
// byte 39 is 02 (the colour pass; the 05 rows are another pass of the same material). The Rust side takes the program pair of the
// first such variant of the chosen vertex shader, so the textures listed here come from the first such row too.
func sightRowEligible(flags string) bool {
	byteAt := func(i int) string {
		if len(flags) < 2*i+2 {
			return ""
		}
		return flags[2*i : 2*i+2]
	}
	return byteAt(0) == "00" && byteAt(8) == "00" && byteAt(14) == "00" && byteAt(39) == "02"
}

// sightRow is the draw of a sight subset (fppoptic.go): the first eligible Standard row (sightRowEligible) whose vertex declaration reads
// the most of the primitive's records and nothing past them. chooseRow does not fit the glass and reticle materials: their vertex shaders
// build no tangent frame from the normal input (uvOf wants the normal at the declaration index it finds), so the declaration is matched on
// offsets alone: every element from the first UV offset on must be one of the primitive's UV offsets; the elements below it are
// position / bone / normal.
func (o *origDraws) sightRow(stem, shader string, uv []int, normal int) (string, *t2sRow, []t2Decl, string) {
	return o.offsetRow(stem+"/"+shader, uv)
}

// offsetRow is sightRow for a whole db key (<mesh stem>/<shader>, as world.json `db_keys`); also the row of the world objects'
// original draws (worldobjectsorig.go: the static and part-visibility vertex shaders build no tangent frame chooseRow recognises either).
func (o *origDraws) offsetRow(key string, uv []int) (string, *t2sRow, []t2Decl, string) {
	ent, ok := o.c.index[shsurvey.Casefold(key)]
	if !ok {
		return "", nil, nil, "not in the shader database"
	}
	if len(uv) == 0 {
		return "", nil, nil, "no uv offsets"
	}
	sorted := append([]int(nil), uv...)
	sort.Ints(sorted)
	have := map[int]bool{}
	for _, off := range sorted {
		have[off] = true
	}
	rows, err := o.c.standardRows(ent.Material)
	if err != nil {
		return "", nil, nil, err.Error()
	}
	var best *t2sRow
	var bestBlock []t2Decl
	for i := range rows {
		r := &rows[i]
		if !sightRowEligible(r.flags) {
			continue
		}
		blocks, err := o.c.declBlocks(r.vs)
		if err != nil {
			return "", nil, nil, err.Error()
		}
		for _, block := range blocks {
			fits := len(block) > 0
			for _, e := range block {
				if e.offset >= sorted[0] && !have[e.offset] {
					fits = false
				}
			}
			if fits && (best == nil || len(block) > len(bestBlock)) {
				best, bestBlock = r, block
			}
		}
	}
	if best == nil {
		return "", nil, nil, "no eligible Standard row reads the layout"
	}
	// the first eligible row of that vertex shader (the Rust resolver finds its program pair by the vs index)
	for i := range rows {
		if rows[i].vsDB == best.vsDB && sightRowEligible(rows[i].flags) {
			best = &rows[i]
			break
		}
	}
	fmt.Printf("  orig: %s -> %s %s (db vs %d)\n", key, best.ps, best.vs, best.vsDB)
	return ent.Material, best, bestBlock, ""
}

// objectRow is the row of a static world object's draw (worldobjectsorig.go): db key <mesh stem>/<shader> and the stride of the subset's
// vertex records. Each db.vs index of the shader database carries its own vertex declaration (the dump's `db.vs[N]:` sections,
// declBlockOf); a row fits when every element of its own declaration is a TEXCOORD inside the record and within the element slots, and its
// byte elements (UBYTE4 / D3DCOLOR: the part index) sit on the record's byte fields (declBytesOnRecord: a row whose declaration belongs to
// another layout of the same shader read the half2 UV bytes of the radar station's interior as part indices 0..255).
// Among the colour-pass rows (sightRowEligible) that fit, the order is:
//  1. the vertex shader reads `worldViewProjMatrix` (the placed form: the Rust static path feeds the instance matrix there and the
//     `boneMatrices` rows as part visibility); else the palette form (vs118 / vs507 / vs1070 / vs1442 of the road signs and the car wreck
//     interior: `viewProjMatrix` times `boneMatrices[3 part + r]`, the part's world matrix rows; the Rust path feeds the instance matrix
//     there); vs_0596 vs vs_0601 of the palm bark keep the placed form,
//  2. the fewest `constants` registers of the vertex shader (2 = the wind pair; the 5-register forms add the LOD cross-fade registers
//     and their pixel shaders a dither noise, values not known),
//  3. the first such row in the database (the Rust resolver takes the first colour-pass row of the chosen vs).
//
// form gives the chosen vertex shader's form and its `boneMatrices` register count; why names the reason when no row fits.
func (o *origDraws) objectRow(key string, stride int, attrs []maAttr) (string, *t2sRow, []t2Decl, ooRowForm, string) {
	none := ooRowForm{}
	ent, ok := o.c.index[shsurvey.Casefold(key)]
	if !ok {
		return "", nil, nil, none, "not in the shader database"
	}
	rows, err := o.c.standardRows(ent.Material)
	if err != nil {
		return "", nil, nil, none, err.Error()
	}
	var best *t2sRow
	var bestBlock []t2Decl
	bestStatic, bestConsts, bestBones := false, 0, 0
	why := "no eligible Standard row"
	for i := range rows {
		r := &rows[i]
		if !sightRowEligible(r.flags) {
			continue
		}
		block, err := o.declBlockOf(r.vs, r.vsDB)
		if err != nil {
			return "", nil, nil, none, err.Error()
		}
		if w := declFits(block, stride, ooSlots); w != "" {
			why = fmt.Sprintf("db vs %d: %s", r.vsDB, w)
			continue
		}
		if w := declBytesOnRecord(block, attrs); w != "" {
			why = fmt.Sprintf("db vs %d: %s", r.vsDB, w)
			continue
		}
		consts, err := o.vsConstants(r.vs)
		if err != nil {
			return "", nil, nil, none, err.Error()
		}
		static := consts["worldViewProjMatrix"] > 0
		n := consts["constants"]
		better := best == nil
		if best != nil && static != bestStatic {
			better = static
		} else if best != nil && n < bestConsts {
			better = true
		}
		if better {
			best, bestBlock, bestStatic, bestConsts, bestBones = r, block, static, n, consts["boneMatrices"]
		}
	}
	if best == nil {
		return "", nil, nil, none, why
	}
	if !bestStatic && bestBones == 0 {
		return "", nil, nil, none, fmt.Sprintf("db vs %d reads neither worldViewProjMatrix nor boneMatrices", best.vsDB)
	}
	// the first eligible row of that vertex shader (the Rust resolver finds its program pair by the vs index)
	for i := range rows {
		if rows[i].vsDB == best.vsDB && sightRowEligible(rows[i].flags) {
			best = &rows[i]
			break
		}
	}
	form := ooRowForm{palette: !bestStatic, bones: bestBones}
	fmt.Printf("  orig: %s -> %s %s (db vs %d)\n", key, best.ps, best.vs, best.vsDB)
	return ent.Material, best, bestBlock, form, ""
}

// ooRowForm: how a static object's vertex shader reads `boneMatrices` (bones = its register count, 0 = not at all): palette = the part's
// world matrix rows at 3 part + r (no worldViewProjMatrix), else one part-visibility register per part.
type ooRowForm struct {
	palette bool
	bones   int
}

// parts is the number of part indices the form's boneMatrices registers hold (0: no boneMatrices).
func (f ooRowForm) parts() int {
	if f.palette {
		return f.bones / 3
	}
	return f.bones
}

// declBytesOnRecord is "" unless a byte element of block (UBYTE4 / UBYTE4N / D3DCOLOR) starts on a field the record stores as something
// else (attribute_map source not "uint8x4 ..."); bytes the attribute_map does not name pass (a subset whose part palette has one entry
// keeps its part byte unnamed: "no vertex field").
func declBytesOnRecord(block []t2Decl, attrs []maAttr) string {
	for _, e := range block {
		if e.typ != "UBYTE4" && e.typ != "UBYTE4N" && e.typ != "D3DCOLOR" {
			continue
		}
		for _, a := range attrs {
			if a.offset == e.offset && !strings.HasPrefix(a.source, "uint8") {
				return fmt.Sprintf("byte element %s at %d reads the record's %s field %s", e.typ, e.offset, a.source, a.name)
			}
		}
	}
	return ""
}

// declFits is "" when every element of block is a TEXCOORD inside a stride-byte record and in the slots element slots, else why not.
func declFits(block []t2Decl, stride, slots int) string {
	if len(block) == 0 {
		return "no vertex declaration"
	}
	for _, e := range block {
		sz := solElemBytes[e.typ]
		if e.usage != "TEXCOORD" || sz == 0 {
			return fmt.Sprintf("element %s %s at %d", e.usage, e.typ, e.offset)
		}
		if e.offset+sz > stride {
			return fmt.Sprintf("element %s at %d past the %d-byte record", e.typ, e.offset, stride)
		}
		if e.index < 0 || e.index >= slots {
			return fmt.Sprintf("usage index %d past the %d element slots", e.index, slots)
		}
	}
	return ""
}

var (
	origDbVsRe  = regexp.MustCompile(`^db\.vs\[(\d+)\]:`)
	origCtabRe  = regexp.MustCompile(`^\s+(\w+)\s+set=\w+ reg=\d+ count=(\d+)`)
	origCtabEnd = "---- disassembly ----"
)

// declBlockOf is the stream-0 vertex declaration of db.vs[db] in the dump file vs: the elements (t2DeclRe) listed under its
// `db.vs[N]:` header (the shader dump writes one section per db index sharing the bytecode, each with its own declaration).
func (o *origDraws) declBlockOf(vs string, db int) ([]t2Decl, error) {
	text, err := o.c.dump.ReadShader(vs)
	if err != nil {
		return nil, err
	}
	head, _, _ := strings.Cut(text, "CTAB")
	var out []t2Decl
	in := false
	for _, line := range strings.Split(head, "\n") {
		line = strings.TrimRight(line, "\r")
		if m := origDbVsRe.FindStringSubmatch(line); m != nil {
			n, _ := strconv.Atoi(m[1])
			in = n == db
			continue
		}
		if !in {
			continue
		}
		m := t2DeclRe.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		stream, _ := strconv.Atoi(m[2])
		off, _ := strconv.Atoi(m[3])
		uidx, _ := strconv.Atoi(m[6])
		if stream == 0 {
			out = append(out, t2Decl{off, m[4], uidx, m[5]})
		}
	}
	return out, nil
}

// vsConstants is the CTAB of the dump file vs: constant name -> register count.
func (o *origDraws) vsConstants(vs string) (map[string]int, error) {
	text, err := o.c.dump.ReadShader(vs)
	if err != nil {
		return nil, err
	}
	_, ctab, _ := strings.Cut(text, "CTAB")
	ctab, _, _ = strings.Cut(ctab, origCtabEnd)
	out := map[string]int{}
	for _, line := range strings.Split(ctab, "\n") {
		if m := origCtabRe.FindStringSubmatch(strings.TrimRight(line, "\r")); m != nil {
			n, _ := strconv.Atoi(m[2])
			out[m[1]] = n
		}
	}
	return out, nil
}
