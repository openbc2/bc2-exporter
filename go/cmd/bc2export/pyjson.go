package main

// A JSON writer that reproduces Python's json.dumps(ensure_ascii=False, allow_nan=False) for the level and misc steps:
// compact (separators "," ":") or indent=0 (separators "," ": ", one value per line), ordered objects, Python float repr.

import (
	"fmt"
	"strconv"
	"unicode/utf8"

	"bc2export/internal/glb"
)

// omap is an ordered object (a Python dict).
type omap struct {
	keys []string
	vals []any
	idx  map[string]int
}

func newOmap() *omap { return &omap{idx: map[string]int{}} }

// om builds an omap from alternating keys and values.
func om(kv ...any) *omap {
	o := newOmap()
	for i := 0; i+1 < len(kv); i += 2 {
		o.set(kv[i].(string), kv[i+1])
	}
	return o
}

// set keeps the position of an existing key.
func (o *omap) set(k string, v any) {
	if i, ok := o.idx[k]; ok {
		o.vals[i] = v
		return
	}
	o.idx[k] = len(o.keys)
	o.keys = append(o.keys, k)
	o.vals = append(o.vals, v)
}

func (o *omap) get(k string) (any, bool) {
	if i, ok := o.idx[k]; ok {
		return o.vals[i], true
	}
	return nil, false
}

func (o *omap) has(k string) bool { _, ok := o.idx[k]; return ok }

// counterMap is collections.Counter: insertion order of first appearance.
type counterMap struct {
	keys []string
	n    map[string]int
}

func newCounterMap() *counterMap { return &counterMap{n: map[string]int{}} }

func (c *counterMap) add(k string) {
	if _, ok := c.n[k]; !ok {
		c.keys = append(c.keys, k)
	}
	c.n[k]++
}

func (c *counterMap) omap() *omap {
	o := newOmap()
	for _, k := range c.keys {
		o.set(k, c.n[k])
	}
	return o
}

const pyHex = "0123456789abcdef"

func pyString(b []byte, s string) []byte {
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
				b = append(b, pyHex[c>>4], pyHex[c&15])
			} else {
				b = append(b, c)
			}
		}
		i++
	}
	return append(b, '"')
}

// pyDump encodes v. indent0 selects json.dumps(indent=0).
func pyDump(v any, indent0 bool) []byte {
	e := &pyEnc{indent0: indent0}
	e.value(v)
	return e.b
}

type pyEnc struct {
	b       []byte
	indent0 bool
}

func (e *pyEnc) open(c byte) { e.b = append(e.b, c) }

func (e *pyEnc) sep(first bool) {
	if !first {
		e.b = append(e.b, ',')
	}
	if e.indent0 {
		e.b = append(e.b, '\n')
	}
}

func (e *pyEnc) closeC(c byte, n int) {
	if n > 0 && e.indent0 {
		e.b = append(e.b, '\n')
	}
	e.b = append(e.b, c)
}

func (e *pyEnc) list(n int, item func(i int)) {
	e.open('[')
	for i := 0; i < n; i++ {
		e.sep(i == 0)
		item(i)
	}
	e.closeC(']', n)
}

func (e *pyEnc) value(v any) {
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
	case uint64:
		e.b = strconv.AppendUint(e.b, x, 10)
	case float64:
		e.b = append(e.b, glb.PyFloat(x)...)
	case string:
		e.b = pyString(e.b, x)
	case *omap:
		e.open('{')
		for i, k := range x.keys {
			e.sep(i == 0)
			e.b = pyString(e.b, k)
			e.b = append(e.b, ':')
			if e.indent0 {
				e.b = append(e.b, ' ')
			}
			e.value(x.vals[i])
		}
		e.closeC('}', len(x.keys))
	case []any:
		e.list(len(x), func(i int) { e.value(x[i]) })
	case []float64:
		e.list(len(x), func(i int) { e.value(x[i]) })
	case []int:
		e.list(len(x), func(i int) { e.value(x[i]) })
	case []string:
		e.list(len(x), func(i int) { e.value(x[i]) })
	case []uint32:
		e.list(len(x), func(i int) { e.value(x[i]) })
	default:
		panic(fmt.Errorf("pyDump: cannot encode %T", v))
	}
}

// pyRound is Python's round(x, digits) for a float (correctly rounded decimal, ties to even).
func pyRound(x float64, digits int) float64 {
	s := strconv.FormatFloat(x, 'f', digits, 64)
	r, _ := strconv.ParseFloat(s, 64)
	return r
}
