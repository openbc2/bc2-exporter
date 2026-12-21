package main

// The extra weapon sounds (port of scripts/build-extra-weapon-sounds.py + the parts of the earlier browser prototype it imports):
// data/common/weapon-sounds/entries.json + the flat-named opus files it names. Gun-engine sound entries for the weapons that
// the prototype's sounds.json has no entry for (XM8 LMG, F2000, Mk14EBR, 870MCS). Pack name "weaponextra" (the files are NOT in a
// common/<pack>-audio folder).
// Chain (nothing chosen by file name): SoldierWeaponData (Name = key) -> WeaponFiring -> PrimaryFire -> FireSoundEffect -> EffectAsset ->
// EffectEntityData -> SoundEntityData -> SoundTemplate -> sampler graph (crossfaders weighted by the ScaleClamp of the physics Distance,
// emitter of the output entry) -> SamplerWaveMapEntry -> Wave. The dbx values come from the archives (dbx.AppendJSON + the Python float
// form, as the dbx/*.dbx.json of the export); the waves are decoded in memory. Opus: mono (the channels averaged, as ffmpeg -ac 1) 64k.
// Only the role of a wave comes from its name (close / far / lfe; casings, breath, reflections, ... dropped), as in build_sounds.py.

import (
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strings"

	"bc2export/internal/dbx"
	"bc2export/internal/opusenc"
)

func init() {
	registerAudioPack(audioPack{name: "weaponextra", dir: "common/weapon-sounds", build: buildWeaponExtra,
		srcOf: func(f string) string {
			return "Sound/" + strings.ReplaceAll(strings.TrimSuffix(f, ".opus"), "__", "/") + ".wav"
		}})
}

var b3ExtraKeys = []string{"XM8 LMG", "F2000", "Mk14EBR", "870MCS", "M1A1 Thompson", "TRCR-357"} // SoldierWeaponData Name = sounds.json key

// ---- dbx values as build_sounds.py Dbx.value makes them

type b3Ref string // {'ref': ...}

type b3FI struct { // {'f': float32[0], 'i': int32[0]}
	f float64
	i int64
}

type b3Obj struct {
	keys []string
	m    map[string]any
}

func (o *b3Obj) get(k string) any { return o.m[k] }

type b3Node struct {
	Tag      string            `json:"tag"`
	Attrs    map[string]string `json:"attrs"`
	Children []*b3Node         `json:"children"`
	Text     *string           `json:"text"`
	BytesHex *string           `json:"bytes_hex"`
	Float32  []any             `json:"float32"`
	Int32    []float64         `json:"int32"`
	Int8     []float64         `json:"int8"`
	Uint8    []float64         `json:"uint8"`
	Int16    []float64         `json:"int16"`
	Uint16   []float64         `json:"uint16"`
	Int64    []float64         `json:"int64"`
	Uint64   []float64         `json:"uint64"`
	Float64  []float64         `json:"float64"`
}

type b3Doc struct {
	Tree []*b3Node `json:"tree"`
}

func b3Floats(l []float64) any {
	if len(l) == 1 {
		return l[0]
	}
	out := make([]any, len(l))
	for i, x := range l {
		out[i] = x
	}
	return out
}

func b3Value(n *b3Node) any {
	switch n.Tag {
	case "field", "item":
		if r, ok := n.Attrs["ref"]; ok {
			return b3Ref(r)
		}
		for _, l := range [][]float64{n.Int8, n.Uint8, n.Int16, n.Uint16, n.Int64, n.Uint64, n.Float64} {
			if l != nil {
				return b3Floats(l)
			}
		}
		if n.Float32 != nil {
			f := func(x any) float64 { v, _ := x.(float64); return v }
			if len(n.Float32) == 1 {
				var i int64
				if len(n.Int32) > 0 {
					i = int64(n.Int32[0])
				}
				return b3FI{f(n.Float32[0]), i}
			}
			out := make([]any, len(n.Float32))
			for k, x := range n.Float32 {
				out[k] = f(x)
			}
			return out
		}
		if n.Text != nil && *n.Text != "" {
			return *n.Text
		}
		if n.BytesHex != nil {
			return "x" + *n.BytesHex
		}
		return nil
	case "complex":
		o := &b3Obj{m: map[string]any{}}
		for _, c := range n.Children {
			k, ok := c.Attrs["name"]
			if !ok {
				k = "?"
			}
			if _, seen := o.m[k]; !seen {
				o.keys = append(o.keys, k)
			}
			o.m[k] = b3Value(c)
		}
		return o
	case "array":
		out := []any{}
		for _, c := range n.Children {
			out = append(out, b3Value(c))
		}
		return out
	}
	return nil
}

func b3Num(x any) any { // num(x)
	if v, ok := x.(b3FI); ok {
		return v.f
	}
	return x
}

func b3Int(x any) any { // integer(x)
	if v, ok := x.(b3FI); ok {
		return v.i
	}
	return x
}

func b3Truthy(x any) bool {
	switch v := x.(type) {
	case nil:
		return false
	case string:
		return v != ""
	case float64:
		return v != 0
	case int64:
		return v != 0
	case []any:
		return len(v) > 0
	case *b3Obj:
		return len(v.keys) > 0
	}
	return true
}

type b3Inst struct {
	typ, id string
	f       *b3Obj
}

type b3Part struct {
	inst  map[string]*b3Inst
	order []string
}

type b3Dbx struct {
	a     *audioCtx
	cache map[string]*b3Part
}

func newB3Dbx(a *audioCtx) *b3Dbx { return &b3Dbx{a: a, cache: map[string]*b3Part{}} }

// partJSON is the dbx/<name>.json bytes of the export for a partition (nil when it does not exist).
func (d *b3Dbx) partJSON(partition string) []byte {
	rel := partition
	if !strings.HasSuffix(strings.ToLower(rel), ".dbx") {
		rel += ".dbx"
	}
	rec := d.a.sc.store.index[strings.ToLower(rel)]
	if rec == nil {
		return nil
	}
	data, err := rec.read()
	if err != nil {
		return nil
	}
	root, err := dbx.Parse(data)
	if err != nil {
		return nil
	}
	return pyFloat32Lists(dbx.AppendJSON(nil, root, rec.e.Name, rec.arc.rel))
}

func (d *b3Dbx) parse(js []byte) *b3Part {
	var doc b3Doc
	if err := json.Unmarshal(js, &doc); err != nil {
		return nil
	}
	p := &b3Part{inst: map[string]*b3Inst{}}
	for _, part := range doc.Tree {
		for _, c := range part.Children {
			if c.Tag != "instance" {
				continue
			}
			fields := &b3Obj{m: map[string]any{}}
			for _, ch := range c.Children {
				k, ok := ch.Attrs["name"]
				if !ok {
					k = "?"
				}
				if _, seen := fields.m[k]; !seen { // setdefault
					fields.keys = append(fields.keys, k)
					fields.m[k] = b3Value(ch)
				}
			}
			g := strings.ToLower(c.Attrs["guid"])
			if _, seen := p.inst[g]; !seen {
				p.order = append(p.order, g)
			}
			p.inst[g] = &b3Inst{c.Attrs["type"], c.Attrs["id"], fields}
		}
	}
	return p
}

func (d *b3Dbx) load(partition string) *b3Part {
	key := strings.ToLower(partition)
	if p, ok := d.cache[key]; ok {
		return p
	}
	var p *b3Part
	if js := d.partJSON(partition); js != nil {
		p = d.parse(js)
	}
	d.cache[key] = p
	return p
}

// resolve is Dbx.resolve: (instance, partition as given, guid).
func (d *b3Dbx) resolve(ref, cur string) (*b3Inst, string, string) {
	if ref == "" || ref == "null" {
		return nil, "", ""
	}
	part, guid := cur, ref
	if i := strings.LastIndex(ref, "/"); i >= 0 {
		part, guid = ref[:i], ref[i+1:]
	}
	if part == "" {
		return nil, "", ""
	}
	p := d.load(part)
	if p == nil {
		return nil, "", ""
	}
	in := p.inst[strings.ToLower(guid)]
	if in == nil {
		return nil, "", ""
	}
	return in, part, strings.ToLower(guid)
}

// b3Refs is refs_in: the refs of a value in document order.
func b3Refs(v any, out *[]string) {
	switch x := v.(type) {
	case b3Ref:
		*out = append(*out, string(x))
	case *b3Obj:
		for _, k := range x.keys {
			b3Refs(x.m[k], out)
		}
	case []any:
		for _, e := range x {
			b3Refs(e, out)
		}
	}
}

func b3RefsOf(v any) []string {
	var out []string
	b3Refs(v, &out)
	return out
}

func b3Dir(p string) string {
	if i := strings.LastIndex(p, "/"); i >= 0 {
		return p[:i]
	}
	return p
}

// ---- weapon rows, fire data, template search

type b3WRow struct {
	file, fpart string
	function    *b3Inst
}

var b3SkipTypes = []string{"Mesh", "Render", "Physics", "Texture", "Shader", "Material", "Anim", "Skeleton", "Collision", "Decal", "Light", "Particle", "Emitter", "Hud", "Camera", "AI"}

// weaponRows is weapon_rows: {Name: [rows]} of every SoldierWeaponData under Objects/Weapons (files in the case-folded path order of a Windows Path sort).
func (d *b3Dbx) weaponRows() map[string][]b3WRow {
	type ent struct {
		parts []string
		name  string
	}
	var ents []ent
	for _, r := range d.a.sc.store.winners {
		k := r.key
		if strings.HasPrefix(k, "objects/weapons/") && strings.HasSuffix(k, ".dbx") {
			ents = append(ents, ent{strings.Split(k, "/"), r.e.Name})
		}
	}
	sort.Slice(ents, func(i, j int) bool {
		a, b := ents[i].parts, ents[j].parts
		for k := 0; k < len(a) && k < len(b); k++ {
			if a[k] != b[k] {
				return a[k] < b[k]
			}
		}
		return len(a) < len(b)
	})
	rows := map[string][]b3WRow{}
	for _, e := range ents {
		js := d.partJSON(e.name)
		if js == nil || !strings.Contains(string(js), "SoldierWeaponData") {
			continue
		}
		rel := strings.TrimSuffix(e.name, ".dbx")
		p := d.load(rel)
		if p == nil {
			continue
		}
		for _, g := range p.order {
			in := p.inst[g]
			if in.typ != "GameSharedResources.SoldierWeaponData" {
				continue
			}
			wf, ok := in.f.get("WeaponFiring").(b3Ref)
			if !ok {
				continue
			}
			fi, fpart, _ := d.resolve(string(wf), rel)
			if fi == nil {
				continue
			}
			ref, ok := fi.f.get("PrimaryFire").(b3Ref)
			if !ok {
				continue
			}
			fn, _, _ := d.resolve(string(ref), fpart)
			if fn != nil {
				name, _ := in.f.get("Name").(string)
				rows[name] = append(rows[name], b3WRow{rel, fpart, fn})
			}
		}
	}
	return rows
}

type b3Tmpl struct {
	ref   string
	chain []string
}

func (d *b3Dbx) findTemplates(ref, cur string) []b3Tmpl {
	type q struct {
		ref, cur string
		chain    []string
	}
	var out []b3Tmpl
	seen := map[[2]string]bool{}
	queue := []q{{ref, cur, nil}}
	n := 0
	for len(queue) > 0 && n < 800 {
		it := queue[0]
		queue = queue[1:]
		in, part, guid := d.resolve(it.ref, it.cur)
		if in == nil {
			continue
		}
		if seen[[2]string{part, guid}] {
			continue
		}
		seen[[2]string{part, guid}] = true
		n++
		kind := in.typ[strings.LastIndex(in.typ, ".")+1:]
		var nm any = in.f.get("Name")
		if !b3Truthy(nm) {
			nm = in.id
		}
		label := kind
		if s, ok := nm.(string); ok && s != "" {
			label += "(" + s + ")"
		}
		if in.typ == "Audio.SoundTemplate" {
			out = append(out, b3Tmpl{part + "/" + guid, append(append([]string(nil), it.chain...), label)})
			continue
		}
		skip := len(it.chain) >= 8
		for _, s := range b3SkipTypes {
			skip = skip || strings.Contains(kind, s)
		}
		if skip {
			continue
		}
		for _, k := range in.f.keys {
			switch k {
			case "Mesh", "Meshes", "PhysicsData", "Material", "Transform":
				continue
			}
			for _, rr := range b3RefsOf(in.f.m[k]) {
				if rr != "null" {
					queue = append(queue, q{rr, part, append(append([]string(nil), it.chain...), label+"."+k)})
				}
			}
		}
	}
	return out
}

type b3Fire struct {
	rof       any
	logic     any
	rounds    any
	looping   bool
	templates []b3Tmpl
}

func (d *b3Dbx) fireData(r b3WRow) b3Fire {
	f := r.function.f
	logic, _ := f.get("FireLogic").(*b3Obj)
	shot, _ := f.get("Shot").(*b3Obj)
	if logic == nil {
		logic = &b3Obj{m: map[string]any{}}
	}
	if shot == nil {
		shot = &b3Obj{m: map[string]any{}}
	}
	var effect string
	if eo, ok := f.get("FireSoundEffect").(b3Ref); ok {
		effect = string(eo)
	}
	var tm []b3Tmpl
	if effect != "" && effect != "null" {
		tm = d.findTemplates(effect, r.fpart)
	}
	rounds := b3Int(shot.get("NumberOfBulletsPerShot"))
	if !b3Truthy(rounds) {
		rounds = int64(1)
	}
	return b3Fire{b3Num(logic.get("RateOfFire")), logic.get("FireLogicType"), rounds, f.get("LoopingFireSound") == "x01", tm}
}

// ---- sound template graph

type b3Graph struct {
	inst     map[string]*b3Inst
	order    []string
	parent   map[string]string
	connFrom map[string][]string
	connTo   map[string]string
	label    map[string][2]string
}

func b3NewGraph(d *b3Dbx, partition string) *b3Graph {
	p := d.load(partition)
	g := &b3Graph{inst: p.inst, order: p.order, parent: map[string]string{}, connFrom: map[string][]string{}, connTo: map[string]string{}, label: map[string][2]string{}}
	for _, guid := range g.order {
		in := g.inst[guid]
		if in.typ == "Audio.SoundNodeConnection" {
			continue
		}
		for _, r := range b3RefsOf(in.f) {
			if !strings.Contains(r, "/") {
				if _, ok := g.parent[strings.ToLower(r)]; !ok {
					g.parent[strings.ToLower(r)] = guid
				}
			}
		}
	}
	for _, guid := range g.order {
		in := g.inst[guid]
		if in.typ == "Audio.SoundNodeConnection" {
			src := b3RefLower(in.f.get("SourcePort"))
			dst := b3RefLower(in.f.get("TargetPort"))
			g.connFrom[src] = append(g.connFrom[src], dst)
			g.connTo[dst] = src
		}
	}
	for _, guid := range g.order {
		in := g.inst[guid]
		if in.typ == "Audio.SoundNodeConnection" {
			continue
		}
		for _, k := range in.f.keys {
			for _, r := range b3RefsOf(in.f.m[k]) {
				if t := g.inst[strings.ToLower(r)]; t != nil && t.typ == "Audio.SoundNodePort" {
					g.label[strings.ToLower(r)] = [2]string{guid, k}
				}
			}
		}
	}
	return g
}

func (g *b3Graph) nodeOf(guid string) string {
	for guid != "" && !strings.HasSuffix(g.inst[guid].typ, "Node") {
		guid = g.parent[guid]
	}
	return guid
}

func (g *b3Graph) portValue(port string) any {
	return b3Num(g.inst[port].f.get("UnconnectedValue"))
}

func b3RefLower(x any) string {
	r, _ := x.(b3Ref)
	return strings.ToLower(string(r))
}

// rampOf is ramp_of: the ScaleClamp stages of the physics Distance feeding a port (ok false = None).
func (g *b3Graph) rampOf(port string, depth int) ([]any, bool) {
	src, ok := g.connTo[port]
	if !ok || depth > 4 {
		return nil, false
	}
	lb, ok := g.label[src]
	if !ok {
		return nil, false
	}
	owner := g.nodeOf(lb[0])
	if owner == "" {
		return nil, false
	}
	in := g.inst[owner]
	switch in.typ {
	case "Audio.PhysicsNode":
		if lb[1] == "Distance" {
			return []any{}, true
		}
		return nil, false
	case "Audio.ScaleClampNode":
		up, ok := g.rampOf(b3RefLower(in.f.get("In")), depth+1)
		if !ok {
			return nil, false
		}
		vals := []any{}
		for _, k := range []string{"InMin", "InMax", "OutMin", "OutMax"} {
			vals = append(vals, g.portValue(b3RefLower(in.f.get(k))))
		}
		return append(append([]any(nil), up...), vals), true
	}
	return nil, false
}

func b3RampAny(l []any, ok bool) any {
	if !ok {
		return nil
	}
	return l
}

func b3EmitterOf(in *b3Inst) any {
	if in == nil {
		return nil
	}
	t := in.typ[strings.LastIndex(in.typ, ".")+1:]
	t = strings.ReplaceAll(strings.ReplaceAll(t, "SoundSource", ""), "Emitter", "")
	o := om("type", t, "min", b3Num(in.f.get("MinDistance")), "slope", b3Num(in.f.get("DistanceSlope")), "gain_db", b3Num(in.f.get("Gain")), "attenuation", in.f.get("AttenuationType"))
	// SP-04 / SP-06 / SP-07 / SP-08 keys (sound-system.md section 2, SoundSourceEmitter and its classes). A key is written only when the dbx has the
	// field, so a missing key = "no effect": hf_* 0 = no cutoff, cone angles 360 / outside_db 0 = no cone, Flat angle 90 = omni.
	add := func(key, field string) {
		if v, ok := in.f.get(field).(b3FI); ok {
			o.set(key, fxRound(v.f))
		}
	}
	add("hf_distance", "HFDampingDistance")       // +0x40
	add("hf_obstruction", "HFDampingObstruction") // +0x34
	add("hf_occlusion", "HFDampingOcclusion")     // +0x30 (dead in the exe: its amount input is the constant 0)
	switch t {
	case "Cone":
		add("hf_angle", "HFDampingAngle")  // +0x3c (Cone only)
		add("outer", "OuterAngle")         // +0x84 deg, full cone angle
		add("inner", "InnerAngle")         // +0x88 deg
		add("outside_db", "OutsideVolume") // +0x80 dB
	case "Flat":
		add("angle", "Angle") // +0x58 deg (pan: radius 100 cos A, 90 = omni)
	case "Lfe":
		add("lfe_loudness", "LfeLoudness") // +0x54 dB
	case "Dialog":
		add("dialog_loudness", "DialogLoudness") // +0x54 dB
	}
	return o
}

func (g *b3Graph) audioPort(r string) bool {
	t := g.inst[strings.ToLower(r)]
	return t != nil && t.typ == "Audio.SoundNodePort" && t.f.get("PortType") == "SgptAudio"
}

func (g *b3Graph) nodePorts(node string) []string {
	var found []string
	stack := []string{node}
	for len(stack) > 0 {
		guid := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		for _, r := range b3RefsOf(g.inst[guid].f) {
			r = strings.ToLower(r)
			if t := g.inst[r]; t != nil {
				if t.typ == "Audio.SoundNodePort" {
					if t.f.get("PortType") == "SgptAudio" {
						found = append(found, r)
					}
				} else if t.typ == "Audio.MixerGroup" {
					stack = append(stack, r)
				}
			}
		}
	}
	return found
}

func (g *b3Graph) samplerPaths(group string) []any {
	paths := []any{}
	seen := map[[2]string]bool{}
	var walk func(port string, factors []any, depth int)
	walk = func(port string, factors []any, depth int) {
		if depth > 12 {
			return
		}
		for _, target := range g.connFrom[port] {
			lb, ok := g.label[target]
			if !ok {
				continue
			}
			owner := g.inst[lb[0]]
			if owner.typ == "Audio.OutputEntry" {
				var em *b3Inst
				if out, ok := owner.f.get("Output").(b3Ref); ok {
					if so := g.inst[strings.ToLower(string(out))]; so != nil {
						em = g.inst[b3RefLower(so.f.get("Emitter"))]
					}
				}
				paths = append(paths, om("factors", factors, "emitter", b3EmitterOf(em)))
				continue
			}
			node := g.nodeOf(lb[0])
			if node == "" {
				continue
			}
			nf := g.inst[node].f
			if g.inst[node].typ == "Audio.OutputNode" && lb[1] == "Lfe" {
				var em *b3Inst
				if r, ok := nf.get("LfeSoundEmitter").(b3Ref); ok {
					em = g.inst[strings.ToLower(string(r))]
				}
				paths = append(paths, om("factors", factors, "emitter", b3EmitterOf(em)))
				continue
			}
			f2 := factors
			if strings.Contains(g.inst[node].typ, "Crossfader") && (lb[1] == "In1" || lb[1] == "In2") {
				l, ok := g.rampOf(b3RefLower(nf.get("Ctrl")), 0)
				side := 0
				if lb[1] == "In2" {
					side = 1
				}
				f2 = append(append([]any(nil), factors...), om("ramp", b3RampAny(l, ok), "side", side))
			}
			if seen[[2]string{node, port}] {
				continue
			}
			seen[[2]string{node, port}] = true
			for _, p := range g.nodePorts(node) {
				if _, ok := g.connFrom[p]; ok {
					walk(p, f2, depth+1)
				}
			}
		}
	}
	for _, p := range b3RefsOf(g.inst[group].f) {
		if g.audioPort(p) {
			walk(strings.ToLower(p), []any{}, 0)
		}
	}
	return paths
}

func b3RoleOf(wave string) string {
	s := strings.ToLower(wave)
	has := func(x ...string) bool {
		for _, v := range x {
			if strings.Contains(s, v) {
				return true
			}
		}
		return false
	}
	switch {
	case has("shell_casing", "breath", "/character/"):
		return "other"
	case has("far_off", "distant"):
		return "far"
	case has("lfe"):
		return "lfe"
	case has("reflections", "indoor", "urban", "forest", "canyon", "tail"):
		return "other"
	}
	return "close"
}

type b3Wave struct {
	wave      string
	basePitch any
	loopMode  any
}

type b3Sampler struct {
	role               string
	random             bool
	waves              []b3Wave
	pitch, amp, delay  any
	delayRamp, ampRamp any
	paths              []any
	offset             any // [min, max] seconds of the uniform NumberGeneratorNode on the Offset port, nil = none
	gate               any // SP-03: the DeMux branch the Trigger sits behind (soundgraph.go gateFn), nil = Start event directly
}

type b3Analysis struct {
	name, loudness, maxInst, masterPitch, doppler    any
	obstruction, reverb, skipDup, dupDist, dupFrames any // SP-08 / SP-19 / SP-12: ObstructionRadius, ReverbLoudness, SkipDuplicateSpawns, PreventDuplicateSpawnDistance / FrameCount
	params                                           []any
	samplers                                         []b3Sampler
}

func (d *b3Dbx) analyzeTemplate(tref string) (*b3Analysis, error) {
	in, part, _ := d.resolve(tref, "")
	if in == nil {
		return nil, fmt.Errorf("template %s not found", tref)
	}
	g := b3NewGraph(d, part)
	f := in.f
	out := &b3Analysis{name: f.get("Name"), loudness: b3Num(f.get("Loudness")), maxInst: b3Int(f.get("MaxInstanceCount")),
		masterPitch: b3Num(f.get("MasterPitch")), doppler: b3Num(f.get("DopplerFactor")), params: []any{},
		obstruction: fxNum(b3Num(f.get("ObstructionRadius"))), reverb: fxNum(b3Num(f.get("ReverbLoudness"))), skipDup: fxBool(f.get("SkipDuplicateSpawns")),
		dupDist: fxNum(b3Num(f.get("PreventDuplicateSpawnDistance"))), dupFrames: fxInt(f.get("PreventDuplicateSpawnFrameCount"))}
	gate := g.gateFn(in)
	if pp, ok := f.get("PublicParameters").([]any); ok {
		for _, x := range pp {
			if r, ok := x.(b3Ref); ok {
				if t := g.inst[string(r)]; t != nil {
					out.params = append(out.params, t.f.get("Name"))
				}
			}
		}
	}
	for _, gid := range g.order {
		gr := g.inst[gid]
		if gr.typ != "Audio.SamplerGroup" {
			continue
		}
		var waves []b3Wave
		wm, _ := gr.f.get("WaveMap").([]any)
		for _, m := range wm {
			mr, _ := m.(b3Ref)
			e := g.inst[string(mr)]
			if e == nil {
				continue
			}
			if w, ok := e.f.get("Wave").(b3Ref); ok && string(w) != "null" {
				waves = append(waves, b3Wave{b3Dir(string(w)), b3Num(e.f.get("BasePitch")), e.f.get("Loop")})
			}
		}
		if len(waves) == 0 {
			continue
		}
		port := func(k string) any {
			if r, ok := gr.f.get(k).(b3Ref); ok {
				// a null port ref (ref:null: the melee impact sounds have no Delay port) is no value: nil, not a crash
				if t := g.inst[strings.ToLower(string(r))]; t != nil {
					return b3Num(t.f.get("UnconnectedValue"))
				}
			}
			return nil
		}
		ramp := func(k string) any {
			if r, ok := gr.f.get(k).(b3Ref); ok {
				return b3RampAny(g.rampOf(strings.ToLower(string(r)), 0))
			}
			return nil
		}
		var offset any
		if src, ok := g.connTo[b3RefLower(gr.f.get("Offset"))]; ok {
			if lb, ok := g.label[src]; ok && g.inst[lb[0]].typ == "Audio.NumberGeneratorNode" {
				offset = []any{b3Num(g.inst[lb[0]].f.get("Min")), b3Num(g.inst[lb[0]].f.get("Max"))}
			}
		}
		out.samplers = append(out.samplers, b3Sampler{role: b3RoleOf(waves[0].wave), random: gr.f.get("Random") == "x01", waves: waves,
			pitch: port("Pitch"), amp: port("Amplitude"), delay: port("Delay"), delayRamp: ramp("Delay"), ampRamp: ramp("Amplitude"), paths: g.samplerPaths(gid), offset: offset, gate: gate(gr)})
	}
	return out, nil
}

// ---- the pack

// b3MonoGain is mono_gain(): the gain that keeps a stereo wave as loud after the mono mix (power L^2 + R^2 over the power of (L+R)/2).
func b3MonoGain(pcm []int16, ch int) (float64, error) {
	if ch == 1 {
		return 1.0, nil
	}
	if ch != 2 {
		return 0, fmt.Errorf("%d channels", ch)
	}
	var power, mono float64
	for i := 0; i+1 < len(pcm); i += 2 {
		l, r := float64(float32(pcm[i])/32768), float64(float32(pcm[i+1])/32768)
		power += l*l + r*r
		mono += (l + r) * (l + r) / 4
	}
	if mono > 0 {
		return pyRound(math.Sqrt(power/mono), 3), nil
	}
	return 1.0, nil
}

// b3Mono is ffmpeg -ac 1: the channels averaged.
func b3Mono(pcm []int16, ch int) []int16 {
	if ch == 1 {
		return pcm
	}
	out := make([]int16, len(pcm)/ch)
	for i := range out {
		s := 0
		for c := 0; c < ch; c++ {
			s += int(pcm[i*ch+c])
		}
		out[i] = int16(math.Floor(float64(s)/float64(ch) + 0.5))
	}
	return out
}

func buildWeaponExtra(a *audioCtx) ([]audioFile, error) {
	d := newB3Dbx(a)
	rows := d.weaponRows()
	var files []audioFile
	have := map[string]bool{}
	var problems []string
	waveEntry := func(ref string, basePitch, loopMode, offset any) (*omap, error) {
		rel := ref + ".wav"
		if err := a.ensure([]string{rel}); err != nil {
			return nil, err
		}
		a.mu.Lock()
		t := a.tasks[strings.ToLower("sound/wav/"+rel)]
		a.mu.Unlock()
		if t == nil || (t.kind != "wave_stub" && t.kind != "wave_embedded") {
			return nil, nil
		}
		dec, err := a.sc.decodeSegs(t)
		if err != nil {
			return nil, fmt.Errorf("%s: %v", ref, err)
		}
		tail := t.wav
		if i := strings.Index(tail, "sound/wav/Sound/"); i >= 0 {
			tail = tail[i+len("sound/wav/Sound/"):]
		}
		name := strings.ReplaceAll(strings.TrimSuffix(tail, ".wav"), "/", "__") + ".opus"
		if !have[name] {
			have[name] = true
			op, err := opusenc.Encode(&opusenc.PCM{Rate: dec.rate, Channels: 1, Samples: b3Mono(dec.pcm, dec.ch)}, opusenc.Options{Bitrate: 64000})
			if err != nil {
				return nil, fmt.Errorf("%s: %v", name, err)
			}
			files = append(files, audioFile{"common/weapon-sounds/" + name, op})
		}
		total := len(dec.pcm) / dec.ch
		gain, err := b3MonoGain(dec.pcm, dec.ch)
		if err != nil {
			return nil, fmt.Errorf("%s: %v", ref, err)
		}
		bp := 1.0
		if f, ok := basePitch.(float64); ok && f != 0 {
			bp = f
		}
		mode, loop := waveLoopFields(dec.loop, dec.rate, loopMode)
		o := om("loop_mode", mode, "file", name, "dur", pyRound(float64(total)/float64(dec.rate), 3), "loop", loop, "pitch", pyRound(bp, 3), "gain", gain)
		if offset != nil {
			o.set("offset", offset)
		}
		return o, nil
	}
	templateCache := map[string]*omap{}
	templateOut := func(tref string) (*omap, error) {
		if o, ok := templateCache[tref]; ok {
			return o, nil
		}
		an, err := d.analyzeTemplate(tref)
		if err != nil {
			return nil, err
		}
		layers := []any{}
		for _, s := range an.samplers {
			if s.role != "close" && s.role != "far" && s.role != "lfe" {
				continue
			}
			var waves []any
			for _, w := range s.waves {
				e, err := waveEntry(w.wave, w.basePitch, w.loopMode, s.offset)
				if err != nil {
					return nil, err
				}
				if e == nil {
					continue
				}
				waves = append(waves, e)
			}
			if len(waves) > 0 {
				layers = append(layers, sgGated(s.gate, om("role", s.role, "random", s.random, "pitch", s.pitch, "amp", s.amp, "delay", s.delay, "delay_ramp", s.delayRamp,
					"amp_ramp", s.ampRamp, "paths", s.paths, "waves", waves)))
			}
		}
		o := om("template", an.name, "loudness", an.loudness, "max_instances", an.maxInst, "master_pitch", an.masterPitch, "doppler", an.doppler, "params", an.params, "layers", layers,
			"obstruction_radius", an.obstruction, "reverb_loudness", an.reverb, "skip_duplicate_spawns", an.skipDup, "duplicate_distance", an.dupDist, "duplicate_frames", an.dupFrames)
		templateCache[tref] = o
		return o, nil
	}
	weapons := om()
	for _, key := range b3ExtraKeys {
		found := rows[key]
		if len(found) == 0 {
			problems = append(problems, key+": no SoldierWeaponData")
			continue
		}
		type variant struct {
			fd  b3Fire
			row b3WRow
		}
		var vkeys []string
		vals := map[string]variant{}
		for _, r := range found {
			fd := d.fireData(r)
			k := fmt.Sprint(fd.rof, "|", fd.logic, "|", fd.rounds, "|", fd.looping)
			for _, t := range fd.templates {
				if !strings.Contains(t.ref, "eflection") {
					k += "|" + t.ref
				}
			}
			if _, ok := vals[k]; !ok {
				vkeys = append(vkeys, k)
			}
			vals[k] = variant{fd, r} // a repeated key keeps its position and takes the last value
		}
		if len(vkeys) > 1 {
			problems = append(problems, fmt.Sprintf("%s: %d differing fire definitions among %d instances; the first is used", key, len(vkeys), len(found)))
		}
		v := vals[vkeys[0]]
		var tmpl []b3Tmpl
		for _, t := range v.fd.templates {
			if !strings.Contains(t.ref, "eflection") {
				tmpl = append(tmpl, t)
			}
		}
		if len(tmpl) == 0 {
			problems = append(problems, key+": no fire sound template")
			continue
		}
		logic, _ := v.fd.logic.(string)
		rounds, _ := v.fd.rounds.(int64)
		mode := "single"
		switch {
		case logic == "fltAutomaticFire":
			mode = "auto"
		case rounds > 1:
			mode = "burst"
		case strings.Contains(logic, "Bolt"):
			mode = "bolt"
		}
		ch := tmpl[0].chain
		if len(ch) > 5 {
			ch = ch[len(ch)-5:]
		}
		to, err := templateOut(tmpl[0].ref)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", key, err)
		}
		w := om("rof", v.fd.rof, "logic", v.fd.logic, "mode", mode, "rounds", v.fd.rounds, "looping", v.fd.looping, "chain", strings.Join(ch, " < "), "source", v.row.file)
		for i, k := range to.keys {
			w.set(k, to.vals[i])
		}
		weapons.set(key, w)
	}
	for _, p := range problems {
		fmt.Println("PROBLEM", p)
	}
	entries := pyDump(om("version", 2, "source", "build-extra-weapon-sounds.py", "weapons", weapons), false)
	files = append(files, audioFile{"common/weapon-sounds/entries.json", entries})
	sort.Slice(files, func(i, j int) bool { return files[i].rel < files[j].rel })
	return files, nil
}
