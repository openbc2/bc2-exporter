package main

// Port "vehicles": everything the game needs for the live (drivable) vehicles, read from a map export tree (<fe>), written to
// <out>/common/vehicles/:
//   index.json                 the vehicles and their files
//   PROVENANCE.md
//   textures/<game path>.dds   the textures the vehicle shaders name (copied as exported)
//   <id>/mesh.json + mesh.bin  lod0 render mesh of the live blueprint, one entry per composite part, with the component / joint each
//                              part follows; the skinned track mesh and its skeleton for tanks; materials by shader key
//   <id>/collision.json        the Havok rigid bodies: shapes (triangle meshes per part, convex hulls), material per shape
// Only what is too big for code: rule and tuning values (seats, weapons, health, gearbox, engine, mass) are typed into the game's code.
// Command line: bc2export vehicles [--repo <older checkout dir, maintainers only>] [--fe <export tree>] [--out <data root>] [--only id,id].
// Joins are by game names (part name, shader path, material name); nothing is keyed by a hash.

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"flag"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"bc2export/internal/havok"
)

func init() { registerPort("vehicles", vhRun) }

type vhSpec struct {
	id, dir, blueprint, mesh, havok, tracksMesh, tracksSkel string
	huds                                                    []string // first-person sight meshes the driver and gunner cameras name (Camera .Mesh, AlternateView .Mesh), in vhCockpits
}

const vhLand = "Objects/Vehicles/Land/"
const vhAir = "Objects/Vehicles/Air/"
const vhCockpits = "Objects/Vehicles/Common/Cockpits"

var vhSpecs = []vhSpec{
	{"quadbike", vhLand + "QuadBike", "QuadBike", "QuadBike_Mesh", "QuadBike_Havok", "", "", nil},
	{"t90", vhLand + "T90", "T90", "T90_Mesh", "T90_havok", "T90Tracks_Mesh", "T90Tracks_Skeleton", []string{"HUD_T90_Mesh", "HUD_T90_Zoom_Mesh", "HUD_Rus_Remote_Mesh"}},
	{"m1a2", vhLand + "M1A2", "M1A2", "M1A2_Mesh", "M1A2_havok", "M1A2Tracks_Mesh", "M1A2Tracks_Skeleton", []string{"HUD_Abrams_Mesh", "HUD_Abrams_Zoom_Mesh", "HUD_us_Remote_Mesh"}},
	// the tanks' third hud: the remote roof gun sight of `Gunner 1P Camera` (Mesh = its AlternateView's Mesh; T90.dbx / M1A2.dbx)
	// tracked IFVs (earlier prototype research): huds = Camera 1stP Driver .Mesh and its AlternateView .Mesh
	{"m3a3", vhLand + "M3A3", "M3A3", "M3A3_Mesh", "M3A3_havok", "M3A3Tracks_Mesh", "M3A3Tracks_Skeleton", []string{"HUD_Bradley_Mesh", "HUD_Bradley_Zoom_Mesh"}},
	{"bmd3", vhLand + "BMD3", "BMD3", "BMD3_Mesh", "BMD3_havok", "BMD3Tracks_Mesh", "BMD3Tracks_Skeleton", []string{"HUD_BMD3_Mesh", "HUD_BMD3_Zoom_Mesh"}},
	// the UAV and its ground station (Arica B): no tracks, no first-person sight mesh
	{"uav_helicopter", vhAir + "UAV", "UAV", "UAV_Helicopter_Mesh", "UAV_Helicopter_Havok", "", "", nil},
	{"uav_station", vhAir + "UAV", "UAV_Station", "UAV_StationMesh_Mesh", "UAV_StationMesh_Havok", "", "", nil},
	// the Kornet guided-missile stand (from the earlier browser prototype)
	{"ru_at_kornet", "Objects/Weapons/Stationary/RU_at_Kornet", "RU_at_Kornet", "RU_at_Kornet_Mesh", "RU_at_Kornet_Havok", "", "", nil},
	// the Humvee (Arica Rush MP_006 rows MP_06_Attacker_Desert_Humvee, MP_06_Attacker_BorderControl_HUMV, MP_02_USSpawn_VS08_HUMV); the mesh asset is `Humvee_mesh`
	{"humvee", vhLand + "Humvee", "Humvee", "Humvee_mesh", "Humvee_Havok", "", "", nil},
}

// vhGuns: the WeaponMesh of a vehicle's roof gun when it is its own asset (not in the vehicle mesh): Humvee.dbx `HUMV#Gun` WeaponMesh =
// objects/weapons/stationary/us_hmg_xm312/us_hmg_xm312_mesh. Its lod0 parts are appended to mesh.json as the stands' gun (stationary.go stGun).
var vhGuns = map[string]stSpec{
	"humvee": {id: "humvee", gunDir: stWeapons + "US_hmg_XM312", gun: "US_hmg_XM312_Mesh"},
}

// vhHud: the first-person sight meshes of a vehicle (lod0 primitives without the ZOnly one, packed like mesh.json; materials by shader key: textures + params).
// Where the camera puts them (MeshOffset) and what the shaders do with the params live in the game's code.
func vhHud(fe string, v vhSpec, mats *vhMaterials, textures map[string]bool) (vhObj, []byte, error) {
	bin := &vhBin{}
	var meshes []any
	for _, name := range v.huds {
		rel := "meshes/" + vhCockpits + "/" + name + ".glb"
		g, _, err := vhReadGlb(foldPath(fe, rel))
		if err != nil {
			return nil, nil, err
		}
		nodes, err := g.lod0()
		if err != nil {
			return nil, nil, fmt.Errorf("%s: %w", rel, err)
		}
		shaders := map[string]bool{}
		var prims []any
		for _, ni := range nodes {
			p, _, err := vhPrims(g, ni, bin, shaders)
			if err != nil {
				return nil, nil, fmt.Errorf("%s: %w", rel, err)
			}
			prims = append(prims, p...)
		}
		meshes = append(meshes, vhObj{{"name", name}, {"source", rel}, {"primitives", prims}, {"materials", mats.table(vhCockpits+"/"+name, shaders, textures)}})
	}
	return vhObj{{"version", 1}, {"vehicle", v.id}, {"lod", 0},
		{"note", "First-person sight meshes in their own frame (game frame: metres, +Z = the camera's forward, Y up). Attribute data is in hud.bin at the byte offsets, little endian."},
		{"meshes", meshes}}, bin.data, nil
}

// ---- ordered JSON

type vhKV struct {
	K string
	V any
}
type vhObj []vhKV

func (o vhObj) MarshalJSON() ([]byte, error) {
	var b bytes.Buffer
	b.WriteByte('{')
	for i, kv := range o {
		if i > 0 {
			b.WriteByte(',')
		}
		k, _ := json.Marshal(kv.K)
		b.Write(k)
		b.WriteByte(':')
		v, err := json.Marshal(kv.V)
		if err != nil {
			return nil, err
		}
		b.Write(v)
	}
	b.WriteByte('}')
	return b.Bytes(), nil
}

// vhF is a float32 value printed with the shortest text that reads back as the same float32.
type vhF float64

func (f vhF) MarshalJSON() ([]byte, error) {
	v := float64(f)
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return []byte("null"), nil
	}
	return []byte(strconv.FormatFloat(v, 'f', -1, 32)), nil
}

func vhFs(v []float64) []vhF {
	out := make([]vhF, len(v))
	for i, x := range v {
		out[i] = vhF(x)
	}
	return out
}

func vhJSON(v any) ([]byte, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	return append(b, '\n'), nil
}

// ---- dbx JSON (as written by the dbx step)

func vhMap(v any) map[string]any { m, _ := v.(map[string]any); return m }
func vhList(v any) []any         { l, _ := v.([]any); return l }
func vhStr(v any) string         { s, _ := v.(string); return s }
func vhAttr(n map[string]any, k string) string {
	return vhStr(vhMap(n["attrs"])[k])
}

func vhField(n map[string]any, name string) map[string]any {
	for _, c := range vhList(n["children"]) {
		if m := vhMap(c); vhAttr(m, "name") == name {
			return m
		}
	}
	return nil
}

type vhDbx struct {
	primary string
	order   []string
	byGUID  map[string]map[string]any
}

func vhReadJSON(path string, into any) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return vhDecodeJSON(path, b, into)
}

func vhDecodeJSON(path string, b []byte, into any) error {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	if err := dec.Decode(into); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	return nil
}

func vhParseDbx(doc map[string]any) *vhDbx {
	d := &vhDbx{byGUID: map[string]map[string]any{}}
	for _, p := range vhList(doc["tree"]) {
		part := vhMap(p)
		if d.primary == "" {
			d.primary = strings.ToLower(vhAttr(part, "primaryInstance"))
		}
		for _, c := range vhList(part["children"]) {
			inst := vhMap(c)
			if inst["tag"] != "instance" {
				continue
			}
			g := strings.ToLower(vhAttr(inst, "guid"))
			if _, dup := d.byGUID[g]; !dup {
				d.order = append(d.order, g)
			}
			d.byGUID[g] = inst
		}
	}
	return d
}

func vhLoadDbx(fe, gamePath string) (*vhDbx, error) {
	var doc map[string]any
	b, err := readFoldFile(fe, "dbx/"+gamePath+".dbx.json")
	if err != nil {
		return nil, err
	}
	if err := vhDecodeJSON(filepath.Join(fe, "dbx", filepath.FromSlash(gamePath)+".dbx.json"), b, &doc); err != nil {
		return nil, err
	}
	return vhParseDbx(doc), nil
}

// ---- components

type vhComp struct {
	guid, typ, name, parent string
	local, world            []float64
	meshNames               []string
	moving                  string // "rotation" (ChildComponentData with a MovingBody), "wheel", "trackwheel", "track" or ""
	rotationAxis            any
	constraintMin           any
	constraintMax           any
	bone, physicsType       string
	mesh, skeleton          string // SkinnedMeshComponentData: the game paths (lower case) of its Mesh and Skeleton
	depth                   int
}

// vhDbxScalar keeps the numeric value as written by the dbx step, or nil if absent.
func vhDbxScalar(inst map[string]any, field, encoding string) any {
	values := vhList(vhField(inst, field)[encoding])
	if len(values) == 1 {
		if n, ok := values[0].(json.Number); ok {
			return n
		}
	}
	return nil
}

func vhMul(a, b []float64) []float64 {
	out := make([]float64, 16)
	for c := 0; c < 4; c++ {
		for r := 0; r < 4; r++ {
			s := 0.0
			for k := 0; k < 4; k++ {
				s += a[r+4*k] * b[k+4*c]
			}
			out[c*4+r] = s
		}
	}
	return out
}

func vhNums(v any) []float64 {
	l := vhList(v)
	out := make([]float64, len(l))
	for i, x := range l {
		if n, ok := x.(json.Number); ok {
			out[i], _ = n.Float64()
		}
	}
	return out
}

func vhShort(typ string) string { return typ[strings.LastIndex(typ, ".")+1:] }

// vhComponents walks Components from the VehicleEntityData. Transform is stored as right, up, forward, position (4 floats each, the
// 4th unused); the accumulated matrix is column-major with the position in 12..14. The entity's own Transform is not applied.
func (d *vhDbx) components() (root string, list []*vhComp, err error) {
	for _, g := range d.order {
		if vhShort(vhAttr(d.byGUID[g], "type")) == "VehicleEntityData" {
			root = g
			break
		}
	}
	if root == "" {
		return "", nil, fmt.Errorf("no VehicleEntityData")
	}
	seen := map[string]bool{}
	var walk func(g, parent string, pm []float64, depth int)
	walk = func(g, parent string, pm []float64, depth int) {
		inst := d.byGUID[g]
		if inst == nil || seen[g] {
			return
		}
		seen[g] = true
		c := &vhComp{guid: g, typ: vhShort(vhAttr(inst, "type")), parent: parent, depth: depth}
		c.local = []float64{1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1}
		if tr := vhField(inst, "Transform"); tr != nil && g != root {
			if v := vhNums(tr["float32"]); len(v) >= 15 {
				c.local = []float64{v[0], v[1], v[2], 0, v[4], v[5], v[6], 0, v[8], v[9], v[10], 0, v[12], v[13], v[14], 1}
			}
		}
		c.world = vhMul(pm, c.local)
		if f := vhField(inst, "Name"); f != nil {
			c.name = vhStr(f["text"])
		}
		if f := vhField(inst, "BoneName"); f != nil {
			c.bone = vhStr(f["text"])
		}
		if f := vhField(inst, "PhysicsType"); f != nil {
			c.physicsType = vhStr(f["text"])
		}
		if f := vhField(inst, "HealthStates"); f != nil {
			for _, it := range vhList(f["children"]) {
				hs := d.byGUID[strings.ToLower(vhAttr(vhMap(it), "ref"))]
				if hs == nil {
					continue
				}
				if mn := vhField(hs, "MeshName"); mn != nil {
					c.meshNames = append(c.meshNames, vhStr(mn["text"]))
				}
			}
		}
		if c.typ == "SkinnedMeshComponentData" {
			c.mesh, c.skeleton = vhRefPath(inst, "Mesh"), vhRefPath(inst, "Skeleton")
		}
		switch c.typ {
		case "WheelComponentData":
			c.moving = "wheel"
		case "TrackWheelComponentData":
			c.moving = "trackwheel"
		case "TrackComponentData":
			c.moving = "track"
		case "ChildComponentData":
			if ref := strings.ToLower(vhAttr(vhField(inst, "MovingBody"), "ref")); ref != "" && ref != "null" {
				c.moving = "rotation"
				body := d.byGUID[ref]
				c.rotationAxis = vhDbxScalar(body, "RotationAxis", "int32")
				c.constraintMin = vhDbxScalar(body, "AngularConstraintMin", "float32")
				c.constraintMax = vhDbxScalar(body, "AngularConstraintMax", "float32")
			}
		}
		list = append(list, c)
		if f := vhField(inst, "Components"); f != nil {
			for _, it := range vhList(f["children"]) {
				walk(strings.ToLower(vhAttr(vhMap(it), "ref")), g, c.world, depth+1)
			}
		}
	}
	walk(root, "", []float64{1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1}, 0)
	return root, list, nil
}

// vhRefPath: the game path (lower case, without the instance guid) a reference field names, "" when it is null.
func vhRefPath(inst map[string]any, field string) string {
	ref := strings.ToLower(vhAttr(vhField(inst, field), "ref"))
	i := strings.LastIndex(ref, "/")
	if i < 0 {
		return ""
	}
	return ref[:i]
}

// vhJoint: the nearest component at or above c that moves against its parent ("" = the chassis).
func vhJoint(c *vhComp, by map[string]*vhComp) *vhComp {
	for ; c != nil; c = by[c.parent] {
		if c.moving != "" {
			return c
		}
	}
	return nil
}

func vhDist(a, b []float64) float64 {
	return math.Sqrt((a[0]-b[0])*(a[0]-b[0]) + (a[1]-b[1])*(a[1]-b[1]) + (a[2]-b[2])*(a[2]-b[2]))
}

// vhJoinPart finds the component of one mesh part: first by HealthStateData.MeshName (the initial state first, then any state), then
// by a unique component whose accumulated position equals the part pivot.
func vhJoinPart(name string, pivot []float64, comps []*vhComp) (*vhComp, string) {
	for _, c := range comps {
		if len(c.meshNames) > 0 && c.meshNames[0] == name {
			return c, "MeshName"
		}
	}
	for _, c := range comps {
		for _, mn := range c.meshNames {
			if mn == name {
				return c, "MeshName"
			}
		}
	}
	var hit *vhComp
	n := 0
	for _, c := range comps {
		switch c.typ {
		case "ChildComponentData", "WheelComponentData", "TrackWheelComponentData", "PartComponentData":
			if len(c.meshNames) == 0 && vhDist(c.world[12:15], pivot) < 2e-3 {
				hit = c
				n++
			}
		}
	}
	if n == 1 {
		return hit, "pivot"
	}
	return nil, ""
}

// ---- GLB (as written by the meshes step)

type vhGlbDoc struct {
	Scenes []struct {
		Nodes []int `json:"nodes"`
	} `json:"scenes"`
	Nodes []struct {
		Name     string         `json:"name"`
		Children []int          `json:"children"`
		Mesh     *int           `json:"mesh"`
		Matrix   []float64      `json:"matrix"`
		Extras   map[string]any `json:"extras"`
	} `json:"nodes"`
	Meshes []struct {
		Primitives []struct {
			Attributes map[string]int `json:"attributes"`
			Indices    *int           `json:"indices"`
			Extras     map[string]any `json:"extras"`
		} `json:"primitives"`
	} `json:"meshes"`
	Accessors []struct {
		BufferView    int    `json:"bufferView"`
		ByteOffset    int    `json:"byteOffset"`
		ComponentType int    `json:"componentType"`
		Count         int    `json:"count"`
		Type          string `json:"type"`
	} `json:"accessors"`
	BufferViews []struct {
		ByteOffset int `json:"byteOffset"`
		ByteStride int `json:"byteStride"`
	} `json:"bufferViews"`
}

type vhGlb struct {
	doc vhGlbDoc
	bin []byte
}

func vhReadGlb(path string) (*vhGlb, int, error) {
	buf, err := os.ReadFile(path)
	if err != nil {
		return nil, 0, err
	}
	g, err := vhParseGlb(path, buf)
	return g, len(buf), err
}

// vhParseGlb reads a GLB held in memory (path names it in errors).
func vhParseGlb(path string, buf []byte) (*vhGlb, error) {
	if len(buf) < 28 || string(buf[:4]) != "glTF" {
		return nil, fmt.Errorf("%s: not a GLB", path)
	}
	jl := int(binary.LittleEndian.Uint32(buf[12:]))
	if 20+jl > len(buf) {
		return nil, fmt.Errorf("%s: JSON chunk past the file", path)
	}
	g := &vhGlb{}
	if err := json.Unmarshal(buf[20:20+jl], &g.doc); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if 20+jl+8 <= len(buf) {
		g.bin = buf[20+jl+8:]
	}
	return g, nil
}

// raw returns the tightly packed bytes of an accessor, its element type ("f32", "u16", "u32", "u8") and components per element.
func (g *vhGlb) raw(i int) ([]byte, string, int, int, error) {
	a := g.doc.Accessors[i]
	comps := map[string]int{"SCALAR": 1, "VEC2": 2, "VEC3": 3, "VEC4": 4}[a.Type]
	kind, size := "", 0
	switch a.ComponentType {
	case 5126:
		kind, size = "f32", 4
	case 5125:
		kind, size = "u32", 4
	case 5123:
		kind, size = "u16", 2
	case 5121:
		kind, size = "u8", 1
	}
	if comps == 0 || size == 0 {
		return nil, "", 0, 0, fmt.Errorf("accessor %d: type %s / %d not handled", i, a.Type, a.ComponentType)
	}
	view := g.doc.BufferViews[a.BufferView]
	el := comps * size
	stride := view.ByteStride
	if stride == 0 {
		stride = el
	}
	start := view.ByteOffset + a.ByteOffset
	out := make([]byte, 0, a.Count*el)
	for k := 0; k < a.Count; k++ {
		out = append(out, g.bin[start+k*stride:start+k*stride+el]...)
	}
	return out, kind, comps, a.Count, nil
}

func (g *vhGlb) lod0() ([]int, error) {
	at := -1
	for _, i := range g.doc.Scenes[0].Nodes {
		if g.doc.Nodes[i].Name == "lod0" {
			at = i
		}
	}
	if at < 0 {
		return nil, fmt.Errorf("no lod0 node")
	}
	return g.doc.Nodes[at].Children, nil
}

type vhBin struct{ data []byte }

func (b *vhBin) put(d []byte) int {
	for len(b.data)%4 != 0 {
		b.data = append(b.data, 0)
	}
	at := len(b.data)
	b.data = append(b.data, d...)
	return at
}

var vhSkipAttr = map[string]bool{"_PART_ID": true, "_VERTEX_INDEX": true}

// vhPrims packs the primitives of one GLB node (no ZOnly ones) into bin; shaders collects the shader keys.
func vhPrims(g *vhGlb, node int, bin *vhBin, shaders map[string]bool) ([]any, int, error) {
	n := g.doc.Nodes[node]
	var out []any
	tris := 0
	if n.Mesh == nil {
		return out, 0, nil
	}
	for _, p := range g.doc.Meshes[*n.Mesh].Primitives {
		if z, _ := p.Extras["zonly"].(bool); z {
			continue
		}
		shader := vhStr(p.Extras["shader"])
		shaders[shader] = true
		names := make([]string, 0, len(p.Attributes))
		for k := range p.Attributes {
			if !vhSkipAttr[k] {
				names = append(names, k)
			}
		}
		sort.Strings(names)
		attrs := vhObj{}
		verts := 0
		for _, k := range names {
			d, kind, comps, count, err := g.raw(p.Attributes[k])
			if err != nil {
				return nil, 0, err
			}
			if k == "POSITION" {
				verts = count
			}
			attrs = append(attrs, vhKV{k, vhObj{{"offset", bin.put(d)}, {"type", kind}, {"size", comps}}})
		}
		o := vhObj{{"subset", p.Extras["subset"]}, {"shader", shader}, {"vertices", verts}}
		if p.Indices != nil {
			d, kind, _, count, err := g.raw(*p.Indices)
			if err != nil {
				return nil, 0, err
			}
			o = append(o, vhKV{"indices", vhObj{{"offset", bin.put(d)}, {"type", kind}, {"count", count}}})
			tris += count / 3
		}
		out = append(out, append(o, vhKV{"attributes", attrs}))
	}
	return out, tris, nil
}

func vhPartName(s string) string { return s[strings.LastIndex(s, "|")+1:] }

// ---- materials

type vhShader struct {
	Textures map[string]string `json:"textures"`
	Params   any               `json:"params"`
}

type vhMaterials struct {
	byLower map[string]vhShader
	more    []map[string]vhShader // sibling trees, searched in order after the primary one (vhSiblingTrees)
	// lower <mesh path>/<set-0 shader> -> the shader of the same surface in the shader set the level's spawn rows pick (vhShaderSets); asked when the
	// set-0 shader is in no tree
	alias map[string]string
}

// vhShaderSets: the MeshShaderSetAsset a vehicle's spawn rows draw with when it is not set 0 (the rows' MeshShaderSetNumber). Humvee: all three Arica Rush
// rows (MP_006) carry MeshShaderSetNumber 1 [C bc2-rust-data arica/vehicle-spawns.json] = `Humvee_Desert` for the HumveeMain surface; the set-0 shader
// (`Humvee_Mesh_HumveeMain`) is in no export tree's shader database.
var vhShaderSets = map[string]int{"humvee": 1}

// addShaderSet: the aliases of one mesh from its `<mesh>.dbx.json`: the MeshShaderSetAsset instances in partition order are sets 0, 1, ...; a surface of
// set 0 maps to the shader of the same SurfaceShaders Name in set `set`.
func (m *vhMaterials) addShaderSet(fe, meshPath string, set int) error {
	d, err := vhLoadDbx(fe, meshPath)
	if err != nil {
		return err
	}
	aliases, err := vhShaderSetAliases(d, meshPath, set)
	if err != nil {
		return err
	}
	if m.alias == nil {
		m.alias = map[string]string{}
	}
	for k, v := range aliases {
		m.alias[k] = v
	}
	return nil
}

// vhShaderSetAliases: lower <meshPath>/<set-0 shader> -> the shader of the same surface in set `set` (the mesh dbx's MeshShaderSetAsset
// instances in partition order are sets 0, 1, ...).
func vhShaderSetAliases(d *vhDbx, meshPath string, set int) (map[string]string, error) {
	var sets []map[string]string // surface Name -> shader game path, per set
	for _, g := range d.order {
		inst := d.byGUID[g]
		if vhShort(vhAttr(inst, "type")) != "MeshShaderSetAsset" {
			continue
		}
		surfaces := map[string]string{}
		for _, item := range vhList(vhField(inst, "SurfaceShaders")["children"]) {
			it := vhMap(item)
			name := vhStr(vhField(it, "Name")["text"])
			ref := vhAttr(vhField(it, "Shader"), "ref")
			if i := strings.LastIndexByte(ref, '/'); name != "" && i > 0 {
				surfaces[name] = ref[:i]
			}
		}
		sets = append(sets, surfaces)
	}
	if set >= len(sets) {
		return nil, fmt.Errorf("%s: shader set %d of %d", meshPath, set, len(sets))
	}
	out := map[string]string{}
	for name, base := range sets[0] {
		if other, ok := sets[set][name]; ok {
			out[strings.ToLower(meshPath+"/"+base)] = other
		}
	}
	return out, nil
}

func vhLoadMaterials(fe string) (*vhMaterials, error) {
	var doc struct {
		Shaders map[string]vhShader `json:"shaders"`
	}
	b, err := os.ReadFile(filepath.Join(fe, "materials.json"))
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(b, &doc); err != nil {
		return nil, fmt.Errorf("materials.json: %w", err)
	}
	m := &vhMaterials{byLower: map[string]vhShader{}}
	for k, v := range doc.Shaders {
		m.byLower[strings.ToLower(k)] = v
	}
	return m, nil
}

// vhSiblingTrees: the other map export trees next to fe (<fe>/../*, sorted by name, those with a materials.json). A vehicle the primary level does not
// place (M3A3, BMD3 are not on Arica) has no shader rows in its materials.json; its rows and textures are taken from the first sibling that has them.
func vhSiblingTrees(fe string) []string {
	ents, err := os.ReadDir(filepath.Dir(filepath.Clean(fe)))
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range ents {
		p := filepath.Join(filepath.Dir(filepath.Clean(fe)), e.Name())
		if !e.IsDir() || filepath.Clean(p) == filepath.Clean(fe) {
			continue
		}
		if _, err := os.Stat(filepath.Join(p, "materials.json")); err == nil {
			out = append(out, p)
		}
	}
	sort.Strings(out)
	return out
}

// addTree: the shader rows of a sibling tree, searched after the primary tree and the trees added before it.
func (m *vhMaterials) addTree(tree string) error {
	o, err := vhLoadMaterials(tree)
	if err != nil {
		return err
	}
	m.more = append(m.more, o.byLower)
	return nil
}

// resolve: the first tree (primary, then the siblings in order) that holds the shader of the mesh under its base name or the level variation
// <shader>_Desert (Arica's database stores its variation under that name; the mesh names the base shader). A tree is asked for both names before the next.
func (m *vhMaterials) resolve(meshPath, k string) (vhShader, string, bool) {
	for _, t := range append([]map[string]vhShader{m.byLower}, m.more...) {
		for _, r := range []string{k, k + "_Desert"} {
			if s, ok := t[strings.ToLower(meshPath+"/"+r)]; ok {
				return s, r, true
			}
		}
	}
	if other, ok := m.alias[strings.ToLower(meshPath+"/"+k)]; ok {
		for _, t := range append([]map[string]vhShader{m.byLower}, m.more...) {
			if s, ok := t[strings.ToLower(meshPath+"/"+other)]; ok {
				return s, other, true
			}
		}
	}
	return vhShader{}, "", false
}

// table: shader key -> {textures: sampler -> texture game path, params}; a shader the level database does not hold gets null.
func (m *vhMaterials) table(meshPath string, shaders map[string]bool, textures map[string]bool) vhObj {
	keys := make([]string, 0, len(shaders))
	for k := range shaders {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := vhObj{}
	for _, k := range keys {
		s, resolved, ok := m.resolve(meshPath, k)
		if !ok {
			out = append(out, vhKV{k, nil})
			continue
		}
		names := make([]string, 0, len(s.Textures))
		for n := range s.Textures {
			names = append(names, n)
		}
		sort.Strings(names)
		tex := vhObj{}
		for _, n := range names {
			tex = append(tex, vhKV{n, s.Textures[n]})
			textures[s.Textures[n]] = true
		}
		out = append(out, vhKV{k, vhObj{{"resolved_as", resolved}, {"textures", tex}, {"params", s.Params}}})
	}
	return out
}

// ---- mesh

func vhMesh(fe string, v vhSpec, comps []*vhComp, mats *vhMaterials, pivots map[string][]float64, textures map[string]bool) (vhObj, []byte, []string, error) {
	rel := "meshes/" + v.dir + "/" + v.mesh + ".glb"
	g, _, err := vhReadGlb(foldPath(fe, rel))
	if err != nil {
		return nil, nil, nil, err
	}
	nodes, err := g.lod0()
	if err != nil {
		return nil, nil, nil, fmt.Errorf("%s: %w", rel, err)
	}
	by := map[string]*vhComp{}
	for _, c := range comps {
		by[c.guid] = c
	}
	live := v.dir + "/" + v.blueprint
	bin := &vhBin{}
	shaders := map[string]bool{}
	var parts []any
	keep := map[string]bool{}
	var notes []string
	skipped := []string{}
	for _, ni := range nodes {
		n := g.doc.Nodes[ni]
		name := vhPartName(n.Name)
		if st, ok := vhMap(n.Extras["initial_state_by_blueprint"])[live].(bool); ok && !st {
			skipped = append(skipped, name)
			continue
		}
		prims, tris, err := vhPrims(g, ni, bin, shaders)
		if err != nil {
			return nil, nil, nil, fmt.Errorf("%s %s: %w", rel, n.Name, err)
		}
		m := n.Matrix
		if len(m) != 16 {
			m = []float64{1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1}
		}
		o := vhObj{{"name", name}, {"part_id", n.Extras["part_id"]}, {"mesh_matrix", m}, {"bounds", n.Extras["bounds"]}, {"triangles", tris}}
		hp := pivots[name]
		if hp != nil {
			o = append(o, vhKV{"havok_pivot", vhFs(hp)})
			if d := vhDist(hp, m[12:15]); d > 2e-3 {
				o = append(o, vhKV{"mesh_vs_havok_pivot", vhF(d)})
				notes = append(notes, fmt.Sprintf("%s part %s: mesh matrix position differs from the Havok part pivot by %.3f", v.id, name, d))
			}
		}
		// join by the Havok pivot when the part has one: it equals the component position where the mesh position is off (quad Main)
		joinAt := m[12:15]
		if hp != nil {
			joinAt = hp
		}
		c, how := vhJoinPart(name, joinAt, comps)
		// pivot: the mesh position, unless the Havok pivot differs from it and the component does not side with the mesh
		pivot, src := m[12:15], "mesh"
		if hp != nil && vhDist(hp, pivot) > 2e-3 && (c == nil || vhDist(c.world[12:15], pivot) > 2e-3) {
			pivot, src = hp, "havok"
		}
		o = append(o, vhKV{"pivot", vhFs(pivot)}, vhKV{"pivot_source", src})
		if c == nil {
			o = append(o, vhKV{"component", nil}, vhKV{"join", nil}, vhKV{"joint", nil})
			notes = append(notes, fmt.Sprintf("%s part %s: no component found (not in any HealthStateData.MeshName, no unique pivot match)", v.id, name))
		} else {
			o = append(o, vhKV{"component", c.guid}, vhKV{"component_name", c.name}, vhKV{"join", how},
				vhKV{"component_position", vhFs(c.world[12:15])})
			if j := vhJoint(c, by); j != nil {
				o = append(o, vhKV{"joint", j.guid}, vhKV{"joint_name", j.name}, vhKV{"joint_kind", j.moving})
			} else {
				o = append(o, vhKV{"joint", nil})
			}
		}
		for x := c; x != nil; x = by[x.parent] {
			keep[x.guid] = true
		}
		parts = append(parts, append(o, vhKV{"primitives", prims}))
	}
	var joints []any
	for _, c := range comps {
		if c.moving != "" || c.mesh != "" {
			for x := c; x != nil; x = by[x.parent] {
				keep[x.guid] = true
			}
		}
	}
	for _, c := range comps {
		if !keep[c.guid] {
			continue
		}
		o := vhObj{{"guid", c.guid}, {"type", c.typ}, {"name", c.name}, {"parent", nil}, {"local", vhFs(c.local)}, {"world", vhFs(c.world)}, {"moving", nil}}
		if c.parent != "" {
			o[3].V = c.parent
		}
		if c.moving != "" {
			o[6].V = c.moving
		}
		if c.moving == "rotation" {
			o = append(o, vhKV{"rotation_axis", c.rotationAxis}, vhKV{"constraint_min", c.constraintMin}, vhKV{"constraint_max", c.constraintMax})
		}
		if c.bone != "" {
			o = append(o, vhKV{"BoneName", c.bone})
		}
		if c.physicsType != "" {
			o = append(o, vhKV{"PhysicsType", c.physicsType})
		}
		joints = append(joints, o)
	}
	meshPath := v.dir + "/" + v.mesh
	doc := vhObj{{"version", 1}, {"vehicle", v.id}, {"source", rel}, {"lod", 0}, {"blueprint", live},
		{"note", "Part vertices are in part space: mesh_matrix (as stored in the mesh; column-major, position in 12..14) places them in the vehicle. " +
			"havok_pivot is the same part's pivot in the Havok file; pivot = the mesh position, or havok_pivot where the two differ and the component position does not equal the mesh one (index.json notes list the parts where they differ); component_position is the dbx position of the part's component and can differ from both (wheels). joints: the blueprint components (dbx Components tree, guid = instance guid) that carry a part " +
			"or move, with their parents; local / world are column-major 4x4 from the dbx Transform (world = accumulated in vehicle space); moving = rotation " +
			"(ChildComponentData with a MovingBody), wheel, trackwheel or track. Rotation rows include rotation_axis (0 = X, 1 = Y, 2 = Z), " +
			"constraint_min and constraint_max in degrees as stored in the dbx, with null for missing fields. A part's component / joint are guids of that table; joint is the nearest " +
			"moving component at or above the part's component (null = fixed to the chassis). Attribute data is in mesh.bin at the byte offsets, little endian."},
		{"joints", joints}, {"parts", parts}, {"parts_not_in_initial_state", skipped}}
	if v.tracksMesh != "" {
		tr, err := vhTracks(fe, v, comps, bin, textures, mats)
		if err != nil {
			return nil, nil, nil, err
		}
		doc = append(doc, vhKV{"tracks", tr})
	}
	sk, err := vhSkinned(fe, v, comps, by, bin, textures, mats)
	if err != nil {
		return nil, nil, nil, err
	}
	if sk != nil {
		doc = append(doc, vhKV{"skinned", sk})
	}
	doc = append(doc, vhKV{"materials", mats.table(meshPath, shaders, textures)})
	for _, kv := range doc[len(doc)-1].V.(vhObj) {
		if kv.V == nil {
			notes = append(notes, fmt.Sprintf("%s shader %s: not in materials.json of the export tree, no textures", v.id, kv.K))
		}
	}
	return doc, bin.data, notes, nil
}

// vhTracks: the skinned track mesh (one mesh, used by both TrackComponentData) and its skeleton.
func vhTracks(fe string, v vhSpec, comps []*vhComp, bin *vhBin, textures map[string]bool, mats *vhMaterials) (vhObj, error) {
	rel := "meshes/" + v.dir + "/" + v.tracksMesh + ".glb"
	g, _, err := vhReadGlb(foldPath(fe, rel))
	if err != nil {
		return nil, err
	}
	nodes, err := g.lod0()
	if err != nil {
		return nil, fmt.Errorf("%s: %w", rel, err)
	}
	shaders := map[string]bool{}
	var prims []any
	for _, ni := range nodes {
		p, _, err := vhPrims(g, ni, bin, shaders)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", rel, err)
		}
		prims = append(prims, p...)
	}
	o := vhObj{{"source", rel}, {"note", "Skinned: _BONE_INDEX_0 / _BONE_WEIGHT_0 are 4 bytes per vertex as stored (index into skeleton.bones not verified by a render). " +
		"The mesh is placed once per TrackComponentData (instances); TrackWheelComponentData.BoneName names the bone a wheel drives."},
		{"primitives", prims}, {"materials", mats.table(v.dir+"/"+v.tracksMesh, shaders, textures)}}
	var inst []any
	for _, c := range comps {
		if c.typ == "TrackComponentData" {
			inst = append(inst, vhObj{{"component", c.guid}, {"name", c.name}, {"world", vhFs(c.world)}})
		}
	}
	o = append(o, vhKV{"instances", inst})
	skelRel := "anim/" + v.dir + "/" + v.tracksSkel + ".json"
	bones, ok := vhBones(fe, skelRel)
	if !ok {
		return append(o, vhKV{"skeleton", nil}, vhKV{"skeleton_missing", skelRel}), nil
	}
	return append(o, vhKV{"skeleton", vhObj{{"source", skelRel}, {"bones", bones}}}), nil
}

// vhSkinnedMesh: the one mesh the SkinnedMeshComponentData of the vehicles place (the antenna), and the vehicles that have it. vhSkinned
// stops on any other.
const vhSkinnedMesh = "Objects/Vehicles/Common/Antennas/Antenna_Large_Mesh"

var vhSkinnedVehicles = map[string]bool{"t90": true, "m1a2": true, "m3a3": true, "bmd3": true, "humvee": true}

// vhSkinned: the skinned meshes the blueprint's SkinnedMeshComponentData place (mesh.json `skinned`, one entry per mesh): its primitives,
// the skeleton and one instance per component (guid = the owner of its BoneFakePhysics rows in common/fx/fake-physics.json; `joint` = the
// nearest moving component above it). `bone_palette` of a primitive: the skeleton bone of each bone number its vertices carry.
func vhSkinned(fe string, v vhSpec, comps []*vhComp, by map[string]*vhComp, bin *vhBin, textures map[string]bool, mats *vhMaterials) ([]any, error) {
	var out []any
	var inst []any
	skelPath := ""
	for _, c := range comps {
		if c.mesh == "" {
			continue
		}
		if c.mesh != strings.ToLower(vhSkinnedMesh) || !vhSkinnedVehicles[v.id] {
			return nil, fmt.Errorf("%s: SkinnedMeshComponentData %s places %s, not in vhSkinnedMesh / vhSkinnedVehicles", v.id, c.guid, c.mesh)
		}
		skelPath = c.skeleton
		o := vhObj{{"component", c.guid}, {"name", c.name}, {"parent", c.parent}, {"joint", nil}, {"world", vhFs(c.world)}}
		if j := vhJoint(c, by); j != nil {
			o[3].V = j.guid
		}
		inst = append(inst, o)
	}
	if len(inst) == 0 {
		return nil, nil
	}
	rel := "meshes/" + vhSkinnedMesh + ".glb"
	g, _, err := vhReadGlb(foldPath(fe, rel))
	if err != nil {
		return nil, err
	}
	nodes, err := g.lod0()
	if err != nil {
		return nil, fmt.Errorf("%s: %w", rel, err)
	}
	shaders := map[string]bool{}
	var prims []any
	for _, ni := range nodes {
		p, _, err := vhPrims(g, ni, bin, shaders)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", rel, err)
		}
		at := 0
		if n := g.doc.Nodes[ni]; n.Mesh != nil {
			for _, gp := range g.doc.Meshes[*n.Mesh].Primitives {
				if z, _ := gp.Extras["zonly"].(bool); z {
					continue
				}
				p[at] = append(p[at].(vhObj), vhKV{"bone_palette", gp.Extras["bone_palette"]})
				at++
			}
		}
		prims = append(prims, p...)
	}
	skelRel := "anim/" + skelPath + ".json"
	bones, ok := vhBones(fe, skelRel)
	if !ok {
		return nil, fmt.Errorf("%s: no skeleton %s", v.id, skelRel)
	}
	return append(out, vhObj{{"mesh", vhSkinnedMesh}, {"source", rel}, {"primitives", prims}, {"materials", mats.table(vhSkinnedMesh, shaders, textures)},
		{"instances", inst}, {"skeleton", vhObj{{"source", skelRel}, {"bones", bones}}}}), nil
}

// vhBones: the bones of an exported skeleton; false when the file is not in the export tree.
func vhBones(fe, skelRel string) ([]any, bool) {
	var skel struct {
		Tree struct {
			Skeletons []struct {
				Name  string `json:"Name"`
				Bones []struct {
					Name        string `json:"Name"`
					ParentIndex int    `json:"ParentIndex"`
					Transform   any    `json:"Transform"`
					Inverse     any    `json:"InverseWorldTransform"`
				} `json:"Bones"`
			} `json:"Skeletons"`
		} `json:"tree"`
	}
	if err := vhReadJSON(foldPath(fe, skelRel), &skel); err != nil {
		return nil, false
	}
	var bones []any
	if len(skel.Tree.Skeletons) > 0 {
		for _, b := range skel.Tree.Skeletons[0].Bones {
			bones = append(bones, vhObj{{"Name", b.Name}, {"ParentIndex", b.ParentIndex}, {"Transform", b.Transform}, {"InverseWorldTransform", b.Inverse}})
		}
	}
	return bones, true
}

// ---- Havok

// vhMaterialGUIDs: Entity.MaterialData Name (lower case) -> instance guid, from the level's Materials_Win32.
func vhMaterialGUIDs(fe string) (map[string]string, string) {
	list, _ := filepath.Glob(filepath.Join(fe, "dbx", "levels", "*", "Materials_Win32.dbx.json"))
	sort.Strings(list)
	for _, p := range list {
		if strings.EqualFold(filepath.Base(filepath.Dir(p)), "mp_006cq") {
			list = []string{p}
			break
		}
	}
	if len(list) == 0 {
		return nil, ""
	}
	var doc map[string]any
	if vhReadJSON(list[0], &doc) != nil {
		return nil, ""
	}
	d := vhParseDbx(doc)
	out := map[string]string{}
	for _, g := range d.order {
		inst := d.byGUID[g]
		if vhShort(vhAttr(inst, "type")) != "MaterialData" {
			continue
		}
		if f := vhField(inst, "Name"); f != nil {
			out[strings.ToLower(vhStr(f["text"]))] = g
		}
	}
	rel, _ := filepath.Rel(fe, list[0])
	return out, filepath.ToSlash(rel)
}

func vhPts(v [][3]float64) []vhF {
	out := make([]vhF, 0, len(v)*3)
	for _, p := range v {
		out = append(out, vhF(p[0]), vhF(p[1]), vhF(p[2]))
	}
	return out
}

// vhUnwrap skips the MOPP trees above a shape (a hkpConvexTranslateShape is kept: vhShape writes its translation).
func vhUnwrap(p *havok.Packfile, o int) *havok.Shape {
	s := p.ParseShape(o)
	for s.Cls == "hkpMoppBvTreeShape" {
		s = p.ParseShape(s.Child)
	}
	return s
}

func vhShape(p *havok.Packfile, o int) vhObj {
	s := vhUnwrap(p, o)
	out := vhObj{{"cls", s.Cls}}
	switch s.Cls {
	case "hkpStorageExtendedMeshShape":
		var verts [][3]float64
		var tris []int
		for _, m := range s.MeshStorage {
			st := p.ParseStorage(m)
			base := len(verts)
			verts = append(verts, st.Vertices...)
			for i := 0; i+3 < len(st.Indices16); i += 4 {
				tris = append(tris, base+st.Indices16[i], base+st.Indices16[i+1], base+st.Indices16[i+2])
			}
		}
		out = append(out, vhKV{"kind", "triangles"}, vhKV{"aabb_center", vhFs(s.AabbCenter[:])}, vhKV{"aabb_half", vhFs(s.AabbHalf[:])},
			vhKV{"vertices", vhPts(verts)}, vhKV{"triangles", tris})
	case "hkpConvexVerticesShape":
		planes := make([]vhF, 0, len(s.Planes)*4)
		for _, pl := range s.Planes {
			planes = append(planes, vhF(pl[0]), vhF(pl[1]), vhF(pl[2]), vhF(pl[3]))
		}
		out = append(out, vhKV{"kind", "convex"}, vhKV{"user_data", s.UserData}, vhKV{"radius", vhF(s.Radius)},
			vhKV{"aabb_center", vhFs(s.AabbCenter[:])}, vhKV{"aabb_half", vhFs(s.AabbHalf[:])},
			vhKV{"vertices", vhPts(s.Vertices)}, vhKV{"planes", planes})
	case "hkpConvexTranslateShape":
		// the child convex in its own space; translation (as stored) places it in the body (UAV rotor hulls)
		out = append(out, vhKV{"kind", "translate"}, vhKV{"radius", vhF(s.Radius)}, vhKV{"translation", vhFs(s.Translation[:])},
			vhKV{"child", vhShape(p, s.Child)})
	default:
		out = append(out, vhKV{"kind", "unhandled"})
	}
	return out
}

type vhPartInfo struct {
	names, materials []string
	mappings         []any
	pivots           map[string][]float64 // part name -> pivot (wrapper vec3); empty when the wrapper stores no pivots
	notes            []string
}

func vhReadPartInfo(fe string, v vhSpec) (*vhPartInfo, error) {
	d, err := vhLoadDbx(fe, v.dir+"/"+v.havok)
	if err != nil {
		return nil, err
	}
	inst := d.byGUID[d.primary]
	if inst == nil {
		return nil, fmt.Errorf("%s: no primary instance", v.havok)
	}
	pi := &vhPartInfo{pivots: map[string][]float64{}}
	if f := vhField(inst, "PartInfoDatas"); f != nil {
		for _, row := range vhList(f["children"]) {
			r := vhMap(row)
			name, mat := "", ""
			if x := vhField(r, "Name"); x != nil {
				name = vhStr(x["text"])
			}
			if x := vhField(r, "MaterialName"); x != nil {
				mat = vhStr(x["text"])
			}
			pi.names = append(pi.names, name)
			pi.materials = append(pi.materials, mat)
		}
	}
	if f := vhField(inst, "MaterialMappings"); f != nil {
		for _, it := range vhList(f["children"]) {
			pi.mappings = append(pi.mappings, vhMap(it)["text"])
		}
	}
	var phys struct {
		Wrapper struct {
			PartNames []string    `json:"part_names"`
			Vec3      [][]float64 `json:"vec3"`
		} `json:"wrapper"`
	}
	if err := vhReadJSON(foldPath(fe, "physics/"+v.dir+"/"+v.havok+".json"), &phys); err != nil {
		return nil, err
	}
	pivots, err := vhWrapperPivots(v.havok, pi.names, phys.Wrapper.PartNames, phys.Wrapper.Vec3)
	if err != nil {
		return nil, err
	}
	pi.pivots = pivots
	if len(pi.names) > 0 && len(phys.Wrapper.Vec3) == 0 {
		pi.notes = append(pi.notes, fmt.Sprintf("%s: the Havok wrapper has no part pivots (vec3 empty); parts placed by their mesh matrices", v.id))
	}
	return pi, nil
}

// vhWrapperPivots: part name -> pivot from the wrapper in front of the packfile. The part names must equal PartInfoDatas in order;
// the pivot list is either one per part or empty (UAV_StationMesh_Havok: no pivots stored, the parts then have none).
func vhWrapperPivots(havokName string, names, partNames []string, vec3 [][]float64) (map[string][]float64, error) {
	if len(partNames) != len(names) || (len(vec3) != len(names) && len(vec3) != 0) {
		return nil, fmt.Errorf("%s: wrapper has %d part names / %d pivots, PartInfoDatas %d", havokName, len(partNames), len(vec3), len(names))
	}
	out := map[string][]float64{}
	for i, n := range partNames {
		if n != names[i] {
			return nil, fmt.Errorf("%s: wrapper part %d is %q, PartInfoDatas %q", havokName, i, n, names[i])
		}
		if len(vec3) > 0 {
			out[n] = vec3[i]
		}
	}
	return out, nil
}

func vhCollision(fe string, v vhSpec, pi *vhPartInfo, guids map[string]string, guidSrc string) (doc vhObj, notes []string, err error) {
	defer func() {
		if r := recover(); r != nil {
			if e, ok := r.(havok.Error); ok {
				err = fmt.Errorf("%s: %w", v.havok, e)
				return
			}
			panic(r)
		}
	}()
	rel := "raw/" + v.dir + "/" + v.havok + ".res"
	d, err := os.ReadFile(foldPath(fe, rel))
	if err != nil {
		return nil, nil, err
	}
	base := bytes.Index(d, []byte(havok.Magic))
	if base < 0 {
		return nil, nil, fmt.Errorf("%s: no Havok packfile", rel)
	}
	p, err := havok.Open(d, base)
	if err != nil {
		return nil, nil, err
	}
	material := func(name string) vhObj {
		o := vhObj{{"material", name}}
		if g, ok := guids[strings.ToLower(name)]; ok {
			return append(o, vhKV{"material_guid", g})
		}
		return append(o, vhKV{"material_guid", nil})
	}
	var bodies []any
	for _, bo := range p.OfClass("hkpRigidBody") {
		info := p.BodyInfo(bo)
		name := ""
		if info.Name != nil {
			name = *info.Name
		}
		b := vhObj{{"name", name}, {"matrix", vhFs(info.Matrix[:])}}
		if info.Mass > 0 {
			b = append(b, vhKV{"mass", vhF(info.Mass)}, vhKV{"unit_inertia", vhFs(info.UnitInertia[:])})
		}
		var shapes []any
		if info.Shape >= 0 {
			top := vhUnwrap(p, info.Shape)
			kids := []int{info.Shape}
			if top.Cls == "hkpListShape" {
				kids = top.Children
			}
			perPart := false
			for _, k := range kids {
				if vhUnwrap(p, k).Cls == "hkpStorageExtendedMeshShape" {
					perPart = len(kids) == len(pi.names)
				}
			}
			if perPart {
				b = append(b, vhKV{"space", "part: every shape is in the space of its part; add pivot for the vehicle rest pose"})
			} else {
				b = append(b, vhKV{"space", "body (vehicle)"})
			}
			for i, k := range kids {
				s := vhShape(p, k)
				if perPart {
					var pivot any // null when the wrapper stores no pivots
					if pv := pi.pivots[pi.names[i]]; pv != nil {
						pivot = vhFs(pv)
					}
					s = append(vhObj{{"part", pi.names[i]}}, append(material(pi.materials[i]), append(vhObj{{"pivot", pivot}}, s...)...)...)
				}
				shapes = append(shapes, s)
			}
			if !perPart && top.Cls == "hkpListShape" && len(kids) != len(pi.names) {
				notes = append(notes, fmt.Sprintf("%s body %s: %d shapes, no per-shape material in the file (shapes carry user_data only)", v.id, name, len(kids)))
			}
		}
		bodies = append(bodies, append(b, vhKV{"shapes", shapes}))
	}
	doc = vhObj{{"version", 1}, {"vehicle", v.id}, {"source", vhObj{{"packfile", rel}, {"parts", "dbx/" + v.dir + "/" + v.havok + ".dbx.json"},
		{"pivots", "physics/" + v.dir + "/" + v.havok + ".json"}, {"material_guids", guidSrc}}},
		{"note", "Values as stored (game units, Y up). Body with one triangle mesh per part: material = PartInfoDatas.MaterialName of that part, material_guid = " +
			"the Entity.MaterialData instance of that Name in Materials_Win32 (the damage table is keyed by it). Body of convex hulls: vertices and planes " +
			"(nx, ny, nz, d) as stored, radius = convex radius."},
		{"MaterialMappings", pi.mappings}, {"bodies", bodies}}
	return doc, notes, nil
}

// ---- run

func vhRun(args []string) error {
	fs := flag.NewFlagSet("vehicles", flag.ContinueOnError)
	repo := fs.String("repo", ".", "folder with an older checkout; optional, maintainers only (defaults of --fe, --out)")
	fe := fs.String("fe", "", "export tree (default <repo>/data/fe/arica)")
	out := fs.String("out", "", "data root to write below (default <repo>/data)")
	only := fs.String("only", "", "comma-separated vehicle ids (default: all)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *fe == "" {
		*fe = filepath.Join(*repo, "data", "fe", "arica")
	}
	if *out == "" {
		*out = filepath.Join(*repo, "data")
	}
	want := map[string]bool{}
	for _, s := range strings.Split(*only, ",") {
		if s != "" {
			want[s] = true
		}
	}
	mats, err := vhLoadMaterials(*fe)
	if err != nil {
		return err
	}
	siblings := vhSiblingTrees(*fe)
	for _, t := range siblings {
		if err := mats.addTree(t); err != nil {
			return fmt.Errorf("%s: %w", t, err)
		}
	}
	guids, guidSrc := vhMaterialGUIDs(*fe)
	dir := filepath.Join(*out, "common", "vehicles")
	textures := map[string]bool{}
	var index []any
	var notes []string
	total := 0
	write := func(rel string, data []byte) (vhObj, error) {
		total += len(data)
		return vhObj{{"path", rel}, {"bytes", len(data)}}, writeFileMk(filepath.Join(dir, filepath.FromSlash(rel)), data)
	}
	for _, v := range vhSpecs {
		if len(want) > 0 && !want[v.id] {
			continue
		}
		path := v.dir + "/" + v.blueprint
		d, err := vhLoadDbx(*fe, path)
		if err != nil {
			return err
		}
		_, comps, err := d.components()
		if err != nil {
			return fmt.Errorf("%s: %w", v.id, err)
		}
		pi, err := vhReadPartInfo(*fe, v)
		if err != nil {
			return err
		}
		if set, ok := vhShaderSets[v.id]; ok {
			if err := mats.addShaderSet(*fe, v.dir+"/"+v.mesh, set); err != nil {
				return err
			}
		}
		mesh, bin, n1, err := vhMesh(*fe, v, comps, mats, pi.pivots, textures)
		if err != nil {
			return err
		}
		if gun, ok := vhGuns[v.id]; ok {
			gunBin := &vhBin{data: bin}
			gunNotes, err := stGun(*fe, gun, comps, mesh, gunBin, mats, textures)
			if err != nil {
				return err
			}
			bin = gunBin.data
			n1 = append(n1, gunNotes...)
			mesh = append(mesh, vhKV{"weapon_mesh", "meshes/" + gun.gunDir + "/" + gun.gun + ".glb"})
		}
		coll, n2, err := vhCollision(*fe, v, pi, guids, guidSrc)
		if err != nil {
			return err
		}
		notes = append(append(append(notes, pi.notes...), n1...), n2...)
		files := vhObj{}
		type vhOut struct {
			key, name string
			doc       any
			raw       []byte
		}
		outs := []vhOut{{"mesh", "mesh.json", mesh, nil}, {"mesh_bin", "mesh.bin", nil, bin}, {"collision", "collision.json", coll, nil}}
		projections, err := vpDocuments(*fe, "", v.id, path, d)
		if err != nil {
			return fmt.Errorf("%s DBX projection: %w", v.id, err)
		}
		for _, doc := range projections {
			outs = append(outs, vhOut{doc.key, doc.name, doc.doc, nil})
		}
		if len(v.huds) > 0 {
			hudDoc, hudBin, err := vhHud(*fe, v, mats, textures)
			if err != nil {
				return err
			}
			outs = append(outs, vhOut{"hud", "hud.json", hudDoc, nil}, vhOut{"hud_bin", "hud.bin", nil, hudBin})
		}
		for _, f := range outs {
			data := f.raw
			if f.doc != nil {
				if data, err = vhJSON(f.doc); err != nil {
					return fmt.Errorf("%s %s: %w", v.id, f.name, err)
				}
			}
			o, err := write(v.id+"/"+f.name, data)
			if err != nil {
				return err
			}
			files = append(files, vhKV{f.key, o})
		}
		index = append(index, vhObj{{"id", v.id}, {"blueprint", path}, {"files", files}})
	}
	texList := make([]string, 0, len(textures))
	for t := range textures {
		texList = append(texList, t)
	}
	sort.Strings(texList)
	var texOut []any
	for _, t := range texList {
		b, err := readFoldFile(*fe, "textures/"+t+".dds")
		for i := 0; err != nil && i < len(siblings); i++ { // a texture of a shader row taken from a sibling tree (vhSiblingTrees)
			b, err = readFoldFile(siblings[i], "textures/"+t+".dds")
		}
		if err != nil {
			notes = append(notes, "texture "+t+": not in the export tree")
			texOut = append(texOut, vhObj{{"texture", t}, {"path", nil}})
			continue
		}
		wide := maLuminanceToBgra(b) // 8-bit luminance (dirt masks) -> BGRA, as the wreck textures; other formats unchanged
		o, err := write("textures/"+t+".dds", wide)
		if err != nil {
			return err
		}
		if len(wide) != len(b) {
			o = append(o, vhKV{"converted", "8-bit luminance -> BGRA8"})
		}
		texOut = append(texOut, append(vhObj{{"texture", t}}, o...))
	}
	sort.Strings(notes)
	idx, err := vhJSON(vhObj{{"version", 1}, {"vehicles", index}, {"textures", texOut}, {"notes", notes}})
	if err != nil {
		return err
	}
	if _, err := write("index.json", idx); err != nil {
		return err
	}
	prov := "# common/vehicles\n\nWritten by `bc2export vehicles` (bc2-exporter, go/cmd/bc2export/vehicles.go) from the user's own game data, through the map export tree (`--fe`).\n\n" +
		"Vehicle folders in the game data (`<dir>` below; `blueprint` in index.json): `Objects/Vehicles/Land/<Vehicle>` (quadbike, t90, m1a2, m3a3, bmd3, humvee),`Objects/Vehicles/Air/UAV` (uav_helicopter: `UAV`, uav_station: `UAV_Station`).\n\n" +
		"- `<id>/mesh.json`, `mesh.bin`: lod0 of `meshes/<dir>/<Vehicle>_Mesh.glb` (and `<Vehicle>Tracks_Mesh.glb`, skeleton from `anim/<dir>/<Vehicle>Tracks_Skeleton.json`); " +
		"parts joined to the components of the blueprint `dbx/<dir>/<Vehicle>.dbx.json` by `HealthStateData.MeshName`, else by equal pivot; materials from `materials.json` by mesh path + shader path (a shader row the primary tree lacks, and its textures, from the first sibling tree under `<fe>/..` that has it: M3A3 and BMD3 are not placed on Arica).\n" +
		"- `<id>/hud.json`, `hud.bin` (tanks): lod0 of the first-person sight meshes the driver and gunner cameras name (`meshes/Objects/Vehicles/Common/Cockpits/HUD_*_Mesh.glb`, ZOnly subset left out); materials as for mesh.json.\n" +
		"- `<id>/collision.json`: `raw/<dir>/<Vehicle>_havok.res` (Havok-5.5.0-r1 packfile): shapes through the exporter's Havok reader; part names and materials from " +
		"`PartInfoDatas` of `<Vehicle>_havok.dbx`, part pivots from the wrapper in front of the packfile (none for uav_station: its wrapper stores no pivots), material guids from `Materials_Win32` by `Name`. " +
		"A shape of kind `translate` (hkpConvexTranslateShape, UAV rotor hulls) carries its `child` convex in the child's own space; add `translation` (as stored) to place it in the body.\n" +
		"- humvee: the roof gun's WeaponMesh (`meshes/Objects/Weapons/Stationary/US_hmg_XM312/US_hmg_XM312_Mesh.glb`, not in the Humvee mesh) is appended to mesh.json as the stands' gun (`weapon_mesh`); " +
		"the HumveeMain surface resolves to the shader of shader set 1 (`Humvee_Desert`, the MeshShaderSetNumber of the Arica Rush rows; the set-0 shader is in no tree's database, the set-1 row comes from a sibling tree).\n" +
		"- `<id>/seats.json` `Records`: the ancestor components of the entries and cameras, and their `MovingBody` (ChildRotationBodyData / ChildMovingBodyData) records.\n" +
		"- `textures/`: the DDS files the vehicle shaders name, copied unchanged except 8-bit luminance files, widened to BGRA8 (`converted` in index.json).\n- `index.json` `notes`: what could not be joined or found in this run.\n\n" +
		"No game files are stored in the repositories; this folder is rebuilt from the game folder.\n"
	if _, err := write("PROVENANCE.md", []byte(prov)); err != nil {
		return err
	}
	fmt.Printf("vehicles: %d vehicles, %d textures, %.1f MB -> %s\n", len(index), len(texList), float64(total)/1e6, filepath.ToSlash(dir))
	for _, n := range notes {
		fmt.Println("  note:", n)
	}
	return nil
}
