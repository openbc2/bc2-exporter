package main

// Turret motor sounds of the world-sounds pack: `turrets.<model>` of sounds.json.
//
// Source [C]: every GameSharedResources.ChildComponentData of the vehicle partition whose SoundEffect is set (T90 `Turret Main` ->
// Sound/Vehicles/Land/Turrets/Turret_Spin_02, M1A2 `Turret Main` -> Turret_Spin_01, the remote MG swivel of both -> Turret_Spin_small; the
// mantlet / barrel components have SoundEffect null), with its SoundEffectStartRpm / SoundEffectStopRpm. The template is compiled like an engine
// (compileEngine: registers, ops, samplers); its parameter is `RPM`, its events `Start` / `Stop` (trigger / release of the sampler).
// What the game feeds as RPM (the rotation body's speed in revolutions per minute) is read from the field names, not traced [P].

import "strings"

// turretSounds returns { model: [ { component, start_rpm, stop_rpm, slot, ...compiled template } ] } for the selected vehicle models.
func (w *wsRun) turretSounds() (*omap, error) {
	d := w.d
	out := om()
	for _, model := range w.sel.models {
		partition, ok := wsModelPartitions[model]
		if !ok {
			continue
		}
		p := d.load(partition)
		if p == nil {
			continue // engines already reported a missing partition
		}
		list := []any{}
		for _, id := range p.order {
			in := p.inst[id]
			if !strings.HasSuffix(in.typ, "ChildComponentData") {
				continue
			}
			ref, ok := in.f.get("SoundEffect").(b3Ref)
			if !ok || ref == "" || ref == "null" {
				continue
			}
			ce, err := w.compileEngine(string(ref), wsEnc{wsKbpsEngine, 1})
			if err != nil {
				return nil, err
			}
			eo := om("component", in.f.get("Name"), "start_rpm", b3Num(in.f.get("SoundEffectStartRpm")), "stop_rpm", b3Num(in.f.get("SoundEffectStopRpm")), "slot", "SoundEffect")
			for k, key := range ce.keys {
				eo.set(key, ce.vals[k])
			}
			list = append(list, eo)
		}
		if len(list) > 0 {
			out.set(model, list)
		}
	}
	return out, nil
}
