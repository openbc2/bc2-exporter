package main

// The projectiles data pack of the Rust port (OpenBC2 docs/projectiles-design.md section 6 "A1", format note docs/formats-projectiles.md):
//   <out>/common/projectiles/projectiles.json   five kinds (hand grenade, 40 mm underslung, RPG-7, M136, Carl Gustaf): every value of the design
//                                               table 1.1 (Shot, entity, explosion, backblast, fire logic, reload, ammo, effects, mesh, fly-by, lock)
//                                               plus vehicle projectile explosion data
//   <out>/common/projectiles/meshes.bin        the flying hand grenade, the 40 mm shell and the rocket in one binary with a JSON header
//   <out>/common/projectiles/PROVENANCE-projrust.md
// and, written by the fxrust pack (fxrust.go calls the methods at the end of this file), into <out>/common/fx/:
//   relations.json   levels[level].explosions: the relation rows of the explosion / direct-hit materials x every surface
//   effects.json     the detonation, trail and muzzle effects of the five kinds (+ FX_Detonation_L)
//   explosion-sounds.json (+ waves/)   the sound templates of those effects, the launcher fire sounds, the grenade / launcher animation sounds
//                                      and the grenade scrape (bounce) sounds
// Run: bc2export audio --only fxrust,projrust --out <data root>   (both packs read the same dbx rows through projLoad).
// Nothing is chosen by file name except the five firing partitions, the extra effect FX_Detonation_L (no firing names it, re:S2613) and the two animation folders of the sound table; every value is read from the dbx archives.

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strings"
)

func init() {
	registerAudioPack(audioPack{name: "projrust", dir: "common/projectiles", build: buildProjRust})
}

// projKind names the dbx partitions of one projectile kind: the WeaponFiringData and the SoldierWeaponData (lock data, weapon name).
type projKind struct {
	id, firing, main string
}

var projKinds = []projKind{
	{"hand_grenade", "Objects/Weapons/Handheld/HandGrenade/HandGrenade_Firing", "Objects/Weapons/Handheld/HandGrenade/HandGrenade"},
	{"ugl_40mm", "Objects/Weapons/Handheld/UL_rgl_HK416/UL_rgl_HK416_Firing", "Objects/Weapons/Handheld/UL_rgl_HK416/UL_rgl_HK416"},
	{"rpg7", "Objects/Weapons/Handheld/RU_at_RPG7/RU_at_RPG7_Firing", "Objects/Weapons/Handheld/RU_at_RPG7/RU_at_RPG7"},
	{"m136", "Objects/Weapons/Handheld/US_at_M136/US_at_M136_Firing", "Objects/Weapons/Handheld/US_at_M136/US_at_M136"},
	{"carl_gustaf", "Objects/Weapons/Handheld/MEC_at_CarlGustaf/MEC_at_CarlGustaf_Firing", "Objects/Weapons/Handheld/MEC_at_CarlGustaf/MEC_at_CarlGustaf"},
}

// projStandKinds are the stationary weapons whose projectile the client draws from its own entry (standKinds[id], the same shape as kinds[id]):
// a stand has a WeaponComponentData, no SoldierWeaponData (main = ""), so weapon.name / weaponClass / mainDbx and lock are null.
var projStandKinds = []projKind{
	{"kornet", "Objects/Weapons/Stationary/RU_at_Kornet/RU_at_Kornet_Firing", ""},
}

// projVehicleWeaponKinds are the vehicle weapons whose projectile the client draws from its own entry (vehicleKinds[id], the same shape as
// kinds[id]): like a stand, a vehicle weapon has no SoldierWeaponData (main = ""). The UAV's Hellfire (UAV_Firing PrimaryFire -> Hellfire
// MissileEntityData: mesh, trail, ProjectileFireSound, engine).
var projVehicleWeaponKinds = []projKind{
	{"uav_hellfire", "Objects/Vehicles/Air/UAV/UAV_Firing", ""},
}

// projAllKinds is the read order of every drawn kind: the soldier kinds, the stand kinds, the vehicle weapon kinds.
func projAllKinds() []projKind {
	var all []projKind
	all = append(all, projKinds...)
	all = append(all, projStandKinds...)
	all = append(all, projVehicleWeaponKinds...)
	return all
}

func projIsVehicleWeaponKind(id string) bool {
	for _, k := range projVehicleWeaponKinds {
		if k.id == id {
			return true
		}
	}
	return false
}

// Shared runtime kinds use the first firing partition's data. Verify that the
// other vehicle in the class has the same BlastImpulse before sharing it.
var projVehicleKinds = []struct {
	id     string
	firing []string
}{
	{"tank_shell", []string{"Objects/Vehicles/Land/T90/T90_Firing", "Objects/Vehicles/Land/M1A2/M1A2_Firing"}},
	{"ifv_cannon", []string{"Objects/Vehicles/Land/M3A3/M3A3_Firing", "Objects/Vehicles/Land/BMD3/BMD3_Firing"}},
	{"kornet", []string{"Objects/Weapons/Stationary/RU_at_Kornet/RU_at_Kornet_Firing"}},
	{"uav_hellfire", []string{"Objects/Vehicles/Air/UAV/UAV_Firing"}},
}

// Effects the pack needs although no firing of the five kinds names them (re:S2614: FX_Detonation_L).
var projExtraEffects = []string{"FX/Explostions/Detonations/Generic/FX_Detonation_L"}

// The sound table of the animation -> sound map (levels/<level>/animationsoundmap): the animation folders below
// animations/weapons/handheld/ whose rows are exported (pin / throw of the hand grenade, reload of the 40 mm launcher).
var projAnimKinds = map[string]string{"hand_grenade": "handgrenade", "ugl_40mm": "ul_rgl_hk416"}

// The materials whose relation rows are exported (relations.json explosions block). Names as the MaterialData of the level spells them.
// C4_explosion, MortarStrike_explosion and MortarStrike (the mortar shell direct hit) are the gadget rows (docs/formats-gadgets.md);
// MeleeAttack (the defibrillator shock bullet) and Powertool (the repair tool bullet) are the bullet-material damage rows the soldier hit table needs
// (re:S2615); the firearm bullet materials also stay in the effect / decal / sound block (fxrustBulletMats); their damage rows are listed below (destruction E1).
// They are appended at the end so no earlier pair moves.
var projRelMats = []string{"Handgrenade_explosion", "40mm_grenade_explosion", "RPG_explosion", "Small_explosion", "40mm_Grenade", "Handgrenade_object", "MissileGrenade",
	"C4_explosion", "MortarStrike_explosion", "MortarStrike", "MeleeAttack", "Powertool",
	// destruction port (docs/destruction-design.md section 4 E1): the knife (MeleeDestruction), the tank / helicopter / rocket rows and the firearm
	// bullet materials, whose damage rows against the part materials (Wood_Fragile, Metal_Light, trees ...) the `bullets` block does not carry
	// (it holds effect / decal / sound only). A material a level lacks is skipped with a problem line.
	"MeleeDestruction", "Rocket_explosion", "TankShell_explosion", "TankShell", "Hellfire", "Bullet", "HMG_bullet", "Sniper_bullet", "Shotgun_pellet",
	// vehicle port (re:S2616, re:S0400 contact damage): the vehicle entity materials against every surface
	// (collision multiplier / threshold, protection, ...). Medium_Tank exists only in the MP_007 / MP_001 / bc1_oasis files (skipped with a problem line elsewhere).
	"Tank", "Civilian_Vehicle", "Medium_Tank", "Vehicle_Part_Metal", "Vehicle_Part_Armored",
	// IFV cannon (M3A3 / BMD3) projectile materials: the surface hit effect of the BMP shell (w59-ifvrel); appended so no earlier pair moves.
	"MediumTank_shell", "AA_explosion",
	// the Humvee's entity material (seats.json Material): its ground smoke rows (MaterialRelationVehicleData); appended so no earlier pair moves.
	"Armoured_Jeep"}

// The vehicle entity materials of projRelMats: only their MaterialRelationDamageData and MaterialRelationVehicleData (ground smoke) rows are exported.
var projVehicleMats = map[string]bool{"Tank": true, "Civilian_Vehicle": true, "Medium_Tank": true, "Vehicle_Part_Metal": true, "Vehicle_Part_Armored": true, "Armoured_Jeep": true}

// projData is one kind read from the archives.
type projData struct {
	kind projKind
	// canonical partition names
	firingPart, fnPart, projPart, explPart, muzzlePart, mainPart string
	// instances
	firing, fn, proj, expl, muzzle, main, fxData, lockCtl *b3Inst
}

func projCanon(a *audioCtx, part string) string {
	rec := a.sc.store.index[fxLower(part)+".dbx"]
	if rec == nil {
		return part
	}
	return strings.TrimSuffix(rec.e.Name, ".dbx")
}

func projFirst(p *b3Part, typ string) *b3Inst {
	for _, g := range p.order {
		if p.inst[g].typ == typ {
			return p.inst[g]
		}
	}
	return nil
}

// projDbx loads dbx partitions like b3Dbx, but keeps the vector fields. b3Value turns a "complex" node that carries a float32 list
// (Shot.InitialSpeed, InitialDirection, InitialPosition, the offsets of the fire effects) into an empty object; projValue turns it into the list.
type projDbx struct {
	d     *b3Dbx
	cache map[string]*b3Part
}

func newProjDbx(d *b3Dbx) *projDbx { return &projDbx{d: d, cache: map[string]*b3Part{}} }

// projValue is b3Value (audioweaponextra.go:79) with one change: a complex node with a float32 list and no children is that list.
func projValue(n *b3Node) any {
	switch n.Tag {
	case "complex":
		if n.Float32 != nil && len(n.Children) == 0 {
			out := make([]any, len(n.Float32))
			for k, x := range n.Float32 {
				// a component the dbx writes as "NaN" / "Inf" / "-Inf" (a string in the list) keeps that sentinel
				// (same spelling as projNum: "NaN", "Infinity", "-Infinity")
				if v, ok := x.(float64); ok {
					out[k] = v
				} else if s, _ := x.(string); s == "Inf" {
					out[k] = "Infinity"
				} else if s == "-Inf" {
					out[k] = "-Infinity"
				} else {
					out[k] = x
				}
			}
			return out
		}
		o := &b3Obj{m: map[string]any{}}
		for _, c := range n.Children {
			k, ok := c.Attrs["name"]
			if !ok {
				k = "?"
			}
			if _, seen := o.m[k]; !seen {
				o.keys = append(o.keys, k)
			}
			o.m[k] = projValue(c)
		}
		return o
	case "array":
		out := []any{}
		for _, c := range n.Children {
			out = append(out, projValue(c))
		}
		return out
	}
	return b3Value(n)
}

// load is b3Dbx.load (audioweaponextra.go:237) / parse (:205) with projValue.
func (p *projDbx) load(partition string) *b3Part {
	key := strings.ToLower(partition)
	if part, ok := p.cache[key]; ok {
		return part
	}
	var out *b3Part
	if js := p.d.partJSON(partition); js != nil {
		var doc b3Doc
		if err := json.Unmarshal(js, &doc); err == nil {
			out = &b3Part{inst: map[string]*b3Inst{}}
			for _, part := range doc.Tree {
				for _, c := range part.Children {
					if c.Tag != "instance" {
						continue
					}
					fields := &b3Obj{m: map[string]any{}}
					for _, ch := range c.Children {
						k, ok := ch.Attrs["name"]
						if !ok {
							k = "?"
						}
						if _, seen := fields.m[k]; !seen {
							fields.keys = append(fields.keys, k)
							fields.m[k] = projValue(ch)
						}
					}
					g := strings.ToLower(c.Attrs["guid"])
					if _, seen := out.inst[g]; !seen {
						out.order = append(out.order, g)
					}
					out.inst[g] = &b3Inst{c.Attrs["type"], c.Attrs["id"], fields}
				}
			}
		}
	}
	p.cache[key] = out
	return out
}

// resolve is b3Dbx.resolve (audioweaponextra.go:251): (instance, partition as given).
func (p *projDbx) resolve(ref, cur string) (*b3Inst, string) {
	if ref == "" || ref == "null" {
		return nil, ""
	}
	part, guid := cur, ref
	if i := strings.LastIndex(ref, "/"); i >= 0 {
		part, guid = ref[:i], ref[i+1:]
	}
	pt := p.load(part)
	if pt == nil {
		return nil, ""
	}
	return pt.inst[strings.ToLower(guid)], part
}

// projResolve follows a ref field of an instance of partition cur; nil for a null ref.
func projResolve(a *audioCtx, d *projDbx, cur string, ref any) (*b3Inst, string, error) {
	s, _ := ref.(b3Ref)
	if s == "" || s == "null" {
		return nil, "", nil
	}
	in, part := d.resolve(string(s), cur)
	if in == nil {
		return nil, "", fmt.Errorf("ref %s (from %s) does not resolve", s, cur)
	}
	return in, projCanon(a, part), nil
}

func projLoadFiring(a *audioCtx, d *projDbx, k projKind) (*projData, error) {
	pd := &projData{kind: k}
	fp := d.load(k.firing)
	if fp == nil {
		return nil, fmt.Errorf("%s: partition %s not found", k.id, k.firing)
	}
	pd.firing = projFirst(fp, "GameSharedResources.WeaponFiringData")
	if pd.firing == nil {
		return nil, fmt.Errorf("%s: %s has no WeaponFiringData", k.id, k.firing)
	}
	pd.firingPart = projCanon(a, k.firing)
	var err error
	pd.fn, pd.fnPart, err = projResolve(a, d, k.firing, pd.firing.f.get("PrimaryFire"))
	if err != nil || pd.fn == nil {
		return nil, fmt.Errorf("%s: PrimaryFire: %v", k.id, err)
	}
	shot := fxObj(pd.fn.f.get("Shot"))
	pd.proj, pd.projPart, err = projResolve(a, d, pd.fnPart, shot.get("ProjectileData"))
	if err != nil || pd.proj == nil {
		return nil, fmt.Errorf("%s: Shot.ProjectileData: %v", k.id, err)
	}
	pd.expl, pd.explPart, err = projResolve(a, d, pd.projPart, pd.proj.f.get("Explosion"))
	if err != nil || pd.expl == nil {
		return nil, fmt.Errorf("%s: Explosion: %v", k.id, err)
	}
	if pd.expl.typ != "GameSharedResources.ExplosionEntityData" {
		return nil, fmt.Errorf("%s: %s projectile Explosion is %s, expected ExplosionEntityData", k.id, pd.firingPart, pd.expl.typ)
	}
	return pd, nil
}

func projLoad(a *audioCtx, d *projDbx, k projKind) (*projData, error) {
	pd, err := projLoadFiring(a, d, k)
	if err != nil {
		return nil, err
	}
	shot := fxObj(pd.fn.f.get("Shot"))
	pd.muzzle, pd.muzzlePart, err = projResolve(a, d, pd.fnPart, shot.get("MuzzleExplosion"))
	if err != nil {
		return nil, fmt.Errorf("%s: Shot.MuzzleExplosion: %v", k.id, err)
	}
	if k.main == "" {
		// a stand or vehicle weapon (projStandKinds, projVehicleWeaponKinds): no SoldierWeaponData, no weapon effects / lock
		return pd, nil
	}
	mp := d.load(k.main)
	if mp == nil {
		return nil, fmt.Errorf("%s: partition %s not found", k.id, k.main)
	}
	pd.main = projFirst(mp, "GameSharedResources.SoldierWeaponData")
	if pd.main == nil {
		return nil, fmt.Errorf("%s: %s has no SoldierWeaponData", k.id, k.main)
	}
	pd.mainPart = projCanon(a, k.main)
	pd.fxData, _, err = projResolve(a, d, k.main, pd.main.f.get("Effects"))
	if err != nil {
		return nil, fmt.Errorf("%s: Effects: %v", k.id, err)
	}
	if pd.fxData != nil && pd.fxData.typ == "GameSharedResources.LockingWeaponEffectsData" {
		pd.lockCtl, _, err = projResolve(a, d, k.main, pd.fxData.f.get("LockingController"))
		if err != nil {
			return nil, fmt.Errorf("%s: LockingController: %v", k.id, err)
		}
	}
	return pd, nil
}

// ---- dbx values as JSON values

var projBoolHex = regexp.MustCompile(`^x[0-9a-f]{2}$`)

// projNum is a float32 slot of the dbx. A small integer stored in the slot reads as a denormal float (1.4e-45 = 1), so a
// nonzero denormal (exponent bits all zero, below 1.18e-38) is the integer; a genuine tiny float such as 1e-35 stays a float.
// The dbx node carries no field type, so the bit pattern is the only discriminator. An all-ones exponent is NaN / Infinity
// (the reader of b3Value keeps only the int32 view of those).
func projNum(v b3FI) any {
	bits := uint32(v.i)
	if bits&0x7f800000 == 0x7f800000 {
		if bits&0x007fffff != 0 {
			return "NaN"
		}
		if bits&0x80000000 != 0 {
			return "-Infinity"
		}
		return "Infinity"
	}
	if bits&0x7f800000 == 0 && bits&0x007fffff != 0 {
		return int(v.i)
	}
	return fxRound(v.f)
}

type projDump struct {
	a *audioCtx
}

// value turns a b3 value into a JSON value. cur = canonical partition of the instance (same-partition refs become "<partition>#<GUID>").
func (p *projDump) value(x any, cur string) any {
	switch v := x.(type) {
	case nil:
		return nil
	case b3Ref:
		s := string(v)
		if s == "null" || s == "" {
			return nil
		}
		i := strings.LastIndex(s, "/")
		if i < 0 {
			return cur + "#" + strings.ToUpper(s)
		}
		return projCanon(p.a, s[:i]) + "#" + strings.ToUpper(s[i+1:])
	case b3FI:
		return projNum(v)
	case string:
		if projBoolHex.MatchString(v) {
			return v != "x00"
		}
		return v
	case float64:
		if v == math.Trunc(v) && math.Abs(v) < 1e9 {
			return int(v)
		}
		return fxRound(v)
	case int64:
		return int(v)
	case []any:
		out := make([]any, len(v))
		for i, e := range v {
			if f, ok := e.(float64); ok {
				out[i] = fxRound(f)
				continue
			}
			out[i] = p.value(e, cur)
		}
		return out
	case *b3Obj:
		return p.obj(v, cur, nil)
	}
	return fmt.Sprint(x)
}

func (p *projDump) obj(o *b3Obj, cur string, skip map[string]bool) *omap {
	out := om()
	if o == nil {
		return out
	}
	for _, k := range o.keys {
		if skip[k] {
			continue
		}
		out.set(k, p.value(o.m[k], cur))
	}
	return out
}

// Engine boilerplate of every entity instance and the noise of the firing function that no rule of the port reads.
var projSkipEntity = map[string]bool{"Components": true, "Enumeration": true, "Transform": true}
var projSkipFire = map[string]bool{"Dispersion": true, "WeaponDispersion": true, "OverHeat": true, "FireEffects1p": true, "FireEffects3p": true,
	"ReflectionSound": true}
var projSkipFiring = map[string]bool{"PrimaryFire": true, "WeaponSway": true}

func projVec3(x any) any {
	l, _ := x.([]any)
	if len(l) < 3 {
		return nil
	}
	out := make([]any, 3)
	for i := 0; i < 3; i++ {
		f, ok := l[i].(float64)
		if !ok {
			out[i] = l[i] // a "NaN" / "Infinity" sentinel stays as it is
			continue
		}
		out[i] = fxRound(f)
	}
	return out
}

// effectRef is the partition + key of an effect ref ("fx/weapons/trails/fx_trail_handgrenade/<guid>"); the partition must exist.
func projEffectOf(a *audioCtx, ref any) (any, any, error) {
	s := fxRefOf(ref)
	if s == "" {
		return nil, nil, nil
	}
	part := projCanon(a, b3Dir(s))
	if a.sc.store.index[fxLower(part)+".dbx"] == nil {
		return nil, nil, fmt.Errorf("effect partition %s is not in the archives", part)
	}
	return part, fxEffectKey(part), nil
}

func projFireEffects(a *audioCtx, list any) ([]any, error) {
	out := []any{}
	entries, _ := list.([]any)
	for _, e := range entries {
		eo := fxObj(e)
		part, key, err := projEffectOf(a, eo.get("Effect"))
		if err != nil {
			return nil, err
		}
		out = append(out, om("effect", part, "key", key, "offset", projVec3(eo.get("Offset")), "rotation", projVec3(eo.get("Rotation")),
			"zoomOffset", projVec3(eo.get("ZoomOffset")), "useZoomOffset", fxBool(eo.get("UseZoomOffset")), "zoomRotation", projVec3(eo.get("ZoomRotation")),
			"useZoomRotation", fxBool(eo.get("UseZoomRotation")), "disableDuringZoom", fxBool(eo.get("DisableDuringZoom"))))
	}
	return out, nil
}

// ---- meshes

type projMesh struct {
	key, stem, guid string
	m               *rkMesh
	// the LOD0 subsets in file order, each a range of m.idx (the Hellfire has two: mainbody_Main and mainbody_Glass)
	subsets  []projSubset
	glbBytes int
	glbSha   string
}

type projSubset struct {
	name, shader            string
	indexStart, indexCount int
}

// projReadMesh is every LOD0, non-ZOnly primitive of meshGLB(stem) (glbPrimitives) joined into one vertex / index list: a later
// subset's indices move by the vertices before it. The helpers of the rocket pack panic on a bad mesh.
func projReadMesh(a *audioCtx, stem string) (pm *projMesh, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("mesh %s: %v", stem, r)
		}
	}()
	glb := a.meshGLB(stem)
	prims, nMesh := glbPrimitives(glb)
	if len(prims) == 0 || nMesh != 1 {
		return nil, fmt.Errorf("mesh %s: %d glTF meshes, %d LOD0 primitives", stem, nMesh, len(prims))
	}
	m := &rkMesh{gamePath: prims[0].gamePath, subset: prims[0].subset, shader: prims[0].shader}
	var subsets []projSubset
	for _, p := range prims {
		if !strings.EqualFold(p.gamePath, stem) {
			return nil, fmt.Errorf("mesh %s: the glb is the asset %s", stem, p.gamePath)
		}
		nv := len(p.pos) / 3
		if len(p.idx)%3 != 0 || len(p.nrm) != nv*3 || len(p.uv) != nv*2 {
			return nil, fmt.Errorf("mesh %s: subset %s: inconsistent counts", stem, p.subset)
		}
		base := len(m.pos) / 3
		if base+nv > 65536 {
			return nil, fmt.Errorf("mesh %s: more than 65536 vertices", stem)
		}
		subsets = append(subsets, projSubset{name: p.subset, shader: p.shader, indexStart: len(m.idx), indexCount: len(p.idx)})
		for _, v := range p.idx {
			if int(v) >= nv {
				return nil, fmt.Errorf("mesh %s: subset %s: index out of range", stem, p.subset)
			}
			m.idx = append(m.idx, uint16(base+int(v)))
		}
		m.pos = append(m.pos, p.pos...)
		m.nrm = append(m.nrm, p.nrm...)
		m.uv = append(m.uv, p.uv...)
	}
	return &projMesh{stem: stem, m: m, subsets: subsets, glbBytes: len(glb), glbSha: sha256Hex(glb)}, nil
}

func pad4(b []byte) []byte {
	for len(b)%4 != 0 {
		b = append(b, 0)
	}
	return b
}

// projMeshBin writes meshes.bin (docs/formats-projectiles.md): "BC2PMSH1", u32 LE header length H (a multiple of 4), the JSON header
// (H bytes, padded with spaces), then the blob; every offset of the header is a byte offset into the blob.
func projMeshBin(meshes []*projMesh) []byte {
	var blob []byte
	list := om()
	for _, pm := range meshes {
		m := pm.m
		nv, ni := len(m.pos)/3, len(m.idx)
		inf := math.Inf(1)
		bounds := [6]float64{inf, inf, inf, -inf, -inf, -inf}
		for i := 0; i < len(m.pos); i += 3 {
			for c := 0; c < 3; c++ {
				v := float64(m.pos[i+c])
				bounds[c], bounds[3+c] = math.Min(bounds[c], v), math.Max(bounds[3+c], v)
			}
		}
		uvb := [4]float64{inf, inf, -inf, -inf}
		for i := 0; i < len(m.uv); i += 2 {
			u, v := float64(m.uv[i]), float64(m.uv[i+1])
			uvb[0], uvb[1], uvb[2], uvb[3] = math.Min(uvb[0], u), math.Min(uvb[1], v), math.Max(uvb[2], u), math.Max(uvb[3], v)
		}
		bnd, uvr := make([]any, 6), make([]any, 4)
		for i := range bnd {
			bnd[i] = r6(bounds[i])
		}
		for i := range uvr {
			uvr[i] = r6(uvb[i])
		}
		posOff := len(blob)
		for _, v := range m.pos {
			blob = binary.LittleEndian.AppendUint32(blob, math.Float32bits(v))
		}
		nrmOff := len(blob)
		for _, v := range m.nrm {
			blob = binary.LittleEndian.AppendUint32(blob, math.Float32bits(v))
		}
		uvOff := len(blob)
		for _, v := range m.uv {
			blob = binary.LittleEndian.AppendUint32(blob, math.Float32bits(v))
		}
		idxOff := len(blob)
		for _, v := range m.idx {
			blob = binary.LittleEndian.AppendUint16(blob, v)
		}
		blob = pad4(blob)
		var subsets []any
		for _, s := range pm.subsets {
			subsets = append(subsets, om("name", s.name, "shader", s.shader, "indexStart", s.indexStart, "indexCount", s.indexCount))
		}
		list.set(pm.key, om("partition", pm.stem, "assetGuid", pm.guid, "source", "meshes/"+pm.stem+".glb", "subset", m.subset,
			"vertices", nv, "indices", ni, "triangles", ni/3, "positionOffset", posOff, "normalOffset", nrmOff, "uvOffset", uvOff, "indexOffset", idxOff,
			"bounds", bnd, "uvBounds", uvr, "subsets", subsets))
	}
	header := om("version", 1,
		"coordinates", "metres, Y up, game frame as exported (no recentring, no axis swap); LOD0 only, the ZOnly primitive is dropped; origin = the model origin of the game asset",
		"layout", "per mesh: float32 positions (3 per vertex), float32 normals (3 per vertex, unit), float32 uv0 (2 per vertex), uint16 indices (triangle list), little endian; every offset is a byte offset into the blob that follows the header; indices end 4-byte aligned; subsets = the LOD0 subsets in file order (name, shader partition, indexStart / indexCount into the index list; their vertices are joined in the same order), subset = the first one",
		"uv", "uv0 (TEXCOORD_0) exactly as exported (glTF top-left origin, v down), NOT flipped",
		"meshes", list)
	h := pyDump(header, false)
	for len(h)%4 != 0 {
		h = append(h, ' ')
	}
	out := []byte("BC2PMSH1")
	out = binary.LittleEndian.AppendUint32(out, uint32(len(h)))
	out = append(out, h...)
	return append(out, blob...)
}

// ---- sounds of the kinds

type projAnim struct {
	animation, template, templateRef string
}

type projKindSounds struct {
	fire       []b3Tmpl
	detonation []b3Tmpl
	trail      []b3Tmpl
	muzzle     []b3Tmpl
	anim       []projAnim
}

// effectRefOf is the full ref (partition/guid of the EffectAsset) of an effect partition, for the template search.
func projEffectAssetRef(d *b3Dbx, part string) (string, error) {
	p := d.load(part)
	if p == nil {
		return "", fmt.Errorf("effect %s: partition not found", part)
	}
	for _, g := range p.order {
		if p.inst[g].typ == "Entity.EffectAsset" {
			return part + "/" + g, nil
		}
	}
	return "", fmt.Errorf("effect %s: no EffectAsset", part)
}

// projEffectTemplates are the SoundTemplates of the SoundEntityData components of an effect.
func projEffectTemplates(d *b3Dbx, part string) ([]b3Tmpl, error) {
	ref, err := projEffectAssetRef(d, part)
	if err != nil {
		return nil, err
	}
	return d.findTemplates(ref, ""), nil
}

// projAnimRows are the rows of the animation -> sound map whose animation lies below animations/weapons/handheld/<dir>/.
func projAnimRows(a *audioCtx, d *b3Dbx, dir string) ([]projAnim, error) {
	p := d.load("levels/" + a.sc.m.Name + "/animationsoundmap")
	if p == nil {
		return nil, fmt.Errorf("levels/%s/animationsoundmap.dbx: missing", a.sc.m.Name)
	}
	m := projFirst(p, "GameSharedResources.AnimationSoundMapData")
	if m == nil {
		return nil, fmt.Errorf("animationsoundmap: no AnimationSoundMapData")
	}
	prefix := "animations/weapons/handheld/" + dir + "/"
	var out []projAnim
	cats, _ := m.f.get("Categories").([]any)
	for _, c := range cats {
		rows, _ := fxObj(c).get("AnimSound").([]any)
		for _, r := range rows {
			ro := fxObj(r)
			anim := fxRefOf(ro.get("Animation"))
			snd := fxRefOf(ro.get("Sound"))
			if !strings.HasPrefix(fxLower(anim), prefix) || snd == "" {
				continue
			}
			animPart := projCanon(a, b3Dir(anim))
			out = append(out, projAnim{animation: animPart, template: projCanon(a, b3Dir(snd)), templateRef: snd})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].animation < out[j].animation })
	return out, nil
}

func projSoundsOf(a *audioCtx, d *b3Dbx, pd *projData) (*projKindSounds, error) {
	ks := &projKindSounds{}
	// the fire sound: FireSoundEffect of the firing function (templates reached through it, the reflection template excluded)
	row := b3WRow{file: pd.kind.firing, fpart: pd.fnPart, function: pd.fn}
	for _, t := range d.fireData(row).templates {
		if !strings.Contains(t.ref, "eflection") {
			ks.fire = append(ks.fire, t)
		}
	}
	var err error
	if _, ok := pd.expl.f.get("DetonationEffect").(b3Ref); ok {
		if part, _, e := projEffectOf(a, pd.expl.f.get("DetonationEffect")); e != nil {
			return nil, e
		} else if part != nil {
			ks.detonation, err = projEffectTemplates(d, part.(string))
			if err != nil {
				return nil, err
			}
		}
	}
	if part, _, e := projEffectOf(a, pd.proj.f.get("TrailEffect")); e != nil {
		return nil, e
	} else if part != nil {
		ks.trail, err = projEffectTemplates(d, part.(string))
		if err != nil {
			return nil, err
		}
	}
	for _, side := range []string{"FireEffects1p", "FireEffects3p"} {
		entries, _ := pd.fn.f.get(side).([]any)
		for _, e := range entries {
			part, _, ee := projEffectOf(a, fxObj(e).get("Effect"))
			if ee != nil {
				return nil, ee
			}
			if part == nil {
				continue
			}
			t, err := projEffectTemplates(d, part.(string))
			if err != nil {
				return nil, err
			}
			ks.muzzle = append(ks.muzzle, t...)
		}
	}
	if dir, ok := projAnimKinds[pd.kind.id]; ok {
		ks.anim, err = projAnimRows(a, d, dir)
		if err != nil {
			return nil, err
		}
		if len(ks.anim) == 0 {
			return nil, fmt.Errorf("%s: no animation sound rows below %s", pd.kind.id, dir)
		}
	}
	return ks, nil
}

func projTmplParts(a *audioCtx, list []b3Tmpl) []any {
	seen := map[string]bool{}
	out := []any{}
	for _, t := range list {
		part := projCanon(a, b3Dir(t.ref))
		if !seen[part] {
			seen[part] = true
			out = append(out, part)
		}
	}
	return out
}

// ---- the pack

func projMatName(names map[string]string, mat any) any {
	s, _ := mat.(string)
	if s == "" {
		return nil
	}
	return names[fxLower(s)]
}

func buildProjRust(a *audioCtx) ([]audioFile, error) {
	d := newB3Dbx(a)
	mp := d.load("levels/" + a.sc.m.Name + "/Materials_Win32")
	if mp == nil {
		return nil, fmt.Errorf("levels/%s/Materials_Win32.dbx: missing", a.sc.m.Name)
	}
	matName := map[string]string{} // lower-case -> MaterialData Name
	for _, g := range mp.order {
		if mp.inst[g].typ == "Entity.MaterialData" {
			n, _ := mp.inst[g].f.get("Name").(string)
			matName[fxLower(n)] = n
		}
	}
	px := newProjDbx(d)
	dump := &projDump{a: a}
	kinds := om()
	var meshes []*projMesh
	meshByStem := map[string]*projMesh{}
	var partRows []string // the dbx partitions read, for PROVENANCE
	seenPart := map[string]bool{}
	notePart := func(p string) {
		if p != "" && !seenPart[p] {
			seenPart[p] = true
			partRows = append(partRows, p)
		}
	}
	standKinds := om()
	vehicleKinds := om()
	for _, k := range projAllKinds() {
		pd, err := projLoad(a, px, k)
		if err != nil {
			return nil, err
		}
		for _, p := range []string{pd.firingPart, pd.mainPart, pd.projPart, pd.explPart, pd.muzzlePart} {
			notePart(p)
		}
		fn := pd.fn.f
		shot := fxObj(fn.get("Shot"))
		proj := pd.proj.f
		kindName := pd.proj.typ[strings.LastIndex(pd.proj.typ, ".")+1:]

		var weaponName, weaponClass any
		if pd.main != nil {
			weaponName, weaponClass = pd.main.f.get("Name"), pd.main.f.get("WeaponClass")
		}
		weapon := om("id", k.id, "name", weaponName, "weaponClass", weaponClass, "mainDbx", projNilIfEmpty(pd.mainPart), "firingDbx", pd.firingPart,
			"projectileDbx", pd.projPart, "explosionDbx", pd.explPart, "muzzleExplosionDbx", projNilIfEmpty(pd.muzzlePart), "projectileType", kindName)
		var muzzle any
		if pd.muzzle != nil {
			mo := dump.obj(pd.muzzle.f, pd.muzzlePart, projSkipEntity)
			mo.set("materialRelationsKey", projMatName(matName, pd.muzzle.f.get("Material")))
			muzzle = mo
		}
		explosion := dump.obj(pd.expl.f, pd.explPart, projSkipEntity)
		explosion.set("materialRelationsKey", projMatName(matName, pd.expl.f.get("Material")))
		projectile := dump.obj(proj, pd.projPart, projSkipEntity)
		projectile.set("materialRelationsKey", projMatName(matName, proj.get("Material")))

		// effects
		fire1p, err := projFireEffects(a, fn.get("FireEffects1p"))
		if err != nil {
			return nil, fmt.Errorf("%s: %w", k.id, err)
		}
		fire3p, err := projFireEffects(a, fn.get("FireEffects3p"))
		if err != nil {
			return nil, fmt.Errorf("%s: %w", k.id, err)
		}
		detPart, detKey, err := projEffectOf(a, pd.expl.f.get("DetonationEffect"))
		if err != nil {
			return nil, fmt.Errorf("%s: %w", k.id, err)
		}
		trails := om()
		for _, t := range []struct{ field, scale, minDist, stop, label string }{
			{"TrailEffect", "TrailEffectVelocityScale", "TrailEffectMinDistanceToSpawn", "StopTrailEffectOnUnspawn", "trail"},
			{"AlternateTrailEffect", "", "", "", "alternateTrail"},
			{"AdditionalTrailEffect", "AdditionalTrailEffectVelocityScale", "AdditionalTrailEffectMinDistanceToSpawn", "StopAdditionalTrailEffectOnUnspawn", "additionalTrail"},
		} {
			part, key, err := projEffectOf(a, proj.get(t.field))
			if err != nil {
				return nil, fmt.Errorf("%s: %w", k.id, err)
			}
			if part == nil {
				trails.set(t.label, nil)
				continue
			}
			tr := om("effect", part, "key", key)
			if t.scale != "" {
				tr.set("velocityScale", fxNum(b3Num(proj.get(t.scale))))
				tr.set("minDistanceToSpawn", fxNum(b3Num(proj.get(t.minDist))))
				tr.set("stopOnUnspawn", fxBool(proj.get(t.stop)))
			}
			trails.set(t.label, tr)
		}
		effects := om("fire1p", fire1p, "fire3p", fire3p, "detonation", om("effect", detPart, "key", detKey), "trails", trails)

		// mesh
		meshRef := fxRefOf(proj.get("Mesh"))
		if meshRef == "" {
			return nil, fmt.Errorf("%s: the projectile has no Mesh", k.id)
		}
		stem := projCanon(a, b3Dir(meshRef))
		pm := meshByStem[fxLower(stem)]
		if pm == nil {
			var err error
			pm, err = projReadMesh(a, stem)
			if err != nil {
				return nil, err
			}
			pm.guid = strings.ToUpper(meshRef[strings.LastIndex(meshRef, "/")+1:])
			switch kindName {
			case "GrenadeEntityData":
				pm.key = "hand_grenade"
			case "BulletEntityData":
				pm.key = "ugl_40mm_shell"
			default:
				pm.key = "rocket"
				for _, o := range meshes {
					if o.key == "rocket" {
						pm.key = "rocket_" + k.id
					}
				}
			}
			meshByStem[fxLower(stem)] = pm
			meshes = append(meshes, pm)
		}
		mesh := om("key", pm.key, "partition", stem, "file", "meshes.bin")

		fly := om("sound", nil, "radius", fxNum(b3Num(proj.get("FlyBySoundRadius"))), "speed", fxNum(b3Num(proj.get("FlyBySoundSpeed"))))
		if ref := fxRefOf(proj.get("FlyBySound")); ref != "" {
			fly.set("sound", projCanon(a, b3Dir(ref)))
		}

		// sounds
		ks, err := projSoundsOf(a, d, pd)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", k.id, err)
		}
		anim := om()
		for _, ar := range ks.anim {
			anim.set(ar.animation, ar.template)
		}
		sounds := om("fire", projTmplParts(a, ks.fire), "detonation", projTmplParts(a, ks.detonation), "trail", projTmplParts(a, ks.trail),
			"muzzle", projTmplParts(a, ks.muzzle), "animation", anim,
			"notes", "template partitions = keys of common/fx/explosion-sounds.json (templates); animation = animation partition -> template; fire sounds of the rocket weapons also live in common/fx/fire-extra.json / weapons.json")

		// lock
		var lock any
		if pd.fxData != nil {
			lo := om("weaponEffectsType", pd.fxData.typ[strings.LastIndex(pd.fxData.typ, ".")+1:])
			if pd.lockCtl != nil {
				lo.set("weaponEffects", dump.obj(pd.fxData.f, pd.mainPart, projSkipEntity))
				lo.set("controller", dump.obj(pd.lockCtl.f, pd.mainPart, projSkipEntity))
			}
			lock = lo
		}
		reload := om()
		logic := fxObj(fn.get("FireLogic"))
		for _, f := range []string{"ReloadDelay", "ReloadTime", "PostReloadSequenceTime", "ReloadThreshold", "HoldReloadUntilFireRelease", "HoldReloadUntilZoomRelease", "ReloadLogic", "ReloadType"} {
			reload.set(f, dump.value(logic.get(f), pd.fnPart))
		}

		target := kinds
		if projIsVehicleWeaponKind(k.id) {
			target = vehicleKinds
		} else if k.main == "" {
			target = standKinds
		}
		target.set(k.id, om("weapon", weapon,
			"firing", dump.obj(pd.firing.f, pd.firingPart, projSkipFiring),
			"fire", dump.obj(fn, pd.fnPart, projSkipFire),
			"shot", dump.obj(shot, pd.fnPart, nil),
			"fireLogic", dump.obj(logic, pd.fnPart, nil),
			"reload", reload,
			"ammo", dump.obj(fxObj(fn.get("Ammo")), pd.fnPart, nil),
			"projectile", projectile,
			"explosion", explosion,
			"backblast", muzzle,
			"effects", effects, "mesh", mesh, "flyBy", fly, "sounds", sounds, "lock", lock))
	}

	vehicleExplosions := om()
	for _, k := range projVehicleKinds {
		var impulse any
		for i, firing := range k.firing {
			pd, err := projLoadFiring(a, px, projKind{id: k.id, firing: firing})
			if err != nil {
				return nil, err
			}
			notePart(pd.firingPart)
			notePart(pd.explPart)
			value := dump.value(pd.expl.f.get("BlastImpulse"), pd.explPart)
			switch value.(type) {
			case int, float64, json.Number:
			default:
				return nil, fmt.Errorf("%s: %s ExplosionEntityData has no numeric BlastImpulse", k.id, pd.firingPart)
			}
			if i == 0 {
				impulse = value
				vehicleExplosions.set(k.id, dump.obj(pd.expl.f, pd.explPart, projSkipEntity))
			} else if !projSame(value, impulse) {
				return nil, fmt.Errorf("%s: %s BlastImpulse %v differs from %v in %s", k.id, pd.firingPart, value, impulse, k.firing[0])
			}
		}
	}

	bin := projMeshBin(meshes)
	notes := "Every value is read from the dbx archives (docs/projectiles-design.md table 1.1); numbers are the float32 value shown as its shortest decimal; an integer stored in a float slot (Ammo, NumberOfBullets*) is an integer; AmmoBoxPickupAmount NaN is the dbx value (-1 = magazine, SRV0 :589). " +
		"kinds[id].weapon = where the rows come from. firing = WeaponFiringData; fire = FiringFunctionData (Shot, FireLogic, Ammo, Dispersion / OverHeat / effects left out); shot / fireLogic / ammo = the Shot, FireLogic, Ammo structs of it (all fields, dbx names); " +
		"reload = the reload fields of FireLogic; projectile = the entity data (Grenade / Bullet / MissileEntityData, all fields, dbx names, boilerplate Components / Enumeration / Transform left out); explosion = ExplosionEntityData of projectile.Explosion; " +
		"backblast = ExplosionEntityData of Shot.MuzzleExplosion (null = none). A ref is the canonical partition name + '#' + GUID. materialRelationsKey = the MaterialData Name (case as relations.json spells it). " +
		"explosion.SootDecal is the name string only (Decals/SmallSootTemplate has no asset in the archives, re:S2617). " +
		"effects.* = effects.json keys (common/fx); offsets / rotations are x, y, z of the dbx vec4. mesh = key into meshes.bin (format: docs/formats-projectiles.md). " +
		"lock = SoldierWeaponData.Effects when it is a LockingWeaponEffectsData (weaponEffects + controller incl. ZoomLevelLock), else weaponEffectsType only. sounds = template partitions (common/fx/explosion-sounds.json)."
	notes += " vehicleExplosions[id] = ExplosionEntityData of the vehicle projectile, using the same DBX field names."
	notes += " standKinds[id] = a stationary weapon's projectile in the shape of kinds[id] (the Kornet stand: WeaponComponentData, no SoldierWeaponData, so weapon.name / weaponClass / mainDbx and lock are null)."
	notes += " vehicleKinds[id] = a vehicle weapon's projectile in the shape of kinds[id] (the UAV Hellfire: no SoldierWeaponData, so weapon.name / weaponClass / mainDbx and lock are null)."
	doc := om("version", 1, "notes", notes, "kinds", kinds, "vehicleExplosions", vehicleExplosions, "standKinds", standKinds, "vehicleKinds", vehicleKinds)
	js := append(pyDump(doc, true), '\n')

	// PROVENANCE
	var prow []string
	files := []audioFile{{"common/projectiles/projectiles.json", js}, {"common/projectiles/meshes.bin", bin}}
	prow = append(prow, fmt.Sprintf("| projectiles.json | %d | %s | dbx %s |", len(js), sha256Hex(js), strings.Join(partRows, ", ")))
	var ms []string
	for _, pm := range meshes {
		ms = append(ms, fmt.Sprintf("meshes/%s.glb (%d bytes, sha256 %s)", pm.stem, pm.glbBytes, pm.glbSha))
	}
	prow = append(prow, fmt.Sprintf("| meshes.bin | %d | %s | %s |", len(bin), sha256Hex(bin), strings.Join(ms, "; ")))
	total := len(js) + len(bin)
	prov := bt(fmt.Sprintf(`# data/common/projectiles provenance (projectiles pack, projrust)

Generated by §bc2export audio --only fxrust,projrust§ (bc2-exporter, projrust.go; deterministic, no timestamps). Derived data; read from the game archives (dbx/Objects/Weapons/**, levels/%s/Materials_Win32, mesh data).
Why: the projectile rows of docs/projectiles-design.md table 1.1 (hand grenade, 40 mm underslung, RPG-7, M136, Carl Gustaf) and the three flying meshes for the Rust port (wave A1). The effects, relation rows and sounds of these kinds are in common/fx (relations.json explosions block, effects.json, explosion-sounds.json).
Vehicle blast impulse: vehicleExplosions follows WeaponFiringData.PrimaryFire -> Shot.ProjectileData -> ExplosionEntityData in the T90, M1A2, M3A3, BMD3, RU_at_Kornet and UAV firing partitions. The tank and IFV pairs are checked for matching BlastImpulse.
Stand kinds: standKinds.kornet is the RU_at_Kornet_Firing projectile (RU_at_Kornet_Missile: hydramissile mesh, FX_Trail_TOW2, its fire effects and sounds) in the shape of kinds.
Vehicle weapon kinds: vehicleKinds.uav_hellfire is the UAV_Firing projectile (Hellfire: hellfire_mesh, FX_Trail_BigMissile, ProjectileFireSound) in the shape of kinds.
Format: docs/formats-projectiles.md of OpenBC2.

Total %d files, %d bytes (excluding this file).

| file | bytes | sha256 | source |
|---|---|---|---|
%s
`, a.sc.m.Name, len(files), total, strings.Join(prow, "\n")))
	files = append(files, audioFile{"common/projectiles/PROVENANCE-projrust.md", []byte(prov)})
	fmt.Printf("[projpack] kinds %d stand kinds %d vehicle weapon kinds %d meshes %d (vertices %s) files %d bytes %d\n", len(projKinds), len(projStandKinds), len(projVehicleWeaponKinds), len(meshes), projMeshCounts(meshes), len(files), total)
	return files, nil
}

func projMeshCounts(meshes []*projMesh) string {
	var s []string
	for _, m := range meshes {
		s = append(s, fmt.Sprintf("%s=%d", m.key, len(m.m.pos)/3))
	}
	return strings.Join(s, ",")
}

func projNilIfEmpty(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// ---- the additions to the fxrust pack (called from buildFxRust)

// projState is what the fxrust run collects for the projectile kinds.
type projState struct {
	refs         map[string]string          // canonical sound template partition -> ref (partition/guid)
	use          map[string]map[string]bool // template partition -> who names it
	effectSounds *omap                      // effect key -> template partitions
	animSounds   *omap                      // animation partition -> template partition
}

const projExplosionNotes = "levels[level].explosions = the relation rows of the explosion and direct-hit materials of docs/projectiles-design.md section 1 (the materials listed in explosions.materials) x every other material: " +
	"materials[name] = MaterialData row (category, penetrable, seeThrough, clientDestructible, noCollisionResponse); surfaces[name] = the same for every surface that has a pair; " +
	"pairs[projectileMaterial][surface] = {effect, decal, sound, scrape, scrapeLength, damage, terrainDestruction}: effect / decal / sound = partition names as in bullets (sound = key of impact-sounds.json), " +
	"scrape = key of the explosion-sounds.json templates (the MaterialRelationSoundData ScrapeSound: the rolling / bounce sound of the hand grenade), " +
	"damage = MaterialRelationDamageData {protection (DamageProtectionMultiplier), penetration (DamagePenetrationMultiplier), threshold (DamageProtectionThreshold), cover (ExplosionCoverDamageModifier), " +
	"neverPenetrate, collisionDamageMultiplier, collisionDamageThreshold, inflictsDemolitionDamage} (a damage row whose SourceMaterial is the listed material or null = damage; whose SourceMaterial is the surface = damageFromSurface, the reverse direction), terrainDestruction = {width, depth} (the crater of MaterialRelationTerrainDestructionData). " +
	"A key is present when the relation has such a row; a value null = the row names ref:null. Both orders of a pair are merged (they must agree); a pair of two listed materials is stored under the one that comes first in the list. " +
	"wheelEffect / trackEffect / chassisEffect = MaterialRelationVehicleData (WheelEffect / TrackEffect / ChassiEffect: the ground smoke of a vehicle material x a ground material; canonical fx path, null = ref:null, absent = no such field). A pair that has no row at all is absent (the engine then uses the default row)."

func (r *fxrustRun) projUse(ref, who string) {
	part := r.canon(b3Dir(ref))
	r.proj.refs[part] = ref
	if r.proj.use[part] == nil {
		r.proj.use[part] = map[string]bool{}
	}
	r.proj.use[part][who] = true
}

// projRegister reads the five kinds and the stand kinds and registers their effects (effects.json), fly-by templates (flyby.json) and sound templates (explosion-sounds.json).
func (r *fxrustRun) projRegister() error {
	r.proj = &projState{refs: map[string]string{}, use: map[string]map[string]bool{}, effectSounds: om(), animSounds: om()}
	effParts := map[string]bool{}
	addEffect := func(ref any) error {
		s := fxRefOf(ref)
		if s == "" {
			return nil
		}
		if _, err := r.useEffect(s); err != nil {
			return err
		}
		effParts[r.canon(b3Dir(s))] = true
		return nil
	}
	px := newProjDbx(r.d)
	for _, k := range projAllKinds() {
		pd, err := projLoad(r.a, px, k)
		if err != nil {
			return err
		}
		refs := []any{pd.expl.f.get("DetonationEffect"), pd.proj.f.get("TrailEffect"), pd.proj.f.get("AlternateTrailEffect"), pd.proj.f.get("AdditionalTrailEffect")}
		if pd.muzzle != nil {
			refs = append(refs, pd.muzzle.f.get("DetonationEffect"))
		}
		for _, side := range []string{"FireEffects1p", "FireEffects3p"} {
			entries, _ := pd.fn.f.get(side).([]any)
			for _, e := range entries {
				refs = append(refs, fxObj(e).get("Effect"))
			}
		}
		for _, ref := range refs {
			if err := addEffect(ref); err != nil {
				return fmt.Errorf("%s: %w", k.id, err)
			}
		}
		if ref := fxRefOf(pd.proj.f.get("FlyBySound")); ref != "" {
			r.flybyRefs[r.canon(b3Dir(ref))] = ref
		}
		ks, err := projSoundsOf(r.a, r.d, pd)
		if err != nil {
			return fmt.Errorf("%s: %w", k.id, err)
		}
		for _, t := range ks.fire {
			r.projUse(t.ref, "fire sound "+k.id)
		}
		for _, ar := range ks.anim {
			r.projUse(ar.templateRef, "animation "+ar.animation)
			r.proj.animSounds.set(ar.animation, r.canon(b3Dir(ar.templateRef)))
		}
	}
	for _, part := range projExtraEffects {
		ref, err := projEffectAssetRef(r.d, part)
		if err != nil {
			return err
		}
		if err := addEffect(b3Ref(ref)); err != nil {
			return err
		}
	}
	var parts []string
	for p := range effParts {
		parts = append(parts, p)
	}
	sort.Strings(parts)
	for _, part := range parts {
		ts, err := projEffectTemplates(r.d, part)
		if err != nil {
			return err
		}
		key := fxEffectKey(part)
		for _, t := range ts {
			r.projUse(t.ref, "effect "+key)
		}
		if len(ts) > 0 {
			r.proj.effectSounds.set(key, projTmplParts(r.a, ts))
		}
	}
	return nil
}

func projDamageOf(f *b3Obj) *omap {
	return om("protection", fxNum(b3Num(f.get("DamageProtectionMultiplier"))), "penetration", fxNum(b3Num(f.get("DamagePenetrationMultiplier"))),
		"threshold", fxNum(b3Num(f.get("DamageProtectionThreshold"))), "cover", fxNum(b3Num(f.get("ExplosionCoverDamageModifier"))),
		"neverPenetrate", fxBool(f.get("NeverPenetrate")), "collisionDamageMultiplier", fxNum(b3Num(f.get("CollisionDamageMultiplier"))),
		"collisionDamageThreshold", fxNum(b3Num(f.get("CollisionDamageThreshold"))), "inflictsDemolitionDamage", fxBool(f.get("InflictsDemolitionDamage")))
}

func projSame(a, b any) bool { return string(pyDump(a, false)) == string(pyDump(b, false)) }

// levelExplosions reads the relations of projRelMats x every surface of one level (context ctx); the int of the result = pairs.
func (r *fxrustRun) levelExplosions(ctx *audioCtx, level string) (*omap, int, error) {
	d := newB3Dbx(ctx)
	partName := "levels/" + level + "/Materials_Win32"
	p := d.load(partName)
	if p == nil {
		return nil, 0, fmt.Errorf("%s: no Materials_Win32.dbx", level)
	}
	names := map[string]string{} // guid -> name
	props := map[string]*omap{}
	for _, g := range p.order {
		in := p.inst[g]
		if in.typ != "Entity.MaterialData" {
			continue
		}
		n, _ := in.f.get("Name").(string)
		names[g] = n
		props[n] = om("category", in.f.get("Category"), "penetrable", fxBool(in.f.get("Penetrable")), "seeThrough", fxBool(in.f.get("SeeThrough")),
			"clientDestructible", fxBool(in.f.get("ClientDestructible")), "noCollisionResponse", fxBool(in.f.get("NoCollisionResponse")))
	}
	pos := map[string]int{}
	var mats []string
	for _, m := range projRelMats {
		if props[m] == nil {
			r.problem("level %s: explosion material %s is no MaterialData", level, m)
			continue
		}
		pos[m] = len(mats)
		mats = append(mats, m)
	}
	table := map[string]*omap{} // "mat|surface"
	surfaces := map[string]bool{}
	for _, g := range p.order {
		in := p.inst[g]
		if in.typ != "Entity.MaterialRelationData" {
			continue
		}
		a := names[fxLower(fxRefOf(in.f.get("Material1")))]
		b := names[fxLower(fxRefOf(in.f.get("Material2")))]
		if a == "" || b == "" {
			continue
		}
		ia, aok := pos[a]
		ib, bok := pos[b]
		var mat, surface string
		switch {
		case aok && bok && ia <= ib:
			mat, surface = a, b
		case aok && bok:
			mat, surface = b, a
		case aok:
			mat, surface = a, b
		case bok:
			mat, surface = b, a
		default:
			continue
		}
		entry := om()
		for _, rr := range b3RefsOf(in.f.get("Data")) {
			x := p.inst[fxLower(rr)]
			if x == nil {
				return nil, 0, fmt.Errorf("%s: relation %s names a missing data row %s", level, g, rr)
			}
			// SourceMaterial (damage rows only): the side of the pair that does the damage. The listed material = the normal
			// row ("damage"); the surface as the source = the reverse row ("damageFromSurface").
			if src := fxRefOf(x.f.get("SourceMaterial")); src != "" {
				srcName := names[fxLower(src)]
				if x.typ != "GameSharedResources.MaterialRelationDamageData" || (srcName != mat && srcName != surface) {
					return nil, 0, fmt.Errorf("%s: relation %s: %s has a SourceMaterial (%s = %s) that is neither side of the pair", level, g, x.typ, src, srcName)
				}
				if srcName == surface && srcName != mat {
					if err := r.projRelSet(entry, "damageFromSurface", projDamageOf(x.f), level, g); err != nil {
						return nil, 0, err
					}
					continue
				}
			}
			// the vehicle materials carry the damage rows only: their effect / decal / sound rows (vehicle hit effects, some of
			// them without a dbx in the tree) belong to the effects port, which does not read them from this block
			if projVehicleMats[mat] && x.typ != "GameSharedResources.MaterialRelationDamageData" && x.typ != "GameSharedResources.MaterialRelationVehicleData" {
				continue
			}
			if err := r.projRelRow(entry, x, mat, level, g); err != nil {
				return nil, 0, err
			}
		}
		if len(entry.keys) == 0 {
			continue
		}
		key := mat + "|" + surface
		if old := table[key]; old != nil {
			for i, k := range entry.keys {
				if ov, ok := old.get(k); ok && !projSame(ov, entry.vals[i]) {
					return nil, 0, fmt.Errorf("%s: pair %s x %s has two different %s values", level, mat, surface, k)
				}
				old.set(k, entry.vals[i])
			}
			continue
		}
		table[key] = entry
		surfaces[surface] = true
	}
	pairs := om()
	n := 0
	for _, m := range mats {
		var list []string
		for k := range table {
			if strings.HasPrefix(k, m+"|") {
				list = append(list, strings.TrimPrefix(k, m+"|"))
			}
		}
		sort.Strings(list)
		row := om()
		for _, s := range list {
			row.set(s, table[m+"|"+s])
			n++
		}
		pairs.set(m, row)
	}
	var surfList []string
	for s := range surfaces {
		surfList = append(surfList, s)
	}
	sort.Strings(surfList)
	surfs := om()
	for _, s := range surfList {
		surfs.set(s, props[s])
	}
	matProps := om()
	for _, m := range mats {
		matProps.set(m, props[m])
	}
	return om("materials", matProps, "surfaces", surfs, "pairs", pairs), n, nil
}

// projRelSet sets one field of an entry; the same value twice is fine (mp_002 lists 40mm_grenade_explosion x WoodNoSoot's effect row twice).
func (r *fxrustRun) projRelSet(entry *omap, field string, value any, level, rel string) error {
	if old, ok := entry.get(field); ok {
		if projSame(old, value) {
			return nil
		}
		return fmt.Errorf("%s: relation %s: two different %s rows", level, rel, field)
	}
	entry.set(field, value)
	return nil
}

// projRelRow adds the fields of one data row of a relation to entry.
func (r *fxrustRun) projRelRow(entry *omap, x *b3Inst, mat, level, rel string) error {
	set := func(field string, value any) error { return r.projRelSet(entry, field, value, level, rel) }
	// a ref field: ref:null = explicit null, no ref and no null = the field is absent
	refField := func(field string, ref any) (string, error) {
		s := fxRefOf(ref)
		if s == "" {
			if ref == b3Ref("null") {
				return "", set(field, nil)
			}
			return "", nil
		}
		return s, set(field, r.canon(b3Dir(s)))
	}
	switch x.typ {
	case "GameSharedResources.MaterialRelationEffectData":
		s, err := refField("effect", x.f.get("ImpactEffect"))
		if err != nil || s == "" {
			return err
		}
		_, err = r.useEffect(s)
		return err
	case "Decal.MaterialRelationDecalData":
		s, err := refField("decal", x.f.get("Decal"))
		if s != "" {
			r.decalParts[r.canon(b3Dir(s))] = true
		}
		return err
	case "GameSharedResources.MaterialRelationSoundData":
		s, err := refField("sound", x.f.get("ImpactSound"))
		if err != nil {
			return err
		}
		if s != "" {
			r.soundRefs[r.canon(b3Dir(s))] = s
		}
		s, err = refField("scrape", x.f.get("ScrapeSound"))
		if err != nil {
			return err
		}
		if s != "" {
			r.projUse(s, "scrape "+mat)
			return set("scrapeLength", fxNum(b3Num(x.f.get("ScrapeLength"))))
		}
		return nil
	case "GameSharedResources.MaterialRelationDamageData":
		return set("damage", projDamageOf(x.f))
	case "GameSharedResources.MaterialRelationTerrainDestructionData":
		return set("terrainDestruction", om("width", fxNum(b3Num(x.f.get("Width"))), "depth", fxNum(b3Num(x.f.get("Depth")))))
	case "GameSharedResources.MaterialRelationVehicleData":
		// ground interaction of a vehicle material x a ground material: the wheel / track / chassis smoke effects (client vehicle_dust.rs).
		// A ref field follows the effect rows' rule: ref:null = null (explicit no effect), no field = absent.
		for _, f := range [][2]string{{"WheelEffect", "wheelEffect"}, {"TrackEffect", "trackEffect"}, {"ChassiEffect", "chassisEffect"}} {
			if _, err := refField(f[1], x.f.get(f[0])); err != nil {
				return err
			}
		}
		return nil
	}
	r.problem("level %s: relation %s: data row type %s is not exported", level, rel, x.typ)
	return nil
}

func (r *fxrustRun) projSoundParts() []string {
	var parts []string
	for p := range r.proj.refs {
		parts = append(parts, p)
	}
	sort.Strings(parts)
	return parts
}

// projSoundPass1 registers the waves of the explosion sound templates (templateDoc does it as a side effect).
func (r *fxrustRun) projSoundPass1() error {
	for _, p := range r.projSoundParts() {
		if _, err := r.templateDoc(r.proj.refs[p], nil, "waves/"); err != nil {
			return fmt.Errorf("explosion sound %s: %w", p, err)
		}
	}
	return nil
}

// projSoundFile is explosion-sounds.json: the templates (shape of impact-sounds.json) + which effect / animation / kind uses which.
func (r *fxrustRun) projSoundFile(waves map[string]*fxrustWaveInfo) (fxrustFile, error) {
	docs := om()
	used := om()
	for _, p := range r.projSoundParts() {
		doc, err := r.templateDoc(r.proj.refs[p], waves, "waves/")
		if err != nil {
			return fxrustFile{}, err
		}
		docs.set(p, doc)
		var who []string
		for w := range r.proj.use[p] {
			who = append(who, w)
		}
		sort.Strings(who)
		used.set(p, anyStrings(who))
	}
	f := fxrustJSON("explosion-sounds.json", "dbx sound templates of the SoundEntityData of the explosion / trail / muzzle effects, the FireSoundEffect of the 40 mm launcher, levels/<level>/animationsoundmap rows of the hand grenade and the HK416 launcher, the ScrapeSound of the explosion relations",
		om("version", 1, "notes", "templates = the sound templates of the projectile kinds in the shape of impact-sounds.json (keys = template partitions, Loudness kept, every sampler with its waves; file = opus under common/fx/waves/). "+
			"effectSounds[effect key] = template partitions of the SoundEntityData components of that effect (effects.json key); animationSounds[animation partition] = template partition (the engine starts it with the clip); "+
			"usedBy[template] = who names it (effect, fire sound of a kind, animation, scrape of a relation material). Bank loading: the same loader as impact-sounds.json (templates key).",
			"templates", docs, "effectSounds", r.proj.effectSounds, "animationSounds", r.proj.animSounds, "usedBy", used))
	fmt.Printf("[fxpack] explosion sounds: templates %d effects-with-sound %d animation rows %d\n", len(docs.keys), len(r.proj.effectSounds.keys), len(r.proj.animSounds.keys))
	return f, nil
}
