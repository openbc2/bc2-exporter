package main

// Python semantics the terrain step needs (export_terrain_full.py): json.dumps(indent=1), statistics, collections.Counter,
// random.Random (MT19937), round(), zlib PNG writing.

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"fmt"
	"hash/crc32"
	"math"
	"math/big"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strconv"

	"bc2export/internal/glb"
)

// ---- json.dumps(ensure_ascii=False, indent=1, separators=(",", ": "))

type tEnc struct{ b []byte }

// tDump encodes v like common.write_json(path, data, indent=1).
func tDump(v any) []byte {
	e := &tEnc{}
	e.value(v, 0)
	return e.b
}

func (e *tEnc) nl(depth int) {
	e.b = append(e.b, '\n')
	for i := 0; i < depth; i++ {
		e.b = append(e.b, ' ')
	}
}

func (e *tEnc) list(n, depth int, item func(i int)) {
	if n == 0 {
		e.b = append(e.b, "[]"...)
		return
	}
	e.b = append(e.b, '[')
	for i := 0; i < n; i++ {
		if i > 0 {
			e.b = append(e.b, ',')
		}
		e.nl(depth + 1)
		item(i)
	}
	e.nl(depth)
	e.b = append(e.b, ']')
}

func (e *tEnc) value(v any, depth int) {
	switch x := v.(type) {
	case nil:
		e.b = append(e.b, "null"...)
	case bool:
		if x {
			e.b = append(e.b, "true"...)
		} else {
			e.b = append(e.b, "false"...)
		}
	case int:
		e.b = strconv.AppendInt(e.b, int64(x), 10)
	case int64:
		e.b = strconv.AppendInt(e.b, x, 10)
	case uint32:
		e.b = strconv.AppendUint(e.b, uint64(x), 10)
	case float64:
		e.b = append(e.b, glb.PyFloat(x)...)
	case string:
		e.b = pyString(e.b, x)
	case *omap:
		if len(x.keys) == 0 {
			e.b = append(e.b, "{}"...)
			return
		}
		e.b = append(e.b, '{')
		for i, k := range x.keys {
			if i > 0 {
				e.b = append(e.b, ',')
			}
			e.nl(depth + 1)
			e.b = pyString(e.b, k)
			e.b = append(e.b, ':', ' ')
			e.value(x.vals[i], depth+1)
		}
		e.nl(depth)
		e.b = append(e.b, '}')
	case []any:
		e.list(len(x), depth, func(i int) { e.value(x[i], depth+1) })
	case []float64:
		e.list(len(x), depth, func(i int) { e.value(x[i], depth+1) })
	case []int:
		e.list(len(x), depth, func(i int) { e.value(x[i], depth+1) })
	case []string:
		e.list(len(x), depth, func(i int) { e.value(x[i], depth+1) })
	case []uint32:
		e.list(len(x), depth, func(i int) { e.value(x[i], depth+1) })
	default:
		panic(fmt.Errorf("tDump: cannot encode %T", v))
	}
}

// omapPop is dict.pop(key): the value, or nil when absent.
func omapPop(o *omap, k string) any {
	i, ok := o.idx[k]
	if !ok {
		return nil
	}
	v := o.vals[i]
	o.keys = append(o.keys[:i], o.keys[i+1:]...)
	o.vals = append(o.vals[:i], o.vals[i+1:]...)
	o.idx = map[string]int{}
	for j, key := range o.keys {
		o.idx[key] = j
	}
	return v
}

func omapClone(o *omap) *omap {
	c := newOmap()
	for i, k := range o.keys {
		c.set(k, o.vals[i])
	}
	return c
}

// omapStr is the value of a string field, "" when absent or not a string.
func omapStr(o *omap, k string) string {
	v, _ := o.get(k)
	s, _ := v.(string)
	return s
}

// ---- numbers

func pyRoundInt(x float64) int { return int(math.RoundToEven(x)) } // round(x) with no digits

// medianInts is statistics.median of ints: an int for an odd count, else a float.
func medianInts(v []int) any {
	s := append([]int(nil), v...)
	sort.Ints(s)
	n := len(s)
	if n == 0 {
		panic("median of nothing")
	}
	if n%2 == 1 {
		return s[n/2]
	}
	return float64(s[n/2-1]+s[n/2]) / 2
}

func medianFloats(v []float64) float64 {
	s := append([]float64(nil), v...)
	sort.Float64s(s)
	n := len(s)
	if n%2 == 1 {
		return s[n/2]
	}
	return (s[n/2-1] + s[n/2]) / 2
}

// meanInts is statistics.mean of ints: an int when exact, else a float.
func meanInts(v []int) any {
	var sum int64
	for _, x := range v {
		sum += int64(x)
	}
	n := int64(len(v))
	if sum%n == 0 {
		return int(sum / n)
	}
	r := new(big.Rat).SetFrac64(sum, n)
	f, _ := r.Float64()
	return f
}

// pyRoundAny is round(x, digits) of an int or a float.
func pyRoundAny(x any, digits int) any {
	switch t := x.(type) {
	case int:
		return t
	case float64:
		return pyRound(t, digits)
	}
	panic("pyRoundAny")
}

// tStats is stats(values, digits) of the script.
func tStats(values []float64, digits int) *omap {
	s := append([]float64(nil), values...)
	sort.Float64s(s)
	n := len(s)
	if n == 0 {
		return om("n", 0)
	}
	return om("n", n, "median", pyRound(medianFloats(s), digits), "p05", pyRound(s[n/20], digits), "p95", pyRound(s[n*19/20], digits),
		"min", pyRound(s[0], digits), "max", pyRound(s[n-1], digits))
}

func minMaxF(v []float64) (float64, float64) {
	lo, hi := v[0], v[0]
	for _, x := range v {
		lo, hi = math.Min(lo, x), math.Max(hi, x)
	}
	return lo, hi
}

func absInt(x int) int {
	if x < 0 {
		return -x
	}
	return x
}

// pyInt is int(x) for a float: truncation towards zero.
func pyInt(x float64) int { return int(x) }

// pyListRepr is repr() of a list of ints.
func pyIntsRepr(v []int) string {
	b := []byte{'['}
	for i, x := range v {
		if i > 0 {
			b = append(b, ',', ' ')
		}
		b = strconv.AppendInt(b, int64(x), 10)
	}
	return string(append(b, ']'))
}

// ---- collections.Counter with insertion order

type ocount[K comparable] struct {
	keys []K
	n    map[K]int
}

func newOcount[K comparable]() *ocount[K] { return &ocount[K]{n: map[K]int{}} }

func (c *ocount[K]) add(k K, n int) {
	if _, ok := c.n[k]; !ok {
		c.keys = append(c.keys, k)
	}
	c.n[k] += n
}

func (c *ocount[K]) get(k K) int { return c.n[k] }

func (c *ocount[K]) total() int {
	t := 0
	for _, v := range c.n {
		t += v
	}
	return t
}

// mostCommon is Counter.most_common(limit); limit <= 0 means all.
func (c *ocount[K]) mostCommon(limit int) []K {
	out := append([]K(nil), c.keys...)
	sort.SliceStable(out, func(i, j int) bool { return c.n[out[i]] > c.n[out[j]] })
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out
}

// ---- random.Random (MT19937) seeded with an int

type pyRandom struct {
	s [624]uint32
	i int
}

func newPyRandom(seed uint32) *pyRandom {
	m := &pyRandom{}
	m.s[0] = 19650218
	for i := 1; i < 624; i++ {
		m.s[i] = 1812433253*(m.s[i-1]^(m.s[i-1]>>30)) + uint32(i)
	}
	i, j := 1, 0
	key := []uint32{seed}
	for k := 624; k > 0; k-- {
		m.s[i] = (m.s[i] ^ ((m.s[i-1] ^ (m.s[i-1] >> 30)) * 1664525)) + key[j] + uint32(j)
		i++
		j++
		if i >= 624 {
			m.s[0] = m.s[623]
			i = 1
		}
		if j >= len(key) {
			j = 0
		}
	}
	for k := 623; k > 0; k-- {
		m.s[i] = (m.s[i] ^ ((m.s[i-1] ^ (m.s[i-1] >> 30)) * 1566083941)) - uint32(i)
		i++
		if i >= 624 {
			m.s[0] = m.s[623]
			i = 1
		}
	}
	m.s[0] = 0x80000000
	m.i = 624
	return m
}

func (m *pyRandom) next() uint32 {
	if m.i >= 624 {
		for k := 0; k < 624; k++ {
			y := (m.s[k] & 0x80000000) | (m.s[(k+1)%624] & 0x7fffffff)
			v := m.s[(k+397)%624] ^ (y >> 1)
			if y&1 != 0 {
				v ^= 0x9908b0df
			}
			m.s[k] = v
		}
		m.i = 0
	}
	y := m.s[m.i]
	m.i++
	y ^= y >> 11
	y ^= (y << 7) & 0x9d2c5680
	y ^= (y << 15) & 0xefc60000
	y ^= y >> 18
	return y
}

// randbelow is Random._randbelow_with_getrandbits for n < 2^32.
func (m *pyRandom) randbelow(n int) int {
	k := 0
	for t := n; t > 0; t >>= 1 {
		k++
	}
	r := int(m.next() >> (32 - uint(k)))
	for r >= n {
		r = int(m.next() >> (32 - uint(k)))
	}
	return r
}

// ---- PNG (8-bit grayscale or indexed), as png() of the script; the zlib stream is Go's, not zlib-ng's

func pngBytes(width, height int, pixels []byte, palette [][3]int) []byte {
	chunk := func(tag string, body []byte) []byte {
		out := binary.BigEndian.AppendUint32(nil, uint32(len(body)))
		out = append(out, tag...)
		out = append(out, body...)
		return binary.BigEndian.AppendUint32(out, crc32.ChecksumIEEE(append([]byte(tag), body...)))
	}
	raw := make([]byte, 0, (width+1)*height)
	for row := 0; row < height; row++ {
		raw = append(raw, 0)
		raw = append(raw, pixels[row*width:(row+1)*width]...)
	}
	ihdr := binary.BigEndian.AppendUint32(nil, uint32(width))
	ihdr = binary.BigEndian.AppendUint32(ihdr, uint32(height))
	ct := byte(0)
	if len(palette) > 0 {
		ct = 3
	}
	ihdr = append(ihdr, 8, ct, 0, 0, 0)
	out := []byte("\x89PNG\r\n\x1a\n")
	out = append(out, chunk("IHDR", ihdr)...)
	if len(palette) > 0 {
		var pl []byte
		for _, c := range palette {
			pl = append(pl, byte(c[0]), byte(c[1]), byte(c[2]))
		}
		out = append(out, chunk("PLTE", pl)...)
	}
	var z bytes.Buffer
	zw, _ := zlib.NewWriterLevel(&z, 6)
	zw.Write(raw)
	zw.Close()
	out = append(out, chunk("IDAT", z.Bytes())...)
	return append(out, chunk("IEND", nil)...)
}

func writeFileMk(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o644)
}

// ---- half floats

func halfToFloat(h uint16) float64 {
	sign := 1.0
	if h&0x8000 != 0 {
		sign = -1
	}
	e := int(h>>10) & 31
	m := float64(h & 0x3ff)
	switch e {
	case 0:
		return sign * m * math.Ldexp(1, -24)
	case 31:
		if m == 0 {
			return sign * math.Inf(1)
		}
		return math.NaN()
	}
	return sign * (1 + m/1024) * math.Ldexp(1, e-15)
}

// cleanFloat is common.clean_float(value) for a float32 read: 9 significant digits, parsed back.
func tCleanFloat(v float64) float64 {
	f, _ := strconv.ParseFloat(strconv.FormatFloat(v, 'g', 9, 64), 64)
	return f
}

func deepEq(a, b any) bool { return reflect.DeepEqual(a, b) }
