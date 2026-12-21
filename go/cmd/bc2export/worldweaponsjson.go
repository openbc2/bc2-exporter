package main

// Ordered JSON reader for the weapons tool: objects keep their key order (*omap), integers stay int, anything with a fraction or an
// exponent is a float64 (what Python's json.loads gives), and the weapons.json writer (compact, ensure_ascii like json.dumps).

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

type wwParser struct {
	b   []byte
	pos int
}

func parseOrdered(b []byte) (v any, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("json: %v", r)
		}
	}()
	p := &wwParser{b: b}
	v = p.value()
	p.ws()
	if p.pos != len(p.b) {
		panic(fmt.Sprintf("trailing data at %d", p.pos))
	}
	return v, nil
}

func (p *wwParser) ws() {
	for p.pos < len(p.b) && (p.b[p.pos] == ' ' || p.b[p.pos] == '\n' || p.b[p.pos] == '\r' || p.b[p.pos] == '\t') {
		p.pos++
	}
}

func (p *wwParser) value() any {
	p.ws()
	if p.pos >= len(p.b) {
		panic("unexpected end")
	}
	switch c := p.b[p.pos]; {
	case c == '{':
		p.pos++
		o := newOmap()
		p.ws()
		if p.b[p.pos] == '}' {
			p.pos++
			return o
		}
		for {
			p.ws()
			k := p.str()
			p.ws()
			if p.b[p.pos] != ':' {
				panic(fmt.Sprintf("':' expected at %d", p.pos))
			}
			p.pos++
			o.set(k, p.value())
			p.ws()
			if p.b[p.pos] == ',' {
				p.pos++
				continue
			}
			if p.b[p.pos] == '}' {
				p.pos++
				return o
			}
			panic(fmt.Sprintf("',' or '}' expected at %d", p.pos))
		}
	case c == '[':
		p.pos++
		l := []any{}
		p.ws()
		if p.b[p.pos] == ']' {
			p.pos++
			return l
		}
		for {
			l = append(l, p.value())
			p.ws()
			if p.b[p.pos] == ',' {
				p.pos++
				continue
			}
			if p.b[p.pos] == ']' {
				p.pos++
				return l
			}
			panic(fmt.Sprintf("',' or ']' expected at %d", p.pos))
		}
	case c == '"':
		return p.str()
	case strings.HasPrefix(string(p.b[p.pos:min(p.pos+4, len(p.b))]), "true"):
		p.pos += 4
		return true
	case strings.HasPrefix(string(p.b[p.pos:min(p.pos+5, len(p.b))]), "false"):
		p.pos += 5
		return false
	case strings.HasPrefix(string(p.b[p.pos:min(p.pos+4, len(p.b))]), "null"):
		p.pos += 4
		return nil
	}
	start := p.pos
	for p.pos < len(p.b) && strings.IndexByte("+-0123456789.eE", p.b[p.pos]) >= 0 {
		p.pos++
	}
	s := string(p.b[start:p.pos])
	if s == "" {
		panic(fmt.Sprintf("unexpected %q at %d", p.b[start], start))
	}
	if strings.ContainsAny(s, ".eE") {
		f, err := strconv.ParseFloat(s, 64)
		if err != nil {
			panic(err)
		}
		return f
	}
	i, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		f, _ := strconv.ParseFloat(s, 64)
		return f
	}
	return int(i)
}

func (p *wwParser) str() string {
	start := p.pos
	if p.b[p.pos] != '"' {
		panic(fmt.Sprintf("string expected at %d", p.pos))
	}
	p.pos++
	for p.b[p.pos] != '"' {
		if p.b[p.pos] == '\\' {
			p.pos++
		}
		p.pos++
	}
	p.pos++
	var s string
	if err := json.Unmarshal(p.b[start:p.pos], &s); err != nil {
		panic(err)
	}
	return s
}

// ---- accessors on parsed values (a missing key is nil, as dict.get)

func oGet(v any, key string) any {
	if o, ok := v.(*omap); ok {
		x, _ := o.get(key)
		return x
	}
	return nil
}

func oPath(v any, keys ...any) any {
	for _, k := range keys {
		switch x := k.(type) {
		case string:
			v = oGet(v, x)
		case int:
			l, _ := v.([]any)
			if x < 0 || x >= len(l) {
				return nil
			}
			v = l[x]
		}
	}
	return v
}

func oFloat(v any) float64 {
	switch x := v.(type) {
	case int:
		return float64(x)
	case float64:
		return x
	}
	panic(fmt.Sprintf("number expected, got %T", v))
}

func oInt(v any) int {
	switch x := v.(type) {
	case int:
		return x
	case float64:
		return int(x)
	}
	panic(fmt.Sprintf("integer expected, got %T", v))
}

func oFloats(v any) []float64 {
	l, _ := v.([]any)
	out := make([]float64, len(l))
	for i, e := range l {
		out[i] = oFloat(e)
	}
	return out
}

func oStr(v any) string { s, _ := v.(string); return s }

// weaponsJSONDump is json.dumps(v, separators=(",", ":")) with the default ensure_ascii=True.
func weaponsJSONDump(v any) []byte {
	raw := pyDump(v, false)
	out := make([]byte, 0, len(raw))
	for _, r := range string(raw) {
		switch {
		case r < 0x80:
			out = append(out, byte(r))
		case r > 0xffff:
			r -= 0x10000
			out = append(out, fmt.Sprintf(`\u%04x\u%04x`, 0xd800+(r>>10), 0xdc00+(r&0x3ff))...)
		default:
			out = append(out, fmt.Sprintf(`\u%04x`, r)...)
		}
	}
	return out
}
