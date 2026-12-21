package main

// Port "stationary": the stationary machine guns (KORD shield / no shield / window, XM312 shield / no shield) as live vehicles for the game, written in the layout of the
// "vehicles" port (vehicles.go) so the game's vehicle renderer loads them like any vehicle: <out>/common/vehicles/<id>/mesh.json + mesh.bin + collision.json, and its own index
// <out>/common/vehicles/stationary.json (the vehicles port's index.json is not touched).
//   - the blueprint (VehicleEntityData, its Components tree) is Objects/Weapons/Stationary/<Weapon>/<Blueprint>; XM312_NoShield exists only in other map trees (mp_001, oasis,
//     mp_007), so each row names the tree that holds its blueprint;
//   - the stand mesh and its Havok asset are the blueprint's VehicleEntityData.Mesh / PhysicsData.Asset, in Objects/Weapons/Stationary/Mounts (read from the --fe tree);
//   - the gun is the WeaponComponentData's own WeaponMesh (a skinned weapon mesh): its lod0 parts are appended to mesh.json, joined to the WeaponComponentData (joint = its nearest
//     moving component: the recoil child under the Pivot), drawn rigid in the bind pose (its skeleton is not exported).
// Joins by game names and guids (MeshName, component guid); nothing is keyed by a hash. Rule values (mount limits, firing) live in the game's code (shared/vehicle/stationary-data.js).
// Command line: bc2export stationary [--repo <older checkout dir, maintainers only>] [--fe <export tree>] [--out <data root>] [--only id,id] [--game <game folder>].

import (
	"flag"
	"fmt"
	"path/filepath"
	"sort"
	"strings"

	"bc2export/internal/dbx"
)

func init() { registerPort("stationary", stRun) }

const stWeapons = "Objects/Weapons/Stationary/"
const stMounts = "Objects/Weapons/Stationary/Mounts"

type stSpec struct {
	id, tree, dir, blueprint string // blueprint = <dir>/<blueprint> in data/fe/<tree> ("" = the --fe tree)
	mount, havok             string // Mounts/<mount>.glb, Mounts/<havok>
	gunDir, gun              string // the WeaponMesh: meshes/<gunDir>/<gun>.glb
}

var stSpecs = []stSpec{
	{"ru_hmg_kord", "", stWeapons + "RU_hmg_KORD", "RU_hmg_KORD", "HMG_AGL_Stand_Mesh", "HMG_AGL_Stand_Havok", stWeapons + "RU_hmg_KORD", "RU_hmg_KORD_Mesh"},
	{"ru_hmg_kord_noshield", "", stWeapons + "RU_hmg_KORD", "RU_hmg_KORD_NoShield", "GMG_QLZ_Mount_Ground_Mesh", "GMG_QLZ_Mount_Ground_Havok", stWeapons + "RU_hmg_KORD", "RU_hmg_KORD_Mesh"},
	{"ru_hmg_kord_window", "", stWeapons + "RU_hmg_KORD", "RU_hmg_KORD_Window", "HMG_AGL_WindowMount_Mesh", "HMG_AGL_WindowMount_Havok", stWeapons + "RU_hmg_KORD", "RU_hmg_KORD_Mesh"},
	{"us_hmg_xm312", "", stWeapons + "US_hmg_XM312", "US_hmg_XM312", "HMG_AGL_Stand_Mesh", "HMG_AGL_Stand_Havok", stWeapons + "US_hmg_XM312", "US_hmg_XM312_Mesh"},
	{"us_hmg_xm312_noshield", "mp_001", stWeapons + "US_hmg_XM312", "US_hmg_XM312_NoShield", "GMG_QLZ_Mount_Ground_Mesh", "GMG_QLZ_Mount_Ground_Havok", stWeapons + "US_hmg_XM312", "US_hmg_XM312_Mesh"},
}

// stGun appends the lod0 parts of the weapon mesh to the stand's mesh document: component = the WeaponComponentData, joint = its nearest moving component.
// The first WeaponComponentData of the walk carries the gun (the stands have one; the Humvee's roof gun `HUMV#Gun` comes before its horn).
func stGun(fe string, s stSpec, comps []*vhComp, doc vhObj, bin *vhBin, mats *vhMaterials, textures map[string]bool) ([]string, error) {
	rel := "meshes/" + s.gunDir + "/" + s.gun + ".glb"
	g, _, err := vhReadGlb(foldPath(fe, rel))
	if err != nil {
		return nil, err
	}
	nodes, err := g.lod0()
	if err != nil {
		return nil, fmt.Errorf("%s: %w", rel, err)
	}
	by := map[string]*vhComp{}
	var weapon *vhComp
	for _, c := range comps {
		by[c.guid] = c
		if c.typ == "WeaponComponentData" && weapon == nil {
			weapon = c
		}
	}
	if weapon == nil {
		return nil, fmt.Errorf("%s: no WeaponComponentData", s.id)
	}
	joint := vhJoint(weapon, by)
	shaders := map[string]bool{}
	var parts []any
	for _, ni := range nodes {
		n := g.doc.Nodes[ni]
		prims, tris, err := vhPrims(g, ni, bin, shaders)
		if err != nil {
			return nil, fmt.Errorf("%s %s: %w", rel, n.Name, err)
		}
		if len(prims) == 0 {
			continue
		}
		pos := weapon.world[12:15]
		m := []float64{1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1, 0, pos[0], pos[1], pos[2], 1} // the gun's vertices are in weapon space: placed at the weapon component (all rotations identity [C dbx])
		o := vhObj{{"name", s.gun + ":" + vhPartName(n.Name)}, {"part_id", nil}, {"mesh_matrix", vhFs(m)}, {"bounds", n.Extras["bounds"]}, {"triangles", tris},
			{"pivot", vhFs(pos)}, {"pivot_source", "weapon component"}, {"component", weapon.guid}, {"component_name", weapon.name}, {"join", "WeaponMesh"}, {"component_position", vhFs(pos)}}
		if joint != nil {
			o = append(o, vhKV{"joint", joint.guid}, vhKV{"joint_name", joint.name}, vhKV{"joint_kind", joint.moving})
		} else {
			o = append(o, vhKV{"joint", nil})
		}
		parts = append(parts, append(o, vhKV{"primitives", prims}))
	}
	for i := range doc {
		switch doc[i].K {
		case "parts":
			list, _ := doc[i].V.([]any)
			doc[i].V = append(list, parts...)
		case "materials":
			mt, _ := doc[i].V.(vhObj)
			doc[i].V = append(mt, mats.table(s.gunDir+"/"+s.gun, shaders, textures)...)
		}
	}
	var notes []string
	for k := range shaders {
		if _, _, ok := mats.resolve(s.gunDir+"/"+s.gun, k); !ok {
			notes = append(notes, fmt.Sprintf("%s gun shader %s: not in materials.json of the export trees, no textures", s.id, k))
		}
	}
	return notes, nil
}

func stBlueprint(fe, game string, s stSpec) (*vhDbx, error) {
	path := s.dir + "/" + s.blueprint
	if s.tree == "" {
		return vhLoadDbx(fe, path)
	}
	if game == "" {
		return vhLoadDbx(vpStationaryTree(fe, s), path)
	}
	// The player pipeline may export only Arica. Read this one partition from
	// the sibling map's archives without requiring a second map export.
	m, err := loadMap(game, s.tree)
	if err != nil {
		return nil, err
	}
	st, err := openStore(game, "", m)
	if err != nil {
		return nil, err
	}
	return vhDbxFromStore(st, path)
}

// vhDbxFromStore reads <path>.dbx from the archives of st.
func vhDbxFromStore(st *store, path string) (*vhDbx, error) {
	entry := st.info(path + ".dbx")
	if entry == nil {
		return nil, fmt.Errorf("no %s.dbx in the archives", path)
	}
	raw, err := st.read(entry.Name)
	if err != nil {
		return nil, err
	}
	root, err := dbx.Parse(raw)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", entry.Name, err)
	}
	var doc map[string]any
	err = vhDecodeJSON(entry.Name, dbx.AppendJSON(nil, root, entry.Name, entry.Archive), &doc)
	if err != nil {
		return nil, err
	}
	return vhParseDbx(doc), nil
}

func stRun(args []string) error {
	fs := flag.NewFlagSet("stationary", flag.ContinueOnError)
	repo := fs.String("repo", ".", "folder with an older checkout; optional, maintainers only (defaults of --fe, --out)")
	fe := fs.String("fe", "", "export tree of the meshes / Havok assets (default <repo>/data/fe/arica)")
	out := fs.String("out", "", "data root to write below (default <repo>/data)")
	only := fs.String("only", "", "comma-separated ids (default: all)")
	game := fs.String("game", "", "game folder for reading cross-map blueprints directly from archives")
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
	write := func(rel string, data []byte) (vhObj, error) {
		return vhObj{{"path", rel}, {"bytes", len(data)}}, writeFileMk(filepath.Join(dir, filepath.FromSlash(rel)), data)
	}
	for _, s := range stSpecs {
		if len(want) > 0 && !want[s.id] {
			continue
		}
		d, err := stBlueprint(*fe, *game, s)
		if err != nil {
			return err
		}
		_, comps, err := d.components()
		if err != nil {
			return fmt.Errorf("%s: %w", s.id, err)
		}
		v := vhSpec{id: s.id, dir: stMounts, blueprint: s.blueprint, mesh: s.mount, havok: s.havok}
		pi, err := vhReadPartInfo(*fe, v)
		if err != nil {
			return err
		}
		mesh, raw, n1, err := vhMesh(*fe, v, comps, mats, pi.pivots, textures)
		if err != nil {
			return err
		}
		bin := &vhBin{data: raw}
		n2, err := stGun(*fe, s, comps, mesh, bin, mats, textures)
		if err != nil {
			return err
		}
		for i := range mesh {
			if mesh[i].K == "blueprint" {
				mesh[i].V = s.dir + "/" + s.blueprint
			}
		}
		mesh = append(mesh, vhKV{"weapon_mesh", "meshes/" + s.gunDir + "/" + s.gun + ".glb"})
		coll, n3, err := vhCollision(*fe, v, pi, guids, guidSrc)
		if err != nil {
			return err
		}
		notes = append(append(append(append(notes, pi.notes...), n1...), n2...), n3...)
		files := vhObj{}
		type stOut struct {
			key, name string
			doc       any
			raw       []byte
		}
		outs := []stOut{{"mesh", "mesh.json", mesh, nil}, {"mesh_bin", "mesh.bin", nil, bin.data}, {"collision", "collision.json", coll, nil}}
		projections, err := vpDocuments(vpStationaryTree(*fe, s), *fe, s.id, s.dir+"/"+s.blueprint, d)
		if err != nil {
			return fmt.Errorf("%s DBX projection: %w", s.id, err)
		}
		for _, doc := range projections {
			outs = append(outs, stOut{doc.key, doc.name, doc.doc, nil})
		}
		for _, f := range outs {
			data := f.raw
			if f.doc != nil {
				if data, err = vhJSON(f.doc); err != nil {
					return fmt.Errorf("%s %s: %w", s.id, f.name, err)
				}
			}
			o, err := write(s.id+"/"+f.name, data)
			if err != nil {
				return err
			}
			files = append(files, vhKV{f.key, o})
		}
		tree := s.tree
		if tree == "" {
			tree = filepath.Base(filepath.Clean(*fe))
		}
		index = append(index, vhObj{{"id", s.id}, {"blueprint", s.dir + "/" + s.blueprint}, {"blueprint_tree", tree}, {"stand", stMounts + "/" + s.mount}, {"gun", s.gunDir + "/" + s.gun}, {"files", files}})
	}
	texList := make([]string, 0, len(textures))
	for t := range textures {
		texList = append(texList, t)
	}
	sort.Strings(texList)
	var texOut []any
	for _, t := range texList {
		b, err := readFoldFile(*fe, "textures/"+t+".dds")
		for i := 0; err != nil && i < len(siblings); i++ {
			b, err = readFoldFile(siblings[i], "textures/"+t+".dds")
		}
		if err != nil {
			notes = append(notes, "texture "+t+": not in the export trees")
			texOut = append(texOut, vhObj{{"texture", t}, {"path", nil}})
			continue
		}
		wide := maLuminanceToBgra(b) // as the vehicles port: 8-bit luminance (dirt masks) -> BGRA, other formats unchanged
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
	idx, err := vhJSON(vhObj{{"version", 1}, {"note", "Stationary weapons in the vehicles layout (bc2export stationary): stand mesh + gun WeaponMesh in <id>/mesh.json, the stand's Havok asset in <id>/collision.json."}, {"vehicles", index}, {"textures", texOut}, {"notes", notes}})
	if err != nil {
		return err
	}
	if _, err := write("stationary.json", idx); err != nil {
		return err
	}
	fmt.Printf("stationary: %d weapons, %d textures -> %s\n", len(index), len(texOut), dir)
	return nil
}
