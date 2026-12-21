package main

// Ordered JSON values and a JSON.stringify(value, null, 1) writer for the world-lod / destruction-chunks ports,
// plus JS-compatible helpers (Math.round, String.prototype.localeCompare for ASCII, Math.hypot of V8).

import (
	"encoding/json"
	"math"
	"strconv"
	"strings"
)

// wlUndef is JavaScript's undefined: skipped in objects, null in arrays.
type wlUndef struct{}

var wlUndefined = wlUndef{}

// wlObj is a JS object with insertion order (integer-like keys are not reordered: callers insert them ascending).
type wlObj struct {
	keys []string
	vals map[string]any
}

func wlNewObj() *wlObj { return &wlObj{vals: map[string]any{}} }

func (o *wlObj) set(k string, v any) *wlObj {
	if _, ok := o.vals[k]; !ok {
		o.keys = append(o.keys, k)
	}
	o.vals[k] = v
	return o
}

// get returns wlUndefined when the key is absent.
func (o *wlObj) get(k string) any {
	if o == nil {
		return wlUndefined
	}
	if v, ok := o.vals[k]; ok {
		return v
	}
	return wlUndefined
}

// wlStringify is JSON.stringify(v, null, 1).
func wlStringify(v any) string {
	var b strings.Builder
	wlWrite(&b, v, 0)
	return b.String()
}

func wlIndent(b *strings.Builder, n int) {
	b.WriteByte('\n')
	for i := 0; i < n; i++ {
		b.WriteByte(' ')
	}
}

func wlWrite(b *strings.Builder, v any, depth int) {
	switch x := v.(type) {
	case nil, wlUndef:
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
	case int32:
		b.WriteString(strconv.Itoa(int(x)))
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) {
			b.WriteString("null")
		} else {
			b.WriteString(cpJsNum(x))
		}
	case []any:
		if len(x) == 0 {
			b.WriteString("[]")
			return
		}
		b.WriteByte('[')
		for i, e := range x {
			if i > 0 {
				b.WriteByte(',')
			}
			wlIndent(b, depth+1)
			wlWrite(b, e, depth+1)
		}
		wlIndent(b, depth)
		b.WriteByte(']')
	case *wlObj:
		n := 0
		for _, k := range x.keys {
			if _, u := x.vals[k].(wlUndef); !u {
				n++
			}
		}
		if n == 0 {
			b.WriteString("{}")
			return
		}
		b.WriteByte('{')
		first := true
		for _, k := range x.keys {
			e := x.vals[k]
			if _, u := e.(wlUndef); u {
				continue
			}
			if !first {
				b.WriteByte(',')
			}
			first = false
			wlIndent(b, depth+1)
			cpJsString(b, k)
			b.WriteString(": ")
			wlWrite(b, e, depth+1)
		}
		wlIndent(b, depth)
		b.WriteByte('}')
	default:
		panic(cpErr("wlStringify: unsupported type"))
	}
}

func wlInts(a []int) []any {
	out := make([]any, len(a))
	for i, v := range a {
		out[i] = v
	}
	return out
}

func wlFloats(a []float64) []any {
	out := make([]any, len(a))
	for i, v := range a {
		out[i] = v
	}
	return out
}

// wlRound is Math.round.
func wlRound(x float64) float64 {
	if math.IsNaN(x) || math.IsInf(x, 0) {
		return x
	}
	r := math.Floor(x)
	if x-r >= 0.5 {
		r++
	}
	return r
}

// wlHypot3 is V8's Math.hypot(a, b, c) (scaled Kahan summation).
func wlHypot3(a, b, c float64) float64 {
	v := [3]float64{math.Abs(a), math.Abs(b), math.Abs(c)}
	max := 0.0
	nan := false
	for _, x := range v {
		if math.IsNaN(x) {
			nan = true
		} else if x > max {
			max = x
		}
	}
	if math.IsInf(max, 1) {
		return math.Inf(1)
	}
	if nan {
		return math.NaN()
	}
	if max == 0 {
		return 0
	}
	sum, comp := 0.0, 0.0
	for _, x := range v {
		n := x / max
		summand := float64(n*n) - comp
		prelim := sum + summand
		comp = (prelim - sum) - summand
		sum = prelim
	}
	return float64(math.Sqrt(sum) * max)
}

const wlCollation = " _-,;:!?.'\"()[]{}@*/\\&#%`^+<=>|~$0123456789aAbBcCdDeEfFgGhHiIjJkKlLmMnNoOpPqQrRsStTuUvVwWxXyYzZ"

var wlCollRank = func() [128]int {
	var r [128]int
	for i := range r {
		r[i] = -1
	}
	for i := 0; i < len(wlCollation); i++ {
		r[wlCollation[i]] = i
	}
	return r
}()

// wlLocaleCompare is a.localeCompare(b) (ICU root collation) for printable ASCII: punctuation < digits < letters,
// letters case-insensitive first, lower case before upper case as the tie break. Anything else falls back to code units.
func wlLocaleCompare(a, b string) int {
	prim := func(c byte) (int, bool) {
		if c >= 128 || wlCollRank[c] < 0 {
			return 0, false
		}
		r := wlCollRank[c]
		if c >= 'A' && c <= 'Z' {
			r = wlCollRank[c+32]
		}
		return r, true
	}
	n := len(a)
	if len(b) < n {
		n = len(b)
	}
	for i := 0; i < n; i++ {
		x, ok1 := prim(a[i])
		y, ok2 := prim(b[i])
		if !ok1 || !ok2 {
			return cpCmp(a, b)
		}
		if x != y {
			if x < y {
				return -1
			}
			return 1
		}
	}
	for i := n; i < len(a); i++ {
		if _, ok := prim(a[i]); !ok {
			return cpCmp(a, b)
		}
	}
	for i := n; i < len(b); i++ {
		if _, ok := prim(b[i]); !ok {
			return cpCmp(a, b)
		}
	}
	if len(a) != len(b) {
		if len(a) < len(b) {
			return -1
		}
		return 1
	}
	for i := 0; i < n; i++ {
		if a[i] != b[i] { // same primary, different case: lower case first
			if a[i] > b[i] {
				return -1
			}
			return 1
		}
	}
	return 0
}

// wlParse parses JSON into ordered values: *wlObj, []any, string, float64, bool, nil.
func wlParse(data []byte) any {
	p := &wlParser{d: data}
	p.ws()
	v := p.value()
	p.ws()
	if p.i != len(p.d) {
		cpFail("json: trailing data")
	}
	return v
}

type wlParser struct {
	d []byte
	i int
}

func (p *wlParser) ws() {
	for p.i < len(p.d) && (p.d[p.i] == ' ' || p.d[p.i] == '\n' || p.d[p.i] == '\r' || p.d[p.i] == '\t') {
		p.i++
	}
}

func (p *wlParser) value() any {
	if p.i >= len(p.d) {
		cpFail("json: unexpected end")
	}
	switch c := p.d[p.i]; {
	case c == '{':
		p.i++
		o := wlNewObj()
		p.ws()
		if p.d[p.i] == '}' {
			p.i++
			return o
		}
		for {
			p.ws()
			k := p.str()
			p.ws()
			if p.d[p.i] != ':' {
				cpFail("json: expected colon")
			}
			p.i++
			p.ws()
			o.set(k, p.value())
			p.ws()
			if p.d[p.i] == ',' {
				p.i++
				continue
			}
			if p.d[p.i] == '}' {
				p.i++
				return o
			}
			cpFail("json: bad object")
		}
	case c == '[':
		p.i++
		a := []any{}
		p.ws()
		if p.d[p.i] == ']' {
			p.i++
			return a
		}
		for {
			p.ws()
			a = append(a, p.value())
			p.ws()
			if p.d[p.i] == ',' {
				p.i++
				continue
			}
			if p.d[p.i] == ']' {
				p.i++
				return a
			}
			cpFail("json: bad array")
		}
	case c == '"':
		return p.str()
	case c == 't' && p.lit("true"):
		return true
	case c == 'f' && p.lit("false"):
		return false
	case c == 'n' && p.lit("null"):
		return nil
	default:
		s := p.i
		for p.i < len(p.d) && strings.IndexByte("+-0123456789.eE", p.d[p.i]) >= 0 {
			p.i++
		}
		f, err := strconv.ParseFloat(string(p.d[s:p.i]), 64)
		if err != nil || s == p.i {
			cpFail("json: bad number")
		}
		return f
	}
}

func (p *wlParser) lit(s string) bool {
	if strings.HasPrefix(string(p.d[p.i:min(p.i+len(s), len(p.d))]), s) {
		p.i += len(s)
		return true
	}
	return false
}

func (p *wlParser) str() string {
	if p.d[p.i] != '"' {
		cpFail("json: expected string")
	}
	s := p.i
	p.i++
	esc := false
	for p.d[p.i] != '"' {
		if p.d[p.i] == '\\' {
			esc = true
			p.i++
		}
		p.i++
	}
	p.i++
	if !esc {
		return string(p.d[s+1 : p.i-1])
	}
	var out string
	if err := json.Unmarshal(p.d[s:p.i], &out); err != nil {
		cpFail("json: %v", err)
	}
	return out
}
