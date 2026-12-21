package main

// Port of the earlier browser prototype: ammo box, medkit, AT mine, C4 and hand grenade -> gadgets.json, gadgets.bin, gadget_textures/.

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"bc2export/internal/glb"
	"bc2export/internal/itexture"
)

const gadgetAmmoTexture = "Objects/Weapons/Handheld/AmmoBox/Textures/AmmoBox_01"

var gadgetModels = []struct{ name, mesh, texture, uv string }{
	{"ammo", "Objects/Weapons/Projectiles/AmmoBox/AmmoBox_Mesh", gadgetAmmoTexture, "TEXCOORD_0"},
	{"medkit", "Objects/Weapons/Projectiles/MedKit/MedKit_Mesh", gadgetAmmoTexture, "TEXCOORD_0"},
	{"mine", "Objects/Weapons/Projectiles/AT_Mine/AT_Mine_Projectile_Mesh", "Textures/Weapons/Handheld/AT_Mine/AT_Mine_C", "TEXCOORD_1"},
	{"c4", "Objects/Weapons/Projectiles/C4_Explosives/C4_Explosives_Projectile_Mesh", "Textures/Weapons/Handheld/C4_Explosives/C4_Explosives_D", "TEXCOORD_0"},
	{"grenade", "Objects/Weapons/Projectiles/HandGrenade/HandGrenade_Mesh", "Textures/Weapons/Handheld/HandGrenade/HandGrenade_C", "TEXCOORD_0"},
}

// glbMesh runs the meshes step's exporter on one stem (all its LODs) into a scratch folder and returns the GLB parsed.
func (c *worldCtx) glbMesh(stem string) (map[string]any, []byte, error) {
	data, err := c.glbMeshFile(stem)
	if err != nil {
		return nil, nil, err
	}
	jc, bin, err := glb.Chunks(data)
	if err != nil {
		return nil, nil, err
	}
	var doc map[string]any
	if err := json.Unmarshal(jc, &doc); err != nil {
		return nil, nil, err
	}
	return doc, bin, nil
}

// glbMeshFile is glbMesh's export: the GLB file bytes (primitives with their source vertex records, extras raw_vertices / raw_stride).
func (c *worldCtx) glbMeshFile(stem string) ([]byte, error) {
	lods := map[int]string{}
	re := regexp.MustCompile(`(?i)^` + regexp.QuoteMeta(stem) + `_lod(\d+)_data\.res$`)
	for _, e := range c.st.ofType("MeshData") {
		if mt := re.FindStringSubmatch(e.Name); mt != nil {
			n, _ := strconv.Atoi(mt[1])
			lods[n] = e.Name
		}
	}
	if len(lods) == 0 {
		return nil, fmt.Errorf("no mesh %s", stem)
	}
	job := &meshJob{stem: stem, lods: lods}
	if set := c.st.info(stem + ".res"); set != nil {
		job.kind, job.hasKind = set.Type, true
	}
	mc := &meshCtx{out: c.tmp, w: &writer{root: c.tmp, dirs: map[string]bool{}}, raw: true}
	res := mc.exportStem(c.st, job)
	if res.failed {
		return nil, fmt.Errorf("mesh %s: export failed (%s)", stem, res.status)
	}
	return os.ReadFile(filepath.Join(c.tmp, "meshes", filepath.FromSlash(treeRel(stem))+".glb"))
}

func jIdx(v any) int { return int(v.(float64)) }

// glbAccessor is accessor(): the values of one accessor, widened like struct.unpack does (float32 -> float64 exact).
func glbAccessor(doc map[string]any, bin []byte, index int) ([]float64, error) {
	row := doc["accessors"].([]any)[index].(map[string]any)
	view := doc["bufferViews"].([]any)[jIdx(row["bufferView"])].(map[string]any)
	width := map[string]int{"SCALAR": 1, "VEC2": 2, "VEC3": 3, "VEC4": 4}[row["type"].(string)]
	ct := jIdx(row["componentType"])
	size := map[int]int{5126: 4, 5123: 2, 5125: 4}[ct]
	if width == 0 || size == 0 {
		return nil, fmt.Errorf("accessor %d: unsupported", index)
	}
	stride := width * size
	if v, ok := view["byteStride"]; ok {
		stride = jIdx(v)
	}
	start := 0
	if v, ok := view["byteOffset"]; ok {
		start = jIdx(v)
	}
	if v, ok := row["byteOffset"]; ok {
		start += jIdx(v)
	}
	count := jIdx(row["count"])
	out := make([]float64, 0, count*width)
	for i := 0; i < count; i++ {
		for k := 0; k < width; k++ {
			p := start + i*stride + k*size
			switch ct {
			case 5126:
				out = append(out, float64(math.Float32frombits(binary.LittleEndian.Uint32(bin[p:]))))
			case 5123:
				out = append(out, float64(binary.LittleEndian.Uint16(bin[p:])))
			default:
				out = append(out, float64(binary.LittleEndian.Uint32(bin[p:])))
			}
		}
	}
	return out, nil
}

// textureDDS is the DDS of the game texture (path without .res), as the textures step writes it.
func (c *worldCtx) textureDDS(game string) ([]byte, error) {
	data, err := c.st.read(game + ".res")
	if err != nil {
		return nil, err
	}
	info, err := itexture.ReadHeader(data)
	if err != nil {
		return nil, err
	}
	return itexture.ToDDS(data, info), nil
}

func worldGadgets(c *worldCtx) error {
	var output []byte
	var js strings.Builder
	js.WriteString(`{"models": {`)
	textures := map[string]string{}
	for mi, md := range gadgetModels {
		doc, bin, err := c.glbMesh(md.mesh)
		if err != nil {
			return err
		}
		var pos, nor, uvs []float64
		var idx []uint32
		for _, mesh := range doc["meshes"].([]any) {
			for _, p := range mesh.(map[string]any)["primitives"].([]any) {
				prim := p.(map[string]any)
				ex, _ := prim["extras"].(map[string]any)
				if z := ex["zonly"]; z != nil && z != false && z != float64(0) {
					continue
				}
				attrs := prim["attributes"].(map[string]any)
				base := len(pos) / 3
				for _, a := range []struct {
					name string
					dst  *[]float64
				}{{"POSITION", &pos}, {"NORMAL", &nor}, {md.uv, &uvs}} {
					v, err := glbAccessor(doc, bin, jIdx(attrs[a.name]))
					if err != nil {
						return err
					}
					*a.dst = append(*a.dst, v...)
				}
				ix, err := glbAccessor(doc, bin, jIdx(prim["indices"]))
				if err != nil {
					return err
				}
				for _, v := range ix {
					idx = append(idx, uint32(base)+uint32(v))
				}
			}
		}
		file := md.texture[strings.LastIndex(md.texture, "/")+1:] + ".dds"
		textures[file] = md.texture
		offs := [4]int{}
		for k, vals := range [3][]float64{pos, nor, uvs} {
			offs[k] = len(output)
			for _, v := range vals {
				output = binary.LittleEndian.AppendUint32(output, math.Float32bits(float32(v)))
			}
		}
		offs[3] = len(output)
		for _, v := range idx {
			output = binary.LittleEndian.AppendUint32(output, v)
		}
		if mi > 0 {
			js.WriteString(", ")
		}
		fmt.Fprintf(&js, `"%s": {"vertices": %d, "indices": %d, "texture": "%s", "positions_offset": %d, "normals_offset": %d, "uvs_offset": %d, "indices_offset": %d}`,
			md.name, len(pos)/3, len(idx), file, offs[0], offs[1], offs[2], offs[3])
	}
	js.WriteString("}}")
	for file, tex := range textures {
		dds, err := c.textureDDS(tex)
		if err != nil {
			return err
		}
		if err := writeFileMk(filepath.Join(c.root, "gadget_textures", file), dds); err != nil {
			return err
		}
	}
	if err := writeFileMk(filepath.Join(c.root, "gadgets.bin"), output); err != nil {
		return err
	}
	return writeFileMk(filepath.Join(c.root, "gadgets.json"), []byte(js.String()))
}
