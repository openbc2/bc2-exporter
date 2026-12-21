package main

// The animsound pack (port of scripts/build-animsound-pack.js): STUDIO-ONLY data pack data/common/animsound/ (animlab studio
// sound markers): every row of the original animation -> sound map with its waves; the game does NOT load it.
//   manifest.json + one Opus (64k) per wave asset (deduplicated) + data/common/PROVENANCE-animsound.md
// Evidence (re:S2602): [C] the clips carry no markers; the link clip -> sound is the level table
// dbx/levels/mp_006cq/animationsoundmap (295 rows {Animation, Sound}, no time field); [P] the engine fires the template's Start
// event when the mapped clip starts (t = 0), Stop on end / interrupt [U]. A layer's start offset is [C wiring, P meaning] the Delay
// port of its sampler group when a Random NumberGeneratorNode (Min / Max) feeds it; otherwise null.
// Row `state` = the clip state our soldiers.js registers (wa_<pack>_<name> of the wa3p / wa3p hi_* packs, Rif fidget_N of
// loco-layer-rif), null when no pack of data/common holds the clip. `fpClip` = the `name` of the 1P clip in data/common/fpp/<w>/poses.json.
// Inputs: the game archives + the packs of earlier steps read from the data root (--out): common/wa3p/*/wa.json,
// common/fpp/*/poses.json, common/loco-layer-rif.json. The pack tables of build-weapon-3p-pack.js / build-handitems-3p-pack.js
// (ITEMS, LAUNCHER_PACKS, GADGET_PACKS, ANIM_DIR_OVERRIDE) and the dbxDir column of scripts/weapon-manifest.json are tracked
// repo data of the earlier browser prototype; they are copied into the tables below (state 2026-11-21). The 3P clip durations (GR2
// Duration) come from the anim step's GR2 reader run on the clip in memory (temporary folder).

import (
	"encoding/json"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"

	"bc2export/internal/opusenc"
)

func init() {
	registerAudioPack(audioPack{name: "animsound", dir: "common/animsound", build: buildAnimSound, extra: []string{"common/PROVENANCE-animsound.md"}})
}

// ---- tracked tables of the earlier browser prototype (scripts/build-weapon-3p-pack.js, build-handitems-3p-pack.js, weapon-manifest.json)

var asItems = [][2]string{ // item, animation dir (items with a `pack` of their own, the ammo box, are left out: they do not own a hi_ pack)
	{"knife", "Knife"}, {"handgrenade", "HandGrenade"}, {"medkit", "MedKit"}, {"motionsensor", "MotionSensor"}, {"c4", "C4_Explosives"},
	{"c4_detonator", "C4_Detonator"}, {"defibrillator", "Defibrillator"}, {"at_mine", "AT_Mine"}, {"mortar", "LaserDesignator"},
	{"powertool", "PowerTool"}, {"tracerdart", "TracerDartGun"},
}

var asLauncher = map[string]string{"ul_rgl_hk416": "UL_rgl_HK416", "ru_rgl_gp30": "RU_rgl_GP30", "mec_rgl_m203": "MEC_rgl_M203", "bu_rgl_f2000": "BU_rgl_F2000", "us_rgl_xm320": "US_rgl_XM320",
	"bu_rgl_an94abakan": "BU_rgl_AN94Abakan", "bu_rgl_m16a2": "BU_rgl_M16A2"}
var asGadget = map[string]string{"gad_defib": "Defibrillator", "gad_c4": "C4_Explosives", "gad_c4det": "C4_Detonator", "gad_ms": "MotionSensor", "gad_medkit": "MedKit"}
var asDirOverride = map[string]string{"us_rif_xm8c": "US_rif_XM8_C", "us_rif_xm8lmg": "US_rif_XM8_LMG", "bu_shg_usas-12": "BU_shg_USAS12"}
var asManifestDir = map[string]string{
	"ru_lmg_pkm":             "RU_lmg_PKM",
	"bu_lmg_m60":             "BU_lmg_M60",
	"ul_rif_hk416":           "UL_rif_HK416",
	"ru_rif_aks74u":          "RU_rif_AKS74u",
	"ru_hg_mp443grach":       "RU_hg_MP443Grach",
	"bu_smg_ump":             "BU_smg_UMP",
	"ul_rif_fnscarl":         "UL_rif_FNSCARL",
	"mec_rif_9a91":           "MEC_rif_9A91",
	"ul_shg_spas12":          "UL_shg_SPAS12",
	"us_sni_m24":             "US_sni_M24",
	"us_hg_m9beretta":        "US_hg_M9Beretta",
	"bu_lmg_mg36":            "BU_lmg_MG36",
	"ru_sni_sv98":            "RU_sni_SV98",
	"ru_at_rpg7":             "RU_at_RPG7",
	"bu_lmg_mg3":             "BU_lmg_MG3",
	"bu_smg_pp2000":          "BU_smg_PP2000",
	"mec_hg_mp412rex":        "MEC_hg_MP412rex",
	"ru_rgl_aek971":          "RU_rgl_AEK971",
	"us_rif_xm8c":            "US_rif_XM8c",
	"us_rif_xm8lmg":          "US_rif_XM8lmg",
	"us_rgl_xm8":             "US_rgl_XM8",
	"bu_rif_g3":              "BU_rif_G3",
	"m1911a1":                "M1911A1",
	"us_hg_m9-3":             "US_hg_M9Beretta",
	"thompson":               "Beach/Thompson",
	"m1garand":               "M1garand",
	"bu_rif_f2000":           "BU_rif_F2000",
	"bu_rif_mk14ebr":         "BU_rif_Mk14EBR",
	"bu_smg_imiuzi":          "BU_smg_IMIUZI",
	"mec_rgl_steyraug":       "MEC_rgl_SteyrAUG",
	"ul_lmg_fnminimi":        "UL_lmg_FNMinimi",
	"bu_sni_qby88":           "BU_sni_QBY88",
	"mec_sni_gol":            "MEC_sni_GOL",
	"ul_sni_svu":             "UL_sni_SVU",
	"bu_rif_an94abakan":      "BU_rif_AN94Abakan",
	"bu_rif_m16a2":           "BU_rif_M16A2",
	"ru_shg_saiga12":         "RU_shg_Saiga12",
	"bu_sni_vssvintores":     "BU_sni_VSSVintores",
	"mec_lmg_qjy88":          "MEC_lmg_QJY88",
	"bu_sni_m95":             "BU_sni_M95",
	"bu_shg_usas-12":         "BU_shg_USAS-12",
	"us_shg_remington870mcs": "US_shg_Remington870MCS",
	"bu_shg_neostead":        "BU_shg_Neostead",
	"mec_at_carlgustaf":      "MEC_at_CarlGustaf",
	"us_at_m136":             "US_at_M136",
}
var asFppAlias = map[string]string{"handgrenade": "grenade", "us_rif_xm8_c": "us_rif_xm8c", "us_rif_xm8_lmg": "us_rif_xm8lmg", "bu_shg_usas12": "bu_shg_usas-12"}
var asKind = map[string]string{"reload": "reload", "reload_in": "reload_in", "reload_out": "reload_out", "boltaction": "bolt", "altdeploy": "altdeploy", "deploy": "deploy"}

var (
	asGuidTail = regexp.MustCompile(`(?i)/[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
	asStance   = regexp.MustCompile(`^(stand|crouch)(.+)$`)
	asIdle     = regexp.MustCompile(`^standidle([123])$`)
	asKnown    = regexp.MustCompile(`^Audio.(OutputNode|NumberGeneratorNode|ReceiveNode)$`)
	asSampler  = regexp.MustCompile(`^Audio.(Monophonic)?SamplerNode$`)
	asOutName  = regexp.MustCompile(`[^A-Za-z0-9_.-]`)
)

func asStrip(ref string) string { return asGuidTail.ReplaceAllString(ref, "") }

// asR6 is Number(x.toFixed(6)).
func asR6(x float64) float64 {
	f, _ := strconv.ParseFloat(strconv.FormatFloat(x, 'f', 6, 64), 64)
	return f
}

// first-match field helpers (the JS fld / fref / fnum / fbool / items)
func asFld(n *sdNode, name string) *sdNode {
	for _, c := range n.Children {
		if c.Attrs != nil && c.Attrs["name"] == name {
			return c
		}
	}
	return nil
}

func asRef(n *sdNode, name string) string {
	if c := asFld(n, name); c != nil {
		if r := c.Attrs["ref"]; r != "" && r != "null" {
			return r
		}
	}
	return ""
}

func asNum(n *sdNode, name string) float64 {
	c := asFld(n, name)
	if c == nil || len(c.Float32) == 0 {
		panic(fmt.Errorf("dbx: missing float field %s", name))
	}
	return c.Float32[0].(float64)
}

func asBool(n *sdNode, name string) bool {
	c := asFld(n, name)
	return c != nil && c.BytesHex != nil && *c.BytesHex == "01"
}

func asItemRefs(n *sdNode, name string) []string {
	var out []string
	if c := asFld(n, name); c != nil {
		for _, x := range c.Children {
			if r := x.Attrs["ref"]; r != "" {
				out = append(out, r)
			}
		}
	}
	return out
}

func asText(n *sdNode, name string) (string, bool) {
	if c := asFld(n, name); c != nil && c.Text != nil {
		return *c.Text, true
	}
	return "", false
}

// ---- waves and templates

type asWave struct {
	file string
	len  float64
	rel  string // below sound/wav/
	// sound stage S1: the sampler entry's loop fields (waveLoopFields); loop_mode "" = LtNone
	mode   string
	loop   any
	offset any
}

type asLayer struct {
	name  string
	waves []asWave
	pick  string
	delay []float64 // nil = null
}

type asTemplate struct {
	name   string
	layers []asLayer
	notes  []string
}

type asCtx struct {
	a      *audioCtx
	waves  map[string]*asWave
	tmpls  map[string]*asTemplate
	dbxMem map[string]*dbxView
}

func (c *asCtx) view(partition string) *dbxView {
	if v := c.dbxMem[strings.ToLower(partition)]; v != nil {
		return v
	}
	_, doc, err := c.a.dbxFile(partition)
	if err != nil {
		panic(err)
	}
	v := newDbxView(doc)
	c.dbxMem[strings.ToLower(partition)] = v
	return v
}

func (c *asCtx) waveInfo(ref string) *asWave {
	key := asStrip(ref)
	if w := c.waves[key]; w != nil {
		return w
	}
	v := c.view(key + ".dbx")
	inst := v.first("Audio.WaveAsset")
	name, _ := asText(inst, "Name")
	has := func(rel string) bool {
		k := strings.ToLower(strings.TrimSuffix(rel, ".wav")) + ".res"
		return c.a.sc.store.index[k] != nil || c.a.sc.extra.index[k] != nil
	}
	rel := name + ".wav"
	if !has(rel) {
		sf, _ := asText(inst, "SourceFile")
		if sf == "" || !has(sf) {
			panic(fmt.Errorf("wav not found for %s", name))
		}
		rel = sf
	}
	out := regexp.MustCompile(`(?i)^Sound/`).ReplaceAllString(name, "")
	out = strings.ToLower(asOutName.ReplaceAllString(strings.ReplaceAll(out, "/", "__"), "_")) + ".opus"
	w := &asWave{file: out, len: asR6(asNum(inst, "LengthInSeconds")), rel: rel}
	c.waves[key] = w
	return w
}

func (c *asCtx) template(ref string) *asTemplate {
	key := asStrip(ref)
	if t := c.tmpls[key]; t != nil {
		return t
	}
	v := c.view(key + ".dbx")
	root := v.first("Audio.SoundTemplate")
	get := func(g string) *sdNode {
		i := v.by[strings.ToLower(g)]
		if i == nil {
			panic(fmt.Errorf("%s: missing instance %s", key, g))
		}
		return i
	}
	into := map[string]string{}
	for _, i := range v.ofType("Audio.SoundNodeConnection") {
		if tp, sn := asRef(i, "TargetPort"), asRef(i, "SourceNode"); tp != "" && sn != "" {
			into[strings.ToLower(tp)] = strings.ToLower(sn)
		}
	}
	t := &asTemplate{}
	for _, g := range asItemRefs(root, "Nodes") {
		node := get(g)
		if !asSampler.MatchString(node.Attrs["type"]) {
			if !asKnown.MatchString(node.Attrs["type"]) {
				t.notes = append(t.notes, fmt.Sprintf("node type %s ignored (unverified)", node.Attrs["type"]))
			}
			continue
		}
		var waves []asWave
		anyPick := false
		var delay []float64
		for _, gg := range asItemRefs(node, "Groups") {
			group := get(gg)
			entries := asItemRefs(group, "WaveMap")
			for _, e := range entries {
				w := asRef(get(e), "Wave")
				if w == "" {
					continue
				}
				wc := *c.waveInfo(w)
				wc.mode, _ = asText(get(e), "Loop")
				var dloop *[2]int
				rate := 0
				if wc.mode != "" && wc.mode != "LtNone" { // a looping entry: the loop segment of the sound bank wave
					_, wif, err := c.a.decodeWaveToWav(wc.rel)
					if err != nil {
						panic(err)
					}
					dloop, rate = wif.Loop, wif.Rate
				}
				wc.mode, wc.loop = waveLoopFields(dloop, rate, wc.mode)
				if o := asRef(group, "Offset"); o != "" && wc.mode != "LtNone" {
					if src, ok := into[strings.ToLower(o)]; ok {
						sn := get(src)
						if nt, _ := asText(sn, "NumberType"); sn.Attrs["type"] == "Audio.NumberGeneratorNode" && nt == "GTRandomUniform" {
							wc.offset = []any{asR6(asNum(sn, "Min")), asR6(asNum(sn, "Max"))}
						}
					}
				}
				waves = append(waves, wc)
			}
			if asBool(group, "Random") && len(entries) > 1 {
				anyPick = true
			}
			if d := asRef(group, "Delay"); d != "" {
				if src, ok := into[strings.ToLower(d)]; ok {
					sn := get(src)
					nt, _ := asText(sn, "NumberType")
					if sn.Attrs["type"] == "Audio.NumberGeneratorNode" && nt == "GTRandomUniform" {
						delay = []float64{asR6(asNum(sn, "Min")), asR6(asNum(sn, "Max"))}
					} else {
						nm, _ := asText(node, "Name")
						t.notes = append(t.notes, fmt.Sprintf("%s: Delay fed by %s %s (unverified)", nm, sn.Attrs["type"], nt))
					}
				}
			}
		}
		nm, _ := asText(node, "Name")
		pick := "all"
		if anyPick {
			pick = "random"
		}
		t.layers = append(t.layers, asLayer{nm, waves, pick, delay})
	}
	full, _ := asText(root, "Name")
	t.name = full[strings.LastIndex(full, "/")+1:]
	c.tmpls[key] = t
	return t
}

func (l asLayer) json() *omap {
	ws := []any{}
	for _, w := range l.waves {
		o := om("file", w.file, "len", w.len, "loop_mode", w.mode, "loop", w.loop)
		if w.offset != nil {
			o.set("offset", w.offset)
		}
		ws = append(ws, o)
	}
	var d any
	if l.delay != nil {
		d = []any{l.delay[0], l.delay[1]}
	}
	return om("name", l.name, "waves", ws, "pick", l.pick, "delay", d)
}

func layersJSON(ls []asLayer) []any {
	out := []any{}
	for _, l := range ls {
		out = append(out, l.json())
	}
	return out
}

// ---- 3P clip durations

type asAnimDur struct {
	stem string
	dur  float64
	ok   bool
}

// clip is the real-case stem and the GR2 Duration of the first animation of anim/<ref>.json (as the anim step writes it).
func (c *asCtx) clip(tmp, ref string) asAnimDur {
	rec := c.a.sc.store.index[strings.ToLower(ref)+".res"]
	if rec == nil {
		return asAnimDur{}
	}
	data, err := rec.read()
	if err != nil {
		return asAnimDur{}
	}
	res := animProcessGr2(tmp, rec.e.Name, rec.e.Type, data)
	if res == nil || res.err != "" {
		return asAnimDur{}
	}
	b, err := os.ReadFile(filepath.Join(tmp, filepath.FromSlash(res.output)))
	if err != nil {
		return asAnimDur{}
	}
	os.Remove(filepath.Join(tmp, filepath.FromSlash(res.output)))
	var doc struct {
		Tree struct {
			Animations []struct {
				Duration float64 `json:"Duration"`
			} `json:"Animations"`
		} `json:"tree"`
	}
	if json.Unmarshal(b, &doc) != nil || len(doc.Tree.Animations) == 0 {
		return asAnimDur{}
	}
	return asAnimDur{stem: path.Base(strings.TrimSuffix(res.output, ".json")), dur: asR6(doc.Tree.Animations[0].Duration), ok: true}
}

// ---- state / 1P resolution against the data root

func asNames(out, pack string) map[string]bool {
	m := map[string]bool{}
	b, err := os.ReadFile(filepath.Join(out, "common", "wa3p", pack, "wa.json"))
	if err != nil {
		return m
	}
	var d struct {
		Animations map[string]json.RawMessage `json:"animations"`
	}
	if json.Unmarshal(b, &d) == nil {
		for k := range d.Animations {
			m[k] = true
		}
	}
	return m
}

type asClip struct {
	name string
	dur  float64
}

func asFppIndex(out string) map[string]map[string]asClip {
	idx := map[string]map[string]asClip{}
	ents, err := os.ReadDir(filepath.Join(out, "common", "fpp"))
	if err != nil {
		return idx
	}
	for _, e := range ents {
		b, err := os.ReadFile(filepath.Join(out, "common", "fpp", e.Name(), "poses.json"))
		if err != nil {
			continue
		}
		var d struct {
			Clips []struct {
				Name     string  `json:"name"`
				Duration float64 `json:"duration"`
			} `json:"clips"`
		}
		if json.Unmarshal(b, &d) != nil {
			continue
		}
		m := map[string]asClip{}
		for _, c := range d.Clips {
			base := strings.ToLower(regexp.MustCompile(`(?i)\.res$`).ReplaceAllString(c.Name[strings.LastIndex(c.Name, "/")+1:], ""))
			if _, ok := m[base]; !ok {
				m[base] = asClip{c.Name, c.Duration}
			}
		}
		idx[e.Name()] = m
	}
	return idx
}

type asRow struct {
	id, view, weapon, clipAsset, clipStem string
	clipLen                               *float64
	state, fpClip                         *string
	template                              string
	layers                                []asLayer
}

func (r *asRow) json() *omap {
	var cl, st, fp any
	if r.clipLen != nil {
		cl = *r.clipLen
	}
	if r.state != nil {
		st = *r.state
	}
	if r.fpClip != nil {
		fp = *r.fpClip
	}
	return om("id", r.id, "view", r.view, "weapon", r.weapon, "clipAsset", r.clipAsset, "clipStem", r.clipStem, "clipLen", cl, "state", st, "fpClip", fp,
		"template", r.template, "layers", layersJSON(r.layers))
}

func buildAnimSound(a *audioCtx) (files []audioFile, err error) {
	defer func() {
		if r := recover(); r != nil {
			if e, ok := r.(error); ok {
				err = e
				return
			}
			panic(r)
		}
	}()
	c := &asCtx{a: a, waves: map[string]*asWave{}, tmpls: map[string]*asTemplate{}, dbxMem: map[string]*dbxView{}}
	tmp, e := os.MkdirTemp("", "bc2export-animsound-")
	if e != nil {
		return nil, e
	}
	defer os.RemoveAll(tmp)

	// animation map rows
	const mapDbx = "levels/mp_006cq/animationsoundmap.dbx"
	_, mdoc, e := a.dbxFile(mapDbx)
	if e != nil {
		return nil, e
	}
	type mapRow struct{ animation, sound string }
	var mrows []mapRow
	var walk func(n *sdNode)
	walk = func(n *sdNode) {
		if n.Tag == "array" && n.Attrs["name"] == "AnimSound" {
			for _, ch := range n.Children {
				g := map[string]string{}
				for _, f := range ch.Children {
					g[f.Attrs["name"]] = f.Attrs["ref"]
				}
				mrows = append(mrows, mapRow{asStrip(g["Animation"]), g["Sound"]})
			}
		}
		for _, ch := range n.Children {
			walk(ch)
		}
	}
	for _, p := range mdoc.Tree {
		walk(p)
	}

	// pack tables from the data root
	hi, weaponPack := map[string]string{}, map[string]string{}
	for _, it := range asItems {
		hi[strings.ToLower(it[1])] = "hi_" + it[0]
	}
	if ents, err := os.ReadDir(filepath.Join(a.out, "common", "wa3p")); err == nil {
		for _, en := range ents {
			id := en.Name()
			if strings.HasPrefix(id, "hi_") {
				continue
			}
			dir := asLauncher[id]
			if dir == "" {
				dir = asGadget[id]
			}
			if dir == "" {
				dir = asDirOverride[id]
			}
			if dir == "" {
				dir = asManifestDir[id]
			}
			if dir != "" && !strings.HasPrefix(id, "gad_") {
				weaponPack[strings.ToLower(dir)] = id
			}
		}
	}
	fpp := asFppIndex(a.out)
	layerRif := map[string]bool{}
	if b, err := os.ReadFile(filepath.Join(a.out, "common", "loco-layer-rif.json")); err == nil {
		var d struct {
			Animations map[string]json.RawMessage `json:"animations"`
		}
		if json.Unmarshal(b, &d) == nil {
			for k := range d.Animations {
				layerRif[k] = true
			}
		}
	}
	nameCache := map[string]map[string]bool{}
	names := func(pack string) map[string]bool {
		if nameCache[pack] == nil {
			nameCache[pack] = asNames(a.out, pack)
		}
		return nameCache[pack]
	}

	var rows []*asRow
	var unresolved, notes []string
	seen := map[string]int{}
	waves := map[string]string{} // out name -> rel
	addWaves := func(t *asTemplate, only func(asLayer) bool) {
		for _, l := range t.layers {
			if only != nil && !only(l) {
				continue
			}
			for _, w := range l.waves {
				if _, ok := waves[w.file]; !ok {
					waves[w.file] = w.rel
				}
			}
		}
	}
	clipCache := map[string]asAnimDur{}
	for _, r := range mrows {
		p := strings.Split(r.animation, "/")
		vi := -1
		for j, x := range p {
			if j > 1 && (x == "1p" || x == "3p") {
				vi = j
				break
			}
		}
		if vi < 0 || vi != len(p)-2 {
			panic(fmt.Errorf("unexpected animation ref %s", r.animation))
		}
		hand := strings.Join(p[:3], "/") == "animations/weapons/handheld"
		var weapon string
		if hand {
			weapon = strings.Join(p[3:vi], "/")
		} else {
			mid := strings.Join(p[2:vi], "/")
			if mid == "" {
				mid = "common"
			}
			weapon = "characters/" + mid
		}
		view, stem := p[vi], p[vi+1]
		row := &asRow{view: view, weapon: weapon, clipAsset: r.animation, clipStem: stem}
		var why string
		if view == "3p" {
			cl, ok := clipCache[r.animation]
			if !ok {
				cl = c.clip(tmp, r.animation)
				clipCache[r.animation] = cl
			}
			if cl.ok {
				row.clipStem = cl.stem
				d := cl.dur
				row.clipLen = &d
			}
			if hand {
				hiPack := hi[weapon]
				switch {
				case hiPack != "" && (names(hiPack)[row.clipStem] || names(hiPack)["delta_"+row.clipStem]):
					s := "wa_" + hiPack + "_" + row.clipStem
					if !names(hiPack)[row.clipStem] {
						s = "wa_" + hiPack + "_delta_" + row.clipStem
					}
					row.state = &s
				default:
					pack := weaponPack[weapon]
					m := asStance.FindStringSubmatch(stem)
					kind := ""
					if m != nil {
						kind = asKind[m[2]]
					}
					if pack != "" && kind != "" && names(pack)[kind+"_"+m[1]] {
						s := "wa_" + pack + "_" + kind + "_" + m[1]
						row.state = &s
					} else if pack != "" {
						k := kind
						if k == "" {
							k = stem
						}
						why = fmt.Sprintf("no %s clip in pack %s", k, pack)
					} else {
						why = "no wa3p pack for this dir"
					}
				}
			} else {
				m := asIdle.FindStringSubmatch(stem)
				if weapon == "characters/bset_rif" && m != nil && layerRif["Rif/fidget_"+m[1]] {
					s := "fidget_" + m[1]
					row.state = &s
				} else if weapon == "characters/bset_rif" {
					why = "relaxed idle / AI death clips are not baked in any pack"
				} else {
					why = "set-qualified idle (not Rif) or character clip without a pack"
				}
			}
		} else {
			pack := ""
			if hand {
				al := weapon
				if x, ok := asFppAlias[weapon]; ok {
					al = x
				}
				if _, ok := fpp[al]; ok {
					pack = al
				}
			}
			if hit, ok := fpp[pack][stem]; pack != "" && ok {
				fc := hit.name
				row.fpClip = &fc
				d := asR6(hit.dur)
				row.clipLen = &d
				row.clipStem = regexp.MustCompile(`(?i)\.res$`).ReplaceAllString(fc[strings.LastIndex(fc, "/")+1:], "")
			} else if hand {
				if pack != "" {
					why = fmt.Sprintf("clip not in fpp/%s/poses.json", pack)
				} else {
					why = "no 1P fpp pack for this weapon"
				}
			} else {
				why = "1P character clip not in any fpp pack"
			}
		}
		tpl := c.template(r.sound)
		for _, n := range tpl.notes {
			s := tpl.name + " " + n
			found := false
			for _, x := range notes {
				found = found || x == s
			}
			if !found {
				notes = append(notes, s)
			}
		}
		addWaves(tpl, nil)
		base := view + ":" + weapon + ":" + stem
		seen[base]++
		row.id = base
		if seen[base] > 1 {
			row.id = fmt.Sprintf("%s#%d", base, seen[base])
		}
		row.template, row.layers = tpl.name, tpl.layers
		rows = append(rows, row)
		if (view == "3p" && row.state == nil) || (view == "1p" && row.fpClip == nil) {
			unresolved = append(unresolved, row.id+": "+why)
		}
	}
	// non-clip weapon events: WeaponDeploySound = Generic_Deploy, OutOfAmmoSoundEffect = Generic_Trigger_Click and WeaponZoomSound = Generic_Zoom_Iron_Sight
	// (zoom: + loudness / pitch / wavePitch, audioanimsound_zoom.go)
	events := om()
	for _, ev := range [][2]string{{"deploy", "sound/weapons/deploy/generic_deploy"}, {"emptyClick", "sound/weapons/deploy/generic_trigger_click"}, {"zoom", asZoomTemplate}} {
		full := c.template(ev[1])
		tpl := &asTemplate{name: full.name, layers: full.layers}
		if ev[0] == "deploy" {
			tpl.layers = nil
			for _, l := range full.layers {
				if l.name == "Deploy" {
					tpl.layers = append(tpl.layers, l)
				}
			}
		}
		addWaves(tpl, nil)
		eo := om("template", tpl.name, "layers", layersJSON(tpl.layers))
		if ev[0] == "zoom" {
			x, err := c.zoomEventExtra(ev[1])
			if err != nil {
				return nil, err
			}
			for i, k := range x.keys {
				eo.set(k, x.vals[i])
			}
		}
		events.set(ev[0], eo)
	}

	// footstep phases
	fv := c.view("Objects/Soldiers/Common/DefaultSoldierSound.dbx")
	arr := asFld(fv.first("GameSharedResources.SoldierSoundData"), "FootStepAnimTrigPositions3P")
	phases := []any{}
	for _, ch := range arr.Children {
		for _, x := range ch.Children {
			if x.Attrs["name"] == "Time" {
				phases = append(phases, asR6(x.Float32[0].(float64)))
				break
			}
		}
	}

	// the waves: decode + Opus 64k
	var wnames []string
	for n := range waves {
		wnames = append(wnames, n)
	}
	sort.Strings(wnames)
	rels := make([]string, len(wnames))
	for i, n := range wnames {
		rels[i] = waves[n]
	}
	if e := a.ensure(rels); e != nil {
		return nil, e
	}
	type enc struct {
		wav, opus []byte
		err       error
	}
	encs := make([]enc, len(wnames))
	var wg sync.WaitGroup
	var mu sync.Mutex
	next := 0
	for k := 0; k < runtime.NumCPU(); k++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				mu.Lock()
				i := next
				next++
				mu.Unlock()
				if i >= len(wnames) {
					return
				}
				w, _, err := a.decodeWaveToWav(rels[i])
				var op []byte
				if err == nil && (len(w) < 44 || string(w[:4]) != "RIFF") {
					err = fmt.Errorf("%s: not a RIFF WAV", rels[i])
				}
				if err == nil {
					op, err = opusenc.EncodeWAV(w, opusenc.Options{Bitrate: 64000})
				}
				encs[i] = enc{w, op, err}
			}
		}()
	}
	wg.Wait()
	dir := audioDir("animsound")
	var listed []any
	var inputRows []string
	total := 0
	for i, n := range wnames {
		if encs[i].err != nil {
			return nil, encs[i].err
		}
		files = append(files, audioFile{dir + "/" + n, encs[i].opus})
		listed = append(listed, om("name", n, "bytes", len(encs[i].opus), "sha256", sha256Hex(encs[i].opus)))
		inputRows = append(inputRows, fmt.Sprintf("| §sound/wav/%s§ | %d | §%s§ | %s |", rels[i], len(encs[i].wav), sha256Hex(encs[i].wav), n))
		total += len(encs[i].opus)
	}
	rj := []any{}
	v3, v1, withState, withFp := 0, 0, 0, 0
	for _, r := range rows {
		rj = append(rj, r.json())
		if r.view == "3p" {
			v3++
		} else {
			v1++
		}
		if r.state != nil {
			withState++
		}
		if r.fpClip != nil {
			withFp++
		}
	}
	manifest := []byte(jsStringify(om("version", 1, "files", listed, "footsteps", om("phases3p", phases), "rows", rj, "events", events), 1) + "\n")
	files = append(files, audioFile{dir + "/manifest.json", manifest})
	list := func(l []string) string {
		if len(l) == 0 {
			return "- none"
		}
		return "- " + strings.Join(l, "\n- ")
	}
	prov := bt(fmt.Sprintf(`# animsound provenance (studio-only)

Derived. Regenerate: §bc2export audio --only animsound§ (bc2-exporter). Served (if at all) as the generic pack §data/common/animsound/§; **the game does not load it**, it feeds the animlab studio's sound markers. Not in data-build.json.
Source (read from the game archives): §dbx/%s.json§ (GameSharedResources.AnimationSoundMapData, %d rows {Animation, Sound}, no time field ) + §dbx/Sound/**§ templates (one SamplerNode = one layer) + §*_Wave.dbx§ (§LengthInSeconds§) + §sound/wav/Sound/**§ waves.
Opus: %s, bitrate 64k, source channels kept, deduplicated by wave asset: %d files, %.2f MB.
Timing (inferred): the engine fires the template Start at clip start (t = 0); layer §delay§ = Min..Max of the Random node wired into the sampler's Delay port (wiring read from the game, meaning inferred); Stop / interruption / time-scaling of the clip (unverified). §pick: random§ = a sampler group with Random set and more than one wave.
Row ids: §<view>:<weapon>:<clip stem lowercase>§; §weapon§ = lowercase export dir (§beach/thompson§), or §characters/<set>§ for the character clips (§characters/common§ = 1P). 3P §clipLen§ = GR2 Duration of §anim/**§; 1P §clipLen§ = §duration§ of the clip in §data/common/fpp/<pack>/poses.json§ (the export has no 1P files).
States: §wa_hi_<item>_<Stem>§ for the hand items (studio packs), else §wa_<pack>_<kind>_<stance>§ of the weapon / launcher pack, §fidget_1..3§ (Rif) for §bset_rif standidle1..3§.
Footsteps: phases3p = DefaultSoldierSound FootStepAnimTrigPositions3P (values read from the game; normalised cycle fractions inferred).

Rows: %d (3p %d, 1p %d); with state %d; with fpClip %d; unresolved %d.

## Unresolved rows (no pack holds the clip; nothing guessed)
%s

## Other (unverified)
%s

## Inputs
| input WAV (read from the game archives) | bytes | sha256 | output file |
|---|---|---|---|
%s

Manifest: %d bytes, §%s§.
`, mapDbx, len(rows), audioEnc, len(listed), float64(total)/1e6, len(rows), v3, v1, withState, withFp, len(unresolved),
		list(unresolved), list(notes), strings.Join(inputRows, "\n"), len(manifest), sha256Hex(manifest)))
	files = append(files, audioFile{"common/PROVENANCE-animsound.md", []byte(prov)})
	return files, nil
}
