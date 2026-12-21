package main

// `bc2export material-programs`: every DX9 pixel / vertex program of the level's materials (Levels/<level>/Shaders/Dx9_Single.res, all db.lists rows)
// translated WHOLE, lane by lane, into the statement language of env_programs.json (postprograms_asm.go, OpenBC2/docs/material-programs.md).
//
//	<out>/<map>/world/material_programs.json
//
// Rows keep the 40-byte key flags (byte 0: 05 = depth-only pass, byte 4: 01 = stream instancing, bytes 8 / 14: 01 = one point light,
// byte 39: shadow filter 01 = 4-tap Fetch4 PCF with texld / 02 = hardware PCF texldp -> txs). States are shared: rows name them by db.states index.

import (
	"encoding/hex"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"bc2export/internal/shaderdb"
)

var mpNewOps = []any{
	om("op", "txc(uTS,x,y,z)", "semantics", "texld on a cube sampler: sample cube map S in direction (x,y,z) (textureSample on texture_cube)"),
	om("op", "txcl(uTS,x,y,z,lod)", "semantics", "texldl on a cube sampler: explicit mip level lod (textureSampleLevel on texture_cube)"),
	om("op", "txs(uTS,x,y,z,w)", "semantics", "texldp on the shadow-map sampler (CTAB name *Shadowmap*): D3D9 hardware shadow compare at (x/w, y/w) with reference z/w, "+
		"2x2 bilinear PCF, the factor in every lane. The DX11 game replaces it by its own 3-cascade 16-tap PCF (S0949), so a replay implements txs freely"),
	om("op", "kill", "semantics", "program field `kill`: texkill lanes; the pixel is discarded when any lane is < 0"),
	om("op", "vFace.x", "semantics", "ps input vFace: > 0 front face, < 0 back face (scalar)"),
	om("op", "abs instruction", "semantics", "asm abs, emitted as abs(x)"),
	om("op", "texldp (other samplers)", "semantics", "expanded to tx(uTS, x*rcp(w), y*rcp(w))"),
	om("op", "rnd(x)", "semantics", "round to nearest, ties to even (asm mova: a0 = rnd(src); WGSL round)"),
	om("op", "crx(i) cry(i) crz(i) crw(i)", "semantics", "relative constant read: lane x/y/z/w of float constant register i (an integer-valued expression: asm cB[a0.l] = crx(B + a0.l)); "+
		"reads the whole constant register file: CTAB constants, then the program's def `immediates` on top; other registers read 0 (the indexed CTAB array is marked used)"),
}

type mpKey struct {
	kind string
	idx  int
}

// keep: the lower-case material names to write (nil = every material); a kept material keeps all its rows, the programs and states they name.
func buildMaterialPrograms(game, mapName, asmDir string, dis func([]byte) (string, string), keep map[string]bool) (*omap, [3]int, map[string]int, error) {
	var counts [3]int
	m, err := loadMap(game, mapName)
	if err != nil {
		return nil, counts, nil, err
	}
	st, err := openStore(game, "", m)
	if err != nil {
		return nil, counts, nil, err
	}
	dbPath := fmt.Sprintf("Levels/%s/Shaders/Dx9_Single.res", m.Level)
	data, err := st.read(dbPath)
	if err != nil {
		return nil, counts, nil, err
	}
	db, err := shaderdb.Parse(data)
	if err != nil {
		return nil, counts, nil, err
	}
	if !db.Dx9 {
		return nil, counts, nil, fmt.Errorf("%s: not a DX9 database", dbPath)
	}
	fragNames := map[[16]byte]string{}
	for _, nh := range db.Fragments {
		fragNames[nh.Hash] = nh.Name
	}
	subNames := map[[16]byte]string{}
	for _, nh := range db.Subsets {
		if _, ok := subNames[nh.Hash]; !ok {
			subNames[nh.Hash] = nh.Name[strings.LastIndex(nh.Name, "/")+1:]
		}
	}
	seen := map[mpKey]bool{}
	var order []mpKey
	states := map[int]bool{}
	mats := []any{}
	names := append([]shaderdb.NameHash(nil), db.Materials...)
	sort.SliceStable(names, func(i, j int) bool { return names[i].Name < names[j].Name })
	for _, nh := range names {
		if keep != nil && !keep[strings.ToLower(nh.Name)] {
			continue
		}
		rows := db.Lists[nh.Hash]
		if len(rows) == 0 {
			continue
		}
		variants := []any{}
		for _, r := range rows {
			if int(r) >= len(db.Solutions) || int(r) >= len(db.Keys) {
				continue
			}
			sol, key := db.Solutions[r], db.Keys[r]
			if sol.Ps < 0 || sol.Ps >= len(db.Ps) || sol.Vs < 0 || sol.Vs >= len(db.Vs) {
				continue
			}
			v := om("row", int(r), "ps", sol.Ps, "vs", sol.Vs, "fragment", fragNames[key.Fragment], "geometry", subNames[key.Geometry],
				"flags", hex.EncodeToString(key.Flags[:]), "ps_state", sol.PsState, "vs_state", sol.VsState)
			// w104: the row's vertex declaration (its VS's stored D3DVERTEXELEMENT9 array, every stream), the geometry record of its
			// key (the subset layout) and the decoded render state (Solution flags / alpha ref)
			decl := []any{}
			for _, e := range db.Vs[sol.Vs].Decl {
				typ := fmt.Sprint(e.Type)
				if int(e.Type) < len(d3dDeclTypes) {
					typ = d3dDeclTypes[e.Type]
				}
				decl = append(decl, om("stream", int(e.Stream), "offset", int(e.Offset), "type", typ, "index", int(e.UsageIndex)))
			}
			v.set("decl", decl)
			if g, ok := db.Geometries[key.Geometry]; ok {
				v.set("layout", geometryJSON(g))
			}
			st, err := shaderdb.DecodeState(sol.Flags, sol.AlphaRef)
			if err != nil {
				return nil, counts, nil, fmt.Errorf("%s row %d: %w", nh.Name, r, err)
			}
			v.set("state", stateJSON(&st))
			variants = append(variants, v)
			states[sol.PsState], states[sol.VsState] = true, true
			for _, k := range []mpKey{{"ps", sol.Ps}, {"vs", sol.Vs}} {
				if !seen[k] {
					seen[k] = true
					order = append(order, k)
				}
			}
		}
		mats = append(mats, om("name", nh.Name, "variants", variants))
	}
	sort.Slice(order, func(i, j int) bool {
		if order[i].kind != order[j].kind {
			return order[i].kind > order[j].kind // ps first
		}
		return order[i].idx < order[j].idx
	})
	reasons := map[string]int{}
	progs, unsup := []any{}, []any{}
	for _, k := range order {
		code := db.Ps[k.idx].Code
		if k.kind == "vs" {
			code = db.Vs[k.idx].Code
		}
		id := fmt.Sprintf("%s%d", k.kind, k.idx)
		p, err := mpTranslate(id, k.kind, code, dis, asmDir)
		if err == nil {
			p.set("db_index", k.idx)
			progs = append(progs, p)
			continue
		}
		reasons[mpReasonClass(err.Error())]++
		unsup = append(unsup, om("name", id, "kind", k.kind, "db_index", k.idx, "sha1", ppSha(code)[:12], "reason", err.Error()))
	}
	sidx := make([]int, 0, len(states))
	for i := range states {
		sidx = append(sidx, i)
	}
	sort.Ints(sidx)
	stj := newOmap()
	for _, i := range sidx {
		if i < 0 || i >= len(db.States) {
			continue
		}
		s := ppStateJSON(db, i)
		smp := []any{}
		for _, b := range db.States[i].Samplers {
			smp = append(smp, hex.EncodeToString(b[:]))
		}
		s.set("samplers", smp)
		stj.set(fmt.Sprint(i), s)
	}
	counts = [3]int{len(mats), len(progs), len(unsup)}
	doc := om("format", ppFormat, "source", dbPath+" : every material of db.materials, every db.lists row (DX9 ps_3_0 / vs_3_0, CTAB names); "+
		"variants[].ps_state / vs_state = key of `states` (db.states index: textures, named constants with default values, engine-fed dynamic names, raw 8-byte sampler records)",
		"language", ppLanguageDoc, "new_ops", append(append([]any{}, ppNewOps...), mpNewOps...), "materials", mats, "states", stj, "programs", progs, "unsupported", unsup)
	return doc, counts, reasons, nil
}

func mpTranslate(id, kind string, code []byte, dis func([]byte) (string, string), asmDir string) (p *omap, err error) {
	text, err := ppDisasm(dis, code)
	if err != nil {
		return nil, err
	}
	ppWriteAsm(asmDir, "mat_"+id, text)
	defer func() {
		if x := recover(); x != nil {
			if pe, ok := x.(*ppErr); ok {
				p, err = nil, pe
				return
			}
			panic(x)
		}
	}()
	return ppProgram(id, kind, code, text)
}

// mpReasonClass folds a reason to its kind (register names and operands dropped) for the summary line.
func mpReasonClass(r string) string {
	for _, k := range []string{"unsupported instruction", "relative addressing", "constant", "read of unwritten", "unsupported source register", "is not translated", "cannot parse"} {
		if i := strings.Index(r, k); i >= 0 {
			w := strings.Fields(r[i+len(k):])
			if k == "unsupported instruction" && len(w) > 0 {
				return k + " " + strings.SplitN(w[0], "_", 2)[0]
			}
			return k
		}
	}
	return r
}

func runMaterialPrograms(args []string) error {
	fs := flag.NewFlagSet("material-programs", flag.ExitOnError)
	game := fs.String("game", defaultGame, "game folder")
	mapName := fs.String("map", "arica", "map definition")
	out := fs.String("out", "", "data root (receives <map>/world/material_programs.json)")
	asm := fs.String("asm", "", "optional folder that receives the disassembly text of every program")
	fs.Parse(args)
	if *out == "" {
		usage()
	}
	dis, err := newDisassembler()
	if err != nil {
		return err
	}
	if *asm != "" {
		if err := os.MkdirAll(*asm, 0o755); err != nil {
			return err
		}
	}
	t0 := time.Now()
	doc, c, reasons, err := buildMaterialPrograms(*game, *mapName, *asm, dis, nil)
	if err != nil {
		return err
	}
	path := filepath.Join(worldFolder(*out, *mapName), "material_programs.json")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(path, pyDump(doc, false), 0o644); err != nil {
		return err
	}
	keys := make([]string, 0, len(reasons))
	for k := range reasons {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return reasons[keys[i]] > reasons[keys[j]] })
	rs := []string{}
	for _, k := range keys {
		rs = append(rs, fmt.Sprintf("%s %d", k, reasons[k]))
	}
	fmt.Printf("material-programs: %d materials, %d programs, %d unsupported (%s) -> %s (%.1fs)\n", c[0], c[1], c[2], strings.Join(rs, ", "), path, time.Since(t0).Seconds())
	return nil
}
