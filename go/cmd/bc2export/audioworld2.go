package main

// Stage 2 of the world sounds (build_sounds.py `stage2`, Control, compile_engine, plain_template, encode_stage2): ambient beds by area, the
// big-world one-shots, placed fires, and the vehicle engines compiled to flat register programs.

import (
	"fmt"
	"math"
	"strings"

	"bc2export/internal/opusenc"

	"github.com/kazzmir/opus-go/resample"
)

// ---- waves of stage 2

// wsClassify says how a stage-2 wave loops: whole file (LtForward without loop points), the loop points in 48 kHz frames, or none.
func wsClassify(loopMode any, loop *[2]int, rate int) (whole bool, out *[2]int) {
	if loopMode == "LtForward" && loop == nil {
		return true, nil
	}
	if loop != nil {
		return false, &[2]int{int(math.RoundToEven(float64(loop[0]*wsOutRate) / float64(rate))), int(math.RoundToEven(float64(loop[1]*wsOutRate) / float64(rate)))}
	}
	return false, nil
}

// wave2 is wave_entry of stage 2.
func (w *wsRun) wave2(ref string, basePitch, loopMode, offset any, enc wsEnc) *omap {
	if w.collecting {
		w.request(2, ref, enc, loopMode)
		return om()
	}
	r := w.res[wsKey(2, ref)]
	if r == nil {
		w.problems = append(w.problems, "no wave for "+ref)
		return nil
	}
	w.files2[r.name] = true
	frames := int(math.RoundToEven(float64(r.frames*wsOutRate) / float64(r.rate)))
	whole, lp := wsClassify(loopMode, r.loop, r.rate)
	var points *[2]int
	switch {
	case whole:
		points = &[2]int{wsLoopMargin, wsLoopMargin + frames - wsSeamFade}
		frames += 2*wsLoopMargin - wsSeamFade
	case lp != nil:
		points = &[2]int{lp[0] + wsSeamFade, lp[1]}
	}
	// stage 2 keeps its own 48 kHz loop points (a whole-clip LtForward wave is padded and crossfaded into the file, see wsClassify): the points are
	// in the same unit (seconds of THIS file); loop_mode comes from waveLoopFields like everywhere else.
	mode, _ := waveLoopFields(nil, 0, loopMode)
	var loop any
	if points != nil {
		loop = []any{pyRound(float64(points[0])/wsOutRate, 6), pyRound(float64(points[1])/wsOutRate, 6)}
	}
	o := om("file", r.name, "dur", pyRound(float64(frames)/wsOutRate, 6), "loop", loop, "pitch", pyRound(wsOr1(basePitch), 3), "loop_mode", mode)
	if offset != nil && mode != "LtNone" {
		o.set("offset", offset)
	}
	return o
}

// wsRematrix converts interleaved int16 to `to` channels in float (units of 1/32768) with swresample's default matrix (center and surround at
// -3 dB, LFE dropped, no normalisation for float output; measured with ffmpeg 9.0: 6 -> 2: L = FL + .7071 FC + .7071 BL, R likewise;
// 6 -> 1: .7071 FL + .7071 FR + FC + .5 BL + .5 BR; 1 -> 2: .7071 each; 2 -> 1: .7071 each). Stage 1 differs: ffmpeg encoded from the s16 WAV
// straight to libopus (integer path, normalised matrix: stereo -> mono is the average, see b3Mono).
func wsRematrix(pcm []int16, from, to int) ([]float32, error) {
	n := len(pcm) / from
	out := make([]float32, n*to)
	const s = float32(1.0 / 32768)
	const c = 0.70710678118654752440
	f := func(i, ch int) float64 { return float64(pcm[i*from+ch]) }
	switch {
	case from == to:
		for i := range out {
			out[i] = float32(pcm[i]) * s
		}
	case from == 2 && to == 1:
		for i := 0; i < n; i++ {
			out[i] = float32(c*(f(i, 0)+f(i, 1))) * s
		}
	case from == 1 && to == 2:
		for i := 0; i < n; i++ {
			v := float32(f(i, 0)*c) * s
			out[2*i], out[2*i+1] = v, v
		}
	case from == 6 && to == 2:
		for i := 0; i < n; i++ {
			out[2*i] = float32(f(i, 0)+c*f(i, 2)+c*f(i, 4)) * s
			out[2*i+1] = float32(f(i, 1)+c*f(i, 2)+c*f(i, 5)) * s
		}
	case from == 6 && to == 1:
		for i := 0; i < n; i++ {
			out[i] = float32(c*f(i, 0)+c*f(i, 1)+f(i, 2)+0.5*f(i, 4)+0.5*f(i, 5)) * s
		}
	default:
		return nil, fmt.Errorf("%d -> %d channels: no rematrix", from, to)
	}
	return out, nil
}

// wsEncode2 is encode_stage2: 48 kHz, the channel count of the request, loop seams crossfaded, libopus.
func wsEncode2(dec *segDecode, rq *wsReq, r *wsRes) ([]byte, error) {
	pcm := dec.pcm
	if dec.rate != wsOutRate {
		pcm = resample.Int16(pcm, dec.ch, dec.rate, wsOutRate)
	}
	ch := rq.enc.ch
	x, err := wsRematrix(pcm, dec.ch, ch)
	if err != nil {
		return nil, err
	}
	fade := func(end, leadIn int) {
		for i := 0; i < wsSeamFade; i++ {
			g := (float64(i) + 0.5) / wsSeamFade
			a, c := math.Sqrt(1-g), math.Sqrt(g)
			for c2 := 0; c2 < ch; c2++ {
				k := (end-wsSeamFade+i)*ch + c2
				x[k] = float32(float64(x[k])*a + float64(x[(leadIn-wsSeamFade+i)*ch+c2])*c)
			}
		}
	}
	whole, lp := wsClassify(rq.loopMode, dec.loop, dec.rate)
	r.whole, r.loopOut = whole, lp
	switch {
	case whole:
		fade(len(x)/ch, wsSeamFade)
		body := x[wsSeamFade*ch:]
		m := wsLoopMargin * ch
		y := make([]float32, 0, len(body)+2*m)
		y = append(y, body[len(body)-m:]...)
		y = append(y, body...)
		y = append(y, body[:m]...)
		x = y
	case lp != nil:
		if lp[1] > len(x)/ch {
			return nil, fmt.Errorf("loop end %d beyond %d frames", lp[1], len(x)/ch)
		}
		fade(lp[1], lp[0]+wsSeamFade)
	}
	q := make([]int16, len(x))
	for i, v := range x {
		t := math.Round(float64(v) * 32768)
		switch {
		case t > 32767:
			t = 32767
		case t < -32768:
			t = -32768
		}
		q[i] = int16(t)
	}
	return opusenc.Encode(&opusenc.PCM{Rate: wsOutRate, Channels: ch, Samples: q}, opusenc.Options{Bitrate: rq.enc.kbps * 1000})
}

// ---- Control: the parameter part of a template compiled to a flat program of registers

type wsControl struct {
	g        *b3Graph
	init     []any
	ops      []any
	params   *omap
	deps     []map[string]bool
	memo     map[[2]string]int
	visiting map[[2]string]bool
	unknown  *counterMap
}

func newWsControl(g *b3Graph) *wsControl {
	return &wsControl{g: g, params: om(), memo: map[[2]string]int{}, visiting: map[[2]string]bool{}, unknown: newCounterMap()}
}

func (c *wsControl) reg(value float64, deps map[string]bool) int {
	c.init = append(c.init, pyRound(value, 6))
	if deps == nil {
		deps = map[string]bool{}
	}
	c.deps = append(c.deps, deps)
	return len(c.init) - 1
}

func (c *wsControl) param(name any) int {
	k := "null"
	if s, ok := name.(string); ok {
		k = s
	}
	if v, ok := c.params.get(k); ok {
		return v.(int)
	}
	r := c.reg(0.0, map[string]bool{k: true})
	c.params.set(k, r)
	return r
}

func (c *wsControl) op(kind string, inputs []int, extra ...any) int {
	deps := map[string]bool{}
	for _, i := range inputs {
		for d := range c.deps[i] {
			deps[d] = true
		}
	}
	out := c.reg(0.0, deps)
	row := []any{kind, out}
	for _, i := range inputs {
		row = append(row, i)
	}
	c.ops = append(c.ops, append(row, extra...))
	return out
}

func (c *wsControl) port(port string) int {
	if port == "" {
		return c.reg(0.0, nil)
	}
	src, ok := c.g.connTo[port]
	var key [2]string
	if ok {
		key, ok = c.g.label[src]
	}
	if !ok {
		return c.reg(wsFloat(c.g.portValue(port)), nil)
	}
	if r, ok := c.memo[key]; ok {
		return r
	}
	if c.visiting[key] { // a feedback wire reads the previous value
		r := c.reg(0.0, nil)
		c.memo[key] = r
		return r
	}
	c.visiting[key] = true
	r := c.output(key[0], key[1])
	delete(c.visiting, key)
	if _, ok := c.memo[key]; !ok {
		c.memo[key] = r
	}
	return c.memo[key]
}

func (c *wsControl) inputs(guid string, names ...string) []int {
	out := make([]int, len(names))
	for i, n := range names {
		out[i] = c.port(b3RefLower(c.g.inst[guid].f.get(n)))
	}
	return out
}

func (c *wsControl) output(owner, label string) int {
	in := c.g.inst[owner]
	kind := in.typ[strings.LastIndex(in.typ, ".")+1:]
	f := in.f
	str := func(k string) string { s, _ := f.get(k).(string); return s }
	switch kind {
	case "ReceiveEntry":
		return c.param(c.g.inst[b3RefLower(f.get("Source"))].f.get("Name"))
	case "PhysicsNode":
		return c.param("@" + label)
	case "ScaleClampNode":
		return c.op("scale", c.inputs(owner, "In", "InMin", "InMax", "OutMin", "OutMax"))
	case "SimpleTransformNode":
		return c.op(strings.ToLower(str("Operation")), c.inputs(owner, "X", "Y"))
	case "ParameterFilterLinearNode":
		return c.op("filter", c.inputs(owner, "In", "AttackSpeed", "ReleaseSpeed"))
	case "Crossfader2Node":
		k := "fade_in"
		if label == "CtrlOut1" {
			k = "fade_out"
		}
		return c.op(k, c.inputs(owner, "Ctrl"))
	case "MultiCrossfaderGroup":
		node := c.g.parent[owner]
		if label == "Amplitude" {
			ft := 0
			if str("FadeType") == "FtCosine" {
				ft = 1
			}
			in := c.inputs(node, "Control")
			return c.op("multi", in, b3Num(f.get("FadeBegin")), b3Num(f.get("FadeEnd")), b3Num(f.get("FadeAmplitude")), ft)
		}
		return c.port(b3RefLower(c.g.inst[node].f.get(label))) // Start, Stop: those of the node
	case "ConditionGroup":
		return c.op(strings.ToLower(str("Condition")), c.inputs(owner, "X", "Y"))
	case "DeltaGroup":
		value := c.inputs(owner, "In")
		previous := c.reg(0.0, nil)
		return c.op("delta", []int{value[0], previous})
	case "NumberGeneratorNode":
		return c.op("random", nil, b3Num(f.get("Min")), b3Num(f.get("Max")))
	case "DeMuxOutput":
		node := c.g.parent[owner]
		outs, _ := c.g.inst[node].f.get("Outputs").([]any)
		idx := -1
		for i, x := range outs {
			if strings.ToLower(string(x.(b3Ref))) == owner && idx < 0 {
				idx = i
			}
		}
		in := c.inputs(node, "Trigger", "Value")
		return c.op("demux", in, idx, len(outs))
	}
	c.unknown.add(kind + "." + label)
	return c.reg(0.0, nil)
}

// ---- audio paths, templates

type wsAudioPath struct {
	gains   []string
	emitter any
	lfe     bool
}

func wsAudioPaths(g *b3Graph, group string) []wsAudioPath {
	outPort := b3RefLower(g.inst[group].f.get("Output"))
	var paths []wsAudioPath
	var walk func(port string, gains []string, depth int)
	walk = func(port string, gains []string, depth int) {
		if depth > 16 {
			return
		}
		for _, target := range g.connFrom[port] {
			lb, ok := g.label[target]
			if !ok {
				continue
			}
			in := g.inst[lb[0]]
			kind := in.typ[strings.LastIndex(in.typ, ".")+1:]
			switch {
			case kind == "OutputEntry":
				so := g.inst[b3RefLower(in.f.get("Output"))]
				paths = append(paths, wsAudioPath{gains, b3EmitterOf(g.inst[b3RefLower(so.f.get("Emitter"))]), false})
			case kind == "OutputNode" && lb[1] == "Lfe":
				paths = append(paths, wsAudioPath{gains, b3EmitterOf(g.inst[b3RefLower(in.f.get("LfeSoundEmitter"))]), true})
			case kind == "MixerGroup":
				mixer := g.parent[lb[0]]
				walk(b3RefLower(g.inst[mixer].f.get("Out")), append(append([]string(nil), gains...), lb[0]), depth+1)
			case kind == "DelayNode":
			default:
				if _, ok := in.f.get("Out").(b3Ref); ok { // filters are in series; their cut-off is not applied
					walk(b3RefLower(in.f.get("Out")), gains, depth+1)
				}
			}
		}
	}
	walk(outPort, nil, 0)
	return paths
}

func wsWaveRef(e *b3Inst) (string, bool) {
	r, ok := e.f.get("Wave").(b3Ref)
	return string(r), ok
}

func wsWaveBase(ref string) string { // rsplit('/', 1)[0]
	if i := strings.LastIndex(ref, "/"); i >= 0 {
		return ref[:i]
	}
	return ref
}

// plainTemplate is plain_template: a sound template without controls.
func (w *wsRun) plainTemplate(tref string, enc wsEnc) (*omap, error) {
	in, part, _ := w.d.resolve(tref, "")
	if in == nil {
		return nil, fmt.Errorf("template %s not found", tref)
	}
	g := b3NewGraph(w.d, part)
	out := om("template", in.f.get("Name"), "loudness", b3Num(in.f.get("Loudness")))
	samplers := []any{}
	for _, gid := range g.order {
		gr := g.inst[gid]
		if gr.typ != "Audio.SamplerGroup" {
			continue
		}
		randomRange := func(k string) any {
			src, ok := g.connTo[b3RefLower(gr.f.get(k))]
			if !ok {
				return nil
			}
			lb, ok := g.label[src]
			if ok && g.inst[lb[0]].typ == "Audio.NumberGeneratorNode" {
				return []any{b3Num(g.inst[lb[0]].f.get("Min")), b3Num(g.inst[lb[0]].f.get("Max"))}
			}
			return nil
		}
		var waves []any
		wm, _ := gr.f.get("WaveMap").([]any)
		for _, m := range wm {
			e := g.inst[strings.ToLower(string(m.(b3Ref)))]
			ref, _ := wsWaveRef(e)
			if ent := w.wave2(wsWaveBase(ref), b3Num(e.f.get("BasePitch")), e.f.get("Loop"), randomRange("Offset"), enc); ent != nil {
				waves = append(waves, ent)
			}
		}
		paths := wsAudioPaths(g, gid)
		var emitter any
		if len(paths) > 0 {
			emitter = paths[0].emitter
		}
		samplers = append(samplers, om("random", gr.f.get("Random") == "x01", "waves", waves, "amp", g.portValue(b3RefLower(gr.f.get("Amplitude"))),
			"pitch", g.portValue(b3RefLower(gr.f.get("Pitch"))), "offset_range", randomRange("Offset"), "pitch_range", randomRange("Pitch"), "emitter", emitter))
	}
	out.set("samplers", samplers)
	return out, nil
}

func wsPyList(s []string) string {
	q := make([]string, len(s))
	for i, x := range s {
		q[i] = "'" + x + "'"
	}
	return "[" + strings.Join(q, ", ") + "]"
}

// neverSet: parameters no replay data can set: a sampler whose triggers hang on these alone never starts.
var wsNeverSet = map[string]bool{"SpringCompression": true, "InteriorCam": true, "IsFirstPerson": true, "Slip": true}

func (w *wsRun) compileEngine(tref string, enc wsEnc) (*omap, error) {
	in, part, _ := w.d.resolve(tref, "")
	if in == nil {
		return nil, fmt.Errorf("template %s not found", tref)
	}
	g := b3NewGraph(w.d, part)
	ctl := newWsControl(g)
	samplers := []any{}
	left := []any{}
	for _, gid := range g.order {
		gr := g.inst[gid]
		if gr.typ != "Audio.SamplerGroup" {
			continue
		}
		var nodeName any
		for _, id := range g.order {
			i := g.inst[id]
			if i.typ != "Audio.SamplerNode" {
				continue
			}
			gs, _ := i.f.get("Groups").([]any)
			hit := false
			for _, x := range gs {
				if r, ok := x.(b3Ref); ok && strings.ToLower(string(r)) == gid {
					hit = true
				}
			}
			if hit {
				nodeName = i.f.get("Name")
				break
			}
		}
		nn := "None"
		if s, ok := nodeName.(string); ok {
			nn = s
		}
		var waves []*b3Inst
		wm, _ := gr.f.get("WaveMap").([]any)
		for _, m := range wm {
			e := g.inst[strings.ToLower(string(m.(b3Ref)))]
			if r, ok := wsWaveRef(e); ok && r != "null" {
				waves = append(waves, e)
			}
		}
		if len(waves) == 0 {
			continue
		}
		trigger := ctl.port(b3RefLower(gr.f.get("Trigger")))
		release := ctl.port(b3RefLower(gr.f.get("Release")))
		var paths []wsAudioPath
		for _, p := range wsAudioPaths(g, gid) {
			if !p.lfe {
				paths = append(paths, p)
			}
		}
		if len(paths) == 0 {
			left = append(left, nn+": LFE only")
			continue
		}
		dp := ctl.deps[trigger]
		subset := true
		for d := range dp {
			subset = subset && wsNeverSet[d]
		}
		if len(dp) == 0 || subset {
			names := sortedStrKeys(dp)
			need := "nothing wired"
			if len(names) > 0 {
				need = wsPyList(names)
			}
			left = append(left, nn+": trigger needs "+need)
			continue
		}
		var entries []any
		for _, e := range waves {
			ref, _ := wsWaveRef(e)
			if ent := w.wave2(wsWaveBase(ref), b3Num(e.f.get("BasePitch")), e.f.get("Loop"), nil, enc); ent != nil {
				entries = append(entries, ent)
			}
		}
		pitch := ctl.port(b3RefLower(gr.f.get("Pitch")))
		amp := ctl.port(b3RefLower(gr.f.get("Amplitude")))
		offset := ctl.port(b3RefLower(gr.f.get("Offset")))
		gains := []any{}
		for _, m := range paths[0].gains {
			gains = append(gains, ctl.port(b3RefLower(g.inst[m].f.get("Amplitude"))))
		}
		samplers = append(samplers, om("name", nodeName, "random", gr.f.get("Random") == "x01", "waves", orEmpty(entries), "emitter", paths[0].emitter,
			"pitch", pitch, "amp", amp, "offset", offset, "trigger", trigger, "release", release, "gains", gains))
	}
	f := in.f
	return om("template", f.get("Name"), "loudness", b3Num(f.get("Loudness")), "master_pitch", b3Num(f.get("MasterPitch")), "doppler", b3Num(f.get("DopplerFactor")),
		"init", ctl.init, "ops", orEmpty(ctl.ops), "params", ctl.params, "samplers", samplers, "left_out", left, "unknown_nodes", ctl.unknown.omap()), nil
}

func orEmpty(l []any) []any {
	if l == nil {
		return []any{}
	}
	return l
}

// ---- the level: sound areas, placed fires

// wsSecondLast is ref.rsplit('/', 2)[1].
func wsSecondLast(ref string) string {
	p := strings.Split(ref, "/")
	if len(p) < 2 {
		return ref
	}
	return p[len(p)-2]
}

func (w *wsRun) stage2() (*omap, *omap, error) {
	d := w.d
	levelPart := "levels/" + strings.ToLower(w.sel.level[strings.LastIndex(w.sel.level, "/")+1:])
	if w.levelInsts == nil {
		js, doc, err := w.a.dbxFile(w.sel.level + ".dbx")
		if err != nil {
			return nil, nil, err
		}
		d.cache[levelPart] = d.parse(js)
		w.levelInsts = map[string]*sdNode{}
		for _, i := range doc.Tree[0].Children {
			if i.Tag == "instance" {
				w.levelInsts[strings.ToLower(i.Attrs["guid"])] = i
			}
		}
	}
	lv := d.load(levelPart)
	var levelData *b3Inst
	for _, g := range lv.order {
		if strings.HasSuffix(lv.inst[g].typ, "LevelData") {
			levelData = lv.inst[g]
			break
		}
	}
	if levelData == nil {
		return nil, nil, fmt.Errorf("%s: no LevelData", levelPart)
	}
	amb, _ := levelData.f.get("AmbientSounds").(b3Ref)
	asset, _, _ := d.resolve(string(amb), levelPart)
	if asset == nil {
		return nil, nil, fmt.Errorf("level AmbientSounds %s not found", amb)
	}
	bedEnc := wsEnc{wsKbpsBed, 2}
	globals := []any{}
	gl, _ := asset.f.get("GlobalAmbientSounds").([]any)
	for _, r := range gl {
		t, err := w.plainTemplate(string(r.(b3Ref)), bedEnc)
		if err != nil {
			return nil, nil, err
		}
		globals = append(globals, t)
	}
	beds, bigWorlds := om(), om()
	var areas []any
	for _, g := range lv.order {
		in := lv.inst[g]
		if in.typ != "GameSharedResources.SoundAreaEntityData" {
			continue
		}
		f := in.f
		sound, _ := f.get("Sound").(b3Ref)
		bed := wsSecondLast(string(sound))
		if !beds.has(bed) {
			t, err := w.plainTemplate(string(sound), bedEnc)
			if err != nil {
				return nil, nil, err
			}
			beds.set(bed, t)
		}
		bw, _ := f.get("BigWorld").([]any)
		var bwNames []any
		for _, x := range bw {
			bigWorlds.set(wsSecondLast(string(x.(b3Ref))), string(x.(b3Ref)))
			bwNames = append(bwNames, wsSecondLast(string(x.(b3Ref))))
		}
		geo, _ := f.get("Geometry").([]any)
		if len(geo) == 0 {
			return nil, nil, fmt.Errorf("sound area %s: no Geometry", g)
		}
		poly, height := wsPolygon(w.levelInsts, strings.ToLower(string(geo[0].(b3Ref))))
		areas = append(areas, om("type", f.get("AreaType"), "fade", b3Num(f.get("FadeWidth")), "min_y", b3Num(f.get("MinY")), "height", height, "polygon", poly,
			"bed", bed, "big_world", orEmpty(bwNames)))
	}
	worlds := om()
	for i, key := range bigWorlds.keys {
		ref := bigWorlds.vals[i].(string)
		found, part, _ := d.resolve(ref, "")
		if found == nil {
			return nil, nil, fmt.Errorf("big world %s not found", ref)
		}
		loaded := d.load(part)
		settings := []any{}
		ss, _ := found.f.get("Settings").([]any)
		for _, s := range ss {
			f := loaded.inst[strings.ToLower(string(s.(b3Ref)))].f
			sref, _ := f.get("Sound").(b3Ref)
			tin, tpart, _ := d.resolve(string(sref), "")
			if tin == nil {
				return nil, nil, fmt.Errorf("big world template %s not found", sref)
			}
			emitterKind := ""
			tp := d.load(tpart)
			for _, id := range tp.order {
				ty := tp.inst[id].typ
				if strings.Contains(ty, "Emitter") && ty != "Audio.SoundSource" {
					emitterKind = ty
					break
				}
			}
			if emitterKind == "" {
				return nil, nil, fmt.Errorf("%s: no emitter", tpart)
			}
			flat := strings.HasSuffix(emitterKind, "FlatEmitter")
			enc := wsEnc{wsKbpsWorld1, 1} // a cone emitter goes through a panner: one channel
			if flat {
				enc = wsEnc{wsKbpsWorld2, 2} // flat emitters stay stereo
			}
			pt, err := w.plainTemplate(string(sref), enc)
			if err != nil {
				return nil, nil, err
			}
			so := om("flat", flat, "min_delay", wsFloat(b3Num(f.get("MinDelayTimeInMinutes")))*60, "max_delay", wsFloat(b3Num(f.get("MaxDelayTimeInMinutes")))*60,
				"min_distance", b3Int(f.get("MinDistance")), "max_distance", b3Int(f.get("MaxDistance")))
			for k, key := range pt.keys {
				so.set(key, pt.vals[k])
			}
			settings = append(settings, so)
		}
		worlds.set(key, settings)
	}
	// Placed fires: GameEffectEntityData -> effect -> SoundEntityData -> fire_rumble, a looping template; CullDistance of the effect 300 m.
	positions := om()
	var posKeys []string
	pos := map[string][][]any{}
	for _, f := range w.placedFires(levelPart) {
		k := f.template
		if _, ok := pos[k]; !ok {
			posKeys = append(posKeys, k)
		}
		pos[k] = append(pos[k], f.position)
	}
	_ = positions
	placed := om()
	for _, ref := range posKeys {
		pt, err := w.plainTemplate(ref, wsEnc{wsKbpsWorld1, 1})
		if err != nil {
			return nil, nil, err
		}
		ps := []any{}
		for _, p := range pos[ref] {
			ps = append(ps, p)
		}
		po := om("positions", ps, "cull", 300.0)
		for k, key := range pt.keys {
			po.set(key, pt.vals[k])
		}
		placed.set(wsSecondLast(ref), po)
	}
	ambient := om("global_beds", globals, "beds", beds, "areas", orEmpty(areas), "big_world", worlds, "placed", placed)
	// Engines: EngineComponentData of each model; SimpleEngineSoundEffect when there is one, else SoundEffect.
	engines := om()
	for _, model := range w.sel.models {
		partition, ok := wsModelPartitions[model]
		if !ok {
			continue
		}
		p := d.load(partition)
		if p == nil {
			return nil, nil, fmt.Errorf("%s: no such partition", partition)
		}
		chosenRef, chosenSlot := "", ""
		for _, id := range p.order {
			in := p.inst[id]
			if !strings.HasSuffix(in.typ, "EngineComponentData") {
				continue
			}
			for _, slot := range []string{"SimpleEngineSoundEffect", "SoundEffect"} {
				if r, ok := in.f.get(slot).(b3Ref); ok && r != "" && r != "null" {
					if chosenRef == "" {
						chosenRef, chosenSlot = string(r), slot
					}
					break
				}
			}
		}
		if chosenRef == "" {
			w.problems = append(w.problems, model+": no engine sound")
			continue
		}
		ce, err := w.compileEngine(chosenRef, wsEnc{wsKbpsEngine, 1})
		if err != nil {
			return nil, nil, err
		}
		eo := om("slot", chosenSlot)
		for k, key := range ce.keys {
			eo.set(key, ce.vals[k])
		}
		engines.set(model, eo)
	}
	return ambient, engines, nil
}

// wsPolygon is the `polygon` of build_links: the Next chain of AreaGeometryEntityData from start (read with treeDump, the Transform of these
// instances is a float32 list that b3Value does not keep) -> ([[x, z]...], height).
func wsPolygon(insts map[string]*sdNode, start string) ([]any, any) {
	pts := []any{}
	var height any
	seen := map[string]bool{}
	cur := start
	for {
		inst, ok := insts[cur]
		if !ok || seen[cur] {
			break
		}
		seen[cur] = true
		data := treeDump(inst)
		if tr, ok := data["Transform"].([]any); ok && len(tr) >= 15 {
			x, _ := tr[12].(float64)
			z, _ := tr[14].(float64)
			pts = append(pts, []any{pyRound(x, 2), pyRound(z, 2)})
		}
		if h, ok := data["Height"]; ok {
			height = h
		}
		next := ""
		if v, ok := data["Next"]; ok {
			next = strings.ToLower(fmt.Sprint(v))
		}
		cur = next
	}
	return pts, height
}
