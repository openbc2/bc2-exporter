package main

// The vehicle-fx pack: data/common/vehicle-fx/{effects.json, PROVENANCE.md}. The original particle effects a vehicle's damage states,
// part breaks and wreck name (VehicleEntityData HealthZone Effect / CriticallyDamagedEffect / PreExplosionEffect, part HealthStateData
// Effects, the <V>_Wreck banger's HealthStateData / EffectComponentData), projected like <map>/ambient-fx/effects.json (b2Emitter + the
// entityTransform of every emitter; ParticleMesh emitters and other components listed, not projected). Effect keys = the last path
// component, lower case (the names the dbx refs carry). Read from the Arica archives (the emitters live in levels/mp_006cq).
// Used by client/render/vehicle-damage-fx.js.

import (
	"fmt"
	"strings"
)

func init() {
	registerAudioPack(audioPack{name: "vehicle-fx", dir: "common/vehicle-fx", build: buildVehicleFx})
}

// vfxEffects: game paths of the effects named by Objects/Vehicles/Land/{T90,M1A2,QuadBike}/{<V>,<V>_Wreck}.dbx (lower case, as the refs).
var vfxEffects = []string{
	// damage states (VehicleEntityData)
	"fx/vehicles/damagestate/damagesmoke/medium/fx_damagestate_smokexz_m",
	"fx/vehicles/damagestate/damagesmoke/medium/fx_damagestate_smoke_tall_m",
	"fx/vehicles/damagestate/damagesmoke/large/fx_damagestate_smokez_l",
	"fx/vehicles/damagestate/damagesmoke/small/fx_damagestate_smokexz_s",
	"fx/vehicles/damagestate/damagecritical/fx_damagestate_critical_m",
	"fx/explostions/vehicleexplosions/tanks/fx_vexp_preexplosion_tanks",
	"fx/explostions/vehicleexplosions/small/fx_vexp_preexplosion_small",
	"fx/explostions/vehicleexplosions/tanks/fx_vexp_tanks", // death explosion (ExplosionEntityData DetonationEffect)
	"fx/explostions/vehicleexplosions/small/fx_vexp_small",
	// the wreck banger
	"fx/firesmoke/heavyfire/fx_heavyfire_l",
	"fx/firesmoke/heavyfire/fx_heavyfire_s",
	"fx/explostions/gasexplosions/fx_flamedparts_onground",
	"fx/firesmoke/smokepillarsoft/fx_smokepillarsoft_s",
	"fx/explostions/vehicleexplosions/tanks/fx_vexp_wreckdetonation",
	"fx/explostions/vehicleexplosions/small/fx_vexp_wreckdetonation_small",
	// part breaks
	"effects/destruction/specific/vehicles/land/t90/effect_t90_partlight_01",
	"effects/destruction/specific/vehicles/land/t90/effect_t90_partheavy_01",
	"effects/destruction/specific/vehicles/land/m1a2/effect_m1a2_partlight_01",
	"effects/destruction/specific/vehicles/land/m1a2/effect_m1a2_partheavy_01",
	"effects/destruction/specific/vehicles/land/quadbike/effect_quadbike_partlight_01",
	"effects/destruction/generic/vehicles/effect_vehiclepartdestruction_01",
	"effects/destruction/generic/vehicles/effect_vehiclepartdestruction_s_01",
	"effects/destruction/generic/vehicles/effect_vehiclepartdestruction_m_01",
	"effects/destruction/generic/vehicles/effect_vehiclepartdestruction_l_01",
	"effects/destruction/generic/vehicles/effect_vehicleparttrailsmoke_01",
	// the Engineer repair tool PWR-700 (powertool_firing.dbx FireEffects1p / 3p, OverHeatEffect = ..._generic_small; RepairGlow is not referenced by any dbx)
	"fx/weapons/misc/repairtool/fx_repairtool_wirlsmoke",
	"fx/weapons/misc/repairtool/fx_repairtool_repairglow",
	"fx/weapons/misc/overheat/fx_wpn_overheat_generic_small",
	// ground interaction (levels/mp_006cq Materials MaterialRelationVehicleData): WheelEffect of Civilian_Vehicle (the quad) x Dirt / Gravel / Sand / Tarmac,
	// TrackEffect of Tank x the same four (SeaBed = the dirt effects)
	"fx/vehicles/groundinteraction/wheelsmoke/fx_wheelsmoke_dirt",
	"fx/vehicles/groundinteraction/wheelsmoke/fx_wheelsmoke_gravel",
	"fx/vehicles/groundinteraction/wheelsmoke/fx_wheelsmoke_sand",
	"fx/vehicles/groundinteraction/wheelsmoke/fx_wheelsmoke_tarmac",
	"fx/vehicles/groundinteraction/tracksmoke/fx_tracksmoke_dirt",
	"fx/vehicles/groundinteraction/tracksmoke/fx_tracksmoke_gravel",
	"fx/vehicles/groundinteraction/tracksmoke/fx_tracksmoke_sand",
	"fx/vehicles/groundinteraction/tracksmoke/fx_tracksmoke_tarmac",
}

// vfxChild: the child emitter a ParticleMesh emitter names in its EmitterData processor (PtEmitter: every mesh particle carries
// its own emitter; FX_FlamedParts_onGround = up to 7 metal shards, each with a small fire), projected as a quad emitter of its
// own (a stand-in entity: probability 1, the parent's instance cap). ok false = the mesh emitter has no child.
func (a *audioCtx) vfxChild(en *sdNode, emFile string) (key string, child *omap, ok bool, err error) {
	_, doc, err := a.dbxFile(strings.TrimSuffix(strings.TrimPrefix(emFile, "dbx/"), ".json"))
	if err != nil {
		return "", nil, false, err
	}
	datas := newDbxView(doc).ofType("Emitter.EmitterData")
	if len(datas) == 0 {
		return "", nil, false, nil
	}
	ref := sdRefOf(sdFields(datas[0])["Emitter"])
	if ref == "" || ref == "null" {
		return "", nil, false, nil
	}
	maxInst := int64(1)
	if mi := sdFields(en)["MaxInstanceCount"]; mi != nil && len(mi.Int32) > 0 {
		maxInst = mi.Int32[0]
	}
	entity := &sdNode{Tag: "instance", Attrs: map[string]string{"guid": en.Attrs["guid"]}, Children: []*sdNode{
		{Tag: "field", Attrs: map[string]string{"name": "Emitter", "ref": ref}},
		{Tag: "field", Attrs: map[string]string{"name": "SpawnProbability"}, Float32: []any{1.0}},
		{Tag: "field", Attrs: map[string]string{"name": "MaxInstanceCount"}, Int32: []int64{maxInst}},
	}}
	child, err = a.b2Emitter(entity)
	if err != nil {
		return "", nil, false, err
	}
	child.set("entityTransform", om("right", []any{1.0, 0.0, 0.0}, "up", []any{0.0, 1.0, 0.0}, "forward", []any{0.0, 0.0, 1.0}, "translation", []any{0.0, 0.0, 0.0}))
	parts := strings.Split(b2RefTail.ReplaceAllString(ref, ""), "/")
	return strings.ToLower(parts[len(parts)-1]), child, true, nil
}

// vfxMeshOnly: the projection b2Emitter makes (name, source, template, processors) without its required-processor check, for
// ParticleMesh emitters only (nil otherwise or on any read error). The mesh is not drawn, so no size / texture processor is needed.
func (a *audioCtx) vfxMeshOnly(en *sdNode) *omap {
	m := b2EmRef.FindStringSubmatch(sdRefOf(sdFields(en)["Emitter"]))
	if m == nil {
		return nil
	}
	file := "dbx/levels/mp_006cq/" + m[1] + ".dbx.json"
	_, doc, err := a.dbxFile("levels/mp_006cq/" + m[1] + ".dbx")
	if err != nil {
		return nil
	}
	inst := newDbxView(doc)
	tpls := inst.ofType("Emitter.EmitterTemplateData")
	if len(tpls) == 0 || sdText(sdFields(tpls[0])["EmittableType"]) != "ParticleMesh" {
		return nil
	}
	processors := om()
	for _, n := range inst.all {
		pt := sdFields(n)["ProcessorType"]
		if pt == nil || pt.Text == nil || *pt.Text == "" {
			continue
		}
		entry := b2Project(n, nil)
		ev, err := b2Evaluators(n, inst)
		if err != nil {
			return nil
		}
		if len(ev) > 0 {
			entry.set("evaluators", ev)
		}
		if en := sdFields(n)["Enable"]; en != nil && en.BytesHex != nil && *en.BytesHex == "00" {
			entry.set("enable", false)
		}
		processors.set(strings.TrimPrefix(*pt.Text, "Pt"), entry)
	}
	sp, _ := sdNum(sdFields(en)["SpawnProbability"])
	parts := strings.Split(m[1], "/")
	return om("name", parts[len(parts)-1], "spawnProbability", sp, "maxInstanceCount", rkInt(sdFields(en)["MaxInstanceCount"]),
		"source", om("file", file, "emitterGuid", strings.ToUpper(m[2]), "entityGuid", en.Attrs["guid"]),
		"template", b2Project(tpls[0], b2TemplateOnly), "processors", processors)
}

// vfxMeshKids: what vfxEffect found under the ParticleMesh emitters of one effect: the parents (their projection + entityTransform
// + child key; the mesh is not served) and the child emitters by key.
type vfxMeshKids struct {
	parents  []any
	children *omap
}

// vfxEffect projects one EffectAsset: its emitter components (quad emitters), plus what was skipped.
func (a *audioCtx) vfxEffect(path string) (*omap, vfxMeshKids, error) {
	kids := vfxMeshKids{parents: []any{}, children: om()}
	rec := a.sc.store.index[path+".dbx"]
	if rec == nil {
		return nil, kids, fmt.Errorf("dbx file %s.dbx missing", path)
	}
	source := "dbx/" + rec.e.Name + ".json"
	_, doc, err := a.dbxFile(path + ".dbx")
	if err != nil {
		return nil, kids, err
	}
	by := newDbxView(doc)
	assets := by.ofType("Entity.EffectAsset")
	if len(assets) == 0 || strings.ToLower(sdText(sdFields(assets[0])["Name"])) != path {
		return nil, kids, fmt.Errorf("dbx: %s is not %s", source, path)
	}
	asset := assets[0]
	root := by.must(rkRef(sdFields(asset)["Object"]))
	skippedComps, skippedEm, emitters := []any{}, []any{}, []any{}
	var ents []*sdNode
	for _, r := range sdRefList(sdFields(root)["Components"]) {
		c := by.by[strings.ToLower(r)]
		switch {
		case c == nil:
			skippedComps = append(skippedComps, nil)
		case c.Attrs["type"] == "Emitter.EmitterEntityData":
			ents = append(ents, c)
		default:
			skippedComps = append(skippedComps, c.Attrs["type"])
		}
	}
	for _, en := range ents {
		em, e := a.b2Emitter(en)
		if e != nil && a.vfxMeshOnly(en) != nil { // a mesh emitter b2Emitter refuses (no SpawnSize: FX_FlamedParts_onGround's shard parent): projected leniently
			em, e = a.vfxMeshOnly(en), nil
		}
		if e != nil {
			parts := strings.Split(sdRefOf(sdFields(en)["Emitter"]), "/")
			skippedEm = append(skippedEm, parts[len(parts)-2]+": "+e.Error())
			continue
		}
		tpl, _ := em.get("template")
		if et, _ := tpl.(*omap).get("emittableType"); et == "ParticleMesh" {
			nm, _ := em.get("name")
			skippedEm = append(skippedEm, nm.(string)+": ParticleMesh")
			src, _ := em.get("source")
			file, _ := src.(*omap).get("file")
			key, child, ok, e := a.vfxChild(en, file.(string))
			if e != nil {
				return nil, kids, e
			}
			if ok {
				em.set("entityTransform", rkTransform(en))
				em.set("child", key)
				kids.parents = append(kids.parents, em)
				kids.children.set(key, child)
			}
			continue
		}
		em.set("entityTransform", rkTransform(en))
		if src, ok := em.get("source"); ok { // a quad emitter with a PtEmitter processor (FX_VExp_Tanks smoketrail_parent): every particle carries the child emitter; the child becomes an effect of its own (childOf)
			file, _ := src.(*omap).get("file")
			key, child, ok, e := a.vfxChild(en, file.(string))
			if e != nil {
				return nil, kids, e
			}
			if ok {
				em.set("child", key)
				kids.children.set(key, child)
			}
		}
		emitters = append(emitters, em)
	}
	return om("name", sdText(sdFields(asset)["Name"]), "assetGuid", asset.Attrs["guid"], "source", source, "maxInstanceCount", rkInt(sdFields(root)["MaxInstanceCount"]),
		"skippedComponents", skippedComps, "skippedEmitters", skippedEm, "emitters", emitters), kids, nil
}

func buildVehicleFx(a *audioCtx) (files []audioFile, err error) {
	defer func() {
		if r := recover(); r != nil {
			if e, ok := r.(error); ok {
				err = e
				return
			}
			panic(r)
		}
	}()
	if a.mapID != "arica" {
		return nil, fmt.Errorf("vehicle-fx is built from the arica archives only")
	}
	effects, meshParents, childFx := om(), om(), om()
	leftOut := []any{}
	var lines []string
	for _, path := range vfxEffects {
		fx, kids, e := a.vfxEffect(path)
		if e != nil {
			return nil, e
		}
		key := path[strings.LastIndex(path, "/")+1:]
		if len(kids.parents) > 0 { // ParticleMesh emitters with a child emitter: the parent's numbers go to meshParents
			meshParents.set(key, kids.parents)
		}
		src, _ := fx.get("source")
		for i, ck := range kids.children.keys { // every child emitter (of a mesh parent or of a quad emitter's PtEmitter) becomes an effect of its own
			childFx.set(ck, om("name", ck, "assetGuid", nil, "source", src, "maxInstanceCount", 1, "skippedComponents", []any{}, "skippedEmitters", []any{}, "emitters", []any{kids.children.vals[i]}, "childOf", key))
		}
		em, _ := fx.get("emitters")
		sk, _ := fx.get("skippedEmitters")
		lines = append(lines, fmt.Sprintf("| %s | %d | %d |", key, len(em.([]any)), len(sk.([]any))))
		if len(em.([]any)) == 0 {
			leftOut = append(leftOut, key)
			continue
		}
		effects.set(key, fx)
	}
	for i, ck := range childFx.keys {
		if !effects.has(ck) {
			effects.set(ck, childFx.vals[i])
		}
	}
	notes := "Vehicle damage states, part breaks and wrecks. Same format as <map>/ambient-fx/effects.json (values copied from the dbx) + per emitter `entityTransform` (right / up / forward / translation rows of the emitter inside the effect). ParticleMesh emitters and other components skipped; effects without a quad emitter are listed in leftOut. meshParents: per effect, its ParticleMesh emitters that carry a child emitter (EmitterData / PtEmitter): their projection (count, speed, direction, box, UpdateAge = how long each mesh particle and its child live) + entityTransform + child = the effect key of the child emitter (in effects, childOf = the parent effect); the meshes themselves are not served."
	body := []byte(jsStringify(om("version", 1, "notes", notes, "leftOut", leftOut, "effects", effects, "meshParents", meshParents), 1) + "\n")
	prov := bt(fmt.Sprintf(`# data/common/vehicle-fx provenance (§bc2export audio --map arica --only vehicle-fx§, exporter source file vehiclefx.go)
Why: the original particle effects of the vehicles' damage states (HealthZone Effect below the low-health line, CriticallyDamagedEffect, PreExplosionEffect), part breaks (HealthStateData Effects) and wrecks (<V>_Wreck banger: heavy fire, flamed parts, smoke pillar), used by §client/render/vehicle-damage-fx.js§. Inputs: §dbx/FX/**§, §dbx/Effects/Destruction/**§ and the emitters under §dbx/levels/mp_006cq/§ of the Arica archives.

| file | bytes | sha256 |
|---|---|---|
| vehicle-fx/effects.json | %d | %s |

| effect | quad emitters | skipped emitters |
|---|---|---|
%s
`, len(body), sha256Hex(body), strings.Join(lines, "\n")))
	dir := audioDir("vehicle-fx")
	return []audioFile{{dir + "/effects.json", body}, {dir + "/PROVENANCE.md", []byte(prov)}}, nil
}
