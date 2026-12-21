package main

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

type maGlbPrim struct {
	Attributes map[string]int `json:"attributes"`
	Indices    *int           `json:"indices"`
	Extras     struct {
		Subset       string          `json:"subset"`
		AttributeMap json.RawMessage `json:"attribute_map"`
		// The source vertex records (meshes step with raw: worldobjectsorig.go): UBYTE accessor, raw_stride bytes per vertex.
		Shader      *string `json:"shader"`
		RawVertices *int    `json:"raw_vertices"`
		RawStride   int     `json:"raw_stride"`
		// Skinned meshes: vertex bone index -> skeleton bone (worldcapturepoints.go).
		BonePalette []int `json:"bone_palette"`
	} `json:"extras"`
}
type maGlbDoc struct {
	Scenes []struct {
		Nodes []int `json:"nodes"`
	} `json:"scenes"`
	Nodes []struct {
		Name     string `json:"name"`
		Children []int  `json:"children"`
		Mesh     *int   `json:"mesh"`
	} `json:"nodes"`
	Meshes []struct {
		Primitives []maGlbPrim `json:"primitives"`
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
type maGlb struct {
	doc maGlbDoc
	bin []byte
}

func maReadGlb(buf []byte) (*maGlb, error) {
	if len(buf) < 20 {
		return nil, fmt.Errorf("glb too short")
	}
	jl := int(binary.LittleEndian.Uint32(buf[12:]))
	g := &maGlb{bin: buf[20+jl+8:]}
	if err := json.Unmarshal(buf[20:20+jl], &g.doc); err != nil {
		return nil, err
	}
	return g, nil
}

func (g *maGlb) accessor(index int) []float32 {
	a := g.doc.Accessors[index]
	view := g.doc.BufferViews[a.BufferView]
	comps := map[string]int{"SCALAR": 1, "VEC2": 2, "VEC3": 3, "VEC4": 4}[a.Type]
	if a.ComponentType != 5126 {
		cpFail("accessor %d: component type %d", index, a.ComponentType)
	}
	start, stride := view.ByteOffset+a.ByteOffset, view.ByteStride
	if stride == 0 {
		stride = comps * 4
	}
	out := make([]float32, a.Count*comps)
	for i := 0; i < a.Count; i++ {
		for c := 0; c < comps; c++ {
			out[i*comps+c] = math.Float32frombits(binary.LittleEndian.Uint32(g.bin[start+i*stride+c*4:]))
		}
	}
	return out
}

// maToHalf: half float bits of a value that is already exactly a half (denormals flushed), as build-vehicle-wrecks.js toHalf.
func maToHalf(v float32) uint16 {
	x := math.Float32bits(v)
	sign := uint16((x >> 16) & 0x8000)
	exp := int((x>>23)&0xff) - 127 + 15
	mant := uint16((x >> 13) & 0x3ff)
	if exp <= 0 {
		return sign
	}
	if exp >= 31 {
		return sign | 0x7c00
	}
	return sign | uint16(exp<<10) | mant
}

func maFromHalf(h uint16) float64 {
	s := 1.0
	if h&0x8000 != 0 {
		s = -1
	}
	e, m := int(h>>10)&31, float64(h&1023)
	if e == 0 {
		return s * m * math.Pow(2, -24)
	}
	return s * (1 + m/1024) * math.Pow(2, float64(e-15))
}

type maAttr struct {
	name   string
	offset int // -1: none
	// source: the field's stored format as the meshes step wrote it (meshes.go attribute_map `source`: "half4", "half2", "float2",
	// "uint8x4, one repeated byte", ...)
	source string
}

// maAttrMap returns the attribute_map entries in JSON insertion order.
func maAttrMap(raw json.RawMessage) []maAttr {
	if len(raw) == 0 {
		return nil
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	if t, err := dec.Token(); err != nil || t != json.Delim('{') {
		return nil
	}
	var out []maAttr
	for dec.More() {
		kt, _ := dec.Token()
		var info struct {
			Offset *int   `json:"offset"`
			Source string `json:"source"`
		}
		if err := dec.Decode(&info); err != nil {
			cpFail("attribute_map: %v", err)
		}
		off := -1
		if info.Offset != nil {
			off = *info.Offset
		}
		out = append(out, maAttr{kt.(string), off, info.Source})
	}
	return out
}

func maIsUV(n string) bool {
	return strings.HasPrefix(n, "TEXCOORD_") || strings.HasPrefix(n, "_UV1D_")
}

type maPrim struct {
	p     maGlbPrim
	attrs []maAttr
}

// lod0Primitives: lod0 primitives without ZOnly, in node order.
func (g *maGlb) lod0Primitives() []maPrim {
	d := &g.doc
	lod0 := -1
	for _, i := range d.Scenes[0].Nodes {
		if d.Nodes[i].Name == "lod0" {
			lod0 = i // a later duplicate wins (Object.fromEntries)
		}
	}
	if lod0 < 0 {
		cpFail("no lod0 node")
	}
	list := d.Nodes[lod0].Children
	if len(list) == 0 {
		list = []int{lod0}
	}
	var out []maPrim
	for _, ni := range list {
		n := d.Nodes[ni]
		if n.Mesh == nil {
			continue
		}
		for _, p := range d.Meshes[*n.Mesh].Primitives {
			if strings.Contains(strings.ToLower(p.Extras.Subset), "zonly") {
				continue
			}
			out = append(out, maPrim{p, maAttrMap(p.Extras.AttributeMap)})
		}
	}
	return out
}

// maLuminanceToBgra widens an 8-bit luminance DDS to BGRA (Humvee_Oc); anything else is returned unchanged.
func maLuminanceToBgra(b []byte) []byte {
	le := binary.LittleEndian
	if len(b) < 128 || le.Uint32(b[0:]) != 0x20534444 || le.Uint32(b[80:])&0x20000 == 0 || le.Uint32(b[88:]) != 8 {
		return b
	}
	width, height := int(le.Uint32(b[16:])), int(le.Uint32(b[12:]))
	mips := max(1, int(le.Uint32(b[28:])))
	total, w, h := 0, width, height
	for i := 0; i < mips; i++ {
		total += w * h
		w, h = max(w>>1, 1), max(h>>1, 1)
	}
	out := make([]byte, 128+total*4)
	copy(out, b[:128])
	le.PutUint32(out[20:], uint32(width*4))
	le.PutUint32(out[80:], 0x41)
	le.PutUint32(out[84:], 0)
	le.PutUint32(out[88:], 32)
	le.PutUint32(out[92:], 0x00ff0000)
	le.PutUint32(out[96:], 0x0000ff00)
	le.PutUint32(out[100:], 0x000000ff)
	le.PutUint32(out[104:], 0xff000000)
	from, to := 128, 128
	w, h = width, height
	for i := 0; i < mips; i++ {
		for p := 0; p < w*h; p++ {
			var l byte
			if from+p < len(b) {
				l = b[from+p]
			}
			out[to], out[to+1], out[to+2], out[to+3] = l, l, l, 255
			to += 4
		}
		from += w * h
		w, h = max(w>>1, 1), max(h>>1, 1)
	}
	return out
}

func maRunVehicleWrecks(args []string) (err error) {
	defer func() {
		if r := recover(); r != nil {
			if e, ok := r.(cpErr); ok {
				err = e
				return
			}
			panic(r)
		}
	}()
	a, err := maParse("vehicle-wrecks", args)
	if err != nil {
		return err
	}
	switch a.mapID {
	case "arica":
	case "oasis":
		fmt.Println("vehicle-wrecks: map oasis has no wreck meshes; nothing built")
		return nil
	default:
		return fmt.Errorf("vehicle-wrecks: unknown map %q (known: arica, oasis)", a.mapID)
	}
	meshesList := []struct{ name, rel string }{
		{"objects/objects/m1a2_wrecked/m1a2_wrecked_mesh", "Objects/Objects/M1A2_Wrecked/M1A2_Wrecked_Mesh.glb"},
		{"objects/objects/truck_wrecked/truck_wrecked_mesh", "Objects/Objects/Truck_Wrecked/Truck_Wrecked_Mesh.glb"},
		{"objects/objects/humvee_wrecked/humvee_wrecked_mesh", "Objects/Objects/Humvee_Wrecked/Humvee_Wrecked_Mesh.glb"},
	}
	textures := [][2]string{
		{"Vehicles/M1A2/M1A2_D", "M1A2_D"}, {"Vehicles/Humvee/Humvee_D", "Humvee_D"}, {"Metal/BrushedMetal", "BrushedMetal"},
		{"Vehicles/Truck/Truck_Dirt", "Truck_Dirt"}, {"Vehicles/Humvee/Humvee_Oc", "Humvee_Oc"}, {"Vehicles/Common/tanktracks_DirtMask", "tanktracks_DirtMask"},
	}
	exp := a.data + "/fe/" + a.mapID
	world := a.data + "/" + a.mapID + "/world"
	wj, err := os.ReadFile(filepath.Join(world, "world.json"))
	if err != nil {
		return err
	}
	var worldJSON struct {
		Batches []struct {
			Mesh            string `json:"mesh"`
			Vertices        int    `json:"vertices"`
			PositionsOffset int    `json:"positions_offset"`
			Uv0Offset       int    `json:"uv0_offset"`
		} `json:"batches"`
	}
	if err := json.Unmarshal(wj, &worldJSON); err != nil {
		return err
	}
	wb, err := os.ReadFile(filepath.Join(world, "world.bin"))
	if err != nil {
		return err
	}
	f32at := func(off int) float32 { return math.Float32frombits(binary.LittleEndian.Uint32(wb[off:])) }

	var chunks [][]byte
	total := 0
	meshes := maObj{}
	for _, m := range meshesList {
		glbBytes, err := readFoldFile(exp, "meshes/"+m.rel)
		if err != nil {
			return err
		}
		glb, err := maReadGlb(glbBytes)
		if err != nil {
			return err
		}
		prims := glb.lod0Primitives()
		bi := -1
		for i := range worldJSON.Batches {
			if worldJSON.Batches[i].Mesh == m.name {
				bi = i
				break
			}
		}
		if bi < 0 {
			return fmt.Errorf("%s: no world batch", m.name)
		}
		batch := worldJSON.Batches[bi]
		vertices := 0
		for _, p := range prims {
			vertices += glb.doc.Accessors[p.p.Attributes["POSITION"]].Count
		}
		if vertices != batch.Vertices {
			return fmt.Errorf("%s: GLB lod0 has %d vertices, world batch %d", m.name, vertices, batch.Vertices)
		}
		offs := map[int]bool{}
		for _, p := range prims {
			for _, at := range p.attrs {
				if _, has := p.p.Attributes[at.name]; maIsUV(at.name) && at.offset >= 0 && has {
					offs[at.offset] = true
				}
			}
		}
		sorted := []int{}
		for o := range offs {
			sorted = append(sorted, o)
		}
		sort.Ints(sorted)
		half := map[int][]uint16{}
		for _, o := range sorted {
			half[o] = make([]uint16, vertices*2)
		}
		at, positionChecks := 0, 0
		for _, p := range prims {
			count := glb.doc.Accessors[p.p.Attributes["POSITION"]].Count
			seen := map[int]bool{}
			names := append([]maAttr(nil), p.attrs...)
			sort.SliceStable(names, func(i, j int) bool { // TEXCOORD_ first, stable
				return strings.HasPrefix(names[i].name, "TEXCOORD_") && !strings.HasPrefix(names[j].name, "TEXCOORD_")
			})
			for _, nm := range names {
				idx, has := p.p.Attributes[nm.name]
				if !maIsUV(nm.name) || nm.offset < 0 || !has || seen[nm.offset] {
					continue
				}
				seen[nm.offset] = true
				values := glb.accessor(idx)
				for i := 0; i < count*2; i++ {
					half[nm.offset][at*2+i] = maToHalf(values[i])
				}
			}
			positions := glb.accessor(p.p.Attributes["POSITION"])
			stride := len(positions) / count
			step := max(1, count/40)
			for i := 0; i < count; i += step {
				for c := 0; c < 3; c++ {
					w := f32at(batch.PositionsOffset + (at+i)*12 + c*4)
					if math.Abs(float64(w)-float64(positions[i*stride+c])) > 0.01 {
						return fmt.Errorf("%s: vertex %d position differs between GLB and world.bin: primitive order is not world.bin's", m.name, at+i)
					}
				}
				positionChecks++
			}
			at += count
		}
		var matching []any
		for _, o := range sorted {
			bad := 0
			for i := 0; i < vertices*2; i += 7 {
				if math.Abs(maFromHalf(half[o][i])-float64(f32at(batch.Uv0Offset+i*4))) > 1e-3 {
					bad++
				}
			}
			if bad == 0 {
				matching = append(matching, o)
			}
		}
		if len(matching) == 0 {
			return fmt.Errorf("%s: world uv0 equals none of the GLB UV sets %v", m.name, sorted)
		}
		slots := maObj{}
		for _, o := range sorted {
			bs := make([]byte, len(half[o])*2)
			for i, h := range half[o] {
				binary.LittleEndian.PutUint16(bs[i*2:], h)
			}
			slots = append(slots, maKV{fmt.Sprint(o), maObj{{"offset", total}, {"bytes", len(bs)}}})
			chunks = append(chunks, bs)
			total += len(bs)
		}
		meshes = append(meshes, maKV{m.name, maObj{{"vertices", vertices}, {"positions_offset", batch.PositionsOffset}, {"uv0_matches_offset", matching}, {"slots", slots},
			{"glb", maObj{{"path", m.rel}, {"bytes", len(glbBytes)}, {"sha256", maSha(glbBytes)}}}, {"position_checks", positionChecks}}})
	}
	bin := bytes.Join(chunks, nil)
	js := maStringify(maObj{{"version", 1}, {"note", "half2 UV sets per world batch vertex order; slot key = vertex byte offset (24 = TEXCOORD_0, 28 = TEXCOORD_1, ...)"},
		{"world", maObj{{"bytes", len(wb)}, {"sha256", maSha(wb)}}}, {"bytes", len(bin)}, {"sha256", maSha(bin)}, {"meshes", meshes}}) + "\n"
	files := []maFile{{a.mapID + "/vehicle-wrecks/uv.bin", bin}, {a.mapID + "/vehicle-wrecks/uv.json", []byte(js)}}
	for _, t := range textures {
		b, err := readFoldFile(exp, "textures/Textures/"+t[0]+".dds")
		if err != nil {
			return err
		}
		files = append(files, maFile{a.mapID + "/textures/vw-" + t[1] + ".dds", maLuminanceToBgra(b)})
	}
	return maEmit("vehicle-wrecks", a, files)
}
