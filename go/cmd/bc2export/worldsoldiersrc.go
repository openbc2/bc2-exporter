package main

// Inputs of the soldiers tool (port of the earlier browser prototype soldier_kits.py): what the Python read from the old file export
// (anim/, dbx/, meshes/, textures/, materials.json) is produced here from the game archives on demand, one file at a time.

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"hash/crc32"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"bc2export/internal/dbx"
	"bc2export/internal/glb"
	"bc2export/internal/itexture"
)

// ---- JSON with key order (Python dict), numbers as Python reads them

func solParseOrdered(b []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	return solParseValue(dec)
}

func solParseValue(dec *json.Decoder) (any, error) {
	t, err := dec.Token()
	if err != nil {
		return nil, err
	}
	switch x := t.(type) {
	case json.Delim:
		if x == '{' {
			o := newOmap()
			for dec.More() {
				kt, err := dec.Token()
				if err != nil {
					return nil, err
				}
				v, err := solParseValue(dec)
				if err != nil {
					return nil, err
				}
				o.set(kt.(string), v)
			}
			_, err := dec.Token()
			return o, err
		}
		l := []any{}
		for dec.More() {
			v, err := solParseValue(dec)
			if err != nil {
				return nil, err
			}
			l = append(l, v)
		}
		_, err := dec.Token()
		return l, err
	case json.Number:
		return pyNumbers(x), nil
	}
	return t, nil
}

func omGet(o any, k string) any {
	if m, ok := o.(*omap); ok {
		v, _ := m.get(k)
		return v
	}
	return nil
}

func omInt(v any) int {
	switch x := v.(type) {
	case int:
		return x
	case float64:
		return int(x)
	}
	panic(fmt.Sprintf("integer expected, got %T", v))
}

func solFloats(v any) []float64 {
	l, _ := v.([]any)
	out := make([]float64, len(l))
	for i, e := range l {
		out[i] = pyF(e)
	}
	return out
}

// ---- one export: the archives of one map and a scratch folder (what Python had as an export folder)

type solExport struct {
	ctx  *worldCtx
	anim map[string]map[string]any
	dbxD map[string]any
}

func newSolExport(c *worldCtx) *solExport {
	return &solExport{ctx: c, anim: map[string]map[string]any{}, dbxD: map[string]any{}}
}

// hasAnim: the clip's JSON would exist in the old export (a GR2 resource of that game path).
func (e *solExport) hasAnim(rel string) bool {
	info := e.ctx.st.info(rel + ".res")
	if info == nil {
		return false
	}
	for _, t := range animGr2Types {
		if info.Type == t {
			return true
		}
	}
	return false
}

// animDoc is json.loads(anim/<rel>.json): the step-anim processing of that one resource.
func (e *solExport) animDoc(rel string) (map[string]any, error) {
	key := strings.ToLower(rel)
	if d, ok := e.anim[key]; ok {
		return d, nil
	}
	if !e.hasAnim(rel) {
		return nil, fmt.Errorf("no animation resource %s", rel)
	}
	info := e.ctx.st.info(rel + ".res")
	data, err := e.ctx.st.read(info.Name)
	if err != nil {
		return nil, err
	}
	root := filepath.Join(e.ctx.tmp, "solanim")
	res := animProcessGr2(root, info.Name, info.Type, data)
	if res.err != "" {
		return nil, fmt.Errorf("%s: %s", rel, res.err)
	}
	b, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(res.output)))
	if err != nil {
		return nil, err
	}
	v, err := decodePy(b)
	if err != nil {
		return nil, err
	}
	d := asMap(v)
	e.anim[key] = d
	return d, nil
}

func (e *solExport) hasDbx(name string) bool { return e.ctx.st.has(name + ".dbx") }

// dbxDoc is json.loads(dbx/<name>.dbx.json); float32 arrays are rebuilt from the bytes as the Python file had them (floats, -0.0 kept).
func (e *solExport) dbxDoc(name string) (any, error) {
	key := strings.ToLower(name)
	if d, ok := e.dbxD[key]; ok {
		return d, nil
	}
	info := e.ctx.st.info(name + ".dbx")
	if info == nil {
		return nil, fmt.Errorf("no dbx %s", name)
	}
	raw, err := e.ctx.st.read(info.Name)
	if err != nil {
		return nil, err
	}
	d, err := solDbxDecode(raw, info)
	if err != nil {
		return nil, err
	}
	e.dbxD[key] = d
	return d, nil
}

func solDbxDecode(raw []byte, info *entryInfo) (any, error) {
	root, err := dbx.Parse(raw)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", info.Name, err)
	}
	v, err := decodePy(dbx.AppendJSON(nil, root, info.Name, info.Archive))
	if err != nil {
		return nil, err
	}
	solFixFloats(v)
	return v, nil
}

func solFixFloats(v any) {
	switch x := v.(type) {
	case []any:
		for _, e := range x {
			solFixFloats(e)
		}
	case map[string]any:
		if h, ok := x["be_hex"].(string); ok && x["width"] == 4 {
			if old, ok := x["float32"].([]any); ok {
				raw, err := hex.DecodeString(h)
				if err == nil && len(raw)/4 == len(old) {
					for i := range old {
						f := float64(math.Float32frombits(binary.BigEndian.Uint32(raw[4*i:])))
						if math.IsNaN(f) || math.IsInf(f, 0) {
							continue
						}
						g, _ := strconv.ParseFloat(strconv.FormatFloat(f, 'g', 9, 64), 64)
						old[i] = g
					}
				}
			}
		}
		for _, e := range x {
			solFixFloats(e)
		}
	}
}

// glbMesh is c.glbMesh with the GLB's JSON read in key order.
func (e *solExport) glbMesh(stem string) (*omap, []byte, error) {
	c := e.ctx
	if _, _, err := c.glbMesh(stem); err != nil {
		return nil, nil, err
	}
	data, err := os.ReadFile(filepath.Join(c.tmp, "meshes", filepath.FromSlash(treeRel(stem))+".glb"))
	if err != nil {
		return nil, nil, err
	}
	jc, bin, err := glb.Chunks(data)
	if err != nil {
		return nil, nil, err
	}
	v, err := solParseOrdered(jc)
	if err != nil {
		return nil, nil, err
	}
	return v.(*omap), bin, nil
}

// solAccessor is accessor_values.
func solAccessor(doc *omap, bin []byte, index int) ([]float64, error) {
	row := wlList(omGet(doc, "accessors"))[index]
	view := wlList(omGet(doc, "bufferViews"))[omInt(omGet(row, "bufferView"))]
	width := map[string]int{"SCALAR": 1, "VEC2": 2, "VEC3": 3, "VEC4": 4}[omGet(row, "type").(string)]
	ct := omInt(omGet(row, "componentType"))
	size := map[int]int{5120: 1, 5121: 1, 5122: 2, 5123: 2, 5125: 4, 5126: 4}[ct]
	if width == 0 || size == 0 {
		return nil, fmt.Errorf("accessor %d: unsupported", index)
	}
	start := 0
	if v := omGet(view, "byteOffset"); v != nil {
		start += omInt(v)
	}
	if v := omGet(row, "byteOffset"); v != nil {
		start += omInt(v)
	}
	stride := width * size
	if v := omGet(view, "byteStride"); v != nil {
		stride = omInt(v)
	}
	count := omInt(omGet(row, "count"))
	out := make([]float64, 0, count*width)
	for i := 0; i < count; i++ {
		for k := 0; k < width; k++ {
			p := start + i*stride + k*size
			var f float64
			switch ct {
			case 5120:
				f = float64(int8(bin[p]))
			case 5121:
				f = float64(bin[p])
			case 5122:
				f = float64(int16(binary.LittleEndian.Uint16(bin[p:])))
			case 5123:
				f = float64(binary.LittleEndian.Uint16(bin[p:]))
			case 5125:
				f = float64(binary.LittleEndian.Uint32(bin[p:]))
			default:
				f = float64(math.Float32frombits(binary.LittleEndian.Uint32(bin[p:])))
			}
			out = append(out, f)
		}
	}
	if omGet(row, "normalized") == true {
		div, ok := map[int]float64{5120: 127, 5121: 255, 5122: 32767, 5123: 65535}[ct]
		if !ok {
			return nil, fmt.Errorf("accessor %d: normalized component type %d", index, ct)
		}
		for i, v := range out {
			out[i] = math.Max(v/div, -1.0)
		}
	}
	return out, nil
}

// ---- textures (TextureLibrary + SoldierTextures of build_soldiers.py)

type solTexRow struct {
	kind string
	dds  []byte
	srgb bool // texture .res header u32 +0xC bit0 (TagSrgb, re:S0120)
}

type solTextures struct {
	st *store
	// objects-orig: the fallback levels' archives asked when st lacks a texture, prefer (the archives of the database whose row is being
	// drawn) first, then every opened fallback level in lookup order
	prefer *store
	alts   []*store
	rows   map[string]*solTexRow // lower-case game path -> row (nil: not an ITexture)
	out    string
	used   map[string]int
	listed []any
}

func newSolTextures(st *store, out string) (*solTextures, error) {
	if err := os.RemoveAll(out); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(out, 0o755); err != nil {
		return nil, err
	}
	return &solTextures{st: st, rows: map[string]*solTexRow{}, out: out, used: map[string]int{}}, nil
}

// row is library.rows[path.casefold()]: nil when the texture is not in the archives.
func (l *solTextures) row(path string) *solTexRow {
	key := strings.ToLower(path)
	if r, ok := l.rows[key]; ok {
		return r
	}
	var row *solTexRow
	for _, st := range append([]*store{l.st, l.prefer}, l.alts...) {
		if st == nil || row != nil {
			continue
		}
		if name, ok := st.textureName(path); ok {
			if data, err := st.read(name + ".res"); err == nil {
				if info, err := itexture.ReadHeader(data); err == nil {
					if fi, known := itexture.Formats[info.Format]; known {
						row = &solTexRow{kind: fi.Kind, dds: itexture.ToDDS(data, info), srgb: len(data) >= 16 && binary.LittleEndian.Uint32(data[12:])&1 != 0}
					}
				}
			}
		}
	}
	l.rows[key] = row
	return row
}

func (l *solTextures) has(path string) bool { return l.row(path) != nil }

func (l *solTextures) loadable(path string) bool {
	r := l.row(path)
	if r == nil {
		return false
	}
	switch r.kind {
	case "DXT1", "DXT3", "DXT5", "L8", "BGRA8":
		return true
	}
	return false
}

// use is SoldierTextures.use: the texture's number in the list (written as <n>.dds, or <n>.png for L8 / BGRA8), None for a nil path.
func (l *solTextures) use(path string) (int, error) {
	key := strings.ToLower(path)
	if n, ok := l.used[key]; ok {
		return n, nil
	}
	row := l.row(path)
	if row == nil {
		return 0, fmt.Errorf("texture %s not in the archives", path)
	}
	n := len(l.listed)
	l.used[key] = n
	if row.kind == "L8" || row.kind == "BGRA8" {
		png, sat := solRawDDSToPNG(row.dds)
		if err := writeFileMk(filepath.Join(l.out, fmt.Sprintf("%d.png", n)), png); err != nil {
			return 0, err
		}
		l.listed = append(l.listed, om("file", fmt.Sprintf("%d.png", n), "path", path, "format", row.kind, "grey", sat > 0.4, "srgb", row.srgb))
		return n, nil
	}
	if err := writeFileMk(filepath.Join(l.out, fmt.Sprintf("%d.dds", n)), row.dds); err != nil {
		return 0, err
	}
	l.listed = append(l.listed, om("file", fmt.Sprintf("%d.dds", n), "path", path, "format", row.kind, "grey", solAverageSaturation(row.dds) > 0.4, "srgb", row.srgb))
	return n, nil
}

// solAverageSaturation is average_saturation: the first colour of the last block of a DXT file.
func solAverageSaturation(dds []byte) float64 {
	colour := binary.LittleEndian.Uint16(dds[len(dds)-8:])
	r, g, b := float64(colour>>11&31)/31, float64(colour>>5&63)/63, float64(colour&31)/31
	return math.Max(r, math.Max(g, b)) - math.Min(r, math.Min(g, b))
}

// solRawDDSToPNG is raw_dds_to_png: level 0 of an L8 or BGRA8 DDS as a PNG (same zlib level as Python's, the deflate bytes may differ).
func solRawDDSToPNG(dds []byte) ([]byte, float64) {
	height := int(binary.LittleEndian.Uint32(dds[12:]))
	width := int(binary.LittleEndian.Uint32(dds[16:]))
	pitch := int(binary.LittleEndian.Uint32(dds[20:]))
	channels := int(binary.LittleEndian.Uint32(dds[88:])) / 8
	stride := max(pitch, width*channels)
	data := dds[128 : 128+stride*height]
	rows := make([]byte, 0, width*channels*height)
	for y := 0; y < height; y++ {
		rows = append(rows, data[y*stride:y*stride+width*channels]...)
	}
	if channels == 4 {
		for i := 0; i+3 < len(rows); i += 4 {
			rows[i], rows[i+2] = rows[i+2], rows[i]
		}
		var sums [3]int
		for i := 0; i+3 < len(rows); i += 4 {
			for k := 0; k < 3; k++ {
				sums[k] += int(rows[i+k])
			}
		}
		var mean [3]float64
		for k := range mean {
			mean[k] = float64(sums[k]) / float64(255*width*height)
		}
		return solPNG(width, height, 4, rows), math.Max(mean[0], math.Max(mean[1], mean[2])) - math.Min(mean[0], math.Min(mean[1], mean[2]))
	}
	return solPNG(width, height, 1, rows), 0.0
}

func solPNG(width, height, channels int, rows []byte) []byte {
	chunk := func(kind string, payload []byte) []byte {
		body := append([]byte(kind), payload...)
		out := binary.BigEndian.AppendUint32(nil, uint32(len(payload)))
		out = append(out, body...)
		return binary.BigEndian.AppendUint32(out, crc32.ChecksumIEEE(body))
	}
	stride := width * channels
	var raw []byte
	for y := 0; y < height; y++ {
		raw = append(raw, 0)
		raw = append(raw, rows[y*stride:(y+1)*stride]...)
	}
	var z bytes.Buffer
	w, _ := zlib.NewWriterLevel(&z, 6)
	w.Write(raw)
	w.Close()
	colour := byte(6)
	if channels == 1 {
		colour = 0
	}
	hdr := binary.BigEndian.AppendUint32(nil, uint32(width))
	hdr = binary.BigEndian.AppendUint32(hdr, uint32(height))
	hdr = append(hdr, 8, colour, 0, 0, 0)
	out := []byte("\x89PNG\r\n\x1a\n")
	out = append(out, chunk("IHDR", hdr)...)
	out = append(out, chunk("IDAT", z.Bytes())...)
	return append(out, chunk("IEND", nil)...)
}
