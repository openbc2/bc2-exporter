package main

// The soldier sounds of the Rust port (OpenBC2 w69: footsteps, landing, jump, ladder rungs, death scream, knife impact).
// Extra wants of the sound graph pack (soundgraph.go graphCollect calls soldierSoundWants after graphSoldierRefs), so every template lands
// in common/fx/sound-graphs.json with its whole graph and the waves in common/fx/waves/; the table that says which template plays where is
//   soldier-sounds.json  {version, notes, level, soldier, materials, melee}
// Sources (all read from the dbx; nothing chosen by file name):
//   - Objects/Soldiers/Common/DefaultSoldierSound.dbx GameSharedResources.SoldierSoundData: every SoundTemplate field -> template Name,
//     every number / number list / struct of numbers as it stands (TimeBetweenTriggers, FootStepAnimTrigPositions3P, BulletImpactsPauseTime, ...)
//   - levels/<run level>/Materials_Win32.dbx: Entity.MaterialRelationData with Material2 null -> GameSharedResources.MaterialPropertySoundData
//     .SoldierSettings -> GameSharedResources.MaterialSoldierSoundSettings FootStepSound / LandSound / ProneSound, for EVERY material that
//     has one (the JS pack folds them onto three surfaces; here all of them, the Rust side chooses)
//   - the same file: MaterialRelationData of the material "MeleeAttack" x every other material -> MaterialRelationSoundData.ImpactSound
//     (the knife impact by surface)
//   - levels/<soldierExtraLevels level>/Materials_Win32.dbx: the property row and the knife row of a material the run level lacks (Snow, from
//     mp_007: the client's lying snow on Arica uses the snow maps' Snow material)

import (
	"fmt"
	"sort"
)

// soldierSndData is what soldierSoundWants collected for soldier-sounds.json.
type soldierSndData struct {
	level     string
	soldier   *omap            // SoldierSoundData field -> template Name | number | [number] | {field: number}
	materials map[string]*omap // material Name -> {footstep, land, prone}
	melee     map[string]any   // surface material Name -> template Name | nil (an explicit null ref)
}

// soldierMeleeMaterial is the MaterialData Name of the knife's relations (its rows name the Melee_Impact_* templates).
const soldierMeleeMaterial = "MeleeAttack"

// soldierTemplate is the SoundTemplate Name of a ref ("" when the ref is null or not a template); a template is also wanted by the graph.
func (r *fxrustRun) soldierTemplate(ref, who string) (string, error) {
	if ref == "" {
		return "", nil
	}
	in, part, guid := r.d.resolve(ref, "")
	if in == nil {
		return "", fmt.Errorf("soldier sounds: %s does not resolve", ref)
	}
	if in.typ != "Audio.SoundTemplate" {
		return "", nil
	}
	name, _ := in.f.get("Name").(string)
	if name == "" {
		return "", fmt.Errorf("soldier sounds: template %s has no Name", ref)
	}
	r.graphWant(part+"/"+guid, "", who)
	return name, nil
}

// soldierValue is a SoldierSoundData number field (float, number list or struct of numbers) as JSON; nil for anything else.
func soldierValue(v any) any {
	switch x := v.(type) {
	case b3FI:
		return fxRound(x.f)
	case float64:
		return fxRound(x)
	case bool:
		return x
	case []any:
		out := []any{}
		for _, e := range x {
			n := soldierValue(e)
			if n == nil {
				return nil
			}
			out = append(out, n)
		}
		return out
	case *b3Obj:
		out := om()
		for _, k := range x.keys {
			n := soldierValue(x.get(k))
			if n == nil {
				return nil
			}
			out.set(k, n)
		}
		return out
	}
	return nil
}

func soldierNameOrNil(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// soldierSoundWants registers the soldier templates (footstep / landing per material, knife impacts) and collects soldier-sounds.json.
func (r *fxrustRun) soldierSoundWants() error {
	out := &soldierSndData{level: r.a.sc.m.Name, soldier: om(), materials: map[string]*omap{}, melee: map[string]any{}}
	// 1. DefaultSoldierSound
	const soldierPart = "Objects/Soldiers/Common/DefaultSoldierSound"
	sp := r.d.load(soldierPart)
	if sp == nil {
		return fmt.Errorf("%s.dbx: missing", soldierPart)
	}
	found := false
	for _, g := range sp.order {
		in := sp.inst[g]
		if in.typ != "GameSharedResources.SoldierSoundData" {
			continue
		}
		found = true
		for _, field := range in.f.keys {
			v := in.f.get(field)
			if ref, ok := v.(b3Ref); ok {
				name, err := r.soldierTemplate(fxRefOf(ref), "SoldierSoundData."+field)
				if err != nil {
					return err
				}
				out.soldier.set(field, soldierNameOrNil(name))
				continue
			}
			if n := soldierValue(v); n != nil {
				out.soldier.set(field, n)
			}
		}
		break
	}
	if !found {
		return fmt.Errorf("%s.dbx: SoldierSoundData missing", soldierPart)
	}
	// 2. Materials_Win32 of the run level
	partName := "levels/" + out.level + "/Materials_Win32"
	p := r.d.load(partName)
	if p == nil {
		return fmt.Errorf("%s.dbx: missing", partName)
	}
	names := map[string]string{}
	for _, g := range p.order {
		in := p.inst[g]
		if in.typ == "Entity.MaterialData" {
			n, _ := in.f.get("Name").(string)
			names[g] = n
		}
	}
	for _, g := range p.order {
		in := p.inst[g]
		if in.typ != "Entity.MaterialRelationData" {
			continue
		}
		a := names[fxLower(fxRefOf(in.f.get("Material1")))]
		b := names[fxLower(fxRefOf(in.f.get("Material2")))]
		for _, rr := range b3RefsOf(in.f.get("Data")) {
			x := p.inst[fxLower(rr)]
			if x == nil {
				return fmt.Errorf("%s: relation %s names a missing data row %s", partName, g, rr)
			}
			// property row: the soldier settings of material a
			if b == "" && a != "" && x.typ == "GameSharedResources.MaterialPropertySoundData" {
				ss := fxRefOf(x.f.get("SoldierSettings"))
				if ss == "" {
					continue
				}
				set, _, _ := r.d.resolve(ss, partName)
				if set == nil || set.typ != "GameSharedResources.MaterialSoldierSoundSettings" {
					return fmt.Errorf("%s: %s SoldierSettings %s is not a MaterialSoldierSoundSettings", partName, a, ss)
				}
				row, err := r.soldierSettingsRow(set)
				if err != nil {
					return err
				}
				if old := out.materials[a]; old != nil && string(pyDump(old, false)) != string(pyDump(row, false)) {
					return fmt.Errorf("%s: material %s has two soldier settings", partName, a)
				}
				out.materials[a] = row
				continue
			}
			// knife relation: MeleeAttack x surface
			if x.typ != "GameSharedResources.MaterialRelationSoundData" || a == "" || b == "" {
				continue
			}
			surface := ""
			if a == soldierMeleeMaterial && b != soldierMeleeMaterial {
				surface = b
			} else if b == soldierMeleeMaterial && a != soldierMeleeMaterial {
				surface = a
			}
			if surface == "" {
				continue
			}
			name, err := r.soldierTemplate(fxRefOf(x.f.get("ImpactSound")), "melee impact")
			if err != nil {
				return err
			}
			if old, ok := out.melee[surface]; ok && old != soldierNameOrNil(name) {
				return fmt.Errorf("%s: %s x %s has two impact sounds", partName, soldierMeleeMaterial, surface)
			}
			out.melee[surface] = soldierNameOrNil(name)
		}
	}
	if len(out.materials) == 0 || len(out.melee) == 0 {
		return fmt.Errorf("%s: no soldier settings (%d) or knife relations (%d)", partName, len(out.materials), len(out.melee))
	}
	// 3. materials of the other levels that the run level lacks (Snow: only the snow maps' Materials_Win32 has it)
	for _, other := range soldierExtraLevels {
		if err := r.soldierExtraMaterials(out, other.level, other.materials); err != nil {
			return err
		}
	}
	r.soldierSnd = out
	return nil
}

// soldierSettingsRow is {footstep, land, prone} of one MaterialSoldierSoundSettings instance (template Names; null = ref null).
func (r *fxrustRun) soldierSettingsRow(set *b3Inst) (*omap, error) {
	row := om()
	for _, f := range [][2]string{{"footstep", "FootStepSound"}, {"land", "LandSound"}, {"prone", "ProneSound"}} {
		name, err := r.soldierTemplate(fxRefOf(set.f.get(f[1])), "MaterialSoldierSoundSettings."+f[1])
		if err != nil {
			return nil, err
		}
		row.set(f[0], soldierNameOrNil(name))
	}
	return row, nil
}

// soldierExtraLevels: materials (property row and knife row) read from another level's Materials_Win32 when the run level has no row of that name.
// The row's templates (Footsteps_Snow, Landing_Snow, ...) are shared partitions, so the run level's dbx resolves them.
var soldierExtraLevels = []struct {
	level     string
	materials []string
}{{"mp_007", []string{"Snow"}}}

// soldierExtraMaterials adds the property rows (MaterialRelationData with Material2 null -> SoldierSettings) of the named materials of
// levels/<level>/Materials_Win32 to out.materials; a material the run level already has is left as it is (the same reader as step 2 of
// soldierSoundWants). A level the install lacks, or a material it lacks, is an error: the row is wanted.
func (r *fxrustRun) soldierExtraMaterials(out *soldierSndData, level string, want []string) error {
	ctx, err := newAudioCtx(r.a.sc.game, level, r.a.out)
	if err != nil {
		return fmt.Errorf("soldier sounds: level %s: %w", level, err)
	}
	d := newB3Dbx(ctx)
	partName := "levels/" + ctx.sc.m.Name + "/Materials_Win32"
	p := d.load(partName)
	if p == nil {
		return fmt.Errorf("%s.dbx: missing", partName)
	}
	names := map[string]string{}
	for _, g := range p.order {
		in := p.inst[g]
		if in.typ == "Entity.MaterialData" {
			n, _ := in.f.get("Name").(string)
			names[g] = n
		}
	}
	for _, w := range want {
		if err := r.soldierExtraMelee(out, p, names, partName, w); err != nil {
			return err
		}
		if out.materials[w] != nil {
			continue
		}
		var row *omap
		for _, g := range p.order {
			in := p.inst[g]
			if in.typ != "Entity.MaterialRelationData" {
				continue
			}
			if names[fxLower(fxRefOf(in.f.get("Material1")))] != w || names[fxLower(fxRefOf(in.f.get("Material2")))] != "" {
				continue
			}
			for _, rr := range b3RefsOf(in.f.get("Data")) {
				x := p.inst[fxLower(rr)]
				if x == nil || x.typ != "GameSharedResources.MaterialPropertySoundData" {
					continue
				}
				ss := fxRefOf(x.f.get("SoldierSettings"))
				if ss == "" {
					continue
				}
				set, _, _ := d.resolve(ss, partName)
				if set == nil || set.typ != "GameSharedResources.MaterialSoldierSoundSettings" {
					return fmt.Errorf("%s: %s SoldierSettings %s is not a MaterialSoldierSoundSettings", partName, w, ss)
				}
				if row, err = r.soldierSettingsRow(set); err != nil {
					return err
				}
			}
		}
		if row == nil {
			return fmt.Errorf("%s: no soldier settings for material %s", partName, w)
		}
		out.materials[w] = row
		fmt.Printf("[soldier-sounds] material %s read from level %s\n", w, ctx.sc.m.Name)
	}
	return nil
}

// soldierExtraMelee adds the knife row of material w (MaterialRelationSoundData.ImpactSound of the relation MeleeAttack x w, either order; the
// same rule as step 2 of soldierSoundWants) from the other level's Materials_Win32 p when the run level has none. A level without that
// relation is an error: the row is wanted.
func (r *fxrustRun) soldierExtraMelee(out *soldierSndData, p *b3Part, names map[string]string, partName, w string) error {
	if _, ok := out.melee[w]; ok {
		return nil
	}
	found := false
	for _, g := range p.order {
		in := p.inst[g]
		if in.typ != "Entity.MaterialRelationData" {
			continue
		}
		a := names[fxLower(fxRefOf(in.f.get("Material1")))]
		b := names[fxLower(fxRefOf(in.f.get("Material2")))]
		if !(a == soldierMeleeMaterial && b == w) && !(b == soldierMeleeMaterial && a == w) {
			continue
		}
		for _, rr := range b3RefsOf(in.f.get("Data")) {
			x := p.inst[fxLower(rr)]
			if x == nil || x.typ != "GameSharedResources.MaterialRelationSoundData" {
				continue
			}
			name, err := r.soldierTemplate(fxRefOf(x.f.get("ImpactSound")), "melee impact")
			if err != nil {
				return err
			}
			if old, ok := out.melee[w]; ok && old != soldierNameOrNil(name) {
				return fmt.Errorf("%s: %s x %s has two impact sounds", partName, soldierMeleeMaterial, w)
			}
			out.melee[w] = soldierNameOrNil(name)
			found = true
		}
	}
	if !found {
		return fmt.Errorf("%s: no %s x %s impact sound", partName, soldierMeleeMaterial, w)
	}
	fmt.Printf("[soldier-sounds] knife surface %s read from %s\n", w, partName)
	return nil
}

// soldierSoundFile is soldier-sounds.json.
func (r *fxrustRun) soldierSoundFile() fxrustFile {
	s := r.soldierSnd
	mats := om()
	var keys []string
	for k := range s.materials {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		mats.set(k, s.materials[k])
	}
	melee := om()
	keys = keys[:0]
	for k := range s.melee {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		melee.set(k, s.melee[k])
	}
	fmt.Printf("[soldier-sounds] level %s materials %d knife surfaces %d\n", s.level, len(s.materials), len(s.melee))
	notes := "Which sound graph template (key of common/fx/sound-graphs.json templates = SoundTemplate Name) a soldier plays. " +
		"soldier = Objects/Soldiers/Common/DefaultSoldierSound.dbx SoldierSoundData: a template field -> its Name (null = ref null), the number fields as the dbx has them (TimeBetweenTriggers struct, FootStepAnimTrigPositions3P list, ...). " +
		"materials[MaterialData Name] = the property row (MaterialRelationData, Material2 null) MaterialPropertySoundData.SoldierSettings -> MaterialSoldierSoundSettings {footstep: FootStepSound, land: LandSound, prone: ProneSound} (null = ref null); a material without SoldierSettings is absent. " +
		"melee.surfaces[MaterialData Name] = MaterialRelationSoundData.ImpactSound of the relation melee.material x that material (either order). level = the Materials_Win32.dbx read; a material it lacks (Snow) has both rows from mp_007."
	return fxrustJSON("soldier-sounds.json", "dbx Objects/Soldiers/Common/DefaultSoldierSound.dbx, dbx levels/<level>/Materials_Win32.dbx",
		om("version", 1, "notes", notes, "level", s.level, "soldier", s.soldier, "materials", mats,
			"melee", om("material", soldierMeleeMaterial, "surfaces", melee)))
}
