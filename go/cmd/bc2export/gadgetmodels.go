package main

// Ports of small model / pack builders (Go-only plan step 4), byte-identical to the JS / Python originals:
//   grenade-model        scripts/build-grenade-model.js       -> <out>/common/grenade-model/
//   gadget-pack          scripts/build-gadget-pack.js         -> <out>/common/gadgets/{ammobox,medkit}.{json,bin}, AmmoBox_01.dds
//   c4-model             scripts/build-c4-model.js            -> <out>/common/gadgets/c4.{json,bin}, C4_Explosives_D.dds
//   motionsensor-model   scripts/build-motionsensor-model.js  -> <out>/common/gadgets/motionsensor.{json,bin} + 2 dds
//   sensor-sweep         scripts/build-sensor-sweep.js        -> <out>/common/minimap/sensor-sweep.png
//   parachute            scripts/build-parachute-pack.js      -> <out>/common/parachute/
//   flag-pack            scripts/build-flag-pack.js           -> <out>/common/flags/{flags.json,flags.bin,flag-*.dds}
//   flag-anim            scripts/build-flag-anim.py           -> <out>/common/flags/{flag-anim.bin,flag-anim.json}
// Command line (every port): bc2export <id> [--repo <older checkout dir, maintainers only>] [--fe <export tree>] [--world <world dir>] [--out <data root>].
// Defaults: --repo "." (run it in the repo), --fe <repo>/data/fe/arica, --world <repo>/data/arica/world, --out <repo>/data; files go to <out>/common/....
// PROVENANCE*.md files are not written (they are not data). flag-anim.json has CR LF line ends like the Python original on Windows.

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"math"
	"path/filepath"
	"strconv"
	"strings"
)

func init() {
	registerPort("grenade-model", gmRunGrenade)
	registerPort("gadget-pack", gmRunGadgetPack)
	registerPort("c4-model", gmRunC4)
	registerPort("motionsensor-model", gmRunMotionSensor)
	registerPort("sensor-sweep", gmRunSensorSweep)
	registerPort("parachute", gmRunParachute)
	registerPort("flag-pack", gmRunFlagPack)
	registerPort("flag-anim", gmRunFlagAnim)
}

// ---- command line

type gmArgs struct{ fe, world, out string }

func gmParse(name string, args []string) (gmArgs, error) {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	repo := fs.String("repo", ".", "folder with an older checkout; optional, maintainers only (defaults of --fe, --world, --out)")
	fe := fs.String("fe", "", "export tree (default <repo>/data/fe/arica)")
	world := fs.String("world", "", "world data (default <repo>/data/arica/world)")
	out := fs.String("out", "", "data root to write below (default <repo>/data)")
	if err := fs.Parse(args); err != nil {
		return gmArgs{}, err
	}
	a := gmArgs{*fe, *world, *out}
	if a.fe == "" {
		a.fe = filepath.Join(*repo, "data", "fe", "arica")
	}
	if a.world == "" {
		a.world = filepath.Join(*repo, "data", "arica", "world")
	}
	if a.out == "" {
		a.out = filepath.Join(*repo, "data")
	}
	return a, nil
}

// gmOut is one output file: path below <out>/common.
type gmOut struct {
	rel  string
	data []byte
}

func gmWriteAll(a gmArgs, name string, files []gmOut) error {
	total := 0
	for _, f := range files {
		if err := writeFileMk(filepath.Join(a.out, "common", filepath.FromSlash(f.rel)), f.data); err != nil {
			return err
		}
		total += len(f.data)
	}
	fmt.Printf("%s: %d files, %d B -> %s\n", name, len(files), total, filepath.Join(a.out, "common"))
	return nil
}

func gmSha(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }

func gmRead(root, rel string) ([]byte, error) { return readFoldFile(root, rel) }

// gmReadSrc reads a source file and records {file, bytes, sha256}.
type gmSrc struct {
	file  string
	bytes int
	sha   string
}

func gmReadSrc(root, rel string, srcs *[]gmSrc) ([]byte, error) {
	b, err := gmRead(root, rel)
	if err != nil {
		return nil, err
	}
	*srcs = append(*srcs, gmSrc{rel, len(b), gmSha(b)})
	return b, nil
}

func gmSrcJSON(srcs []gmSrc) []any {
	out := make([]any, len(srcs))
	for i, s := range srcs {
		out[i] = gmO("file", s.file, "bytes", s.bytes, "sha256", s.sha)
	}
	return out
}

// gmRound is Math.round (floor(x + 0.5) without the double rounding of x + 0.5).
func gmRound(x float64) float64 {
	f := math.Floor(x)
	if x-f >= 0.5 {
		return f + 1
	}
	return f
}

func gmR5(v float64) float64 { t := v * 1e5; return gmRound(t) / 1e5 }

func gmR5s(v []float64) []any {
	out := make([]any, len(v))
	for i, x := range v {
		out[i] = gmR5(x)
	}
	return out
}

// ---- ordered JSON (JSON.stringify(v, null, 1) / Python json.dumps(v, indent=1) layout)

type gmObj struct {
	k []string
	v []any
}

func gmO(kv ...any) *gmObj {
	o := &gmObj{}
	for i := 0; i < len(kv); i += 2 {
		o.k = append(o.k, kv[i].(string))
		o.v = append(o.v, kv[i+1])
	}
	return o
}

func (o *gmObj) set(k string, v any) {
	o.k = append(o.k, k)
	o.v = append(o.v, v)
}

// gmPy is a Python float (repr).
type gmPy float64

func gmPyRepr(v float64) string {
	if v == 0 {
		if math.Signbit(v) {
			return "-0.0"
		}
		return "0.0"
	}
	e := strconv.FormatFloat(v, 'e', -1, 64)
	mant, expS, _ := strings.Cut(e, "e")
	exp, _ := strconv.Atoi(expS)
	if exp >= -4 && exp < 16 {
		s := strconv.FormatFloat(v, 'f', -1, 64)
		if !strings.Contains(s, ".") {
			s += ".0"
		}
		return s
	}
	sign := "+"
	if exp < 0 {
		sign = "-"
		exp = -exp
	}
	return fmt.Sprintf("%se%s%02d", mant, sign, exp)
}

func gmFloats(v []float64) []any {
	out := make([]any, len(v))
	for i, x := range v {
		out[i] = x
	}
	return out
}

func gmEmit(b *strings.Builder, v any, level int) {
	ind := func(n int) { b.WriteString(strings.Repeat(" ", n)) }
	switch x := v.(type) {
	case nil:
		b.WriteString("null")
	case bool:
		if x {
			b.WriteString("true")
		} else {
			b.WriteString("false")
		}
	case string:
		cpJsString(b, x)
	case int:
		b.WriteString(strconv.Itoa(x))
	case float64:
		b.WriteString(cpJsNum(x))
	case gmPy:
		b.WriteString(gmPyRepr(float64(x)))
	case []any:
		if len(x) == 0 {
			b.WriteString("[]")
			return
		}
		b.WriteString("[\n")
		for i, e := range x {
			if i > 0 {
				b.WriteString(",\n")
			}
			ind(level + 1)
			gmEmit(b, e, level+1)
		}
		b.WriteString("\n")
		ind(level)
		b.WriteString("]")
	case *gmObj:
		if len(x.k) == 0 {
			b.WriteString("{}")
			return
		}
		b.WriteString("{\n")
		for i, k := range x.k {
			if i > 0 {
				b.WriteString(",\n")
			}
			ind(level + 1)
			cpJsString(b, k)
			b.WriteString(": ")
			gmEmit(b, x.v[i], level+1)
		}
		b.WriteString("\n")
		ind(level)
		b.WriteString("}")
	default:
		panic(fmt.Sprintf("gmEmit: %T", v))
	}
}

// gmJSON is JSON.stringify(v, null, 1) + '\n'.
func gmJSON(v any) []byte {
	var b strings.Builder
	gmEmit(&b, v, 0)
	b.WriteString("\n")
	return []byte(b.String())
}

// ---- GLB

type gmPrim struct {
	Attributes map[string]int         `json:"attributes"`
	Indices    *int                   `json:"indices"`
	Extras     map[string]any         `json:"extras"`
}

type gmGlbDoc struct {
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
	Meshes []struct {
		Primitives []gmPrim `json:"primitives"`
	} `json:"meshes"`
	Nodes []struct {
		Extras map[string]any `json:"extras"`
	} `json:"nodes"`
}

type gmGlb struct {
	doc gmGlbDoc
	bin []byte
}

func gmReadGlb(buf []byte) (*gmGlb, error) {
	if len(buf) < 28 || binary.LittleEndian.Uint32(buf) != 0x46546c67 {
		return nil, fmt.Errorf("not a GLB")
	}
	jl := int(binary.LittleEndian.Uint32(buf[12:]))
	g := &gmGlb{bin: buf[20+jl+8:]}
	if err := json.Unmarshal(buf[20:20+jl], &g.doc); err != nil {
		return nil, err
	}
	return g, nil
}

// gmAcc is an accessor's data: floats (componentType 5126) in f, integers (5121 / 5123 / 5125) in u.
type gmAcc struct {
	ct    int
	comps int
	f     []float32
	u     []uint32
}

func (a *gmAcc) n() int {
	if a.ct == 5126 {
		return len(a.f)
	}
	return len(a.u)
}

func (g *gmGlb) acc(i int) (*gmAcc, error) {
	if i < 0 || i >= len(g.doc.Accessors) {
		return nil, fmt.Errorf("accessor %d missing", i)
	}
	a := g.doc.Accessors[i]
	view := g.doc.BufferViews[a.BufferView]
	comps := map[string]int{"SCALAR": 1, "VEC2": 2, "VEC3": 3, "VEC4": 4}[a.Type]
	width := map[int]int{5126: 4, 5125: 4, 5123: 2, 5121: 1}[a.ComponentType]
	if comps == 0 || width == 0 {
		return nil, fmt.Errorf("accessor %d: unsupported %s/%d", i, a.Type, a.ComponentType)
	}
	start := view.ByteOffset + a.ByteOffset
	stride := view.ByteStride
	if stride == 0 {
		stride = comps * width
	}
	out := &gmAcc{ct: a.ComponentType, comps: comps}
	if a.ComponentType == 5126 {
		out.f = make([]float32, a.Count*comps)
	} else {
		out.u = make([]uint32, a.Count*comps)
	}
	for n := 0; n < a.Count; n++ {
		for c := 0; c < comps; c++ {
			at := start + n*stride + c*width
			switch a.ComponentType {
			case 5126:
				out.f[n*comps+c] = math.Float32frombits(binary.LittleEndian.Uint32(g.bin[at:]))
			case 5125:
				out.u[n*comps+c] = binary.LittleEndian.Uint32(g.bin[at:])
			case 5123:
				out.u[n*comps+c] = uint32(binary.LittleEndian.Uint16(g.bin[at:]))
			case 5121:
				out.u[n*comps+c] = uint32(g.bin[at])
			}
		}
	}
	return out, nil
}

// gmFloatAcc is an accessor that must hold floats.
func (g *gmGlb) floats(i int) ([]float32, error) {
	a, err := g.acc(i)
	if err != nil {
		return nil, err
	}
	if a.ct != 5126 {
		return nil, fmt.Errorf("accessor %d: float32 expected", i)
	}
	return a.f, nil
}

func gmExtraBool(extras map[string]any, k string) bool {
	v, ok := extras[k]
	if !ok || v == nil {
		return false
	}
	switch x := v.(type) {
	case bool:
		return x
	case float64:
		return x != 0
	case string:
		return x != ""
	}
	return true
}

func gmExtraNum(extras map[string]any, k string) (float64, bool) {
	f, ok := extras[k].(float64)
	return f, ok
}

// ---- little-endian blobs

func gmF32Bytes(a []float32) []byte {
	b := make([]byte, 4*len(a))
	for i, v := range a {
		binary.LittleEndian.PutUint32(b[4*i:], math.Float32bits(v))
	}
	return b
}

func gmU16Bytes(a []uint16) []byte {
	b := make([]byte, 2*len(a))
	for i, v := range a {
		binary.LittleEndian.PutUint16(b[2*i:], v)
	}
	return b
}

func gmU32Bytes(a []uint32) []byte {
	b := make([]byte, 4*len(a))
	for i, v := range a {
		binary.LittleEndian.PutUint32(b[4*i:], v)
	}
	return b
}

// gmBlob is the `put` of the JS builders: append, pad to 4, return the offset.
type gmBlob struct{ b []byte }

func (p *gmBlob) put(data []byte) int {
	off := len(p.b)
	p.b = append(p.b, data...)
	for len(p.b)%4 != 0 {
		p.b = append(p.b, 0)
	}
	return off
}

// gmBounds6 is min / max of float32 triples as doubles: [x0 y0 z0 x1 y1 z1].
func gmBounds6(pos []float32) []float64 {
	b := []float64{math.Inf(1), math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1), math.Inf(-1)}
	for i := 0; i+2 < len(pos); i += 3 {
		for c := 0; c < 3; c++ {
			v := float64(pos[i+c])
			b[c] = math.Min(b[c], v)
			b[3+c] = math.Max(b[3+c], v)
		}
	}
	return b
}
