// Package glb writes and reads uncompressed glTF 2.0 binary files the way export_tools/glb.py does: the JSON chunk is
// built from ordered objects and written like Python's json.dumps(ensure_ascii=False, separators=(",", ":")), so the
// bytes can equal the Python export.
package glb

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"unicode/utf8"
)

// glTF component types and buffer targets.
const (
	BYTE, UBYTE, SHORT, USHORT, UINT32, FLOAT = 5120, 5121, 5122, 5123, 5125, 5126
	ARRAY_BUFFER, ELEMENT_ARRAY_BUFFER        = 34962, 34963
)

// Generator is the same for every map (glb.py GENERATOR).
const Generator = "bc2 full_export"

var componentSize = map[int]int{BYTE: 1, UBYTE: 1, SHORT: 2, USHORT: 2, UINT32: 4, FLOAT: 4}
var typeSize = map[string]int{"SCALAR": 1, "VEC2": 2, "VEC3": 3, "VEC4": 4, "MAT4": 16}

// KV is one key of an Obj.
type KV struct {
	K string
	V any
}

// Obj is an ordered object (a Python dict): Set keeps the position of an existing key.
type Obj struct{ KVs []KV }

// NewObj builds an object from alternating keys and values.
func NewObj(kv ...any) *Obj {
	o := &Obj{}
	for i := 0; i+1 < len(kv); i += 2 {
		o.Set(kv[i].(string), kv[i+1])
	}
	return o
}

func (o *Obj) Set(k string, v any) {
	for i := range o.KVs {
		if o.KVs[i].K == k {
			o.KVs[i].V = v
			return
		}
	}
	o.KVs = append(o.KVs, KV{k, v})
}

func (o *Obj) Get(k string) (any, bool) {
	for i := range o.KVs {
		if o.KVs[i].K == k {
			return o.KVs[i].V, true
		}
	}
	return nil, false
}

func (o *Obj) Has(k string) bool { _, ok := o.Get(k); return ok }

func (o *Obj) Len() int { return len(o.KVs) }

// Clone is a shallow copy (dict(d)).
func (o *Obj) Clone() *Obj {
	return &Obj{KVs: append([]KV(nil), o.KVs...)}
}

// Latin1 decodes bytes as latin-1 (every byte one code point), as the Python readers do.
func Latin1(b []byte) string {
	ascii := true
	for _, c := range b {
		if c >= 0x80 {
			ascii = false
			break
		}
	}
	if ascii {
		return string(b)
	}
	r := make([]rune, len(b))
	for i, c := range b {
		r[i] = rune(c)
	}
	return string(r)
}

// PyFloat formats a float64 like Python's repr (json.dumps): shortest digits, fixed notation for
// -5 < exp10 < 16, otherwise 1e-05 / 1.5e+16.
func PyFloat(f float64) string {
	if math.IsNaN(f) || math.IsInf(f, 0) {
		panic(errors.New("Out of range float values are not JSON compliant"))
	}
	if f == 0 {
		if math.Signbit(f) {
			return "-0.0"
		}
		return "0.0"
	}
	s := strconv.FormatFloat(f, 'e', -1, 64) // [-]d[.ddd]e±XX
	neg := false
	if s[0] == '-' {
		neg = true
		s = s[1:]
	}
	ei := strings.IndexByte(s, 'e')
	mant, expS := s[:ei], s[ei+1:]
	exp, _ := strconv.Atoi(expS)
	digits := strings.Replace(mant, ".", "", 1)
	decpt := exp + 1
	var out string
	if decpt <= -4 || decpt > 16 {
		out = digits[:1]
		if len(digits) > 1 {
			out += "." + digits[1:]
		}
		sign := "+"
		e := exp
		if e < 0 {
			sign = "-"
			e = -e
		}
		out += "e" + sign + fmt.Sprintf("%02d", e)
	} else if decpt <= 0 {
		out = "0." + strings.Repeat("0", -decpt) + digits
	} else if decpt >= len(digits) {
		out = digits + strings.Repeat("0", decpt-len(digits)) + ".0"
	} else {
		out = digits[:decpt] + "." + digits[decpt:]
	}
	if neg {
		out = "-" + out
	}
	return out
}

const hexdigits = "0123456789abcdef"

// appendString writes a JSON string like json.dumps(ensure_ascii=False).
func appendString(b []byte, s string) []byte {
	b = append(b, '"')
	for i := 0; i < len(s); {
		c := s[i]
		if c >= utf8.RuneSelf {
			_, w := utf8.DecodeRuneInString(s[i:])
			b = append(b, s[i:i+w]...)
			i += w
			continue
		}
		switch c {
		case '"':
			b = append(b, `\"`...)
		case '\\':
			b = append(b, `\\`...)
		case '\n':
			b = append(b, `\n`...)
		case '\r':
			b = append(b, `\r`...)
		case '\t':
			b = append(b, `\t`...)
		case '\b':
			b = append(b, `\b`...)
		case '\f':
			b = append(b, `\f`...)
		default:
			if c < 0x20 {
				b = append(b, `\u00`...)
				b = append(b, hexdigits[c>>4], hexdigits[c&15])
			} else {
				b = append(b, c)
			}
		}
		i++
	}
	return append(b, '"')
}

// Append writes a value: nil, bool, int, int64, uint32, float64, string, *Obj, []any, []float64, []int, []string, []uint32.
func Append(b []byte, v any) []byte {
	switch x := v.(type) {
	case nil:
		return append(b, "null"...)
	case bool:
		if x {
			return append(b, "true"...)
		}
		return append(b, "false"...)
	case int:
		return strconv.AppendInt(b, int64(x), 10)
	case int64:
		return strconv.AppendInt(b, x, 10)
	case uint32:
		return strconv.AppendUint(b, uint64(x), 10)
	case float64:
		return append(b, PyFloat(x)...)
	case string:
		return appendString(b, x)
	case *Obj:
		b = append(b, '{')
		for i, kv := range x.KVs {
			if i > 0 {
				b = append(b, ',')
			}
			b = appendString(b, kv.K)
			b = append(b, ':')
			b = Append(b, kv.V)
		}
		return append(b, '}')
	case []any:
		b = append(b, '[')
		for i, e := range x {
			if i > 0 {
				b = append(b, ',')
			}
			b = Append(b, e)
		}
		return append(b, ']')
	case []float64:
		b = append(b, '[')
		for i, e := range x {
			if i > 0 {
				b = append(b, ',')
			}
			b = append(b, PyFloat(e)...)
		}
		return append(b, ']')
	case []int:
		b = append(b, '[')
		for i, e := range x {
			if i > 0 {
				b = append(b, ',')
			}
			b = strconv.AppendInt(b, int64(e), 10)
		}
		return append(b, ']')
	case []uint32:
		b = append(b, '[')
		for i, e := range x {
			if i > 0 {
				b = append(b, ',')
			}
			b = strconv.AppendUint(b, uint64(e), 10)
		}
		return append(b, ']')
	case []string:
		b = append(b, '[')
		for i, e := range x {
			if i > 0 {
				b = append(b, ',')
			}
			b = appendString(b, e)
		}
		return append(b, ']')
	}
	panic(fmt.Errorf("glb: cannot encode %T", v))
}

// Marshal encodes a value like json.dumps(ensure_ascii=False, separators=(",", ":")).
func Marshal(v any) []byte { return Append(nil, v) }

// Glb is the writer (class Glb of glb.py).
type Glb struct {
	bin                                   []byte
	asset                                 *Obj
	bufferViews, accessors, meshes, nodes []any
	scenes                                []any
}

// New starts a document; assetExtras may be nil.
func New(assetExtras *Obj) *Glb {
	g := &Glb{asset: NewObj("version", "2.0", "generator", Generator)}
	if assetExtras != nil && assetExtras.Len() > 0 {
		g.asset.Set("extras", assetExtras)
	}
	return g
}

// Accessor appends data on a 4-byte boundary and returns the accessor index. min/max may be nil; target 0 is none.
func (g *Glb) Accessor(data []byte, component int, kind string, count int, min, max []float64, target int) int {
	expected := componentSize[component] * typeSize[kind] * count
	if len(data) != expected {
		panic(fmt.Errorf("accessor data %d bytes, expected %d", len(data), expected))
	}
	for len(g.bin)%4 != 0 {
		g.bin = append(g.bin, 0)
	}
	view := NewObj("buffer", 0, "byteOffset", len(g.bin), "byteLength", len(data))
	if target != 0 {
		view.Set("target", target)
	}
	g.bin = append(g.bin, data...)
	g.bufferViews = append(g.bufferViews, view)
	acc := NewObj("bufferView", len(g.bufferViews)-1, "componentType", component, "count", count, "type", kind)
	if min != nil {
		acc.Set("min", min)
	}
	if max != nil {
		acc.Set("max", max)
	}
	g.accessors = append(g.accessors, acc)
	return len(g.accessors) - 1
}

// Mesh adds a mesh; prims are *Obj primitives.
func (g *Glb) Mesh(name string, prims []any) int {
	g.meshes = append(g.meshes, NewObj("name", name, "primitives", prims))
	return len(g.meshes) - 1
}

// Node adds a node; mesh < 0 means none; matrix, children and extras are skipped when empty.
func (g *Glb) Node(name string, mesh int, matrix []float64, children []int, extras *Obj) int {
	item := NewObj("name", name)
	if mesh >= 0 {
		item.Set("mesh", mesh)
	}
	if matrix != nil {
		item.Set("matrix", matrix)
	}
	if len(children) > 0 {
		item.Set("children", children)
	}
	if extras != nil && extras.Len() > 0 {
		item.Set("extras", extras)
	}
	g.nodes = append(g.nodes, item)
	return len(g.nodes) - 1
}

func (g *Glb) Scene(nodes []int) {
	if nodes == nil {
		nodes = []int{}
	}
	g.scenes = append(g.scenes, NewObj("name", "scene", "nodes", nodes))
}

// Bytes is tobytes().
func (g *Glb) Bytes() []byte {
	for len(g.bin)%4 != 0 {
		g.bin = append(g.bin, 0)
	}
	doc := NewObj("asset", g.asset, "buffers", []any{NewObj("byteLength", len(g.bin))})
	add := func(k string, v []any) {
		if len(g.meshes) == 0 && len(v) == 0 { // glTF forbids empty arrays
			return
		}
		if v == nil {
			v = []any{}
		}
		doc.Set(k, v)
	}
	add("bufferViews", g.bufferViews)
	add("accessors", g.accessors)
	add("meshes", g.meshes)
	add("nodes", g.nodes)
	add("scenes", g.scenes)
	doc.Set("scene", 0)
	blob := Marshal(doc)
	for len(blob)%4 != 0 {
		blob = append(blob, ' ')
	}
	total := 12 + 8 + len(blob) + 8 + len(g.bin)
	out := make([]byte, 0, total)
	out = append(out, "glTF"...)
	out = binary.LittleEndian.AppendUint32(out, 2)
	out = binary.LittleEndian.AppendUint32(out, uint32(total))
	out = binary.LittleEndian.AppendUint32(out, uint32(len(blob)))
	out = append(out, "JSON"...)
	out = append(out, blob...)
	out = binary.LittleEndian.AppendUint32(out, uint32(len(g.bin)))
	out = append(out, "BIN\x00"...)
	return append(out, g.bin...)
}

// Chunks splits a GLB into its JSON chunk (with padding) and BIN chunk.
func Chunks(data []byte) (jsonChunk, bin []byte, err error) {
	if len(data) < 20 || string(data[:4]) != "glTF" || binary.LittleEndian.Uint32(data[4:]) != 2 || int(binary.LittleEndian.Uint32(data[8:])) != len(data) {
		return nil, nil, errors.New("not a valid GLB 2.0 file")
	}
	jlen := int(binary.LittleEndian.Uint32(data[12:]))
	if string(data[16:20]) != "JSON" || 20+jlen > len(data) {
		return nil, nil, errors.New("first GLB chunk is not JSON")
	}
	jsonChunk = data[20 : 20+jlen]
	pos := 20 + jlen
	if pos < len(data) {
		if pos+8 > len(data) {
			return nil, nil, errors.New("truncated BIN chunk")
		}
		blen := int(binary.LittleEndian.Uint32(data[pos:]))
		if string(data[pos+4:pos+8]) != "BIN\x00" || pos+8+blen > len(data) {
			return nil, nil, errors.New("second GLB chunk is not BIN")
		}
		bin = data[pos+8 : pos+8+blen]
	}
	return jsonChunk, bin, nil
}

// Read decodes the JSON chunk (numbers as float64) and returns the BIN chunk.
func Read(data []byte) (doc any, bin []byte, err error) {
	j, bin, err := Chunks(data)
	if err != nil {
		return nil, nil, err
	}
	dec := json.NewDecoder(bytes.NewReader(j))
	if err := dec.Decode(&doc); err != nil {
		return nil, nil, err
	}
	return doc, bin, nil
}
