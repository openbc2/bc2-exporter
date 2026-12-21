package main

// The world sounds (port of the earlier browser prototype): <map>/world/sounds/*.opus + <map>/world/sounds.json (+ PROVENANCE-sounds.md
// next to them). Weapon fire layers (close / far / lfe), explosions, tank guns (stage 1, mono 64k) and ambient + vehicle engines (stage 2,
// files named s2__*, see audioworld2.go), straight from the game archives.
//
// Chain (nothing chosen by file name, see build_sounds.py): SoldierWeaponData (Name = key) -> WeaponFiring -> PrimaryFire -> FireSoundEffect
// -> EffectEntityData -> SoundEntityData -> SoundTemplate -> sampler graph (crossfaders weighted by the ScaleClamp of the physics Distance,
// emitter of the output entry) -> SamplerWaveMapEntry -> Wave. Only the role of a wave comes from its name (close / far / lfe).
// The dbx helpers are those of audioweaponextra.go (b3*).
//
// What the Python read from the replay (arica_24min.json) is frozen in audioworld_table.go (wsSelections, keyed by map id): the weapon keys, the
// u12 -> key table, the level and the vehicle models. Everything else is derived from the archives.
//
// Opus: ffmpeg -ac 1 -c:a libopus -b:a 64k of the WAV (stage 1; stereo averaged, as b3Mono) and, for stage 2, ffmpeg -ac N -ar 48000 -> f32 ->
// seam crossfades -> libopus at 96k (beds, stereo) / 64k (engines, mono) / 64k stereo or 48k mono (world sounds); the channel conversion is
// swresample's default rematrix (see wsRematrix). The sources are decoded in memory; EA-XAS ones are pinned by WAV bytes + sha256, EALayer3
// ones by channels + rate + frames (audioworld_pins.go; BC2_WS_PINGEN=<file> writes a new pin table instead of checking).

import (
	"fmt"
	"math"
	"runtime"
	"sort"
	"strings"
	"sync"

	"bc2export/internal/opusenc"
)

func init() {
	registerAudioPack(audioPack{name: "world-sounds", dir: "<map>/world/sounds", build: buildWorldSounds,
		srcOf: func(f string) string {
			f = strings.TrimPrefix(f, "s2__")
			return "Sound/" + strings.ReplaceAll(strings.TrimSuffix(f, ".opus"), "__", "/") + ".wav"
		}})
}

const (
	wsKbps1       = 64
	wsKbpsBed     = 96
	wsKbpsEngine  = 64
	wsKbpsWorld2  = 64
	wsKbpsWorld1  = 48
	wsOutRate     = 48000
	wsLoopMargin  = 5760
	wsSeamFade    = 480
	wsPrefixStage = "s2__"
)

// Explosion kinds of the replay and the weapon whose projectile chain gives their template (build_sounds.py EXPLOSION_SOURCES).
var wsExplosionSources = []struct {
	kind    string
	sources []string
}{
	{"small", []string{"HG-2", "RPG7", "M2CG", "40mmgl"}},
	{"big", []string{"DTN-4", "ATM-00"}},
	{"mortar", []string{"MRTR-5"}},
}

// Tank firings with a fire sound: the 120 mm cannons, the driver's coax MG (t90_coax_firing / tank_coax_firing: FireSoundEffect FiringPort_SmallArms_Fire_Sound,
// LoopingFireSound 1), the smoke launcher's sound-only weapon (smoke_launcher_sfx_Firing: Smoke_Launcher_Fire_Sound; the six launcher firings carry no sound) and the
// gunner's remote roof HMG (T90_hmg_Firing: RU_HMG_KORD_Fire_Sound, M1A2_hmg_Firing: US_HMG_M2HB_Fire_Sound; LoopingFireSound 1).
var wsTankFirings = []string{"Objects/Vehicles/Land/M1A2/M1A2_Firing", "Objects/Vehicles/Land/T90/T90_Firing", "Objects/Vehicles/Common/t90_coax_firing",
	"Objects/Vehicles/Common/tank_coax_firing", "Objects/Vehicles/Common/smoke_launcher_sfx_Firing", "Objects/Vehicles/Land/T90/T90_hmg_Firing", "Objects/Vehicles/Land/M1A2/M1A2_hmg_Firing"}

// Vehicle horns (an earlier research report of the browser prototype): the horn is a driver weapon whose WeaponFiringData carries the FireSoundEffect
// (Sound/Vehicles/Land/Horns/<X>_Horn, one Start-triggered sampler + a Delay / HighPassIir2 branch). Optional rows: a map whose dbx lacks a firing (Arica has the quad and
// Humvee ones; Cobra / Vodnik / Truck only on oasis) or its template is skipped, not an error. The M151A1 horn is inline in its vehicle partition (not listed).
var wsHornFirings = []string{"Objects/Vehicles/Common/Horn_Quadbike_Firing", "Objects/Vehicles/Common/Horn_Humvee_Firing", "Objects/Vehicles/Common/Horn_Cobra_Firing",
	"Objects/Vehicles/Common/Horn_Vodnik_Firing", "Objects/Vehicles/Common/Horn_Truck_Firing"}

var wsModelPartitions = map[string]string{"quadbike": "Objects/Vehicles/Land/QuadBike/QuadBike", "t90": "Objects/Vehicles/Land/T90/T90",
	"m1a2": "Objects/Vehicles/Land/M1A2/M1A2", "uav_helicopter": "Objects/Vehicles/Air/UAV/UAV"}

// wsEnc is how a stage-2 wave is encoded.
type wsEnc struct{ kbps, ch int }

// wsReq is one wave the assembly asked for (key: stage + lower-case wave ref).
type wsReq struct {
	ref      string // Sound/.../X_Wave
	stage    int
	enc      wsEnc
	loopMode any
}

// wsRes is a decoded + encoded wave.
type wsRes struct {
	name             string
	rel              string // below sound/wav/ (Sound/...wav)
	rate, ch, frames int
	loop             *[2]int
	gain             float64
	opus             []byte
	srcSha           string
	codec            string
	whole            bool
	loopOut          *[2]int // stage 2: loop in 48 kHz frames
}

type wsRun struct {
	a          *audioCtx
	d          *b3Dbx
	sel        wsMapSel
	collecting bool
	reqs       map[string]*wsReq
	order      []string
	res        map[string]*wsRes
	problems   []string
	files1     map[string]bool
	files2     map[string]bool
	levelInsts map[string]*sdNode // the level instances by guid (stage 2)
}

func wsKey(stage int, ref string) string { return fmt.Sprint(stage, "|", strings.ToLower(ref)) }

func (w *wsRun) request(stage int, ref string, enc wsEnc, loopMode any) {
	k := wsKey(stage, ref)
	if _, ok := w.reqs[k]; !ok {
		w.order = append(w.order, k)
	}
	w.reqs[k] = &wsReq{ref, stage, enc, loopMode} // a later call replaces the spec, as `files[name] = ...` does
}

// wave1 is wave_entry of stage 1: nil when the wave is not in the sound index.
func (w *wsRun) wave1(ref string, basePitch, loopMode, offset any) *omap {
	if w.collecting {
		w.request(1, ref, wsEnc{wsKbps1, 1}, nil)
		return om()
	}
	r := w.res[wsKey(1, ref)]
	if r == nil {
		return nil
	}
	w.files1[r.name] = true
	mode, loop := waveLoopFields(r.loop, r.rate, loopMode)
	o := om("loop_mode", mode, "file", r.name, "dur", pyRound(float64(r.frames)/float64(r.rate), 3), "loop", loop, "pitch", pyRound(wsOr1(basePitch), 3), "gain", r.gain)
	if offset != nil {
		o.set("offset", offset)
	}
	return o
}

func wsOr1(x any) float64 {
	if f := wsFloat(x); f != 0 {
		return f
	}
	return 1.0
}

// wsFloat is float(x) of a dbx value (0 for None).
func wsFloat(x any) float64 {
	switch v := x.(type) {
	case float64:
		return v
	case int64:
		return float64(v)
	case int:
		return float64(v)
	case b3FI:
		return v.f
	}
	return 0
}

type wsOut struct {
	json   []byte
	opus   map[string][]byte
	srcOf  map[string]*wsRes // opus name -> result
	names1 []string
	names2 []string
}

// assemble is main() + stage2() of build_sounds.py without the encoding: it runs twice, first collecting the wave requests, then with the decoded waves.
func (w *wsRun) assemble() (*omap, error) {
	d := w.d
	rows := d.weaponRows()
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
			for _, wv := range s.waves {
				e := w.wave1(wv.wave, wv.basePitch, wv.loopMode, s.offset)
				if e == nil {
					continue
				}
				waves = append(waves, e)
			}
			if len(waves) > 0 {
				layers = append(layers, om("role", s.role, "random", s.random, "pitch", s.pitch, "amp", s.amp, "delay", s.delay, "delay_ramp", s.delayRamp,
					"amp_ramp", s.ampRamp, "paths", s.paths, "waves", waves))
			}
		}
		o := om("template", an.name, "loudness", an.loudness, "max_instances", an.maxInst, "master_pitch", an.masterPitch, "doppler", an.doppler, "params", an.params, "layers", layers)
		templateCache[tref] = o
		return o, nil
	}
	chainOf := func(c []string) string {
		if len(c) > 5 {
			c = c[len(c)-5:]
		}
		return strings.Join(c, " < ")
	}
	weapons := om()
	for _, key := range w.sel.weapons {
		found := rows[key]
		if len(found) == 0 {
			w.problems = append(w.problems, key+": no SoldierWeaponData")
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
			vals[k] = variant{fd, r}
		}
		if len(vkeys) > 1 {
			w.problems = append(w.problems, fmt.Sprintf("%s: %d differing fire definitions among %d instances; the first is used", key, len(vkeys), len(found)))
		}
		v := vals[vkeys[0]]
		var tmpl []b3Tmpl
		for _, t := range v.fd.templates {
			if !strings.Contains(t.ref, "eflection") {
				tmpl = append(tmpl, t)
			}
		}
		if len(tmpl) == 0 {
			w.problems = append(w.problems, key+": no fire sound template ("+v.row.file+")")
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
		to, err := templateOut(tmpl[0].ref)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", key, err)
		}
		wo := om("rof", v.fd.rof, "logic", v.fd.logic, "mode", mode, "rounds", v.fd.rounds, "looping", v.fd.looping, "chain", chainOf(tmpl[0].chain), "source", v.row.file)
		for i, k := range to.keys {
			wo.set(k, to.vals[i])
		}
		weapons.set(key, wo)
	}
	// Explosions: the template of the explosion effect in the projectile chain of each source weapon.
	explosions := om()
	for _, ex := range wsExplosionSources {
		var foundOrder []string
		foundFor := map[string][]string{}
		for _, key := range ex.sources {
			rr := rows[key]
			if len(rr) == 0 {
				return nil, fmt.Errorf("explosion source %s: no SoldierWeaponData", key)
			}
			row := rr[0]
			shot, _ := row.function.f.get("Shot").(*b3Obj)
			var proj string
			if shot != nil {
				if r, ok := shot.get("ProjectileData").(b3Ref); ok {
					proj = string(r)
				}
			}
			for _, t := range d.findTemplates(proj, row.fpart) {
				if strings.Contains(strings.ToLower(t.ref), "/explosions/close/explosion_") {
					if _, ok := foundFor[t.ref]; !ok {
						foundOrder = append(foundOrder, t.ref)
					}
					foundFor[t.ref] = append(foundFor[t.ref], key)
				}
			}
		}
		if len(foundOrder) == 0 {
			w.problems = append(w.problems, fmt.Sprintf("explosion %s: no Explosions/Close template in the chains of %v", ex.kind, ex.sources))
			continue
		}
		tref := foundOrder[0]
		for _, t := range foundOrder {
			if len(foundFor[t]) > len(foundFor[tref]) {
				tref = t
			}
		}
		to, err := templateOut(tref)
		if err != nil {
			return nil, err
		}
		eo := om("sources", anyStrings(foundFor[tref]))
		for i, k := range to.keys {
			eo.set(k, to.vals[i])
		}
		explosions.set(ex.kind, eo)
	}
	guns := om()
	gunFirings := append(append([]string{}, wsTankFirings...), wsHornFirings...)
	for gi, firing := range gunFirings {
		optional := gi >= len(wsTankFirings) // a horn row the map lacks is skipped
		p := d.load(firing)
		if p == nil {
			if optional {
				continue
			}
			return nil, fmt.Errorf("%s: no such partition", firing)
		}
		for _, g := range p.order {
			in := p.inst[g]
			if !strings.HasSuffix(in.typ, "FiringFunctionData") {
				continue
			}
			f := in.f
			logic, _ := f.get("FireLogic").(*b3Obj)
			if logic == nil {
				logic = &b3Obj{m: map[string]any{}}
			}
			fse, _ := f.get("FireSoundEffect").(b3Ref)
			var tmpl []b3Tmpl
			for _, t := range d.findTemplates(string(fse), firing) {
				if !strings.Contains(t.ref, "eflection") {
					tmpl = append(tmpl, t)
				}
			}
			var proj string
			if shot, _ := f.get("Shot").(*b3Obj); shot != nil {
				if r, ok := shot.get("ProjectileData").(b3Ref); ok {
					proj = string(r)
				}
			}
			var shotTemplates []string
			for _, t := range d.findTemplates(proj, firing) {
				if strings.Contains(strings.ToLower(t.ref), "/explosions/close/explosion_") {
					shotTemplates = append(shotTemplates, t.ref)
				}
			}
			if len(tmpl) == 0 {
				if optional {
					w.problems = append(w.problems, fmt.Sprintf("%s: no fire sound template (horn row skipped)", firing))
					continue
				}
				return nil, fmt.Errorf("%s: no fire sound template", firing)
			}
			var explosion any
			if len(shotTemplates) > 0 {
				eo, err := templateOut(shotTemplates[0])
				if err != nil {
					return nil, err
				}
				explosion, _ = eo.get("template")
			}
			to, err := templateOut(tmpl[0].ref)
			if err != nil {
				return nil, err
			}
			go1 := om("rof", b3Num(logic.get("RateOfFire")), "reload", b3Num(logic.get("ReloadTime")), "logic", logic.get("FireLogicType"), "looping", f.get("LoopingFireSound") == "x01", "chain", chainOf(tmpl[0].chain), "explosion", explosion)
			for i, k := range to.keys {
				go1.set(k, to.vals[i])
			}
			guns.set(firing[strings.LastIndex(firing, "/")+1:], go1)
		}
	}
	// The tank smoke launcher's burst (smoke_launcher_Firing: no fire sound; its MissileGrenade's ExplosionEntityData -> DetonationEffect FX_SmokeGrenade_L ->
	// Explosion_Smoke_Grenade): explosions.tank_smoke, the same shape as the replay kinds above.
	if err := func() error {
		const firing = "Objects/Vehicles/Common/smoke_launcher_Firing"
		p := d.load(firing)
		if p == nil {
			return fmt.Errorf("%s: no such partition", firing)
		}
		for _, g := range p.order {
			in := p.inst[g]
			if !strings.HasSuffix(in.typ, "FiringFunctionData") {
				continue
			}
			var proj string
			if shot, _ := in.f.get("Shot").(*b3Obj); shot != nil {
				if r, ok := shot.get("ProjectileData").(b3Ref); ok {
					proj = string(r)
				}
			}
			for _, t := range d.findTemplates(proj, firing) {
				if strings.Contains(strings.ToLower(t.ref), "/explosions/close/explosion_") {
					to, err := templateOut(t.ref)
					if err != nil {
						return err
					}
					eo := om("sources", []any{firing[strings.LastIndex(firing, "/")+1:]}, "chain", chainOf(t.chain))
					for i, k := range to.keys {
						eo.set(k, to.vals[i])
					}
					explosions.set("tank_smoke", eo)
					return nil
				}
			}
		}
		return fmt.Errorf("%s: no Explosions/Close template in the projectile chain", firing)
	}(); err != nil {
		return nil, err
	}
	ambient, engines, err := w.stage2()
	if err != nil {
		return nil, err
	}
	meta := om("version", 2, "source", w.sel.source, "opus_kbps", wsKbps1, "weapons", weapons, "explosions", explosions, "guns", guns)
	meta.set("sizes", w.sizes(w.files1))
	meta.set("ambient", ambient)
	meta.set("engines", engines)
	turrets, err := w.turretSounds() // audioworld_turret.go
	if err != nil {
		return nil, err
	}
	meta.set("turrets", turrets)
	meta.set("sizes_stage2", w.sizes(w.files2))
	return meta, nil
}

func (w *wsRun) sizes(files map[string]bool) *omap {
	names := make([]string, 0, len(files))
	for n := range files {
		names = append(names, n)
	}
	sort.Strings(names)
	o := om()
	for _, n := range names {
		size := 0
		if !w.collecting {
			for _, r := range w.res {
				if r.name == n {
					size = len(r.opus)
					break
				}
			}
		}
		o.set(n, size)
	}
	return o
}

// wsOpusName is the file name of a wave: its path below sound/wav/Sound/ with / -> __ (s2__ prefix for stage 2).
func wsOpusName(wav string, stage int) string {
	tail := wav
	if i := strings.Index(tail, "sound/wav/Sound/"); i >= 0 {
		tail = tail[i+len("sound/wav/Sound/"):]
	}
	n := strings.ReplaceAll(strings.TrimSuffix(tail, ".wav"), "/", "__") + ".opus"
	if stage == 2 {
		n = wsPrefixStage + n
	}
	return n
}

func buildWorldSounds(a *audioCtx) ([]audioFile, error) {
	sel, ok := wsSelections[a.mapID]
	if !ok {
		return nil, fmt.Errorf("world-sounds: no frozen replay selection for map %q (audioworld_table.go)", a.mapID)
	}
	w := &wsRun{a: a, d: newB3Dbx(a), sel: sel, collecting: true, reqs: map[string]*wsReq{}, res: map[string]*wsRes{}, files1: map[string]bool{}, files2: map[string]bool{}}
	if _, err := w.assemble(); err != nil {
		return nil, fmt.Errorf("pass 1: %w", err)
	}
	if err := w.decodeAll(); err != nil {
		return nil, err
	}
	w.collecting = false
	w.problems = nil
	meta, err := w.assemble()
	if err != nil {
		return nil, fmt.Errorf("pass 2: %w", err)
	}
	for _, p := range w.problems {
		fmt.Println("PROBLEM", p)
	}
	dir := packDir(audioPack{name: "world-sounds"}, a.mapID)
	_ = dir
	root := strings.ReplaceAll("<map>/world", "<map>", a.mapID)
	var files []audioFile
	var names []string
	seen := map[string]*wsRes{}
	for _, r := range w.res {
		if r.opus != nil {
			if _, dup := seen[r.name]; !dup {
				seen[r.name] = r
				names = append(names, r.name)
			}
		}
	}
	// only the files the JSON names
	used := map[string]bool{}
	for n := range w.files1 {
		used[n] = true
	}
	for n := range w.files2 {
		used[n] = true
	}
	sort.Strings(names)
	total := 0
	var rows []string
	for _, n := range names {
		if !used[n] {
			continue
		}
		r := seen[n]
		files = append(files, audioFile{root + "/sounds/" + n, r.opus})
		total += len(r.opus)
		rows = append(rows, fmt.Sprintf("| %s | %d | Sound/%s | %s | %s |", n, len(r.opus), strings.TrimPrefix(r.rel, "Sound/"), r.codec, r.srcSha))
	}
	js := pyDump(meta, false)
	files = append(files, audioFile{root + "/sounds.json", js})
	files = append(files, audioFile{root + "/PROVENANCE-sounds.md", []byte(wsProvenance(w, rows, total, len(files)))})
	sort.Slice(files, func(i, j int) bool { return files[i].rel < files[j].rel })
	fmt.Printf("world-sounds: %d opus files, %.2f MB, sounds.json %d bytes\n", len(rows), float64(total)/1e6, len(js))
	return files, nil
}

func wsProvenance(w *wsRun, rows []string, total, n int) string {
	var b strings.Builder
	b.WriteString("# world/sounds (world-sounds pack)\n\n")
	b.WriteString(bt("Weapon fire layers, explosions, tank guns, ambient beds, vehicle engines and turret motors of the map, with §sounds.json§ (the layer / emitter / crossfade / control tables read from the sound-template graphs of the game archives).\n\n"))
	b.WriteString(bt("Selection (weapons, level, vehicle models) is frozen in audioworld_table.go: source §" + w.sel.source + "§, level §" + w.sel.level + "§.\n\n"))
	b.WriteString("Encoding: libopus (bc2export, opus-go), stage 1 mono 64k (stereo averaged); stage 2 (s2__*) 48 kHz, beds stereo 96k, engines mono 64k, world sounds stereo 64k / mono 48k, 6-channel sources downmixed as swresample's default matrix (see audioworld.go), loop seams crossfaded 480 frames.\n")
	b.WriteString("Sources: decoded from the game archives; nothing is compared with a pin. The last column is the sha256 of the decoded WAV of an EA-XAS source as measured in this run; none is listed for EALayer3 (float decode, not reproducible between machines).\n\n")
	b.WriteString(audioProvRegen("world-sounds") + "\n\n")
	b.WriteString(fmt.Sprintf("%d opus files, %d bytes.\n\n", len(rows), total))
	b.WriteString("| file | bytes | source | codec | source sha256 |\n|---|---|---|---|---|\n")
	for _, r := range rows {
		b.WriteString(r + "\n")
	}
	return b.String()
}

// decodeAll plans, decodes (pin-checks) and encodes every requested wave, in parallel.
func (w *wsRun) decodeAll() error {
	a := w.a
	rels := make([]string, 0, len(w.order))
	for _, k := range w.order {
		rels = append(rels, w.reqs[k].ref+".wav")
	}
	if err := a.ensure(rels); err != nil {
		return err
	}
	type job struct {
		key string
		req *wsReq
		t   *sTask
	}
	var jobs []job
	for _, k := range w.order {
		rq := w.reqs[k]
		a.mu.Lock()
		t := a.tasks[strings.ToLower("sound/wav/"+rq.ref+".wav")]
		a.mu.Unlock()
		if t == nil || (t.kind != "wave_stub" && t.kind != "wave_embedded") {
			continue
		}
		jobs = append(jobs, job{k, rq, t})
	}
	results := make([]*wsRes, len(jobs))
	errs := make([]error, len(jobs))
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
				if i >= len(jobs) {
					return
				}
				j := jobs[i]
				results[i], errs[i] = w.decodeOne(j.req, j.t)
			}
		}()
	}
	wg.Wait()
	for i, e := range errs {
		if e != nil {
			return fmt.Errorf("%s: %w", jobs[i].req.ref, e)
		}
		w.res[jobs[i].key] = results[i]
	}
	return nil
}

// decodeOne decodes one wave and encodes it as its request says.
func (w *wsRun) decodeOne(rq *wsReq, t *sTask) (*wsRes, error) {
	dec, err := w.a.sc.decodeSegs(t)
	if err != nil {
		return nil, err
	}
	rel := t.wav
	if i := strings.Index(rel, "sound/wav/"); i >= 0 {
		rel = rel[i+len("sound/wav/"):]
	}
	codec := dec.infos[0].codec
	frames := len(dec.pcm) / dec.ch
	r := &wsRes{name: wsOpusName(t.wav, rq.stage), rel: rel, rate: dec.rate, ch: dec.ch, frames: frames, loop: dec.loop, codec: codec}
	if codec == "EA-XAS" {
		r.srcSha = "`" + sha256Hex(buildWavBytes(dec.pcm, dec.ch, dec.rate, dec.loop)) + "`"
	} else {
		// float decode: the sha256 is not reproducible between machines, so none is listed
		r.srcSha = "(EALayer3, not listed)"
	}
	if rq.stage == 1 {
		if r.gain, err = b3MonoGain(dec.pcm, dec.ch); err != nil {
			return nil, err
		}
		r.opus, err = opusenc.Encode(&opusenc.PCM{Rate: dec.rate, Channels: 1, Samples: b3Mono(dec.pcm, dec.ch)}, opusenc.Options{Bitrate: rq.enc.kbps * 1000})
		return r, err
	}
	r.opus, err = wsEncode2(dec, rq, r)
	return r, err
}

var _ = math.Pi
