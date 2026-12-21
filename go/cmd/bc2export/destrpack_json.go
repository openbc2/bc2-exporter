package main

// Destruction pack port (scripts/build-destruction-pack.js): JavaScript-faithful JSON values.
// dpObj keeps insertion order and iterates like a JS object (integer-like keys first, ascending); dpStringify is JSON.stringify
// (compact, or indent 1); dpParse is JSON.parse into dpObj / []any / float64 / string / bool / nil.

import (
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
)

// dpUndef is JS `undefined`: skipped in objects, null in arrays.
type dpUndef struct{}

var dpUndefined any = dpUndef{}

type dpObj struct {
	keys []string
	vals map[string]any
}

func dpNewObj() *dpObj { return &dpObj{vals: map[string]any{}} }

// dpO builds an object from alternating key, value arguments.
func dpO(kv ...any) *dpObj {
	o := dpNewObj()
	for i := 0; i+1 < len(kv); i += 2 {
		o.set(kv[i].(string), kv[i+1])
	}
	return o
}

func (o *dpObj) set(k string, v any) {
	if _, ok := o.vals[k]; !ok {
		o.keys = append(o.keys, k)
	}
	o.vals[k] = v
}

func (o *dpObj) get(k string) any {
	if v, ok := o.vals[k]; ok {
		return v
	}
	return dpUndefined
}

func (o *dpObj) has(k string) bool { _, ok := o.vals[k]; return ok }

// dpIsIndexKey: a canonical array index (JS orders these first, ascending).
func dpIsIndexKey(k string) (uint32, bool) {
	if k == "" || len(k) > 10 || (len(k) > 1 && k[0] == '0') {
		return 0, false
	}
	for i := 0; i < len(k); i++ {
		if k[i] < '0' || k[i] > '9' {
			return 0, false
		}
	}
	v, err := strconv.ParseUint(k, 10, 64)
	if err != nil || v >= 4294967295 {
		return 0, false
	}
	return uint32(v), true
}

// order is Object.keys order.
func (o *dpObj) order() []string {
	var idx []string
	hasOther := false
	for _, k := range o.keys {
		if _, ok := dpIsIndexKey(k); ok {
			idx = append(idx, k)
		} else {
			hasOther = true
		}
	}
	if len(idx) == 0 {
		return o.keys
	}
	sort.SliceStable(idx, func(i, j int) bool { a, _ := dpIsIndexKey(idx[i]); b, _ := dpIsIndexKey(idx[j]); return a < b })
	if !hasOther {
		return idx
	}
	out := append([]string{}, idx...)
	for _, k := range o.keys {
		if _, ok := dpIsIndexKey(k); !ok {
			out = append(out, k)
		}
	}
	return out
}

// ---- stringify --------------------------------------------------------------------------------------------------

func dpStringify(v any, indent string) string {
	var b strings.Builder
	dpWrite(&b, v, indent, 0)
	return b.String()
}

func dpNl(b *strings.Builder, indent string, depth int) {
	b.WriteByte('\n')
	for i := 0; i < depth; i++ {
		b.WriteString(indent)
	}
}

func dpWriteList(b *strings.Builder, n int, indent string, depth int, item func(i int)) {
	if n == 0 {
		b.WriteString("[]")
		return
	}
	b.WriteByte('[')
	for i := 0; i < n; i++ {
		if i > 0 {
			b.WriteByte(',')
		}
		if indent != "" {
			dpNl(b, indent, depth+1)
		}
		item(i)
	}
	if indent != "" {
		dpNl(b, indent, depth)
	}
	b.WriteByte(']')
}

func dpWrite(b *strings.Builder, v any, indent string, depth int) {
	switch x := v.(type) {
	case nil:
		b.WriteString("null")
	case dpUndef:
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
	case int64:
		b.WriteString(strconv.FormatInt(x, 10))
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) {
			b.WriteString("null")
		} else {
			b.WriteString(cpJsNum(x))
		}
	case []any:
		dpWriteList(b, len(x), indent, depth, func(i int) { dpWrite(b, x[i], indent, depth+1) })
	case []int:
		dpWriteList(b, len(x), indent, depth, func(i int) { b.WriteString(strconv.Itoa(x[i])) })
	case []string:
		dpWriteList(b, len(x), indent, depth, func(i int) { cpJsString(b, x[i]) })
	case []float64:
		dpWriteList(b, len(x), indent, depth, func(i int) { dpWrite(b, x[i], indent, depth+1) })
	case *dpObj:
		var keys []string
		for _, k := range x.order() {
			if _, u := x.vals[k].(dpUndef); !u {
				keys = append(keys, k)
			}
		}
		if len(keys) == 0 {
			b.WriteString("{}")
			return
		}
		b.WriteByte('{')
		for i, k := range keys {
			if i > 0 {
				b.WriteByte(',')
			}
			if indent != "" {
				dpNl(b, indent, depth+1)
			}
			cpJsString(b, k)
			b.WriteByte(':')
			if indent != "" {
				b.WriteByte(' ')
			}
			dpWrite(b, x.vals[k], indent, depth+1)
		}
		if indent != "" {
			dpNl(b, indent, depth)
		}
		b.WriteByte('}')
	default:
		panic(cpErr(fmt.Sprintf("dpStringify: unsupported %T", v)))
	}
}

// ---- parse ------------------------------------------------------------------------------------------------------

type dpParser struct {
	b []byte
	i int
}

func dpParse(b []byte) any {
	p := &dpParser{b: b}
	p.ws()
	v := p.value()
	p.ws()
	if p.i != len(p.b) {
		cpFail("json: trailing data at %d", p.i)
	}
	return v
}

func (p *dpParser) ws() {
	for p.i < len(p.b) && (p.b[p.i] == ' ' || p.b[p.i] == '\n' || p.b[p.i] == '\r' || p.b[p.i] == '\t') {
		p.i++
	}
}

func (p *dpParser) value() any {
	if p.i >= len(p.b) {
		cpFail("json: unexpected end")
	}
	switch c := p.b[p.i]; {
	case c == '{':
		p.i++
		o := dpNewObj()
		p.ws()
		if p.b[p.i] == '}' {
			p.i++
			return o
		}
		for {
			p.ws()
			k := p.str()
			p.ws()
			if p.b[p.i] != ':' {
				cpFail("json: ':' expected at %d", p.i)
			}
			p.i++
			p.ws()
			o.set(k, p.value())
			p.ws()
			if p.b[p.i] == ',' {
				p.i++
				continue
			}
			if p.b[p.i] == '}' {
				p.i++
				return o
			}
			cpFail("json: ',' or '}' expected at %d", p.i)
		}
	case c == '[':
		p.i++
		out := []any{}
		p.ws()
		if p.b[p.i] == ']' {
			p.i++
			return out
		}
		for {
			p.ws()
			out = append(out, p.value())
			p.ws()
			if p.b[p.i] == ',' {
				p.i++
				continue
			}
			if p.b[p.i] == ']' {
				p.i++
				return out
			}
			cpFail("json: ',' or ']' expected at %d", p.i)
		}
	case c == '"':
		return p.str()
	case c == 't':
		p.i += 4
		return true
	case c == 'f':
		p.i += 5
		return false
	case c == 'n':
		p.i += 4
		return nil
	default:
		s := p.i
		for p.i < len(p.b) && (p.b[p.i] == '-' || p.b[p.i] == '+' || p.b[p.i] == '.' || p.b[p.i] == 'e' || p.b[p.i] == 'E' || (p.b[p.i] >= '0' && p.b[p.i] <= '9')) {
			p.i++
		}
		f, err := strconv.ParseFloat(string(p.b[s:p.i]), 64)
		if err != nil {
			cpFail("json: bad number at %d", s)
		}
		return f
	}
}

func (p *dpParser) str() string {
	if p.b[p.i] != '"' {
		cpFail("json: string expected at %d", p.i)
	}
	s := p.i + 1
	j := s
	esc := false
	for p.b[j] != '"' {
		if p.b[j] == '\\' {
			esc = true
			j++
		}
		j++
	}
	p.i = j + 1
	if !esc {
		return string(p.b[s:j])
	}
	var out string
	if err := json.Unmarshal(p.b[s-1:j+1], &out); err != nil {
		cpFail("json: bad string: %v", err)
	}
	return out
}

// ---- typed access over parsed values ----------------------------------------------------------------------------

// dpAt is v[key] for an array (numeric key) or object.
func dpAt(v any, key any) any {
	var idx int
	var ks string
	switch k := key.(type) {
	case int:
		idx, ks = k, strconv.Itoa(k)
	case float64:
		idx, ks = int(k), cpJsNum(k)
		if float64(idx) != k {
			return dpUndefined
		}
	case string:
		ks = k
		n, err := strconv.Atoi(k)
		if err != nil {
			n = -1
		}
		idx = n
	default:
		return dpUndefined
	}
	switch x := v.(type) {
	case []any:
		if idx >= 0 && idx < len(x) {
			return x[idx]
		}
		return dpUndefined
	case *dpObj:
		return x.get(ks)
	}
	return dpUndefined
}

func dpGet(v any, k string) any {
	if o, ok := v.(*dpObj); ok {
		return o.get(k)
	}
	return dpUndefined
}

func dpIsNull(v any) bool {
	if v == nil {
		return true
	}
	_, u := v.(dpUndef)
	return u
}

func dpNum(v any, what string) float64 {
	f, ok := v.(float64)
	if !ok {
		cpFail("%s: number expected, got %T", what, v)
	}
	return f
}

func dpInt(v any, what string) int {
	f := dpNum(v, what)
	if f != math.Trunc(f) {
		cpFail("%s: integer expected, got %v", what, f)
	}
	return int(f)
}

func dpArr(v any, what string) []any {
	a, ok := v.([]any)
	if !ok {
		cpFail("%s: array expected, got %T", what, v)
	}
	return a
}

func dpObjOf(v any, what string) *dpObj {
	o, ok := v.(*dpObj)
	if !ok {
		cpFail("%s: object expected, got %T", what, v)
	}
	return o
}

// dpJsString is String(v) for the value kinds the builder meets.
func dpJsString(v any) string {
	switch x := v.(type) {
	case nil:
		return "null"
	case dpUndef:
		return "undefined"
	case string:
		return x
	case float64:
		return cpJsNum(x)
	case bool:
		if x {
			return "true"
		}
		return "false"
	}
	return fmt.Sprint(v)
}

// dpStrs converts []string to []any (for objects that hold lists next to other values).
func dpStrs(s []string) []any {
	out := make([]any, len(s))
	for i, x := range s {
		out[i] = x
	}
	return out
}

// dpR3 is Math.round(x * 1000) / 1000.
func dpR3(x float64) float64 {
	y := float64(x * 1000)
	r := math.Floor(y)
	if y-r >= 0.5 {
		r++
	}
	return r / 1000
}

// dpHypot is V8's Math.hypot (Kahan-compensated, scaled by the maximum).
func dpHypot(v ...float64) float64 {
	max := 0.0
	nan := false
	for _, x := range v {
		if math.IsNaN(x) {
			nan = true
			continue
		}
		if a := math.Abs(x); a > max {
			max = a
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
		n := math.Abs(x) / max
		summand := float64(n*n) - comp
		pre := sum + summand
		comp = (pre - sum) - summand
		sum = pre
	}
	return math.Sqrt(sum) * max
}

// dpNN is String(v ?? '').
func dpNN(v any) string {
	if dpIsNull(v) {
		return ""
	}
	return dpJsString(v)
}
