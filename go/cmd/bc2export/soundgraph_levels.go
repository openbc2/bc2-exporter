package main

// The templates the Rust client plays for their level data (OpenBC2 w98a-levels: every sound level from the original's
// templates, no hand gains). Extra wants of the sound graph pack (graphCollect calls levelSoundWants last), so they land in
// common/fx/sound-graphs.json with their whole graph and waves like every other template. Templates the graph already had only get
// one more used_by entry. Sources (nothing chosen by file name except the two wave-player templates the original names by string, re:S2624):
//   - Audio.VoiceOverTree of Sound/VO/VO_Common: every *SoundTemplate field (Talk, Scream, Scripted, ScriptedUnpositioned, Radio,
//     RadioEffect) = the six templates the VoSystem wave players use (re:S2625 [C]).
//     used_by "vo VoiceOverTree.<Field>".
//   - Sound/SimpleSound and Sound/SimpleSound_Music: the templates of the UI / HUD / music wave player, named by string in the original
//     (re:S1238, re:S2626 [C]). used_by "wave player <Name>".
//   - every vehicle partition (objects/vehicles/**): the *WarnSoundEffect fields of the vehicle data (LockingWarnSoundEffect,
//     LockedWarnSoundEffect, AimWarnSoundEffect, MissileWarnSoundEffect, LowHealthWarnSoundEffect; SoundTemplate refs).
//     used_by "vehicle <blueprint partition> <Field>" (the blueprint as vehicles/index.json names it).
//   - every FiringFunctionData of a vehicle partition that sets ProjectileFireSound (only UAV_Firing in the data): its
//     ProjectileFireSound and the templates of its FireSoundEffect. used_by "vehicle firing <partition> FiringFunctionData.<Field>".
//     The other FiringFunctionData of the same vehicle folder (UAV_MG_Firing, UAV_Smoke_Firing) add their FireSoundEffect (w100-uav).
//   - the Gameinfo VO trigger sets of the level with their waves: vo_events (soundgraph_vo.go).

import (
	"fmt"
	"sort"
	"strings"
)

// levelWaveplayerTemplates are the wave-player templates the original names by string (re:S2627).
var levelWaveplayerTemplates = []string{"Sound/SimpleSound", "Sound/SimpleSound_Music"}

func (r *fxrustRun) levelSoundWants() error {
	d := r.d
	// VO tree
	if p := d.load("Sound/VO/VO_Common"); p != nil {
		for _, gu := range p.order {
			in := p.inst[gu]
			if in.typ != "Audio.VoiceOverTree" {
				continue
			}
			for _, k := range in.f.keys {
				if !strings.HasSuffix(k, "SoundTemplate") {
					continue
				}
				ref := fxRefOf(in.f.get(k))
				t, tpart, tguid := d.resolve(ref, "Sound/VO/VO_Common")
				if t == nil || t.typ != "Audio.SoundTemplate" {
					r.problem("VoiceOverTree.%s: %s is no SoundTemplate", k, ref)
					continue
				}
				r.graphWant(tpart+"/"+tguid, "", "vo VoiceOverTree."+k)
			}
		}
	} else {
		r.problem("Sound/VO/VO_Common.dbx: missing")
	}
	// wave-player templates by name
	for _, name := range levelWaveplayerTemplates {
		p := d.load(name)
		found := false
		if p != nil {
			for _, gu := range p.order {
				in := p.inst[gu]
				if in.typ != "Audio.SoundTemplate" {
					continue
				}
				if n, _ := in.f.get("Name").(string); strings.EqualFold(n, name) {
					r.graphWant(name+"/"+gu, "", "wave player "+name)
					found = true
				}
			}
		}
		if !found {
			r.problem("%s.dbx: no SoundTemplate of that name", name)
		}
	}
	// vehicle warnings and projectile fire sounds
	var parts []string
	for _, rec := range r.a.sc.store.winners {
		if strings.HasPrefix(rec.key, "objects/vehicles/") && strings.HasSuffix(rec.key, ".dbx") {
			parts = append(parts, strings.TrimSuffix(rec.e.Name, ".dbx"))
		}
	}
	sort.Strings(parts)
	// w102: the vehicle partitions the level reaches (the other levels' vehicles name waves this level's archives lack).
	reached := r.levelVehicleParts(parts)
	projDirs := map[string]bool{}
	var others [][2]string
	for _, part := range parts {
		js := d.partJSON(part + ".dbx")
		if js == nil {
			continue
		}
		text := string(js)
		if !strings.Contains(text, "SoundEffect") && !strings.Contains(text, "ProjectileFireSound") {
			continue
		}
		p := d.load(part)
		if p == nil {
			continue
		}
		for _, gu := range p.order {
			in := p.inst[gu]
			// w102: the motor sound of a rotating child component (turret / gun mount: Turret_Spin_*), started and stopped by the
			// component's SoundEffectStartRpm / StopRpm. used_by "vehicle <partition> ChildComponentData.SoundEffect".
			if reached[part] && strings.HasSuffix(in.typ, "ChildComponentData") {
				if ref := fxRefOf(in.f.get("SoundEffect")); ref != "" {
					if t, tpart, tguid := d.resolve(ref, part); t != nil && t.typ == "Audio.SoundTemplate" {
						r.graphWant(tpart+"/"+tguid, "", "vehicle "+part+" ChildComponentData.SoundEffect")
					} else {
						r.problem("%s: ChildComponentData.SoundEffect %s is no SoundTemplate", part, ref)
					}
				}
			}
			for _, k := range in.f.keys {
				if !strings.HasSuffix(k, "WarnSoundEffect") {
					continue
				}
				ref := fxRefOf(in.f.get(k))
				if ref == "" {
					continue
				}
				t, tpart, tguid := d.resolve(ref, part)
				if t == nil || t.typ != "Audio.SoundTemplate" {
					r.problem("%s: %s %s is no SoundTemplate", part, k, ref)
					continue
				}
				r.graphWant(tpart+"/"+tguid, "", "vehicle "+part+" "+k)
			}
			if !strings.HasSuffix(in.typ, ".FiringFunctionData") {
				continue
			}
			fire := fxRefOf(in.f.get("FireSoundEffect"))
			proj := fxRefOf(in.f.get("ProjectileFireSound"))
			// w102: the sounds the shot's projectile reaches (its flight loop and explosion / detonation effect: the tank smoke launcher's
			// Explosion_Smoke_Grenade). used_by "vehicle firing <partition> FiringFunctionData.Shot.ProjectileData". A vehicle "projectile"
			// (the UAV station launches the UAV: VehicleProjectileEntityData) is the vehicle itself, whose sounds are the vehicle pack's.
			if shot, _ := in.f.get("Shot").(*b3Obj); reached[part] && shot != nil {
				projData := fxRefOf(shot.get("ProjectileData"))
				if pd, _, _ := d.resolve(projData, part); pd != nil && strings.HasSuffix(pd.typ, "VehicleProjectileEntityData") {
					projData = ""
				}
				if projData != "" {
					for _, tm := range d.findTemplates(projData, part) {
						r.graphWant(tm.ref, "", "vehicle firing "+part+" FiringFunctionData.Shot.ProjectileData")
					}
				}
			}
			if proj == "" {
				if fire != "" {
					others = append(others, [2]string{part, fire})
				}
				continue
			}
			projDirs[strings.ToLower(b3Dir(part))] = true
			who := "vehicle firing " + part + " FiringFunctionData."
			if t, tpart, tguid := d.resolve(proj, part); t != nil && t.typ == "Audio.SoundTemplate" {
				r.graphWant(tpart+"/"+tguid, "", who+"ProjectileFireSound")
			} else {
				r.problem("%s: ProjectileFireSound %s is no SoundTemplate", part, proj)
			}
			r.levelFireWant(part, fire)
		}
	}
	// the other weapons of a vehicle with a ProjectileFireSound (w100-uav: UAV_MG_Firing / UAV_Smoke_Firing next to UAV_Firing) and, since
	// w102, every weapon of a vehicle the level reaches (tank cannons, coax / firing-port MGs, roof HMGs, smoke launchers, horns): their
	// FireSoundEffect, used_by "vehicle firing <partition> FiringFunctionData.FireSoundEffect"
	for _, o := range others {
		if projDirs[strings.ToLower(b3Dir(o[0]))] || reached[o[0]] {
			r.levelFireWant(o[0], o[1])
		}
	}
	if err := r.levelAmbientWants(); err != nil {
		return err
	}
	if err := r.voGameinfoWants(); err != nil {
		return err
	}
	r.everyTemplateWant()
	return nil
}

// everyTemplateWant registers every Audio.SoundTemplate partition of the level's archives that no consumer above reached (w104
// export-all, user 12-09: "export everything it can, even ahead of need"), used_by "level template"; a template already wanted keeps
// its used_by list unchanged.
func (r *fxrustRun) everyTemplateWant() {
	var names []string
	for _, rec := range r.d.a.sc.store.winners {
		name := rec.e.Name
		lower := strings.ToLower(name)
		if strings.HasPrefix(lower, "sound/") && strings.HasSuffix(lower, ".dbx") {
			names = append(names, name[:len(name)-len(".dbx")])
		}
	}
	sort.Strings(names)
	added, absent := 0, 0
	for _, part := range names {
		p := r.d.load(part)
		if p == nil {
			continue
		}
		for _, gu := range p.order {
			if p.inst[gu].typ != "Audio.SoundTemplate" {
				continue
			}
			ref := part + "/" + gu
			if r.sg.reqs[fxLower(ref)] != nil {
				continue
			}
			// a template of another level whose waves this level's archives do not ship (mp_common carries every MP level's
			// ambience templates) is left out: export-gaps.json lists it as not reached
			if !r.wavesShipped(p) {
				absent++
				continue
			}
			r.graphWant(ref, "", "level template")
			added++
		}
	}
	fmt.Printf("fxrust: every level sound template: %d more templates wanted, %d left out (waves not in the archives)\n", added, absent)
}

// wavesShipped: every Wave ref of the partition's instances names a wave whose .res the level's archives hold.
func (r *fxrustRun) wavesShipped(p *b3Part) bool {
	for _, gu := range p.order {
		ws, _ := p.inst[gu].f.get("Wave").(b3Ref)
		if ws == "" || ws == "null" {
			continue
		}
		// a bare guid is a local SoundNodePort (SamplerGroup.Wave wires a port), not a wave asset
		wave := string(ws)
		i := strings.LastIndex(wave, "/")
		if i < 0 {
			continue
		}
		key := strings.ToLower(wave[:i]) + ".res"
		if r.d.a.sc.store.index[key] == nil && (r.d.a.sc.extra == nil || r.d.a.sc.extra.index[key] == nil) {
			return false
		}
	}
	return true
}

// levelAmbientLevel is the level partition whose ambience and vehicles the pack carries (Arica Conquest, as graphAnimRefs).
const levelAmbientLevel = "Levels/MP_006CQ"

// levelVehicleParts (w102) returns the vehicle partitions of `parts` the level reaches: named (as a partition path, case-folded) in the
// level partition's text or in the text of a partition already reached, repeated until nothing new is reached. Prints one line with the
// count and the names.
func (r *fxrustRun) levelVehicleParts(parts []string) map[string]bool {
	d := r.d
	reached := map[string]bool{}
	var texts []string
	if js := d.partJSON(levelAmbientLevel + ".dbx"); js != nil {
		texts = append(texts, strings.ToLower(string(js)))
	} else {
		r.problem("%s.dbx: missing (no vehicle reaches the sound pack)", levelAmbientLevel)
		return reached
	}
	for grew := true; grew; {
		grew = false
		for _, part := range parts {
			if reached[part] {
				continue
			}
			name := strings.ToLower(part) + "/"
			for _, t := range texts {
				if strings.Contains(t, name) {
					reached[part] = true
					grew = true
					if js := d.partJSON(part + ".dbx"); js != nil {
						texts = append(texts, strings.ToLower(string(js)))
					}
					break
				}
			}
		}
	}
	var names []string
	for _, part := range parts {
		if reached[part] {
			names = append(names, part)
		}
	}
	fmt.Printf("[sgraph] level %s reaches %d vehicle partitions: %s\n", levelAmbientLevel, len(names), strings.Join(names, ", "))
	return reached
}

// levelAmbientWants (w102) wants the level's ambience templates, read the way the world pack reads them (audioworld2.go stage2):
// LevelData.AmbientSounds -> GlobalAmbientSounds (used_by "level ambient GlobalAmbientSounds"), every SoundAreaEntityData's Sound
// ("level sound area Sound") and the Sound of every BigWorld setting it names ("level sound area BigWorld"), and the templates every placed
// GameEffectEntityData reaches (the fire rumble; "level placed effect").
func (r *fxrustRun) levelAmbientWants() error {
	d := r.d
	lv := d.load(levelAmbientLevel)
	if lv == nil {
		return fmt.Errorf("%s.dbx: missing", levelAmbientLevel)
	}
	wantTemplate := func(ref, cur, who string) {
		t, tpart, tguid := d.resolve(ref, cur)
		if t == nil || t.typ != "Audio.SoundTemplate" {
			r.problem("%s: %s %s is no SoundTemplate", levelAmbientLevel, who, ref)
			return
		}
		r.graphWant(tpart+"/"+tguid, "", who)
	}
	for _, g := range lv.order {
		in := lv.inst[g]
		switch {
		case strings.HasSuffix(in.typ, "LevelData"):
			amb := fxRefOf(in.f.get("AmbientSounds"))
			asset, apart, _ := d.resolve(amb, levelAmbientLevel)
			if asset == nil {
				r.problem("%s: LevelData.AmbientSounds %s not found", levelAmbientLevel, amb)
				continue
			}
			globals, _ := asset.f.get("GlobalAmbientSounds").([]any)
			for _, x := range globals {
				wantTemplate(fxRefOf(x), apart, "level ambient GlobalAmbientSounds")
			}
		case in.typ == "GameSharedResources.SoundAreaEntityData":
			wantTemplate(fxRefOf(in.f.get("Sound")), levelAmbientLevel, "level sound area Sound")
			worlds, _ := in.f.get("BigWorld").([]any)
			for _, x := range worlds {
				world, wpart, _ := d.resolve(fxRefOf(x), levelAmbientLevel)
				if world == nil {
					r.problem("%s: BigWorld %v not found", levelAmbientLevel, x)
					continue
				}
				settings, _ := world.f.get("Settings").([]any)
				for _, s := range settings {
					setting, spart, _ := d.resolve(fxRefOf(s), wpart)
					if setting == nil {
						continue
					}
					wantTemplate(fxRefOf(setting.f.get("Sound")), spart, "level sound area BigWorld")
				}
			}
		case strings.HasSuffix(in.typ, "GameEffectEntityData"):
			for _, k := range in.f.keys {
				ref := fxRefOf(in.f.get(k))
				if ref == "" {
					continue
				}
				for _, tm := range d.findTemplates(ref, levelAmbientLevel) {
					r.graphWant(tm.ref, "", "level placed effect")
				}
			}
		}
	}
	return nil
}

// levelFireWant wants the templates of a vehicle FiringFunctionData.FireSoundEffect (a SoundTemplate or an EffectAsset).
func (r *fxrustRun) levelFireWant(part, fire string) {
	if fire == "" {
		return
	}
	d := r.d
	who := "vehicle firing " + part + " FiringFunctionData.FireSoundEffect"
	t, tpart, tguid := d.resolve(fire, part)
	if t == nil {
		r.problem("%s: FireSoundEffect %s does not resolve", part, fire)
		return
	}
	switch t.typ {
	case "Audio.SoundTemplate":
		r.graphWant(tpart+"/"+tguid, "", who)
	case "Entity.EffectAsset":
		effPart := r.canon(tpart)
		for _, tm := range d.findTemplates(fire, part) {
			r.graphWant(tm.ref, effPart, who)
		}
	}
}
