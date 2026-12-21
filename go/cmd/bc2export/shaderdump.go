package main

// bc2export shader-dump: port of export_tools/dump_shaders.py. Read-only text dump of the DX9 shader database
// (Levels/<level>/Shaders/Dx9_Single.res, read from the game archives) for the chosen materials: one file per material, one
// file per unique shader bytecode (text + .bin), index.txt, ps_usage.txt, vs_usage.txt, run.log, summary.tsv.
// The disassembly comes from internal/d3d9asm (pure Go, text byte-identical to D3DDisassemble of D3DCompiler_47.dll). Files are written with
// CRLF line endings like the Python script did in Windows text mode.

import (
	"crypto/sha1"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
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

	"bc2export/internal/d3d9asm"
	"bc2export/internal/fbrb"
	"bc2export/internal/shaderdb"
)

var (
	sdDeclTypes = map[int]string{0: "FLOAT1", 1: "FLOAT2", 2: "FLOAT3", 3: "FLOAT4", 4: "D3DCOLOR", 5: "UBYTE4", 6: "SHORT2", 7: "SHORT4",
		8: "UBYTE4N", 9: "SHORT2N", 10: "SHORT4N", 11: "USHORT2N", 12: "USHORT4N", 13: "UDEC3", 14: "DEC3N",
		15: "FLOAT16_2", 16: "FLOAT16_4", 17: "UNUSED"}
	sdDeclUsages = map[int]string{0: "POSITION", 1: "BLENDWEIGHT", 2: "BLENDINDICES", 3: "NORMAL", 4: "PSIZE", 5: "TEXCOORD", 6: "TANGENT",
		7: "BINORMAL", 8: "TESSFACTOR", 9: "POSITIONT", 10: "COLOR", 11: "FOG", 12: "DEPTH", 13: "SAMPLE"}
	sdDeclMethods = map[int]string{0: "DEFAULT", 1: "PARTIALU", 2: "PARTIALV", 3: "CROSSUV", 4: "UV", 5: "LOOKUP", 6: "LOOKUPPRESAMPLED"}
	sdRegSets     = map[int]string{0: "bool", 1: "int4", 2: "float4", 3: "sampler"}
	sdCtClass     = map[int]string{0: "scalar", 1: "vector", 2: "matrix_rows", 3: "matrix_columns", 4: "object", 5: "struct"}
	sdCtType      = map[int]string{0: "void", 1: "bool", 2: "int", 3: "float", 4: "string", 5: "texture", 6: "texture1d", 7: "texture2d",
		8: "texture3d", 9: "texturecube", 10: "sampler", 11: "sampler1d", 12: "sampler2d", 13: "sampler3d",
		14: "samplercube", 15: "pixelshader", 16: "vertexshader", 17: "pixelfragment", 18: "vertexfragment", 19: "unsupported"}
	sdEndMark = []byte{0xff, 0, 0, 0, 0x11, 0, 0, 0}
	sdLE      = binary.LittleEndian
)

// the string the Python script printed; it is part of every shader text file, so it stays byte for byte (internal/d3d9asm now
// prints the same text as that DLL call, proven by shaderdump_oracle_windows_test.go)
const sdDisasmMethod = `D3DDisassemble from C:\Windows\System32\D3DCompiler_47.dll (ctypes, flags=0)`

func sdName(m map[int]string, k int) string {
	if s, ok := m[k]; ok {
		return s
	}
	return strconv.Itoa(k)
}

func sdQ(m map[int]string, k int) string {
	if s, ok := m[k]; ok {
		return s
	}
	return "?"
}

// pyRepr is repr() of a str for the characters that occur here.
func pyRepr(s string) string {
	q := byte('\'')
	if strings.Contains(s, "'") && !strings.Contains(s, `"`) {
		q = '"'
	}
	var b strings.Builder
	b.WriteByte(q)
	for _, r := range s {
		switch {
		case r == rune(q) || r == '\\':
			b.WriteByte('\\')
			b.WriteRune(r)
		case r == '\n':
			b.WriteString(`\n`)
		case r == '\r':
			b.WriteString(`\r`)
		case r == '\t':
			b.WriteString(`\t`)
		case r < 0x20 || r == 0x7f:
			fmt.Fprintf(&b, `\x%02x`, r)
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte(q)
	return b.String()
}

func pyStrList(l []string) string {
	p := make([]string, len(l))
	for i, s := range l {
		p[i] = pyRepr(s)
	}
	return "[" + strings.Join(p, ", ") + "]"
}

func pyIntList(l []int) string {
	p := make([]string, len(l))
	for i, v := range l {
		p[i] = strconv.Itoa(v)
	}
	return "[" + strings.Join(p, ", ") + "]"
}

func pyBool(b bool) string {
	if b {
		return "True"
	}
	return "False"
}

// g9 is Python's format(v, ".9g").
func g9(v float64) string {
	switch {
	case math.IsNaN(v):
		return "nan"
	case math.IsInf(v, 1):
		return "inf"
	case math.IsInf(v, -1):
		return "-inf"
	}
	return strconv.FormatFloat(v, 'g', 9, 64)
}

func f32(b []byte) float64 { return float64(math.Float32frombits(sdLE.Uint32(b))) }

func hexSp(b []byte) string {
	p := make([]string, len(b))
	for i, c := range b {
		p[i] = fmt.Sprintf("%02x", c)
	}
	return strings.Join(p, " ")
}

// ---- CTAB

type sdType struct {
	cls, typ, rows, cols, elems int
	members                     []sdMember
}

type sdMember struct {
	name string
	t    *sdType
}

func sdFmtType(t *sdType) string {
	if t == nil {
		return "?"
	}
	s := fmt.Sprintf("%s/%s rows=%d cols=%d elems=%d", sdName(sdCtClass, t.cls), sdName(sdCtType, t.typ), t.rows, t.cols, t.elems)
	if len(t.members) > 0 {
		p := make([]string, len(t.members))
		for i, m := range t.members {
			p[i] = m.name + ": " + sdFmtType(m.t)
		}
		s += " members={" + strings.Join(p, "; ") + "}"
	}
	return s
}

type sdConst struct {
	index, set, reg, count, reserved int
	name                             string
	typ                              *sdType
	def                              []byte
	hasDef                           bool
}

type sdCtab struct {
	found                bool
	comments             []string
	size, version, flags uint32
	creator, target      string
	count                int
	constants            []sdConst
}

// sdParseCtab reads the CTAB block with the one CTAB reader (d3d9asm.ParseConstantTable) and turns its strings into
// Latin-1 text like the Python script did.
func sdParseCtab(code []byte) *sdCtab {
	table := d3d9asm.ParseConstantTable(code)
	res := &sdCtab{found: table.Found, size: table.Size, version: table.Version, flags: table.Flags,
		creator: fbrb.Latin1([]byte(table.Creator)), target: fbrb.Latin1([]byte(table.Target)), count: table.Count}
	for _, tag := range table.CommentTags {
		res.comments = append(res.comments, fbrb.Latin1([]byte(tag)))
	}
	for _, c := range table.Constants {
		res.constants = append(res.constants, sdConst{index: c.Index, name: fbrb.Latin1([]byte(c.Name)), set: c.Set, reg: c.Register,
			count: c.Count, reserved: c.Reserved, typ: sdTypeOf(c.Type), def: c.Default, hasDef: c.HasDefault})
	}
	return res
}

// sdTypeOf copies a d3d9asm type record (nil stays nil).
func sdTypeOf(t *d3d9asm.TypeInfo) *sdType {
	if t == nil {
		return nil
	}
	res := &sdType{cls: t.Class, typ: t.Type, rows: t.Rows, cols: t.Columns, elems: t.Elements}
	for _, m := range t.Members {
		res.members = append(res.members, sdMember{fbrb.Latin1([]byte(m.Name)), sdTypeOf(m.Type)})
	}
	return res
}

func sdFmtDefault(raw []byte, set int) string {
	n := len(raw) / 4
	p := make([]string, n)
	for i := 0; i < n; i++ {
		if set == 2 {
			p[i] = g9(f32(raw[4*i:]))
		} else {
			p[i] = strconv.Itoa(int(int32(sdLE.Uint32(raw[4*i:]))))
		}
	}
	return "[" + strings.Join(p, ", ") + "] raw=" + hex.EncodeToString(raw)
}

func sdCtabText(ct *sdCtab) []string {
	if !ct.found {
		return []string{"CTAB: not found (leading comment blocks: " + pyStrList(ct.comments) + ")"}
	}
	lines := []string{fmt.Sprintf("CTAB: creator=%s version=0x%08x target=%s flags=%#x constants=%d header_size_field=%d leading_comment_blocks=%s",
		pyRepr(ct.creator), ct.version, pyRepr(ct.target), ct.flags, ct.count, ct.size, pyStrList(ct.comments))}
	cs := append([]sdConst(nil), ct.constants...)
	sort.SliceStable(cs, func(i, j int) bool {
		a, b := cs[i], cs[j]
		if a.set != b.set {
			return a.set < b.set
		}
		if a.reg != b.reg {
			return a.reg < b.reg
		}
		return a.index < b.index
	})
	for _, c := range cs {
		s := fmt.Sprintf("  %s  set=%s reg=%d count=%d", c.name, sdName(sdRegSets, c.set), c.reg, c.count)
		if c.reserved != 0 {
			s += fmt.Sprintf(" reserved=%d", c.reserved)
		}
		s += "  type: " + sdFmtType(c.typ)
		if c.hasDef {
			s += "  default=" + sdFmtDefault(c.def, c.set)
		}
		lines = append(lines, s)
	}
	return lines
}

func sdLookup(ct *sdCtab, set, reg int) *sdConst {
	for i := range ct.constants {
		c := &ct.constants[i]
		if c.set == set && c.reg <= reg && reg < c.reg+max(c.count, 1) {
			return c
		}
	}
	return nil
}

// ---- record walk (VS / PS tables)

type sdElem struct {
	stream, offset, typ, method, usage, uidx int
	raw                                      []byte
}

type sdRec struct {
	pos, size, pre int
	hash, code     []byte
	a, idx, zero   uint32
	k              int
	declPos        int
	elems          []sdElem
	tail           []byte
}

func sdWalk(data []byte, db *shaderdb.DB) (vs, ps []sdRec, after int) {
	pos := db.LayoutEnd
	for _, vertex := range []bool{true, false} {
		count := int(sdLE.Uint32(data[pos:]))
		pos += 4
		recs := make([]sdRec, 0, count)
		for i := 0; i < count; i++ {
			r := sdRec{pos: pos, hash: data[pos : pos+16], size: int(sdLE.Uint32(data[pos+16:])), pre: int(data[pos+20])}
			end := pos + 20 + r.size
			r.code = data[pos+21 : end]
			if vertex {
				r.a, r.idx, r.zero, r.k = sdLE.Uint32(data[end:]), sdLE.Uint32(data[end+4:]), sdLE.Uint32(data[end+8:]), int(sdLE.Uint32(data[end+12:]))
				r.declPos = end + 16
				for j := 0; j < r.k; j++ {
					q := end + 16 + 8*j
					r.elems = append(r.elems, sdElem{int(sdLE.Uint16(data[q:])), int(sdLE.Uint16(data[q+2:])), int(data[q+4]), int(data[q+5]), int(data[q+6]), int(data[q+7]), data[q : q+8]})
				}
				pos = end + 16 + 8*r.k
			} else {
				r.tail = data[end : end+12]
				pos = end + 12
			}
			recs = append(recs, r)
		}
		if vertex {
			vs = recs
		} else {
			ps = recs
		}
	}
	return vs, ps, pos
}

func sdVerify(data []byte, db *shaderdb.DB, vs, ps []sdRec, after int) []string {
	var bad []string
	if len(vs) != len(db.Vs) || len(ps) != len(db.Ps) {
		bad = append(bad, "table counts differ")
	}
	chk := func(kind string, recs []sdRec, tab []shaderdb.Shader) {
		for i, r := range recs {
			if i >= len(tab) || string(r.hash) != string(tab[i].Hash[:]) || string(r.code) != string(tab[i].Code) {
				bad = append(bad, fmt.Sprintf("%s[%d] hash/code differ from shaderdb", kind, i))
			}
		}
	}
	chk("vs", vs, db.Vs)
	chk("ps", ps, db.Ps)
	for i, r := range vs {
		if r.zero != 0 {
			bad = append(bad, fmt.Sprintf("vs[%d] zero field != 0", i))
		}
		var ends []int
		for j, e := range r.elems {
			if string(e.raw) == string(sdEndMark) {
				ends = append(ends, j)
			}
		}
		if len(ends) != 1 || ends[0] != len(r.elems)-1 {
			bad = append(bad, fmt.Sprintf("vs[%d] END marker not unique/last: %s of %d", i, pyIntList(ends), len(r.elems)))
		}
		for j := 0; j+1 < len(r.elems); j++ {
			e := r.elems[j]
			_, okT := sdDeclTypes[e.typ]
			_, okU := sdDeclUsages[e.usage]
			_, okM := sdDeclMethods[e.method]
			if !okT || e.typ == 17 || !okU || !okM || e.stream == 0xFF {
				bad = append(bad, fmt.Sprintf("vs[%d] odd element %s", i, hex.EncodeToString(e.raw)))
			}
		}
	}
	if int(sdLE.Uint32(data[after:])) != len(db.Solutions) {
		bad = append(bad, "after the PS table the u32 is not the solutions count")
	}
	return bad
}

func sdFmtDecl(r *sdRec) []string {
	lines := []string{fmt.Sprintf("vertex declaration: k=%d (includes END element); tail fields a=%d idx=%d zero=%d; elements at file offset %#x",
		r.k, r.a, r.idx, r.zero, r.declPos)}
	for j, e := range r.elems {
		if string(e.raw) == string(sdEndMark) {
			lines = append(lines, fmt.Sprintf("  [%d] END  raw=%s", j, hex.EncodeToString(e.raw)))
		} else {
			lines = append(lines, fmt.Sprintf("  [%d] stream=%d offset=%d type=%s(%d) method=%s(%d) usage=%s(%d) usageIndex=%d  raw=%s",
				j, e.stream, e.offset, sdQ(sdDeclTypes, e.typ), e.typ, sdQ(sdDeclMethods, e.method), e.method, sdQ(sdDeclUsages, e.usage), e.usage, e.uidx, hex.EncodeToString(e.raw)))
		}
	}
	return lines
}

func sdFmtState(db *shaderdb.DB, idx int, ctab *sdCtab, kind string) []string {
	st := db.States[idx]
	lines := []string{fmt.Sprintf("  %s #%d: head=%s textures=%d constants=%d dynamic=%d samplers=%d", kind, idx, hex.EncodeToString(st.Head[:]),
		len(st.Textures), len(st.Constants), len(st.Dynamic), len(st.Samplers))}
	for j, t := range st.Textures {
		reg := int(t.Index & 0xFF)
		name := "(none at this register)"
		if sc := sdLookup(ctab, 3, reg); sc != nil {
			name = sc.name
		}
		lines = append(lines, fmt.Sprintf("    texture[%d] index=0x%08x reg(low byte)=%d second_byte=%d high_bytes=0x%04x path=%s  ctab_sampler=%s",
			j, t.Index, reg, (t.Index>>8)&0xFF, t.Index>>16, t.Path, name))
	}
	for j, c := range st.Constants {
		var f4 [4]string
		for i := range f4 {
			f4[i] = g9(f32(c.Raw[4*i:]))
		}
		cov := "(none)"
		if cv := sdLookup(ctab, 2, int(c.Register)); cv != nil {
			cov = fmt.Sprintf("%s c%d+%d", cv.name, cv.reg, cv.count)
		}
		lines = append(lines, fmt.Sprintf("    constant[%d] name=%s hash=0x%08x register=%d width=%d flag(pad)=%d float4=(%s) raw=%s  ctab_float_cover=%s",
			j, pyRepr(c.Name), c.Hash, c.Register, c.Width, c.Pad, strings.Join(f4[:], ", "), hex.EncodeToString(c.Raw[:]), cov))
	}
	for j, d := range st.Dynamic {
		lines = append(lines, fmt.Sprintf("    dynamic[%d] name=%s value=0x%08x", j, pyRepr(d.Name), d.Reg))
	}
	for j, s := range st.Samplers {
		lines = append(lines, fmt.Sprintf("    sampler[%d] bytes=%s", j, hexSp(s[:])))
	}
	return lines
}

var sdUnsafe = regexp.MustCompile(`[^A-Za-z0-9_.-]+`)

func sdSafeName(name string, h [16]byte) string {
	s := sdUnsafe.ReplaceAllString(strings.ReplaceAll(name, "/", "__"), "_")
	if r := []rune(s); len(r) > 110 {
		s = string(r[len(r)-110:])
		if i := strings.Index(s, "__"); i >= 0 {
			s = s[i+2:]
		}
	}
	return strings.TrimLeft(s, "_") + "__" + hex.EncodeToString(h[:])[:8]
}

func sdVariant(name string) string { return name[strings.LastIndex(name, "/")+1:] }

// ---- files

func sdWrite(path string, text string) error {
	return os.WriteFile(path, []byte(strings.ReplaceAll(text, "\n", "\r\n")), 0o644)
}

type sdFlagList []string

func (s *sdFlagList) String() string     { return strings.Join(*s, ",") }
func (s *sdFlagList) Set(v string) error { *s = append(*s, v); return nil }

type sdMat struct {
	params map[string]any
	byReg  map[string]map[string]any
}

func sdLoadMaterialsJSON(path string) (map[string]*sdMat, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var doc struct {
		Shaders map[string]struct {
			Params map[string]any            `json:"params"`
			ByReg  map[string]map[string]any `json:"textures_by_register"`
		} `json:"shaders"`
	}
	if err := json.Unmarshal(b, &doc); err != nil {
		return nil, err
	}
	out := map[string]*sdMat{}
	for k, v := range doc.Shaders {
		out[k] = &sdMat{v.Params, v.ByReg}
	}
	return out, nil
}

func sdStrs(v any) []string {
	var out []string
	if l, ok := v.([]any); ok {
		for _, x := range l {
			if s, ok := x.(string); ok {
				out = append(out, s)
			}
		}
	}
	return out
}

func sdContains(l []string, s string) bool {
	for _, x := range l {
		if x == s {
			return true
		}
	}
	return false
}

// sdSlotRepr is a best-effort repr of a materials.json slot for the mismatch lines (keys sorted).
func sdSlotRepr(slot map[string]any) string {
	if slot == nil {
		return "None"
	}
	keys := make([]string, 0, len(slot))
	for k := range slot {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	p := make([]string, len(keys))
	for i, k := range keys {
		var v string
		switch x := slot[k].(type) {
		case string:
			v = pyRepr(x)
		case []any:
			v = pyStrList(sdStrs(x))
		default:
			v = fmt.Sprint(x)
		}
		p[i] = pyRepr(k) + ": " + v
	}
	return "{" + strings.Join(p, ", ") + "}"
}

type sdSumRow struct {
	name, tag, variant, frag          string
	row, ps, vs, pst, vst, pcan, vcan int
}

func runShaderDump(args []string) error {
	fs := flag.NewFlagSet("shader-dump", flag.ExitOnError)
	game := fs.String("game", defaultGame, "game folder")
	mapName := fs.String("map", "arica", "map definition")
	out := fs.String("out", "", "output folder")
	var materials, endswith, exclude, marks sdFlagList
	fs.Var(&materials, "material", "substring of the full material name (repeatable)")
	fs.Var(&endswith, "endswith", "material name suffix (repeatable)")
	fs.Var(&exclude, "exclude", "drop names containing this (repeatable)")
	fs.Var(&marks, "mark", "SUBSTR=LABEL (repeatable)")
	summaryOn := fs.Bool("summary", false, "write summary.tsv")
	shaderDirArg := fs.String("shader-dir", "", "directory of the unique shader dumps (default <out>/shaders)")
	matJSON := fs.String("materials-json", "", "materials.json of the map for the cross-check of the ps_state textures (default: none)")
	fs.Parse(args)
	if *out == "" {
		usage()
	}
	t0 := time.Now()
	disasm0, err := newDisassembler()
	if err != nil {
		return err
	}
	m, err := loadMap(*game, *mapName)
	if err != nil {
		return err
	}
	outDir, err := filepath.Abs(*out)
	if err != nil {
		return err
	}
	shaderDir := filepath.Join(outDir, "shaders")
	if *shaderDirArg != "" {
		if shaderDir, err = filepath.Abs(*shaderDirArg); err != nil {
			return err
		}
	}
	for _, d := range []string{outDir, filepath.Join(outDir, "materials"), shaderDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return err
		}
	}
	var logLines []string
	logf := func(format string, a ...any) {
		s := fmt.Sprintf(format, a...)
		fmt.Println(s)
		logLines = append(logLines, s)
	}

	st, err := openStore(*game, outDir, m)
	if err != nil {
		return err
	}
	dbPath := fmt.Sprintf("Levels/%s/Shaders/Dx9_Single.res", m.Level)
	data, err := st.read(dbPath)
	if err != nil {
		return err
	}
	db, err := shaderdb.Parse(data)
	if err != nil {
		return err
	}
	if !db.Dx9 {
		return fmt.Errorf("not a DX9 database")
	}
	logf("database: %s  size=%d  states=%d vs=%d ps=%d solutions=%d materials=%d", dbPath, len(data), len(db.States), len(db.Vs), len(db.Ps), len(db.Solutions), len(db.Materials))

	vsRecs, psRecs, after := sdWalk(data, db)
	bad := sdVerify(data, db, vsRecs, psRecs, after)
	msg := "hash and code identical to shaderdb at every index, END marker unique and last in every declaration, solutions count follows the PS table"
	if len(bad) > 0 {
		msg = fmt.Sprintf("PROBLEMS: %d", len(bad))
	}
	logf("vertex declaration walk: %d VS and %d PS re-walked, table end %#x; %s", len(vsRecs), len(psRecs), after, msg)
	for i := 0; i < len(bad) && i < 20; i++ {
		logf("  %s", bad[i])
	}
	logf("disassembler: %s", sdDisasmMethod)

	tabs := map[string][]shaderdb.Shader{"ps": db.Ps, "vs": db.Vs}
	recs := map[string][]sdRec{"ps": psRecs, "vs": vsRecs}
	digests := map[string][]string{}
	by := map[string]map[string][]int{"ps": {}, "vs": {}}
	for _, kind := range []string{"ps", "vs"} {
		for i, s := range tabs[kind] {
			sum := sha1.Sum(s.Code)
			d := hex.EncodeToString(sum[:])
			digests[kind] = append(digests[kind], d)
			by[kind][d] = append(by[kind][d], i)
		}
	}
	logf("unique bytecode in file: PS %d of %d, VS %d of %d", len(by["ps"]), len(db.Ps), len(by["vs"]), len(db.Vs))

	type kd struct{ kind, digest string }
	type ctKey struct {
		kind string
		i    int
	}
	ctabCache := map[ctKey]*sdCtab{}
	ctabOf := func(kind string, i int) *sdCtab {
		k := ctKey{kind, i}
		if c, ok := ctabCache[k]; ok {
			return c
		}
		c := sdParseCtab(tabs[kind][i].Code)
		ctabCache[k] = c
		return c
	}
	type dres struct{ text, err string }
	disCache := map[kd]dres{}
	disasm := func(kind, digest string) dres {
		k := kd{kind, digest}
		if r, ok := disCache[k]; ok {
			return r
		}
		c := by[kind][digest][0]
		t, e := disasm0(tabs[kind][c].Code)
		if e == "" {
			t = fbrb.Latin1([]byte(strings.TrimRight(t, "\x00")))
		}
		r := dres{t, e}
		disCache[k] = r
		return r
	}
	written := map[kd]bool{}
	writeShader := func(kind, digest string) error {
		k := kd{kind, digest}
		if written[k] {
			return nil
		}
		written[k] = true
		group := by[kind][digest]
		c := group[0]
		base := filepath.Join(shaderDir, fmt.Sprintf("%s_%04d", kind, c))
		dr := disasm(kind, digest)
		code := tabs[kind][c].Code
		if err := os.WriteFile(base+".bin", code, 0o644); err != nil {
			return err
		}
		L := []string{fmt.Sprintf("%s unique bytecode  canonical index db.%s[%d]  sha1=%s  length=%d bytes  version token=0x%08x", strings.ToUpper(kind), kind, c, digest, len(code), sdLE.Uint32(code)),
			fmt.Sprintf("same bytecode at db.%s indices: %s", kind, pyIntList(group)),
			"disassembler: " + sdDisasmMethod, ""}
		for _, i := range group {
			r := &recs[kind][i]
			head := fmt.Sprintf("db.%s[%d]: record at file offset %#x hash16=%s size_field=%d byte_before_code=0x%02x", kind, i, r.pos, hex.EncodeToString(r.hash), r.size, r.pre)
			if kind == "vs" {
				L = append(L, head)
				for _, x := range sdFmtDecl(r) {
					L = append(L, "  "+x)
				}
			} else {
				L = append(L, head+" tail12="+hex.EncodeToString(r.tail))
			}
		}
		L = append(L, "")
		L = append(L, sdCtabText(ctabOf(kind, c))...)
		L = append(L, "")
		if dr.err != "" || dr.text == "" {
			L = append(L, "DISASSEMBLY FAILED: "+dr.err)
		} else {
			L = append(L, "---- disassembly ----", dr.text)
		}
		return sdWrite(base+".txt", strings.Join(L, "\n")+"\n")
	}

	type mark struct{ sub, label string }
	var mk []mark
	for _, s := range marks {
		a, b, _ := strings.Cut(s, "=")
		mk = append(mk, mark{a, b})
	}
	type selT struct {
		name  string
		h     [16]byte
		label string
	}
	var sel []selT
	for _, nh := range db.Materials {
		ok := false
		for _, s := range materials {
			ok = ok || strings.Contains(nh.Name, s)
		}
		for _, s := range endswith {
			ok = ok || strings.HasSuffix(nh.Name, s)
		}
		for _, x := range exclude {
			if strings.Contains(nh.Name, x) {
				ok = false
			}
		}
		if ok {
			label := ""
			for _, mm := range mk {
				if strings.Contains(nh.Name, mm.sub) {
					label = mm.label
					break
				}
			}
			sel = append(sel, selT{nh.Name, nh.Hash, label})
		}
	}
	if len(sel) == 0 {
		logf("no material matched")
		return fmt.Errorf("no material matched")
	}
	logf("selected materials: %d", len(sel))

	var mj map[string]*sdMat
	if *matJSON != "" {
		if mj, err = sdLoadMaterialsJSON(*matJSON); err != nil {
			return err
		}
		if len(mj) == 0 {
			mj = nil
		}
	}

	subsetVariants := map[[16]byte]map[string]bool{}
	subsetCount := map[[16]byte]int{}
	for _, nh := range db.Subsets {
		if subsetVariants[nh.Hash] == nil {
			subsetVariants[nh.Hash] = map[string]bool{}
		}
		subsetVariants[nh.Hash][sdVariant(nh.Name)] = true
		subsetCount[nh.Hash]++
	}
	fragNames := map[[16]byte]string{}
	for _, nh := range db.Fragments {
		fragNames[nh.Hash] = nh.Name
	}
	used := map[string]map[string]map[string]int{"ps": {}, "vs": {}}
	var summary []sdSumRow
	var indexLines []string
	xc := map[string]int{}
	unknownGeometry, multiVariant := 0, 0
	var zero16 [16]byte

	distinct := func(kind string, idx []int) int {
		s := map[string]bool{}
		for _, i := range idx {
			s[digests[kind][i]] = true
		}
		return len(s)
	}
	sortedKeys := func(s map[int]bool) []int {
		l := make([]int, 0, len(s))
		for k := range s {
			l = append(l, k)
		}
		sort.Ints(l)
		return l
	}
	for _, sm := range sel {
		name, h, tag := sm.name, sm.h, sm.label
		var rows []int
		for _, r := range db.Lists[h] {
			rows = append(rows, int(r))
		}
		psSet, vsSet := map[int]bool{}, map[int]bool{}
		allMat := true
		for _, r := range rows {
			psSet[db.Solutions[r].Ps] = true
			vsSet[db.Solutions[r].Vs] = true
			allMat = allMat && db.Keys[r].Material == h
		}
		psIdx, vsIdx := sortedKeys(psSet), sortedKeys(vsSet)
		mjm := mj[name]
		tagS := tag
		if tagS == "" {
			tagS = "-"
		}
		mjLine := "absent"
		if mjm != nil {
			keys := make([]string, 0, len(mjm.params))
			for k := range mjm.params {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			mjLine = "present; params keys: " + pyStrList(keys)
		}
		rel, _ := filepath.Rel(filepath.Join(outDir, "materials"), shaderDir)
		L := []string{"MATERIAL " + name, "material hash16: " + hex.EncodeToString(h[:]), "tag: " + tagS, fmt.Sprintf("rows in db.lists: %d", len(rows)),
			"keys[row].material16 == material hash for all rows: " + pyBool(allMat),
			fmt.Sprintf("distinct db.ps indices: %d  distinct PS bytecodes: %d", len(psIdx), distinct("ps", psIdx)),
			fmt.Sprintf("distinct db.vs indices: %d  distinct VS bytecodes: %d", len(vsIdx), distinct("vs", vsIdx)),
			"materials.json entry: " + mjLine,
			"unique shader files: " + strings.ReplaceAll(rel, "\\", "/") + "/", ""}
		var geoOrder [][16]byte
		geoSeen := map[[16]byte]bool{}
		for _, r := range rows {
			sol := db.Solutions[r]
			key := db.Keys[r]
			frag16, geo16 := key.Fragment, key.Geometry
			for _, kind := range []string{"ps", "vs"} {
				i := sol.Ps
				if kind == "vs" {
					i = sol.Vs
				}
				d := digests[kind][i]
				if err := writeShader(kind, d); err != nil {
					return err
				}
				if used[kind][d] == nil {
					used[kind][d] = map[string]int{}
				}
				used[kind][d][name]++
			}
			pcan := by["ps"][digests["ps"][sol.Ps]][0]
			vcan := by["vs"][digests["vs"][sol.Vs]][0]
			variants := subsetVariants[geo16]
			vtxt := "?"
			if len(variants) > 0 {
				vl := make([]string, 0, len(variants))
				for v := range variants {
					vl = append(vl, v)
				}
				sort.Strings(vl)
				vtxt = strings.Join(vl, "|")
			} else {
				unknownGeometry++
			}
			if len(variants) > 1 {
				multiVariant++
			}
			frag, hasFrag := fragNames[frag16]
			fragTxt := frag
			if !hasFrag {
				fragTxt = "UNKNOWN " + hex.EncodeToString(frag16[:])
				if frag16 == zero16 {
					fragTxt = "-"
				}
			}
			if !geoSeen[geo16] {
				geoSeen[geo16] = true
				geoOrder = append(geoOrder, geo16)
			}
			L = append(L, fmt.Sprintf("=== row %d  variant=%s  fragment=%s", r, vtxt, fragTxt),
				fmt.Sprintf("  geometry16=%s  subset names with this hash: %d; distinct variant suffixes: %s", hex.EncodeToString(geo16[:]), subsetCount[geo16], vtxt),
				"  fragment16="+hex.EncodeToString(frag16[:]),
				"  flags40="+hex.EncodeToString(key.Flags[:]),
				fmt.Sprintf("  solution hash16=%s a=%d b=%d h=%d (0x%08x) vs=%d ps=%d vs_state=%d ps_state=%d", hex.EncodeToString(sol.Hash[:]), sol.Flags, sol.AlphaRef, sol.H, sol.H, sol.Vs, sol.Ps, sol.VsState, sol.PsState))
			for _, x := range []struct {
				kind string
				i, c int
			}{{"ps", sol.Ps, pcan}, {"vs", sol.Vs, vcan}} {
				ok := "ok"
				if disasm(x.kind, digests[x.kind][x.i]).err != "" {
					ok = "FAILED"
				}
				L = append(L, fmt.Sprintf("  %s db.%s[%d] -> unique file %s_%04d.txt  disassembly %s", strings.ToUpper(x.kind), x.kind, x.i, x.kind, x.c, ok))
			}
			pct, vct := ctabOf("ps", sol.Ps), ctabOf("vs", sol.Vs)
			L = append(L, sdFmtState(db, sol.PsState, pct, "ps_state")...)
			L = append(L, sdFmtState(db, sol.VsState, vct, "vs_state")...)
			if mjm != nil {
				for _, t := range db.States[sol.PsState].Textures {
					reg := int(t.Index & 0xFF)
					slot := mjm.byReg[strconv.Itoa(reg)]
					sc := sdLookup(pct, 3, reg)
					pathOK := false
					if len(slot) > 0 {
						p, _ := slot["path"].(string)
						pathOK = t.Path == p || sdContains(sdStrs(slot["other_paths"]), t.Path)
					}
					nameOK := sc != nil && slot != nil && sdContains(sdStrs(slot["names"]), sc.name)
					xc["tex"]++
					if pathOK {
						xc["path_ok"]++
					}
					if sc != nil {
						xc["ctab_present"]++
					}
					if nameOK {
						xc["ctab_name_in_json"]++
					}
					if !pathOK || (sc != nil && !nameOK) {
						ct := "None"
						if sc != nil {
							ct = pyRepr(sc.name)
						}
						L = append(L, fmt.Sprintf("  !! materials.json mismatch at reg %d: path_ok=%s ctab=%s json=%s", reg, pyBool(pathOK), ct, sdSlotRepr(slot)))
					}
				}
			}
			L = append(L, "")
			summary = append(summary, sdSumRow{name, tag, vtxt, frag, r, sol.Ps, sol.Vs, sol.PsState, sol.VsState, pcan, vcan})
		}
		L = append(L, "=== geometry records (db.geometry, 73 bytes, undecoded) ===")
		for _, g := range geoOrder {
			if rec, ok := db.Geometry[g]; ok {
				L = append(L, fmt.Sprintf("  %s: %s", hex.EncodeToString(g[:]), hex.EncodeToString(rec[:])))
			} else {
				L = append(L, fmt.Sprintf("  %s: MISSING", hex.EncodeToString(g[:])))
			}
		}
		fn := sdSafeName(name, h) + ".txt"
		if tag != "" {
			fn = tag + "__" + fn
		}
		if err := sdWrite(filepath.Join(outDir, "materials", fn), strings.Join(L, "\n")+"\n"); err != nil {
			return err
		}
		indexLines = append(indexLines, fmt.Sprintf("%s\t%d\t%d\t%d\tmaterials/%s\t%s", tagS, len(rows), len(psIdx), len(vsIdx), fn, name))
	}

	if err := sdWrite(filepath.Join(outDir, "index.txt"), "tag\trows\tdistinct_ps_idx\tdistinct_vs_idx\tfile\tmaterial\n"+strings.Join(indexLines, "\n")+"\n"); err != nil {
		return err
	}
	for _, kind := range []string{"ps", "vs"} {
		order := make([]string, 0, len(used[kind]))
		for d := range used[kind] {
			order = append(order, d)
		}
		sort.Slice(order, func(i, j int) bool { return by[kind][order[i]][0] < by[kind][order[j]][0] })
		var b strings.Builder
		fmt.Fprintf(&b, "Unique %s bytecodes used by the selected materials: %d\n(id = lowest db.%s index with identical bytecode; file %s_NNNN.txt in %s)\n\n", strings.ToUpper(kind), len(order), kind, kind, shaderDir)
		for _, d := range order {
			g := by[kind][d]
			mats := used[kind][d]
			ct := ctabOf(kind, g[0])
			type sam struct {
				reg  int
				name string
			}
			var sams []sam
			for _, c := range ct.constants {
				if c.set == 3 {
					sams = append(sams, sam{c.reg, c.name})
				}
			}
			sort.SliceStable(sams, func(i, j int) bool {
				if sams[i].reg != sams[j].reg {
					return sams[i].reg < sams[j].reg
				}
				return sams[i].name < sams[j].name
			})
			rowsN := 0
			names := make([]string, 0, len(mats))
			for n, c := range mats {
				rowsN += c
				names = append(names, n)
			}
			sort.Strings(names)
			fmt.Fprintf(&b, "%s_%04d  sha1=%s  db indices=%s  rows=%d  materials=%d\n", kind, g[0], d[:12], pyIntList(g), rowsN, len(mats))
			sp := make([]string, len(sams))
			for i, s := range sams {
				sp[i] = fmt.Sprintf("s%d=%s", s.reg, s.name)
			}
			b.WriteString("  samplers(ctab): " + strings.Join(sp, ", ") + "\n")
			for _, n := range names {
				fmt.Fprintf(&b, "    %3d rows  %s\n", mats[n], n)
			}
			b.WriteString("\n")
		}
		if err := sdWrite(filepath.Join(outDir, kind+"_usage.txt"), b.String()); err != nil {
			return err
		}
	}
	if *summaryOn {
		var b strings.Builder
		b.WriteString("material\ttag\trow\tvariant\tps_idx\tvs_idx\tps_state\tvs_state\tps_unique_file_idx\tvs_unique_file_idx\tfragment\n")
		for _, s := range summary {
			frag := s.frag
			if frag == "" {
				frag = "-"
			}
			fmt.Fprintf(&b, "%s\t%s\t%d\t%s\t%d\t%d\t%d\t%d\t%d\t%d\t%s\n", s.name, s.tag, s.row, s.variant, s.ps, s.vs, s.pst, s.vst, s.pcan, s.vcan, frag)
		}
		if err := sdWrite(filepath.Join(outDir, "summary.tsv"), b.String()); err != nil {
			return err
		}
	}
	nfail := 0
	for _, r := range disCache {
		if r.err != "" || r.text == "" {
			nfail++
		}
	}
	dps, dvs := map[int]bool{}, map[int]bool{}
	for _, s := range summary {
		dps[s.ps], dvs[s.vs] = true, true
	}
	logf("rows written: %d; unique PS bytecodes used: %d; unique VS bytecodes used: %d; distinct db.ps indices: %d; distinct db.vs indices: %d", len(summary), len(used["ps"]), len(used["vs"]), len(dps), len(dvs))
	logf("disassembly failures among the shaders disassembled in this run: %d of %d", nfail, len(disCache))
	if mj != nil {
		logf("materials.json cross-check of ps_state textures: total=%d path matches=%d CTAB sampler present at register=%d of which name listed in json names=%d", xc["tex"], xc["path_ok"], xc["ctab_present"], xc["ctab_name_in_json"])
	}
	logf("rows whose geometry16 has no subset name: %d; rows whose geometry16 maps to >1 variant suffix: %d", unknownGeometry, multiVariant)
	if err := sdWrite(filepath.Join(outDir, "run.log"), strings.Join(logLines, "\n")+"\n"); err != nil {
		return err
	}
	fmt.Printf("shader-dump: %.1fs\n", time.Since(t0).Seconds())
	return nil
}

// shaderDumpMaterials is the material column of the index.txt that `shader-dump` writes with no selection flags: the name of every
// material of the level's Dx9_Single.res, in database order (in memory, no files).
func shaderDumpMaterials(st *store, m *mapDef) ([]string, error) {
	data, err := st.read(fmt.Sprintf("Levels/%s/Shaders/Dx9_Single.res", m.Level))
	if err != nil {
		return nil, err
	}
	db, err := shaderdb.Parse(data)
	if err != nil {
		return nil, err
	}
	if !db.Dx9 {
		return nil, fmt.Errorf("not a DX9 database")
	}
	names := make([]string, len(db.Materials))
	for i, nh := range db.Materials {
		names[i] = nh.Name
	}
	return names, nil
}
