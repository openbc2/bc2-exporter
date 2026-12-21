package main

import (
	"fmt"
	"strings"
)

func init() {
	registerAudioPack(audioPack{name: "vehicle-sounds", dir: "common/fx", build: buildVehicleSounds})
}

func graphVehicleRefs(a *audioCtx, horns *omap) (*fxrustRun, error) {
	r := &fxrustRun{a: a, d: newB3Dbx(a), waveWanted: map[string]string{}}
	r.sg = &sgState{px: newProjDbx(r.d), reqs: map[string]*sgReq{}}
	for _, v := range vhSpecs {
		partition := v.dir + "/" + v.blueprint
		p := r.sg.px.load(partition)
		if err := r.graphVehiclePartition(v.id, partition, p); err != nil {
			return nil, err
		}
		if err := r.graphVehicleHorn(v.id, partition, p, horns); err != nil {
			return nil, err
		}
	}
	for _, v := range stSpecs {
		partition := v.dir + "/" + v.blueprint
		p := r.sg.px.load(partition)
		// Like stBlueprint, read a stationary blueprint from its source map if needed.
		if p == nil && v.tree != "" {
			source, err := newAudioCtx(a.sc.game, v.tree, a.out)
			if err != nil {
				return nil, err
			}
			p = newProjDbx(newB3Dbx(source)).load(partition)
		}
		if err := r.graphVehiclePartition(v.id, partition, p); err != nil {
			return nil, err
		}
	}
	return r, nil
}

func (r *fxrustRun) graphVehiclePartition(id, partition string, p *b3Part) error {
	if p == nil {
		return fmt.Errorf("vehicle %s: missing blueprint %s.dbx", id, partition)
	}
	// audioworld2.go reads the same EngineComponentData fields from the DBX blueprint.
	for _, guid := range p.order {
		in := p.inst[guid]
		if !strings.HasSuffix(in.typ, "EngineComponentData") {
			continue
		}
		for _, field := range []string{"SoundEffect", "SimpleEngineSoundEffect", "SurfaceSoundEffect"} {
			ref := fxRefOf(in.f.get(field))
			if ref == "" {
				continue
			}
			if !strings.Contains(ref, "/") {
				ref = partition + "/" + ref
			}
			r.graphWant(ref, "", "vehicle "+id+" "+field)
		}
	}
	return nil
}

// The vehicle's WeaponComponentData selects the firing partition, as listed in audioworld.go.
// Follow WeaponFiringData.PrimaryFire and the same FireSoundEffect graph walk as weapon sounds.
func (r *fxrustRun) graphVehicleHorn(id, partition string, p *b3Part, horns *omap) error {
	for _, guid := range p.order {
		in := p.inst[guid]
		if !strings.HasSuffix(in.typ, "WeaponComponentData") {
			continue
		}
		ref := fxRefOf(in.f.get("WeaponFiring"))
		for _, firing := range wsHornFirings {
			if !strings.EqualFold(b3Dir(ref), firing) {
				continue
			}
			weapon, part, _ := r.d.resolve(ref, partition)
			if weapon == nil {
				return fmt.Errorf("vehicle %s: missing horn firing %s", id, ref)
			}
			fire, part, _ := r.d.resolve(fxRefOf(weapon.f.get("PrimaryFire")), part)
			if fire == nil {
				return fmt.Errorf("vehicle %s: missing horn PrimaryFire", id)
			}
			effect := fxRefOf(fire.f.get("FireSoundEffect"))
			templates := r.d.findTemplates(effect, part)
			if len(templates) == 0 {
				return fmt.Errorf("vehicle %s: no horn template for %s", id, effect)
			}
			for _, template := range templates {
				r.graphWant(template.ref, r.canon(b3Dir(effect)), "vehicle "+id+" horn")
			}
			logic := fxObj(fire.f.get("FireLogic"))
			horns.set(id, om("rate_of_fire", b3Num(logic.get("RateOfFire")),
				"wait_for_trigger_release", fxBool(logic.get("WaitForTriggerRelease"))))
			return nil
		}
	}
	return nil
}

const vehicleSoundSource = "Vehicle catalog DBX blueprints (vehicles.go and stationary.go), EngineComponentData sound fields, and horn WeaponFiringData.FireSoundEffect via PrimaryFire"

func (r *fxrustRun) graphVehicleFile(waves map[string]*fxrustWaveInfo, horns *omap) (fxrustFile, error) {
	templates, err := r.graphTemplates(waves)
	if err != nil {
		return fxrustFile{}, err
	}
	doc := om("version", 1, "notes", "Vehicle engine, wheel and horn graphs in the sound-graphs.json format. Horn firing rows are keyed by vehicle catalog ID; rate_of_fire is in rounds per minute.",
		"counts", r.sg.stats.counts(len(templates.keys)), "sound_states", om(), "horns", horns, "templates", templates)
	return fxrustJSON("vehicle-sounds.json", vehicleSoundSource, doc), nil
}

func buildVehicleSounds(a *audioCtx) ([]audioFile, error) {
	horns := om()
	r, err := graphVehicleRefs(a, horns)
	if err != nil {
		return nil, err
	}
	if err := r.graphPass1(); err != nil {
		return nil, err
	}
	waves, files, err := r.decodeWaves()
	if err != nil {
		return nil, err
	}
	graph, err := r.graphVehicleFile(waves, horns)
	if err != nil {
		return nil, err
	}
	files = append(files, graph)
	out := make([]audioFile, 0, len(files)+1)
	var rows strings.Builder
	for _, f := range files {
		out = append(out, audioFile{"common/fx/" + f.name, f.data})
		fmt.Fprintf(&rows, "| %s | %d | %s | %s |\n", f.name, len(f.data), sha256Hex(f.data), f.source)
	}
	prov := "# Vehicle sound graph provenance\n\n" + bt(audioProvRegen("vehicle-sounds")) + "\n\n" +
		"`vehicle-sounds.json` uses the `Audio.SoundTemplate` graph writer in `soundgraph.go` and the pack schema parsed by `bc2-audio/src/graph.rs` (`parse_graph_pack`).\n" +
		"Opus = " + audioEnc + ".\n\n| file | bytes | sha256 | source |\n|---|---|---|---|\n" + rows.String()
	out = append(out, audioFile{"common/fx/PROVENANCE-vehicle-sounds.md", []byte(prov)})
	return out, nil
}
