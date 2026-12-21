package main

// The sounds of the gadgets and the weapon "end" sound (OpenBC2 docs/PLAN-gadgets.md task 0F, E4; docs/formats-gadgets.md section 6).
// Both are extra wants of the sound graph pack (soundgraph.go graphCollect calls gadgetSoundWants last), so the templates land in
// common/fx/sound-graphs.json with their whole graph and the waves in common/fx/waves/. Templates the graph already had are NOT touched
// (no used_by / roots change): they are only listed in common/fx/gadget-sounds.json ("inGraph": true).
//   gadget-sounds.json   {version, notes, rows, huds}: which template / wave each gadget event uses
//   weapons.json         weapons[id].sound.endTemplate / endTemplateRef (and the same in variants.<name>.sound): FFD+0xf0
// Sources, all read from the dbx (nothing chosen by file name except the three HUD fields and the vehicle folder prefix):
//   - every direct SoundTemplate ref and every EffectAsset ref (its SoundEntityData templates, findTemplates) of the partitions of a gadget
//     (main, firing, entity, explosion, weapon effects, physics, muzzle explosion): FireSoundEffect, AttachSound, SpottingSound, RepairSound, ...
//   - RadarSweepComponentData.SpottingSound of the vehicles (Motion_Sensor_Beep_In_Vehicle_01: the vehicle radar sweep beep)
//   - Menu/hudConfig HudConfigAsset MortarStrikeFiring / MortarStrikeLocking / LaserDesignatorLocking: WaveAssets played raw by the HUD
//   - FiringFunctionData.ReflectionSound of every weapon row: the second fire request (re:S1238, re:S2610)

import (
	"path"
	"sort"
	"strings"
)

// gadgetSndRow is one event -> template (or wave) of a gadget.
type gadgetSndRow struct {
	gadget, field        string // gadget id; "<Type>.<Field>" of the dbx instance that names it
	kind                 string // "template" | "wave"
	name, ref, partition string // template Name / full ref, or the wave partition
	effect               string // canonical partition of the EffectAsset that spawns it ("" = a direct template ref)
	inGraph              bool   // the graph pack had the template before the gadget wants
	wave                 string // wave file (kind wave) under waves/
	vehicles             []string
}

func shortType(t string) string { return t[strings.LastIndex(t, ".")+1:] }

// gadgetSoundWants registers the gadget templates and the end sounds of the weapons. all = the 46 weapons and their variants.
func (r *fxrustRun) gadgetSoundWants(all []*fxrustWeapon) error {
	d := r.d
	before := map[string]bool{}
	for k := range r.sg.reqs {
		before[k] = true
	}
	seen := map[string]*gadgetSndRow{}
	add := func(gadget, field, ref, effPart, who string) {
		in, part, guid := d.resolve(ref, "")
		if in == nil || in.typ != "Audio.SoundTemplate" {
			return
		}
		full := part + "/" + guid
		key := gadget + "|" + field + "|" + fxLower(full) + "|" + effPart
		if row := seen[key]; row != nil {
			return
		}
		name, _ := in.f.get("Name").(string)
		row := &gadgetSndRow{gadget: gadget, field: field, kind: "template", name: name, ref: full, partition: r.canon(part), effect: effPart,
			inGraph: before[fxLower(full)]}
		seen[key] = row
		r.gadgetSnd = append(r.gadgetSnd, row)
		if !before[fxLower(full)] {
			r.graphWant(full, effPart, who)
		}
	}
	for _, row := range gadgetRows {
		g, err := gadgetLoad(r.a, r.sg.px, row)
		if err != nil {
			return err
		}
		// the resolved instances of the gadget (not every instance of their partitions), each with the partition it lives in
		for _, src := range []struct {
			in   *b3Inst
			part string
		}{{g.main, g.mainPart}, {g.firing, g.firingPart}, {g.fn, g.fnPart}, {g.proj, g.projPart}, {g.expl, g.explPart}, {g.fx, g.fxPart},
			{g.phys, g.physPart}, {g.muzzle, g.muzzlePart}} {
			in, part := src.in, src.part
			if in == nil {
				continue
			}
			for _, k := range in.f.keys {
				field := shortType(in.typ) + "." + k
				for _, rr := range b3RefsOf(in.f.m[k]) {
					if rr == "null" {
						continue
					}
					target, tpart, tguid := d.resolve(rr, part)
					if target == nil {
						r.problem("gadget %s: %s (partition %s): ref %s does not resolve", row.id, field, part, rr)
						continue
					}
					switch target.typ {
					case "Audio.SoundTemplate":
						add(row.id, field, tpart+"/"+tguid, "", "gadget "+row.id+" "+field)
					case "Entity.EffectAsset":
						effPart := r.canon(tpart)
						for _, t := range d.findTemplates(rr, part) {
							add(row.id, field, t.ref, effPart, "gadget "+row.id+" "+field)
						}
					}
				}
			}
		}
	}
	if err := r.gadgetVehicleBeep(add); err != nil {
		return err
	}
	if err := r.gadgetHudWaves(); err != nil {
		return err
	}
	// FFD+0xf0 of every weapon row
	for _, w := range all {
		ref := fxRefOf(w.row.function.f.get("ReflectionSound"))
		if ref == "" {
			continue
		}
		in, part, guid := d.resolve(ref, w.fnPart)
		if in == nil || in.typ != "Audio.SoundTemplate" {
			r.problem("%s: ReflectionSound %s (partition %s) is not a SoundTemplate", w.id, ref, w.fnPart)
			continue
		}
		full := part + "/" + guid
		if !before[fxLower(full)] {
			r.graphWant(full, "", "weapon "+w.name+" end sound")
		}
	}
	sort.SliceStable(r.gadgetSnd, func(i, j int) bool { return r.gadgetSnd[i].gadget < r.gadgetSnd[j].gadget })
	return nil
}

// gadgetVehicleBeep: the RadarSweepComponentData of the vehicles name the beep a driver hears (the sensor in a vehicle).
func (r *fxrustRun) gadgetVehicleBeep(add func(gadget, field, ref, effPart, who string)) error {
	var parts []string
	for _, rec := range r.a.sc.store.winners {
		if strings.HasPrefix(rec.key, "objects/vehicles/") && strings.HasSuffix(rec.key, ".dbx") {
			parts = append(parts, strings.TrimSuffix(rec.e.Name, ".dbx"))
		}
	}
	sort.Strings(parts)
	byTemplate := map[string][]string{}
	var order []string
	for _, part := range parts {
		js := r.d.partJSON(part + ".dbx")
		if js == nil || !strings.Contains(string(js), "RadarSweepComponentData") {
			continue
		}
		p := r.d.load(part)
		if p == nil {
			continue
		}
		for _, gu := range p.order {
			in := p.inst[gu]
			if !strings.HasSuffix(in.typ, ".RadarSweepComponentData") {
				continue
			}
			ref := fxRefOf(in.f.get("SpottingSound"))
			if ref == "" {
				continue
			}
			t, tpart, guid := r.d.resolve(ref, part)
			if t == nil || t.typ != "Audio.SoundTemplate" {
				continue
			}
			full := tpart + "/" + guid
			if _, ok := byTemplate[full]; !ok {
				order = append(order, full)
			}
			byTemplate[full] = addUnique(byTemplate[full], part)
		}
	}
	for _, full := range order {
		add("motionsensor", "RadarSweepComponentData.SpottingSound", full, "", "gadget motionsensor RadarSweepComponentData.SpottingSound (vehicles)")
		for _, row := range r.gadgetSnd {
			if strings.EqualFold(row.ref, full) && row.gadget == "motionsensor" && row.field == "RadarSweepComponentData.SpottingSound" {
				row.vehicles = byTemplate[full]
			}
		}
	}
	return nil
}

var gadgetHudFields = []struct{ gadget, field string }{
	{"mortarstrike", "MortarStrikeFiring"},  // the confirmation beep when the strike is called
	{"mortarstrike", "MortarStrikeLocking"}, // the locking tone while the designator holds
	{"mortarstrike", "LaserDesignatorLocking"},
}

// gadgetHudWaves: the WaveAssets of Menu/hudConfig HudConfigAsset the mortar designator plays (raw waves, no template).
func (r *fxrustRun) gadgetHudWaves() error {
	p := r.d.load("Menu/hudConfig")
	if p == nil {
		r.problem("Menu/hudConfig.dbx: missing")
		return nil
	}
	for _, gu := range p.order {
		in := p.inst[gu]
		if !strings.HasSuffix(in.typ, ".HudConfigAsset") {
			continue
		}
		for _, h := range gadgetHudFields {
			ref := fxRefOf(in.f.get(h.field))
			if ref == "" {
				continue
			}
			w, wpart, _ := r.d.resolve(ref, "Menu/hudConfig")
			if w == nil || w.typ != "Audio.WaveAsset" {
				r.problem("hudConfig %s: %s is not a WaveAsset", h.field, ref)
				continue
			}
			file := r.wantWave(wpart)
			r.gadgetSnd = append(r.gadgetSnd, &gadgetSndRow{gadget: h.gadget, field: "HudConfigAsset." + h.field, kind: "wave", partition: r.canon(wpart),
				name: path.Base(wpart), ref: ref, wave: file})
		}
	}
	return nil
}

// gadgetSoundFile is gadget-sounds.json.
func (r *fxrustRun) gadgetSoundFile(waves map[string]*fxrustWaveInfo) fxrustFile {
	rows := []any{}
	nTemplates, nNew, nWaves := 0, 0, 0
	for _, row := range r.gadgetSnd {
		o := om("gadget", row.gadget, "field", row.field, "kind", row.kind)
		if row.kind == "template" {
			nTemplates++
			if !row.inGraph {
				nNew++
			}
			var eff any
			if row.effect != "" {
				eff = row.effect
			}
			o.set("template", row.name)
			o.set("ref", row.ref)
			o.set("effect", eff)
			o.set("inGraph", row.inGraph)
			if len(row.vehicles) > 0 {
				o.set("vehicles", anyStrings(row.vehicles))
			}
		} else {
			nWaves++
			o.set("wave", row.partition)
			o.set("file", "waves/"+row.wave)
			if wi := waves[row.wave]; wi != nil {
				var loop any
				if wi.loop != nil {
					loop = []any{wi.loop[0], wi.loop[1]}
				}
				o.set("dur", pyRound(float64(wi.frames)/float64(wi.rate), 3))
				o.set("rate", wi.rate)
				o.set("channels", wi.ch)
				o.set("frames", wi.frames)
				o.set("loop", loop)
			}
		}
		rows = append(rows, o)
	}
	notes := "gadget -> sound rows for the nine gadget weapons (ids as gadgets.json). kind template: template = SoundTemplate Name = the key of common/fx/sound-graphs.json templates; field = the dbx '<Type>.<Field>' that names it (the instance lives in one of the gadget's partitions: weapon, firing, entity, explosion, weapon effects, physics); " +
		"effect = the EffectAsset partition whose SoundEntityData spawns it (null = the field is the template itself, e.g. ExplosionPackEntityData.AttachSound, MotionSensorEntityData.SpottingSound, PowerToolWeaponEffectsData.RepairSound); inGraph true = the graph pack had the template already (its entry is unchanged), false = added by this task. " +
		"The animation sounds of the hand clips (C4 throw / detonator, defibrillator deploy, medkit open / close, mine throw, sensor fire start, dart reload) are not repeated here: they are in the graph with used_by 'animation <clip>'. " +
		"Vehicle radar sweep (RadarSweepComponentData.SpottingSound, vehicles = the vehicle partitions that name it) = the beep a driver hears from a sensor. kind wave: the HUD plays the WaveAsset raw (Menu/hudConfig HudConfigAsset): file under waves/ of common/fx. " +
		"Ammo box and medkit have no sound template of their own in the dbx (only the medkit open / close hand clip)."
	f := fxrustJSON("gadget-sounds.json", "dbx Objects/Weapons/Handheld/<gadget>/*, Objects/Vehicles/**/*.dbx RadarSweepComponentData, Menu/hudConfig.dbx",
		om("version", 1, "notes", notes, "rows", rows))
	return f
}

// endSoundOf is FiringFunctionData.ReflectionSound (FFD+0xf0) of a weapon row: the SoundTemplate Name and its ref, nil when the weapon has none.
func (r *fxrustRun) endSoundOf(w *fxrustWeapon) (any, any) {
	ref := fxRefOf(w.row.function.f.get("ReflectionSound"))
	if ref == "" {
		return nil, nil
	}
	in, part, guid := r.d.resolve(ref, w.fnPart)
	if in == nil || in.typ != "Audio.SoundTemplate" {
		return nil, nil
	}
	name, _ := in.f.get("Name").(string)
	return name, part + "/" + guid
}
