package main

// `bc2export post-programs`: the original game's POST-PROCESS, SKY and FOG pixel / vertex programs (DX9, ps_3_0 / vs_3_0) translated into the
// statement language of world.json `programs[]` (see postprograms_asm.go and OpenBC2/docs/post-programs.md).
//
//	<out>/common/post_programs.json          Dist/win32/async/startup-00.fbrb, Systems/PostProcess/ShaderContainer/<name>_d3d9.res (map independent)
//	<out>/<map>/world/env_programs.json      Levels/<level>/Shaders/Dx9_Single.res, the three Systems/Weather/Shaders/Surface/Environment* materials
//
// Nothing else is written; existing outputs are untouched.

import (
	"crypto/sha1"
	"encoding/hex"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"bc2export/internal/fbrb"
	"bc2export/internal/shaderdb"
)

const (
	ppContainer   = "Systems/PostProcess/ShaderContainer/"
	ppStartupArc  = "Dist/win32/async/startup-00.fbrb"
	ppFormat      = "bc2-programs-1"
	ppEnvPrefix   = "Systems/Weather/Shaders/Surface/Environment"
	ppLanguageDoc = "Scalar statements, one per computed lane (same language as world.json programs[].statements, plus the ops listed in new_ops). " +
		"Names: nK = float, tK = vec4 texture result (tK.x), vN.x = interpolant / vertex input register N, cN.x = constant register N (lane x), uTS = sampler register S. " +
		"Immediates (def cN) are inlined as literals. Output lanes are expressions of the same names."
)

// ppNewOps lists the operations beyond world.json's helper set (rcp rsq dpow cmp slt sge, mix clamp abs max min, tx).
var ppNewOps = []any{
	om("op", "exp2(x)", "semantics", "2^x  (asm exp)"),
	om("op", "log2(x)", "semantics", "log2 of x; the translator always passes abs(x) (asm log = log2(|x|)); x = 0 gives -inf"),
	om("op", "fract(x)", "semantics", "x - floor(x)  (asm frc)"),
	om("op", "sin(x)", "semantics", "sine, radians (asm sincos .y)"),
	om("op", "cos(x)", "semantics", "cosine, radians (asm sincos .x)"),
	om("op", "txl(uTS,u,v,lod)", "semantics", "texldl: sample 2D sampler S at (u,v) with explicit mip level lod (textureSampleLevel)"),
	om("op", "uTS", "semantics", "sampler register S (same as tx); the program's `samplers` give the CTAB name and `registers` the used ones"),
	om("op", "vN.x", "semantics", "interpolant (pixel program) or vertex input (vertex program) register N, lane x/y/z/w; `inputs` lists the semantics"),
	om("op", "cN.x", "semantics", "float constant register N, lane x/y/z/w; `constants` maps register ranges to CTAB names"),
}

// ppPass names the frame pass of known shaders (original-frame-capture.md section 1, frame 7562, events).
var ppPass = map[string]string{
	"psDownsampleHalfGrayscaleLog": "log-luminance downsample, first step 1920x1080 -> 256x128 (events 7695-7879)",
	"psTex2dGrayscaleLog":          "log-luminance downsample, later steps down to 1x1 (events 7695-7879)",
	"psDownsampleHalf":             "half-res downsample of the HDR scene (bloom source, not seen in the Arica capture)",
	"psDownsampleQuarter":          "quarter-res downsample of the HDR scene (bloom source, not seen in the Arica capture)",
	"psExposure":                   "exposure adaptation, 1x1 R32F target (event 7902)",
	"psFilmicTonemap":              "final tone map + vignette + colour matrix, one pass to the swapchain (event 7936); plain variant",
	"psFilmicTonemapAndGrain":      "final tone map (event 7936) with film grain",
	"psSeperableFilter5H":          "separable blur (bloom path, not seen in the Arica capture)",
	"psCombineTextures2":           "weighted sum of two textures (bloom path, not seen in the Arica capture)",
	"psHalfResUpsampleBilateral":   "bilateral upsample of a half-res target (half-res environment / particles)",
	"psUnprojectDepthBuffer":       "depth to linear metres (event 7200)",
	"psUnprojectDepthBufferHalf":   "depth to linear metres, half-res copy (event 7225)",
	"psColorMatrix":                "colour matrix only (not in the main chain)",
	"psColorTint":                  "colour tint only (not in the main chain)",
}

func ppDefaultPass(name string) string {
	if p, ok := ppPass[name]; ok {
		return p
	}
	switch {
	case strings.HasPrefix(name, "psFilmicTonemap"):
		return "final tone map variant (event 7936 runs one of them; which one is selected by the CPU, re:S2612)"
	case strings.HasPrefix(name, "psSeperableFilter"):
		return "separable blur (bloom path, not seen in the Arica capture)"
	}
	return ""
}

func ppSha(code []byte) string {
	s := sha1.Sum(code)
	return hex.EncodeToString(s[:])
}

func ppTypeName(t *sdType) string {
	if t == nil {
		return "?"
	}
	base := map[int]string{0: "void", 1: "bool", 2: "int", 3: "float"}[t.typ]
	if base == "" {
		base = "type" + strconv.Itoa(t.typ)
	}
	var s string
	switch t.cls {
	case 0:
		s = base
	case 1:
		s = base + strconv.Itoa(t.cols)
	case 2, 3:
		s = base + strconv.Itoa(t.rows) + "x" + strconv.Itoa(t.cols)
	default:
		s = base + "(class" + strconv.Itoa(t.cls) + ")"
	}
	if t.elems > 1 {
		s += "[" + strconv.Itoa(t.elems) + "]"
	}
	return s
}

func ppLaneSet(m map[int]bool) string {
	s := ""
	for j := 0; j < 4; j++ {
		if m[j] {
			s += string(ppLanes[j])
		}
	}
	return s
}

func ppUsed(tr *ppTr, reg, count int) bool {
	for r := reg; r < reg+max(count, 1); r++ {
		if tr.usedC[r] {
			return true
		}
	}
	return false
}

// ppProgram is the JSON record of one translated program.
func ppProgram(name, kind string, code []byte, text string) (*omap, error) {
	ctab := sdParseCtab(code)
	tr, err := ppTranslate(text, ctab)
	if err != nil {
		return nil, err
	}
	p := om("name", name, "kind", kind, "model", kind+"_3_0", "sha1", ppSha(code)[:12])
	ins := make([]any, 0, len(tr.inputs))
	for _, d := range tr.inputs {
		idx, _ := strconv.Atoi(d.reg[1:])
		_ = idx
		ins = append(ins, om("reg", d.reg, "semantic", d.semantic, "mask", d.mask, "used", ppLaneSet(tr.usedV[d.reg])))
	}
	p.set("inputs", ins)
	consts := []any{}
	cs := append([]sdConst(nil), ctab.constants...)
	sort.SliceStable(cs, func(i, j int) bool {
		if cs[i].set != cs[j].set {
			return cs[i].set < cs[j].set
		}
		return cs[i].reg < cs[j].reg
	})
	samplerNames := map[int]string{}
	for _, c := range cs {
		switch c.set {
		case 3:
			samplerNames[c.reg] = c.name
		case 2:
			consts = append(consts, om("name", c.name, "reg", c.reg, "count", c.count, "type", ppTypeName(c.typ), "used", ppUsed(tr, c.reg, c.count)))
		case 0, 1:
			ppFail("%s constant %s (bool / int) is not translated", map[int]string{0: "bool", 1: "int"}[c.set], c.name)
		}
	}
	p.set("constants", consts)
	samplers := []any{}
	regs := []int{}
	for _, s := range tr.samplerOr {
		samplers = append(samplers, om("name", samplerNames[s], "slot", s, "dim", tr.samplers[s], "used", tr.usedS[s]))
		if tr.usedS[s] {
			regs = append(regs, s)
		}
	}
	sort.Ints(regs)
	p.set("samplers", samplers)
	p.set("registers", nzi(regs))
	imm := newOmap()
	for _, i := range tr.immOrder {
		v := tr.imm[i]
		imm.set("c"+strconv.Itoa(i), []any{ppF32(v[0]), ppF32(v[1]), ppF32(v[2]), ppF32(v[3])})
	}
	p.set("immediates", imm)
	p.set("statements", tr.stmts)
	if len(tr.outOrder) == 0 {
		ppFail("no output register written")
	}
	semOf := map[string]string{}
	for _, d := range tr.outDecls {
		semOf[d.reg] = d.semantic
	}
	outs := []any{}
	order := append([]string(nil), tr.outOrder...)
	sort.Strings(order)
	for _, reg := range order {
		sem := semOf[reg]
		if sem == "" && strings.HasPrefix(reg, "oC") {
			sem = "color" + reg[2:]
		} else if reg == "oDepth" {
			sem = "depth"
		}
		lanes := make([]string, 4)
		for j := range lanes {
			lanes[j] = tr.outputLane(reg, j)
		}
		outs = append(outs, om("reg", reg, "semantic", sem, "lanes", lanes))
	}
	p.set("outputs", outs)
	if len(tr.kill) > 0 {
		p.set("kill", tr.kill)
	}
	return p, nil
}

func ppF32(f float32) float64 {
	v, _ := strconv.ParseFloat(strconv.FormatFloat(float64(f), 'g', -1, 32), 64)
	return v
}

// ---- post chain (startup-00.fbrb)

type ppRaw struct {
	name, kind string
	code       []byte
}

func ppLoadContainer(game string) ([]ppRaw, error) {
	a, err := fbrb.Open(filepath.Join(game, filepath.FromSlash(ppStartupArc)))
	if err != nil {
		return nil, err
	}
	p, err := a.OpenPayload()
	if err != nil {
		return nil, err
	}
	defer p.Close()
	var out []ppRaw
	for i := range a.Entries {
		e := &a.Entries[i]
		if !e.Live() || !strings.HasPrefix(e.Name, ppContainer) || !strings.HasSuffix(e.Name, "_d3d9.res") {
			continue
		}
		var kind string
		switch e.Type {
		case "Dx9PixelShader":
			kind = "ps"
		case "Dx9VertexShader":
			kind = "vs"
		default:
			continue
		}
		b, err := p.Read(e)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", e.Name, err)
		}
		out = append(out, ppRaw{strings.TrimSuffix(strings.TrimPrefix(e.Name, ppContainer), "_d3d9.res"), kind, append([]byte(nil), b...)})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].name < out[j].name })
	return out, nil
}

func ppDisasm(dis func([]byte) (string, string), code []byte) (string, error) {
	t, e := dis(code)
	if e != "" {
		return "", fmt.Errorf("disassembly failed: %s", e)
	}
	return fbrb.Latin1([]byte(strings.TrimRight(t, "\x00"))), nil
}

func ppWriteAsm(dir, name, text string) {
	if dir != "" {
		os.WriteFile(filepath.Join(dir, name+".txt"), []byte(strings.ReplaceAll(strings.TrimRight(text, "\x00"), "\r", "")), 0o644)
	}
}

func buildPostPrograms(game, asmDir string, dis func([]byte) (string, string)) (*omap, int, int, error) {
	raws, err := ppLoadContainer(game)
	if err != nil {
		return nil, 0, 0, err
	}
	progs, unsup := []any{}, []any{}
	for _, r := range raws {
		text, err := ppDisasm(dis, r.code)
		if err == nil {
			ppWriteAsm(asmDir, r.name, text)
			var p *omap
			func() {
				defer func() {
					if x := recover(); x != nil {
						if pe, ok := x.(*ppErr); ok {
							err = pe
							return
						}
						panic(x)
					}
				}()
				p, err = ppProgram(r.name, r.kind, r.code, text)
			}()
			if err == nil {
				if pass := ppDefaultPass(r.name); pass != "" {
					p.set("pass", pass)
				}
				progs = append(progs, p)
				continue
			}
		}
		unsup = append(unsup, om("name", r.name, "kind", r.kind, "sha1", ppSha(r.code)[:12], "reason", err.Error()))
	}
	doc := om("format", ppFormat, "source", ppStartupArc+" : "+ppContainer+"<name>_d3d9.res (DX9 ps_3_0 / vs_3_0 bytecode, CTAB names)",
		"language", ppLanguageDoc, "new_ops", ppNewOps, "programs", progs, "unsupported", unsup)
	return doc, len(progs), len(unsup), nil
}

// ---- level environment (sky + fog)

func ppStateJSON(db *shaderdb.DB, idx int) *omap {
	st := db.States[idx]
	tex := []any{}
	for _, t := range st.Textures {
		tex = append(tex, om("register", int(t.Index&0xFF), "path", t.Path))
	}
	consts := []any{}
	for _, c := range st.Constants {
		var v [4]float64
		for i := range v {
			v[i] = ppF32(f32bits(c.Raw[4*i:]))
		}
		consts = append(consts, om("name", c.Name, "register", int(c.Register), "width", int(c.Width), "value", []float64{v[0], v[1], v[2], v[3]}))
	}
	dyn := []any{}
	for _, d := range st.Dynamic {
		dyn = append(dyn, om("name", d.Name, "id", int(d.Reg)))
	}
	return om("textures", tex, "constants", consts, "dynamic", dyn)
}

func f32bits(b []byte) float32 { return float32(f32(b)) }

func buildEnvPrograms(game, mapName string, asmDir string, dis func([]byte) (string, string)) (*omap, int, int, error) {
	m, err := loadMap(game, mapName)
	if err != nil {
		return nil, 0, 0, err
	}
	st, err := openStore(game, "", m)
	if err != nil {
		return nil, 0, 0, err
	}
	dbPath := fmt.Sprintf("Levels/%s/Shaders/Dx9_Single.res", m.Level)
	data, err := st.read(dbPath)
	if err != nil {
		return nil, 0, 0, err
	}
	db, err := shaderdb.Parse(data)
	if err != nil {
		return nil, 0, 0, err
	}
	if !db.Dx9 {
		return nil, 0, 0, fmt.Errorf("%s: not a DX9 database", dbPath)
	}
	fragNames := map[[16]byte]string{}
	for _, nh := range db.Fragments {
		fragNames[nh.Hash] = nh.Name
	}
	type pk struct {
		kind string
		idx  int
	}
	seen := map[pk]bool{}
	var order []pk
	mats := []any{}
	for _, nh := range db.Materials {
		if !strings.HasPrefix(nh.Name, ppEnvPrefix) {
			continue
		}
		variants := []any{}
		for _, r := range db.Lists[nh.Hash] {
			sol, key := db.Solutions[r], db.Keys[r]
			v := om("row", int(r), "ps", sol.Ps, "vs", sol.Vs, "fragment", fragNames[key.Fragment], "flags", hex.EncodeToString(key.Flags[:]),
				"ps_state", ppStateJSON(db, sol.PsState), "vs_state", ppStateJSON(db, sol.VsState))
			variants = append(variants, v)
			for _, k := range []pk{{"ps", sol.Ps}, {"vs", sol.Vs}} {
				if !seen[k] {
					seen[k] = true
					order = append(order, k)
				}
			}
		}
		mats = append(mats, om("name", nh.Name, "variants", variants))
	}
	if len(mats) == 0 {
		return nil, 0, 0, fmt.Errorf("%s: no %s* material", dbPath, ppEnvPrefix)
	}
	sort.Slice(order, func(i, j int) bool {
		if order[i].kind != order[j].kind {
			return order[i].kind > order[j].kind // ps first
		}
		return order[i].idx < order[j].idx
	})
	progs, unsup := []any{}, []any{}
	for _, k := range order {
		code := db.Ps[k.idx].Code
		if k.kind == "vs" {
			code = db.Vs[k.idx].Code
		}
		id := fmt.Sprintf("%s%d", k.kind, k.idx)
		text, err := ppDisasm(dis, code)
		if err == nil {
			ppWriteAsm(asmDir, "env_"+id, text)
			var p *omap
			func() {
				defer func() {
					if x := recover(); x != nil {
						if pe, ok := x.(*ppErr); ok {
							err = pe
							return
						}
						panic(x)
					}
				}()
				p, err = ppProgram(id, k.kind, code, text)
			}()
			if err == nil {
				p.set("db_index", k.idx)
				progs = append(progs, p)
				continue
			}
		}
		unsup = append(unsup, om("name", id, "kind", k.kind, "db_index", k.idx, "sha1", ppSha(code)[:12], "reason", err.Error()))
	}
	doc := om("format", ppFormat, "source", dbPath+" : "+ppEnvPrefix+"{Main,CubemapMain,HalfResMain} (DX9 ps_3_0 / vs_3_0, CTAB names; ps_state / vs_state = the material's shader state: textures, named constants with default values, engine-fed dynamic names)",
		"language", ppLanguageDoc, "new_ops", ppNewOps, "materials", mats, "programs", progs, "unsupported", unsup)
	return doc, len(progs), len(unsup), nil
}

// ---- command

func runPostPrograms(args []string) error {
	fs := flag.NewFlagSet("post-programs", flag.ExitOnError)
	game := fs.String("game", defaultGame, "game folder")
	mapName := fs.String("map", "arica", "map definition")
	out := fs.String("out", "", "data root (receives common/post_programs.json and <map>/world/env_programs.json)")
	only := fs.String("only", "", "post, env (default: both)")
	asm := fs.String("asm", "", "optional folder that receives the disassembly text of every program")
	fs.Parse(args)
	if *out == "" {
		usage()
	}
	want := map[string]bool{"post": true, "env": true}
	if *only != "" {
		want = map[string]bool{}
		for _, n := range strings.Split(*only, ",") {
			n = strings.TrimSpace(n)
			if n != "post" && n != "env" {
				return fmt.Errorf("post-programs: unknown part %q (post, env)", n)
			}
			want[n] = true
		}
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
	if want["post"] {
		t0 := time.Now()
		doc, ok, bad, err := buildPostPrograms(*game, *asm, dis)
		if err != nil {
			return err
		}
		path := filepath.Join(*out, "common", "post_programs.json")
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(path, pyDump(doc, true), 0o644); err != nil {
			return err
		}
		fmt.Printf("post-programs post: %d programs, %d unsupported -> %s (%.1fs)\n", ok, bad, path, time.Since(t0).Seconds())
	}
	if want["env"] {
		t0 := time.Now()
		doc, ok, bad, err := buildEnvPrograms(*game, *mapName, *asm, dis)
		if err != nil {
			return err
		}
		path := filepath.Join(worldFolder(*out, *mapName), "env_programs.json")
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(path, pyDump(doc, true), 0o644); err != nil {
			return err
		}
		fmt.Printf("post-programs env: %d programs, %d unsupported -> %s (%.1fs)\n", ok, bad, path, time.Since(t0).Seconds())
	}
	return nil
}
