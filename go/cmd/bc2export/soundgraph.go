package main

// The sound graph pack (re:S2621, SP-01, SP-03, SP-09, SP-11, SP-12, SP-13 of the sound port):
// common/fx/sound-graphs.json, written by `bc2export audio --only fxrust` (buildFxRust calls graphCollect / graphBuild).
// Read from the dbx Audio.SoundTemplate instances; nothing is chosen by file name. The reference for the fields is
// the sound-system table (re:S2622: class / field / offset / meaning); every key below is the dbx field of that table.
//
// Naming rule: a PascalCase key is copied from the dbx field of the same name (value as the dbx has it: enum = its text, bool = true / false,
// float = shortest float32 decimal, int fields = integers); a snake_case key is derived by the exporter.
//
// FILE
//   { "version": 1, "notes": str, "counts": {...}, "sound_states": {...}, "templates": { <Name>: TEMPLATE, ... }, "vo_events": {...} }
//   vo_events: the Gameinfo VO trigger sets of the level, layout in soundgraph_vo.go.
//   key of templates = SoundTemplate.Name (the `template` key of the layer rows in the other packs, e.g. "Sound/Weapons/.../X_Fire").
//
// TEMPLATE (one Audio.SoundTemplate; the whole graph)
//   "name"                              str    SoundTemplate.Name
//   "ref"                               str    partition/guid of the instance in the archives
//   "partition"                         str    partition (case of the archive entry)
//   "used_by"                           [str]  who names it ("weapon <Name>", "effect <key>", "relation", "flyby", "animation <partition>", ...)
//   "loudness", "ai_loudness", "lfe_loudness", "dialog_loudness", "reverb_loudness"      float dB / AI scale (Loudness +0xa4 ...)
//   "obstruction_radius"                float  m (+0x20)
//   "doppler_factor"                    float  (+0x24)
//   "master_pitch"                      float  (+0x38), "master_min_distance" (+0x3c), "master_distance_slope" (+0x34)
//   "max_instance_count"                int    template MaxInstanceCount (+0xac)
//   "skip_duplicate_spawns"             bool   (+0xb8)
//   "prevent_duplicate_spawn_distance"  float  m (+0x2c), strict <, squared in the exe
//   "prevent_duplicate_spawn_frame_count" int  frames (+0x30)
//   "wire_count"                        int    number of value slots (+0xa0)
//   "roots"                             [ROOT] the EffectAsset roots that spawn it (empty = reached as a bare template: the original synthesises
//                                              a root with n = max_instance_count and reset = true). ROOT = {"effect": partition,
//                                              "root_max_instance_count": int, "root_reset_when_started": bool,
//                                              "entity_max_instance_count": int|null, "entity_reset_when_started": bool|null}
//                                              (EffectEntityData +0x90 / +0x9c of EffectAsset.Object; SoundEntityData naming the template)
//   "public_parameters", "public_events" [SGPARAM] SoundGraphParameter / SoundGraphEvent: {"type", "Name", "DefaultValue", "Id": uint32 (djb2-xor
//                                              hash of Name), "WireIndex": int}
//   "receive_node"                      NODE|null   the ReceiveNode: Entries = [{"type":"ReceiveEntry","Out": PORT, "Source": SGPARAM}]
//   "audio_connections"                 [[SourceId, TargetId]]  AudioConnections (audio wire of an out port -> audio wire of an in port)
//   "emitters"                          [EMITTER]   every emitter record; a node refers to one as {"emitter": index}
//   "source_emitters"                   [int]       SoundSource.Emitters, indexes into "emitters", in order (record i of the original's source)
//   "nodes"                             [NODE]      SoundTemplate.Nodes in array order (= evaluation order)
//
// NODE = {"type": class without "Audio." (SamplerNode, ScaleClampNode, DeMuxNode, ...), then every dbx field of the node (Name, ...)}.
//   A field holding a port is a PORT, an array of sub-objects (Groups, MixerGroups, Outputs, LfoGroups, CrossfaderGroups, Entries, ...) is a list of
//   objects built the same way ({"type": ..., fields}; inline complex values have no "type"). Skipped fields: EffectDescCachedIndex (-1),
//   MemoryReportGroup (tool only).
// PORT   = {"wire": int (WireIndex, -1 = unconnected), "value": float|null (UnconnectedValue), "kind": "audio"|"event"|"param"}
//   readPort: wire == -1 -> value; else the slot of that wire.
// SamplerWaveMapEntry (item of SamplerGroup.WaveMap) = {"type", "Wave": partition|null, "BasePitch": float, "Loop": "LtNone"|"LtForward"|"LtRelease"|
//   "LtInstantRelease"|..., "wave": partition (case of the archive), "file": "waves/<name>.opus" (relative to common/fx/), "dur": s (decoded),
//   "rate": Hz, "channels": int, "frames": int, "loop": [start, end] s | null (loop points of the wave, as the layer rows), "length_s": LengthInSeconds
//   of the WaveAsset (or null)}. Waves that failed to register have only "wave"/"file".
// SamplerGroup keys: Trigger, Release, Amplitude, Pitch, Offset, Delay, Wave, Finished, Output (PORTs), Random (bool), ChannelCount (int),
//   RandomOnDemandVariationCount (int), WaveMap [SamplerWaveMapEntry].
// EMITTER = {"type": "Cone"|"Flat"|"Lfe"|"Dialog", Gain, MinDistance, DistanceSlope, AttenuationType (text), HFDampingDistance, HFDampingAngle,
//   HFDampingObstruction, HFDampingOcclusion, Solo, + Cone: Position [x,y,z], Direction [x,y,z], OutsideVolume, OuterAngle, InnerAngle;
//   Flat: Angle, Bleed; Lfe: LfeLoudness; Dialog: DialogLoudness}
// OutputNode keys: Dialog, BypassHeadroom, Lfe (PORTs), ConnectTo ("GameMixMain"|"GameMixAlt"|"DirectOut" text), DialogSoundEmitter / LfeSoundEmitter
//   ({"emitter": i}|null), Entries [{"type":"OutputEntry","In": PORT, "Output": {"type":"SoundOutput","Emitter":{"emitter": i}, "Source": "source"}}].
//
// SOUND STATES (SP-09), "sound_states" = {"impaired_hearing_impulse_threshold": float, "scream_threshold": float, "states": [STATE], "hdr_settings": [HDR]}
//   STATE = {"Name", "LpCutoffFrequency" Hz, "SendLpCutoffFrequencyToVo" bool, "Duration" s, "FadeInTime" s, "FadeOutTime" s,
//            "BypassSound": template Name|null, "bypass_in_pack": bool (false for the menu music), "HdrSetting": index into hdr_settings|null}
//   HDR   = {"WindowAttackTime", "WindowReleaseTime", "WindowSize", "Headroom", "CompressFactor", "RmsAttackTime", "RmsReleaseTime",
//            "RmsSmoothFactor", "WindowMinBottom", "WindowMinTop"}
//   Source partition: Sound/SoundStates (Audio.SoundStateSettingsAsset).
//
// The layer rows of the other packs (impact-sounds.json, ...) also get the keys of SP-03 / SP-04 .. SP-08 / SP-11 / SP-12:
//   layer "gate": null | {"trigger": "Start"|"Stop"|<event>|"node"|"const", "param": "IsFirstPerson"|"IsUrban"|"IsForest"|...|"node"|"const",
//   "index": int, "outer": [{"param","index"}]}: the sampler is started by the DeMux output `index` of the public parameter `param`
//   (DeMux.Value is the ReceiveEntry of that parameter); "node" = the DeMux selector is a node output; "outer" = further DeMux hops above;
//   null = started by the Start event directly. Emitter keys: see b3EmitterOf. Template keys: obstruction_radius, reverb_loudness,
//   skip_duplicate_spawns, duplicate_distance, duplicate_frames.

import (
	"fmt"
	"math"
	"sort"
	"strings"
)

var sgIntFields = map[string]bool{"WireIndex": true, "WireCount": true, "MaxInstanceCount": true, "PreventDuplicateSpawnFrameCount": true,
	"RandomOnDemandVariationCount": true, "EffectDescCachedIndex": true}

var sgSkipFields = map[string]bool{"EffectDescCachedIndex": true, "MemoryReportGroup": true}

// ---- the gate of a sampler (SP-03)

type sgHop struct {
	param string
	index int
	in    int64 // wire of the DeMux Trigger input
}

// b3WireOf is the WireIndex of a port ref (-1 when unconnected or not a port).
func (g *b3Graph) wireOf(ref any) int64 {
	r := b3RefLower(ref)
	if r == "" || r == "null" {
		return -1
	}
	in := g.inst[r]
	if in == nil {
		return -1
	}
	if w, ok := b3Int(in.f.get("WireIndex")).(int64); ok {
		return w
	}
	return -1
}

// b3GateFn returns the function that gives the gate of a sampler group of the template tmpl (nil = Start without a DeMux).
func (g *b3Graph) gateFn(tmpl *b3Inst) func(group *b3Inst) any {
	names := map[int64]string{} // wire of a public parameter / event -> name
	for _, k := range []string{"PublicParameters", "PublicEvents"} {
		list, _ := tmpl.f.get(k).([]any)
		for _, x := range list {
			in := g.inst[b3RefLower(x)]
			if in == nil {
				continue
			}
			w, ok := b3Int(in.f.get("WireIndex")).(int64)
			name, _ := in.f.get("Name").(string)
			if ok {
				names[w] = name
			}
		}
	}
	recv := map[int64]string{} // slot written by a ReceiveEntry -> parameter name
	for _, guid := range g.order {
		in := g.inst[guid]
		if in.typ != "Audio.ReceiveEntry" {
			continue
		}
		out := g.wireOf(in.f.get("Out"))
		src := g.wireOf(in.f.get("Source"))
		if out >= 0 {
			if n, ok := names[src]; ok {
				recv[out] = n
			} else {
				recv[out] = fmt.Sprintf("w%d", src)
			}
		}
	}
	demux := map[int64]sgHop{} // DeMux output Trigger wire -> the hop
	for _, guid := range g.order {
		in := g.inst[guid]
		if in.typ != "Audio.DeMuxNode" {
			continue
		}
		val := g.wireOf(in.f.get("Value"))
		param := "const"
		if val >= 0 {
			param = "node"
			if n, ok := recv[val]; ok {
				param = n
			}
		}
		outs, _ := in.f.get("Outputs").([]any)
		for i, o := range outs {
			var trig any
			switch x := o.(type) {
			case b3Ref:
				if oi := g.inst[strings.ToLower(string(x))]; oi != nil {
					trig = oi.f.get("Trigger")
				}
			case *b3Obj:
				trig = x.get("Trigger")
			}
			if w := g.wireOf(trig); w >= 0 {
				demux[w] = sgHop{param, i, g.wireOf(in.f.get("Trigger"))}
			}
		}
	}
	return func(group *b3Inst) any {
		tw := g.wireOf(group.f.get("Trigger"))
		var hops []sgHop
		for len(hops) < 4 {
			h, ok := demux[tw]
			if !ok {
				break
			}
			hops = append(hops, h)
			tw = h.in
		}
		trigger := "const"
		if tw >= 0 {
			trigger = "node"
			if n, ok := recv[tw]; ok {
				trigger = n
			}
		}
		if len(hops) == 0 && trigger == "Start" {
			return nil
		}
		o := om("trigger", trigger)
		if len(hops) > 0 {
			o.set("param", hops[0].param)
			o.set("index", hops[0].index)
			if len(hops) > 1 {
				outer := []any{}
				for _, h := range hops[1:] {
					outer = append(outer, om("param", h.param, "index", h.index))
				}
				o.set("outer", outer)
			}
		}
		return o
	}
}

// ---- requests: which templates the pack holds

type sgReq struct {
	ref     string
	effects []string // canonical partitions of the effects that name it
	who     []string
}

type sgState struct {
	px    *projDbx
	reqs  map[string]*sgReq // lower-case ref -> request
	order []string
	stats sgStats
	vo    *omap // vo_events (soundgraph_vo.go)
}

type sgStats struct {
	templates, samplerNodes, groups, groupsWave                 int
	pitchWired, ampWired, offsetWired, delayWired, releaseWired int
	mixerGroups, mixerAmp03, mixerAmp05, mixerAmpWired          int
	multiPath, lfeGroups, lfeGated, outputNodes, outputEntries  int
	skipDup                                                     int
	nodes, connectTo, emitters, gates                           map[string]int
}

func addUnique(l []string, s string) []string {
	for _, x := range l {
		if x == s {
			return l
		}
	}
	return append(l, s)
}

// graphWant registers a template (ref = partition/guid) for the pack. effectPart = canonical partition of the effect that names it ("" = a bare template).
func (r *fxrustRun) graphWant(ref, effectPart, who string) {
	if ref == "" || ref == "null" {
		return
	}
	if r.sg == nil {
		r.sg = &sgState{px: newProjDbx(r.d), reqs: map[string]*sgReq{}}
	}
	key := fxLower(ref)
	rq := r.sg.reqs[key]
	if rq == nil {
		rq = &sgReq{ref: ref}
		r.sg.reqs[key] = rq
		r.sg.order = append(r.sg.order, key)
	}
	if effectPart != "" {
		rq.effects = addUnique(rq.effects, effectPart)
	}
	rq.who = addUnique(rq.who, who)
}

// graphCollect names every template the packs reach (fire sounds of the 46 weapons with their reflections, impact, fly-by, explosion and
// animation and soldier sounds, the bypass sounds of the sound states). Call after the relations / effects / projectile steps.
func (r *fxrustRun) graphCollect(walked []*fxrustWeapon, variantsOf map[string][]*fxrustWeapon) error {
	if r.sg == nil {
		r.sg = &sgState{px: newProjDbx(r.d), reqs: map[string]*sgReq{}}
	}
	// weapons: the whole FireSoundEffect (fire body and reflections)
	var all []*fxrustWeapon
	for _, w := range walked {
		all = append(all, w)
		all = append(all, variantsOf[w.id]...)
	}
	for _, w := range all {
		effect := fxRefOf(w.row.function.f.get("FireSoundEffect"))
		effPart := ""
		if effect != "" {
			effPart = r.canon(b3Dir(effect))
		}
		fd := r.d.fireData(w.row)
		for _, t := range fd.templates {
			r.graphWant(t.ref, effPart, "weapon "+w.name)
		}
	}
	for _, p := range sgSortedKeys(r.soundRefs) {
		r.graphWant(r.soundRefs[p], "", "impact sound")
	}
	for _, p := range sgSortedKeys(r.flybyRefs) {
		r.graphWant(r.flybyRefs[p], "", "fly-by")
	}
	if r.proj != nil {
		for _, p := range sgSortedKeys(r.proj.refs) {
			var who []string
			for w := range r.proj.use[p] {
				who = append(who, w)
			}
			sort.Strings(who)
			for _, w := range who {
				effPart := ""
				if strings.HasPrefix(w, "effect ") {
					effPart = r.effectKeys[strings.TrimPrefix(w, "effect ")]
				}
				r.graphWant(r.proj.refs[p], effPart, w)
			}
		}
	}
	if err := r.graphAnimRefs(); err != nil {
		return err
	}
	if err := r.graphStateRefs(); err != nil {
		return err
	}
	if err := r.gadgetSoundWants(all); err != nil {
		return err
	}
	if err := r.graphSoldierRefs(); err != nil {
		return err
	}
	if err := r.soldierSoundWants(); err != nil {
		return err
	}
	return r.levelSoundWants()
}

func sgSortedKeys(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// graphAnimRefs: the Sound of every AnimationSoundData row of the animation sound map (SP-13: the 3P / 1P animation sounds).
func (r *fxrustRun) graphAnimRefs() error {
	p := r.d.load("levels/mp_006cq/animationsoundmap")
	if p == nil {
		return fmt.Errorf("levels/mp_006cq/animationsoundmap.dbx: missing")
	}
	var walk func(v any)
	walk = func(v any) {
		switch x := v.(type) {
		case *b3Obj:
			if snd, ok := x.get("Sound").(b3Ref); ok && x.get("Animation") != nil {
				ref := string(snd)
				if ref != "null" && ref != "" {
					anim, _ := x.get("Animation").(b3Ref)
					r.graphWant(ref, "", "animation "+r.canon(b3Dir(string(anim))))
				}
				return
			}
			for _, k := range x.keys {
				walk(x.m[k])
			}
		case []any:
			for _, e := range x {
				walk(e)
			}
		}
	}
	for _, g := range p.order {
		walk(p.inst[g].f)
	}
	return nil
}

// graphStateRefs: the BypassSound templates of the sound states (the menu music is a streamed music template and stays out).
func (r *fxrustRun) graphStateRefs() error {
	p := r.sg.px.load("Sound/SoundStates")
	if p == nil {
		return fmt.Errorf("Sound/SoundStates.dbx: missing")
	}
	for _, g := range p.order {
		in := p.inst[g]
		if in.typ != "Audio.SoundState" {
			continue
		}
		ref := fxRefOf(in.f.get("BypassSound"))
		name, _ := in.f.get("Name").(string)
		if ref != "" && !strings.Contains(fxLower(ref), "/music/") {
			r.graphWant(ref, "", "sound state "+name)
		}
	}
	return nil
}

// graphSoldierRefs collects every template reference from DefaultSoldierSound.
func (r *fxrustRun) graphSoldierRefs() error {
	const partition = "Objects/Soldiers/Common/DefaultSoldierSound"
	p := r.sg.px.load(partition)
	if p == nil {
		return fmt.Errorf("%s.dbx: missing", partition)
	}
	for _, guid := range p.order {
		in := p.inst[guid]
		if in.typ != "GameSharedResources.SoldierSoundData" {
			continue
		}
		for _, field := range in.f.keys {
			r.graphWant(fxRefOf(in.f.get(field)), "", "SoldierSoundData."+field)
		}
		return nil
	}
	return fmt.Errorf("%s.dbx: SoldierSoundData missing", partition)
}

// ---- the pack

// graphPass1 registers the waves of every template (wantWave) so the wave decode knows them.
func (r *fxrustRun) graphPass1() error {
	for _, key := range r.sg.order {
		if _, _, err := r.sgTemplate(r.sg.reqs[key], nil, "waves/", false); err != nil {
			return err
		}
	}
	return nil
}

func (r *fxrustRun) graphTemplates(waves map[string]*fxrustWaveInfo) (*omap, error) {
	s := r.sg
	s.stats = sgStats{nodes: map[string]int{}, connectTo: map[string]int{}, emitters: map[string]int{}, gates: map[string]int{}}
	byName := map[string]*omap{}
	var names []string
	for _, key := range s.order {
		name, doc, err := r.sgTemplate(s.reqs[key], waves, "waves/", true)
		if err != nil {
			return nil, err
		}
		if _, dup := byName[name]; dup {
			r.problem("sound graph: two templates named %s", name)
			continue
		}
		byName[name] = doc
		names = append(names, name)
	}
	sort.Strings(names)
	templates := om()
	for _, n := range names {
		templates.set(n, byName[n])
	}
	return templates, nil
}

// graphBuild is sound-graphs.json.
func (r *fxrustRun) graphBuild(waves map[string]*fxrustWaveInfo) (fxrustFile, error) {
	templates, err := r.graphTemplates(waves)
	if err != nil {
		return fxrustFile{}, err
	}
	states, err := r.sgStates(templates)
	if err != nil {
		return fxrustFile{}, err
	}
	st := &r.sg.stats
	fmt.Printf("[sgraph] templates %d samplernodes %d groups %d (with wave %d) pitch wired %d amp wired %d offset wired %d delay wired %d release wired %d\n",
		len(templates.keys), st.samplerNodes, st.groups, st.groupsWave, st.pitchWired, st.ampWired, st.offsetWired, st.delayWired, st.releaseWired)
	fmt.Printf("[sgraph] mixer groups %d (amp const 0.3: %d, 0.5: %d, wired %d) multi-path groups %d lfe groups %d (behind IsFirstPerson[1]: %d) outputnodes %d entries %d skipDup %d\n",
		st.mixerGroups, st.mixerAmp03, st.mixerAmp05, st.mixerAmpWired, st.multiPath, st.lfeGroups, st.lfeGated, st.outputNodes, st.outputEntries, st.skipDup)
	fmt.Printf("[sgraph] nodes %v connectTo %v emitters %v gates %v\n", st.nodes, st.connectTo, st.emitters, st.gates)
	vo := r.sg.vo
	if vo == nil {
		vo = om()
	}
	f := fxrustJSON("sound-graphs.json", "dbx Audio.SoundTemplate graphs of every template the fx packs, the 46 weapons (fire body + reflections), the animation sound map, the sound states and Objects/Soldiers/Common/DefaultSoldierSound.dbx name; Sound/SoundStates.dbx; the level's Gameinfo VO trigger sets (Sound/VO_triggers/MP/*/VO_MP_*_Gameinfo.dbx, VO_Common / VO_EN entries)",
		om("version", 1, "notes", "Layout: see the comment at the top of bc2-exporter soundgraph.go. templates[Name] = the whole graph (nodes in evaluation order with every dbx field, ports as {wire, value, kind}, AudioConnections, emitters, sampler waves); sound_states = SoundStates.dbx; vo_events = the Gameinfo VO trigger sets (soundgraph_vo.go).",
			"counts", st.counts(len(templates.keys)), "sound_states", states, "templates", templates, "vo_events", vo))
	return f, nil
}

func (st *sgStats) counts(templates int) *omap {
	return om("templates", templates, "sampler_nodes", st.samplerNodes, "sampler_groups", st.groups, "sampler_groups_with_wave", st.groupsWave,
		"pitch_wired", st.pitchWired, "amplitude_wired", st.ampWired, "offset_wired", st.offsetWired, "delay_wired", st.delayWired, "release_wired", st.releaseWired,
		"mixer_groups", st.mixerGroups, "mixer_amplitude_const_0_3", st.mixerAmp03, "mixer_amplitude_const_0_5", st.mixerAmp05, "mixer_amplitude_wired", st.mixerAmpWired,
		"multi_path_groups", st.multiPath, "lfe_groups", st.lfeGroups, "lfe_groups_isfirstperson_1", st.lfeGated,
		"output_nodes", st.outputNodes, "output_entries", st.outputEntries, "skip_duplicate_spawns", st.skipDup,
		"nodes", sgCountMap(st.nodes), "connect_to", sgCountMap(st.connectTo), "emitters", sgCountMap(st.emitters), "gates", sgCountMap(st.gates))
}

func sgCountMap(m map[string]int) *omap {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	o := om()
	for _, k := range keys {
		o.set(k, m[k])
	}
	return o
}

// sgStates is the sound_states object.
func (r *fxrustRun) sgStates(templates *omap) (*omap, error) {
	p := r.sg.px.load("Sound/SoundStates")
	if p == nil {
		return nil, fmt.Errorf("Sound/SoundStates.dbx: missing")
	}
	var asset *b3Inst
	for _, g := range p.order {
		if p.inst[g].typ == "Audio.SoundStateSettingsAsset" {
			asset = p.inst[g]
			break
		}
	}
	if asset == nil {
		return nil, fmt.Errorf("Sound/SoundStates.dbx: no SoundStateSettingsAsset")
	}
	hdrIndex := map[string]int{}
	hdrs := []any{}
	hdrOf := func(guid string) int {
		if i, ok := hdrIndex[guid]; ok {
			return i
		}
		in := p.inst[guid]
		o := om()
		for _, k := range []string{"WindowAttackTime", "WindowReleaseTime", "WindowSize", "Headroom", "CompressFactor", "RmsAttackTime", "RmsReleaseTime", "RmsSmoothFactor", "WindowMinBottom", "WindowMinTop"} {
			o.set(k, fxNum(b3Num(in.f.get(k))))
		}
		hdrIndex[guid] = len(hdrs)
		hdrs = append(hdrs, o)
		return hdrIndex[guid]
	}
	states := []any{}
	list, _ := asset.f.get("SoundStates").([]any)
	for _, x := range list {
		st := p.inst[b3RefLower(x)]
		if st == nil || st.typ != "Audio.SoundState" {
			continue
		}
		var bypass any
		inPack := false
		if ref := fxRefOf(st.f.get("BypassSound")); ref != "" {
			bin, bpart := r.sg.px.resolve(ref, "")
			if bin != nil {
				bypass, _ = bin.f.get("Name").(string)
			} else {
				bypass = r.canon(b3Dir(ref))
			}
			inPack = templates.has(fmt.Sprint(bypass))
			_ = bpart
		}
		var hdr any
		if h := b3RefLower(st.f.get("HdrSetting")); h != "" && h != "null" && p.inst[h] != nil {
			hdr = hdrOf(h)
		}
		states = append(states, om("Name", st.f.get("Name"), "LpCutoffFrequency", fxNum(b3Num(st.f.get("LpCutoffFrequency"))),
			"SendLpCutoffFrequencyToVo", fxBool(st.f.get("SendLpCutoffFrequencyToVo")), "Duration", fxNum(b3Num(st.f.get("Duration"))),
			"FadeInTime", fxNum(b3Num(st.f.get("FadeInTime"))), "FadeOutTime", fxNum(b3Num(st.f.get("FadeOutTime"))),
			"BypassSound", bypass, "bypass_in_pack", inPack, "HdrSetting", hdr))
	}
	return om("impaired_hearing_impulse_threshold", fxNum(b3Num(asset.f.get("ImpairedHearingImpulseThreshold"))),
		"scream_threshold", fxNum(b3Num(asset.f.get("ScreamThreshold"))), "states", states, "hdr_settings", hdrs), nil
}

// ---- one template

type sgCtx struct {
	r        *fxrustRun
	p        *b3Part // the vector-keeping load
	waves    map[string]*fxrustWaveInfo
	prefix   string
	emitters []any
	emitIdx  map[string]int
	visiting map[string]bool
}

func sgFloat(f float64) any {
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return nil
	}
	return fxRound(f)
}

func (c *sgCtx) val(name string, v any) any {
	switch x := v.(type) {
	case nil:
		return nil
	case b3FI:
		if name == "Id" {
			return int64(uint32(x.i))
		}
		if sgIntFields[name] {
			return x.i
		}
		return sgFloat(x.f)
	case float64:
		if x == math.Trunc(x) && math.Abs(x) < 9e15 {
			return int64(x)
		}
		return sgFloat(x)
	case int64:
		return x
	case string:
		if x == "x01" {
			return true
		}
		if x == "x00" {
			return false
		}
		return x
	case b3Ref:
		return c.ref(string(x))
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = c.val(name, e)
		}
		return out
	case *b3Obj:
		o := om()
		for _, k := range x.keys {
			if sgSkipFields[k] {
				continue
			}
			o.set(k, c.val(k, x.m[k]))
		}
		return o
	}
	return nil
}

func sgShortType(typ string) string { return typ[strings.LastIndex(typ, ".")+1:] }

func (c *sgCtx) ref(s string) any {
	if s == "" || s == "null" {
		return nil
	}
	if strings.Contains(s, "/") {
		return c.r.canon(b3Dir(s))
	}
	guid := strings.ToLower(s)
	in := c.p.inst[guid]
	if in == nil {
		return nil
	}
	switch {
	case in.typ == "Audio.SoundNodePort":
		return c.port(in)
	case in.typ == "Audio.SoundSource":
		return "source"
	case strings.HasPrefix(in.typ, "Audio.SoundSource") && strings.HasSuffix(in.typ, "Emitter"):
		return om("emitter", c.emitter(guid, in))
	}
	if c.visiting[guid] {
		return om("cycle", guid)
	}
	c.visiting[guid] = true
	defer delete(c.visiting, guid)
	if in.typ == "Audio.SamplerWaveMapEntry" {
		return c.waveEntry(in)
	}
	return c.inst(in)
}

func (c *sgCtx) port(in *b3Inst) any {
	kind, _ := in.f.get("PortType").(string)
	kind = strings.ToLower(strings.TrimPrefix(kind, "Sgpt"))
	wire := int64(-1)
	if w, ok := b3Int(in.f.get("WireIndex")).(int64); ok {
		wire = w
	}
	var value any
	if u, ok := b3Num(in.f.get("UnconnectedValue")).(float64); ok {
		value = sgFloat(u)
	}
	return om("wire", wire, "value", value, "kind", kind)
}

func (c *sgCtx) emitter(guid string, in *b3Inst) int {
	if i, ok := c.emitIdx[guid]; ok {
		return i
	}
	i := len(c.emitters)
	c.emitIdx[guid] = i
	c.emitters = append(c.emitters, nil) // reserve (an emitter has no refs back, but keep the index stable)
	t := strings.ReplaceAll(strings.ReplaceAll(sgShortType(in.typ), "SoundSource", ""), "Emitter", "")
	o := om("type", t)
	for _, k := range in.f.keys {
		if sgSkipFields[k] || k == "Components" || k == "Enumeration" || k == "Name" {
			continue
		}
		o.set(k, c.val(k, in.f.m[k]))
	}
	c.emitters[i] = o
	return i
}

func (c *sgCtx) inst(in *b3Inst) *omap {
	o := om("type", sgShortType(in.typ))
	for _, k := range in.f.keys {
		if sgSkipFields[k] {
			continue
		}
		o.set(k, c.val(k, in.f.m[k]))
	}
	return o
}

func (c *sgCtx) waveEntry(in *b3Inst) *omap {
	o := om("type", "SamplerWaveMapEntry")
	ws, _ := in.f.get("Wave").(b3Ref)
	basePitch := b3Num(in.f.get("BasePitch"))
	loopType := in.f.get("Loop")
	o.set("BasePitch", c.val("BasePitch", in.f.get("BasePitch")))
	o.set("Loop", loopType)
	if ws == "" || ws == "null" {
		o.set("Wave", nil)
		return o
	}
	wave := string(ws)
	if i := strings.LastIndex(wave, "/"); i >= 0 {
		wave = wave[:i]
	}
	canon := c.r.canon(wave)
	o.set("Wave", canon)
	file := c.r.wantWave(wave)
	o.set("wave", canon)
	o.set("file", c.prefix+file)
	if c.waves != nil {
		if wi := c.waves[file]; wi != nil {
			_, loop := waveLoopFields(wi.loop, wi.rate, loopType)
			o.set("dur", pyRound(float64(wi.frames)/float64(wi.rate), 4))
			o.set("rate", wi.rate)
			o.set("channels", wi.ch)
			o.set("frames", wi.frames)
			o.set("loop", loop)
			var length any
			if wp := c.r.sg.px.load(wave); wp != nil {
				for _, g := range wp.order {
					if wp.inst[g].typ == "Audio.WaveAsset" {
						length = fxNum(b3Num(wp.inst[g].f.get("LengthInSeconds")))
						break
					}
				}
			}
			o.set("length_s", length)
		}
	}
	_ = basePitch
	return o
}

// sgTemplate returns (Name, the template object). final = false: only registers the waves.
func (r *fxrustRun) sgTemplate(rq *sgReq, waves map[string]*fxrustWaveInfo, prefix string, final bool) (string, *omap, error) {
	in, part := r.sg.px.resolve(rq.ref, "")
	if in == nil {
		return "", nil, fmt.Errorf("sound graph: template %s not found", rq.ref)
	}
	if in.typ != "Audio.SoundTemplate" {
		return "", nil, fmt.Errorf("sound graph: %s is a %s, not a SoundTemplate", rq.ref, in.typ)
	}
	p := r.sg.px.load(part)
	c := &sgCtx{r: r, p: p, waves: waves, prefix: prefix, emitIdx: map[string]int{}, visiting: map[string]bool{}}
	name, _ := in.f.get("Name").(string)
	f := in.f

	nodes := []any{}
	list, _ := f.get("Nodes").([]any)
	for _, x := range list {
		ni := p.inst[b3RefLower(x)]
		if ni == nil {
			return "", nil, fmt.Errorf("sound graph: %s: node %v does not resolve", name, x)
		}
		nodes = append(nodes, c.inst(ni))
	}
	if !final {
		return name, nil, nil
	}
	// the emitters of the source first, in order (record i of the original's source), then the ones only an output names
	srcEm := []any{}
	if ss := p.inst[b3RefLower(f.get("SoundSource"))]; ss != nil {
		el, _ := ss.f.get("Emitters").([]any)
		for _, x := range el {
			if ei := p.inst[b3RefLower(x)]; ei != nil {
				srcEm = append(srcEm, c.emitter(b3RefLower(x), ei))
			}
		}
	}
	// nodes were walked before the emitters: the table order is by first sight, source_emitters carries the order of the source
	params := []any{}
	if pl, ok := f.get("PublicParameters").([]any); ok {
		for _, x := range pl {
			params = append(params, c.val("", x))
		}
	}
	events := []any{}
	if pl, ok := f.get("PublicEvents").([]any); ok {
		for _, x := range pl {
			events = append(events, c.val("", x))
		}
	}
	var recv any
	if rn := p.inst[b3RefLower(f.get("ReceiveNode"))]; rn != nil {
		recv = c.inst(rn)
	}
	conns := []any{}
	if al, ok := f.get("AudioConnections").([]any); ok {
		for _, x := range al {
			if o, ok := x.(*b3Obj); ok {
				conns = append(conns, []any{c.val("SourceId", o.get("SourceId")), c.val("TargetId", o.get("TargetId"))})
			}
		}
	}
	roots := r.sgRoots(rq, part)
	doc := om("name", name, "ref", rq.ref, "partition", r.canon(part), "used_by", anyStrings(rq.who),
		"loudness", fxNum(b3Num(f.get("Loudness"))), "ai_loudness", fxNum(b3Num(f.get("AILoudness"))), "lfe_loudness", fxNum(b3Num(f.get("LfeLoudness"))),
		"dialog_loudness", fxNum(b3Num(f.get("DialogLoudness"))), "reverb_loudness", fxNum(b3Num(f.get("ReverbLoudness"))),
		"obstruction_radius", fxNum(b3Num(f.get("ObstructionRadius"))), "doppler_factor", fxNum(b3Num(f.get("DopplerFactor"))),
		"master_pitch", fxNum(b3Num(f.get("MasterPitch"))), "master_min_distance", fxNum(b3Num(f.get("MasterMinDistance"))),
		"master_distance_slope", fxNum(b3Num(f.get("MasterDistanceSlope"))), "max_instance_count", fxInt(f.get("MaxInstanceCount")),
		"skip_duplicate_spawns", fxBool(f.get("SkipDuplicateSpawns")), "prevent_duplicate_spawn_distance", fxNum(b3Num(f.get("PreventDuplicateSpawnDistance"))),
		"prevent_duplicate_spawn_frame_count", fxInt(f.get("PreventDuplicateSpawnFrameCount")), "wire_count", fxInt(f.get("WireCount")),
		"roots", roots, "public_parameters", params, "public_events", events, "receive_node", recv, "audio_connections", conns,
		"emitters", c.emitters, "source_emitters", srcEm, "nodes", nodes)
	r.sgCount(in, part)
	return name, doc, nil
}

// sgRoots finds the EffectAsset roots that name the template.
func (r *fxrustRun) sgRoots(rq *sgReq, tmplPart string) []any {
	out := []any{}
	for _, ep := range rq.effects {
		p := r.sg.px.load(ep)
		if p == nil {
			continue
		}
		var root *b3Inst
		for _, g := range p.order {
			if p.inst[g].typ == "Entity.EffectAsset" {
				root = p.inst[b3RefLower(p.inst[g].f.get("Object"))]
				break
			}
		}
		if root == nil {
			continue
		}
		o := om("effect", ep, "root_max_instance_count", fxInt(root.f.get("MaxInstanceCount")), "root_reset_when_started", fxBool(root.f.get("ResetInstanceWhenStarted")),
			"entity_max_instance_count", nil, "entity_reset_when_started", nil)
		for _, g := range p.order {
			e := p.inst[g]
			if e.typ != "Audio.SoundEntityData" {
				continue
			}
			tr := fxRefOf(e.f.get("SoundTemplate"))
			if tr != "" && fxLower(b3Dir(tr)) == fxLower(tmplPart) {
				o.set("entity_max_instance_count", fxInt(e.f.get("MaxInstanceCount")))
				o.set("entity_reset_when_started", fxBool(e.f.get("ResetInstanceWhenStarted")))
				break
			}
		}
		out = append(out, o)
	}
	return out
}

// sgCount adds the template to the counts of re:S2623.
func (r *fxrustRun) sgCount(tmpl *b3Inst, part string) {
	st := &r.sg.stats
	g := b3NewGraph(r.d, part)
	gate := g.gateFn(tmpl)
	st.templates++
	if b3Truthy(tmpl.f.get("SkipDuplicateSpawns")) && tmpl.f.get("SkipDuplicateSpawns") == "x01" {
		st.skipDup++
	}
	wired := func(group *b3Inst, k string) bool { return g.wireOf(group.f.get(k)) >= 0 }
	nl, _ := tmpl.f.get("Nodes").([]any)
	for _, x := range nl {
		n := g.inst[b3RefLower(x)]
		if n == nil {
			continue
		}
		st.nodes[sgShortType(n.typ)]++
		switch n.typ {
		case "Audio.SamplerNode":
			st.samplerNodes++
			gl, _ := n.f.get("Groups").([]any)
			for _, gx := range gl {
				gid := b3RefLower(gx)
				gr := g.inst[gid]
				if gr == nil {
					continue
				}
				st.groups++
				hasWave := false
				isLfe := false
				wm, _ := gr.f.get("WaveMap").([]any)
				for _, m := range wm {
					e := g.inst[b3RefLower(m)]
					if e == nil {
						continue
					}
					if w, ok := e.f.get("Wave").(b3Ref); ok && string(w) != "null" {
						hasWave = true
						if b3RoleOf(b3Dir(string(w))) == "lfe" {
							isLfe = true
						}
					}
				}
				if !hasWave {
					continue
				}
				st.groupsWave++
				for _, pk := range []struct {
					k string
					c *int
				}{{"Pitch", &st.pitchWired}, {"Amplitude", &st.ampWired}, {"Offset", &st.offsetWired}, {"Delay", &st.delayWired}, {"Release", &st.releaseWired}} {
					if wired(gr, pk.k) {
						*pk.c++
					}
				}
				if len(g.samplerPaths(gid)) >= 2 {
					st.multiPath++
				}
				gt := gate(gr)
				if o, ok := gt.(*omap); ok {
					param, _ := o.get("param")
					idx, _ := o.get("index")
					tr, _ := o.get("trigger")
					key := fmt.Sprintf("%v[%v]", param, idx)
					if param == nil {
						key = fmt.Sprint("event ", tr)
					}
					st.gates[key]++
					if isLfe && param == "IsFirstPerson" && idx == 1 {
						st.lfeGated++
					}
				} else {
					st.gates["Start"]++
				}
				if isLfe {
					st.lfeGroups++
				}
			}
		case "Audio.MixerNode":
			ml, _ := n.f.get("MixerGroups").([]any)
			for _, mx := range ml {
				mg := g.inst[b3RefLower(mx)]
				if mg == nil {
					continue
				}
				st.mixerGroups++
				if g.wireOf(mg.f.get("Amplitude")) >= 0 {
					st.mixerAmpWired++
					continue
				}
				if pi := g.inst[b3RefLower(mg.f.get("Amplitude"))]; pi != nil {
					u, _ := b3Num(pi.f.get("UnconnectedValue")).(float64)
					switch {
					case math.Abs(u-0.3) < 1e-6:
						st.mixerAmp03++
					case math.Abs(u-0.5) < 1e-6:
						st.mixerAmp05++
					}
				}
			}
		case "Audio.OutputNode":
			st.outputNodes++
			ct, _ := n.f.get("ConnectTo").(string)
			st.connectTo[ct]++
			el, _ := n.f.get("Entries").([]any)
			st.outputEntries += len(el)
		}
	}
	if ss := g.inst[b3RefLower(tmpl.f.get("SoundSource"))]; ss != nil {
		el, _ := ss.f.get("Emitters").([]any)
		for _, x := range el {
			if e := g.inst[b3RefLower(x)]; e != nil {
				st.emitters[sgShortType(e.typ)]++
			}
		}
	}
}

// sgGated adds the SP-03 keys to a layer row: gate {param, index [, outer]} only when a DeMux branch gates the sampler (absent = no gate),
// and trigger when the sampler is not started by the Start event.
func sgGated(gate any, row *omap) *omap {
	g, ok := gate.(*omap)
	if !ok {
		return row
	}
	if p, ok := g.get("param"); ok {
		idx, _ := g.get("index")
		ge := om("param", p, "index", idx)
		if outer, ok := g.get("outer"); ok {
			ge.set("outer", outer)
		}
		row.set("gate", ge)
	}
	if t, _ := g.get("trigger"); t != "Start" {
		row.set("trigger", t)
	}
	return row
}
