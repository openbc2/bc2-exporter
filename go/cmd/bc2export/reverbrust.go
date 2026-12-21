package main

// The reverb of the Rust port's level (OpenBC2 w111-reverb): <map>/reverb/reverb.json and the impulse responses beside it.
//   reverbs[]        the rows of LevelData.ReverbSettings -> ReverbSettingsAsset.Reverbs in order: every ReverbAsset field (dbx names) and "file" = the impulse response below <map>/reverb (null = the row names none)
//   indoor_dampings[]  LevelData.AmbientSounds -> AmbientSoundsAsset.IndoorDampings in order: every IndoorDampingSetting field (dbx names: MaxArea m^2, Damping dB); OpenBC2 w123
//   group_members[]  the StaticModelGroupMemberData.MemberType partitions, lower case: these objects are one merged body in the
//                    original, which the listener's roof probe does not take for a roof (re:S1236, re:S2620: single fixed bodies only)
// An .irf file is the game's "irf1" resource as it is (frequency-domain partitions; layout: soundir.go decodeIR), so it keeps
// its absolute level.
// Run: bc2export audio --only reverbrust --out <data root>.

import (
	"fmt"
	"strings"
)

func init() {
	registerAudioPack(audioPack{name: "reverbrust", dir: "arica/reverb", build: buildReverbRust})
}

func buildReverbRust(a *audioCtx) ([]audioFile, error) {
	dir := a.mapID + "/reverb/"
	levelPart := "levels/" + strings.ToLower(a.sc.m.Name)
	d := newProjDbx(newB3Dbx(a))
	dump := &projDump{a: a}
	lv := d.load(levelPart)
	if lv == nil {
		return nil, fmt.Errorf("%s.dbx: missing", levelPart)
	}
	files := []audioFile{}
	reverbs, members := []any{}, []any{}
	settingsRef, ambientRef := "", ""
	for _, g := range lv.order {
		in := lv.inst[g]
		switch {
		case in.typ == "GameSharedResources.LevelData":
			settingsRef = fxRefOf(in.f.get("ReverbSettings"))
			ambientRef = fxRefOf(in.f.get("AmbientSounds"))
		case in.typ == "GameSharedResources.StaticModelGroupMemberData":
			ref := fxRefOf(in.f.get("MemberType"))
			if i := strings.LastIndex(ref, "/"); i > 0 {
				members = append(members, strings.ToLower(ref[:i]))
			}
		}
	}
	settings, part, err := projResolve(a, d, levelPart, b3Ref(settingsRef))
	if err != nil {
		return nil, err
	}
	if settings == nil {
		return nil, fmt.Errorf("%s: LevelData has no ReverbSettings", levelPart)
	}
	rows, _ := settings.f.get("Reverbs").([]any)
	done := map[string]bool{}
	for _, ref := range rows {
		asset, apart, err := projResolve(a, d, part, ref)
		if err != nil {
			return nil, err
		}
		if asset == nil {
			continue
		}
		row := om()
		fields := dump.obj(asset.f, apart, nil)
		for i, k := range fields.keys {
			row.set(k, fields.vals[i])
		}
		var file any
		irRef := fxRefOf(asset.f.get("ImpulseResponse"))
		if i := strings.LastIndex(irRef, "/"); i > 0 {
			stem := irRef[:i]
			rec := a.sc.store.index[strings.ToLower(stem)+".res"]
			if rec == nil || rec.e.Type != "ImpulseResponse" {
				return nil, fmt.Errorf("%s: impulse response %s.res missing", apart, stem)
			}
			name := strings.ToLower(stem[strings.LastIndex(stem, "/")+1:]) + ".irf"
			file = name
			if !done[name] {
				done[name] = true
				data, err := rec.read()
				if err != nil {
					return nil, err
				}
				if _, _, err := decodeIR(data); err != nil {
					return nil, fmt.Errorf("%s: %v", stem, err)
				}
				files = append(files, audioFile{dir + name, data})
			}
		}
		row.set("file", file)
		reverbs = append(reverbs, row)
	}
	dampings := []any{}
	ambient, ambientPart, err := projResolve(a, d, levelPart, b3Ref(ambientRef))
	if err != nil {
		return nil, err
	}
	if ambient == nil {
		return nil, fmt.Errorf("%s: LevelData has no AmbientSounds", levelPart)
	}
	dampingRefs, _ := ambient.f.get("IndoorDampings").([]any)
	for _, ref := range dampingRefs {
		setting, settingPart, err := projResolve(a, d, ambientPart, ref)
		if err != nil {
			return nil, err
		}
		if setting == nil {
			return nil, fmt.Errorf("%s: an IndoorDampings row is missing", ambientPart)
		}
		dampings = append(dampings, dump.obj(setting.f, settingPart, nil))
	}
	js := append(pyDump(om("version", 1, "level", levelPart, "reverb_settings", part, "reverbs", reverbs, "indoor_dampings", dampings, "group_members", members), true), '\n')
	fmt.Printf("[reverb] %s: rows %d, impulse responses %d, indoor dampings %d, group members %d\n", part, len(reverbs), len(files), len(dampings), len(members))
	return append([]audioFile{{dir + "reverb.json", js}}, files...), nil
}
