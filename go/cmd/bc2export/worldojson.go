package main

// An order-preserving JSON reader with Python's int / float split, for the world objects tool: the key order of objmat.json, materials.json,
// the GLB extras and the dbx / anim trees drives texture numbering, colour choice and the output key order, and decodePy keeps maps only.
// Values: *omap, []any, int, float64, string, bool, nil.

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

type ojParser struct {
	b   []byte
	pos int
}

func ojParse(b []byte) (v any, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("json: %v", r)
		}
	}()
	p := &ojParser{b: b}
	p.ws()
	v = p.value()
	p.ws()
	if p.pos != len(p.b) {
		panic(fmt.Sprintf("trailing data at %d", p.pos))
	}
	return v, nil
}

func (p *ojParser) ws() {
	for p.pos < len(p.b) {
		switch p.b[p.pos] {
		case ' ', '\t', '\n', '\r':
			p.pos++
		default:
			return
		}
	}
}

func (p *ojParser) value() any {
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
			p.ws()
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
			p.ws()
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
	case c == 't' && strings.HasPrefix(string(p.b[p.pos:min(p.pos+4, len(p.b))]), "true"):
		p.pos += 4
		return true
	case c == 'f' && strings.HasPrefix(string(p.b[p.pos:min(p.pos+5, len(p.b))]), "false"):
		p.pos += 5
		return false
	case c == 'n' && strings.HasPrefix(string(p.b[p.pos:min(p.pos+4, len(p.b))]), "null"):
		p.pos += 4
		return nil
	case c == 'N' && strings.HasPrefix(string(p.b[p.pos:min(p.pos+3, len(p.b))]), "NaN"):
		p.pos += 3
		return math.NaN()
	case c == 'I' && strings.HasPrefix(string(p.b[p.pos:min(p.pos+8, len(p.b))]), "Infinity"):
		p.pos += 8
		return math.Inf(1)
	case c == '-' && strings.HasPrefix(string(p.b[p.pos:min(p.pos+9, len(p.b))]), "-Infinity"):
		p.pos += 9
		return math.Inf(-1)
	default:
		start := p.pos
		isFloat := false
		for p.pos < len(p.b) {
			switch d := p.b[p.pos]; {
			case d >= '0' && d <= '9', d == '-', d == '+':
			case d == '.', d == 'e', d == 'E':
				isFloat = true
			default:
				goto done
			}
			p.pos++
		}
	done:
		s := string(p.b[start:p.pos])
		if s == "" {
			panic(fmt.Sprintf("unexpected %q at %d", c, p.pos))
		}
		if s == "-0" {
			// the Go dbx / anim writers print a float32 -0.0 as "-0"; no integer field holds a negative zero
			return math.Copysign(0, -1)
		}
		if !isFloat {
			if i, err := strconv.ParseInt(s, 10, 64); err == nil {
				return int(i)
			}
		}
		f, err := strconv.ParseFloat(s, 64)
		if err != nil && !math.IsInf(f, 0) {
			panic(fmt.Sprintf("bad number %q", s))
		}
		return f
	}
}

func (p *ojParser) str() string {
	if p.b[p.pos] != '"' {
		panic(fmt.Sprintf("string expected at %d", p.pos))
	}
	p.pos++
	start := p.pos
	for p.pos < len(p.b) && p.b[p.pos] != '"' && p.b[p.pos] != '\\' {
		p.pos++
	}
	if p.b[p.pos] == '"' {
		s := string(p.b[start:p.pos])
		p.pos++
		return s
	}
	var sb strings.Builder
	sb.Write(p.b[start:p.pos])
	for {
		c := p.b[p.pos]
		switch c {
		case '"':
			p.pos++
			return sb.String()
		case '\\':
			p.pos++
			e := p.b[p.pos]
			p.pos++
			switch e {
			case 'n':
				sb.WriteByte('\n')
			case 't':
				sb.WriteByte('\t')
			case 'r':
				sb.WriteByte('\r')
			case 'b':
				sb.WriteByte('\b')
			case 'f':
				sb.WriteByte('\f')
			case '/', '\\', '"':
				sb.WriteByte(e)
			case 'u':
				r := p.hex4()
				if utf16.IsSurrogate(r) && p.pos+1 < len(p.b) && p.b[p.pos] == '\\' && p.b[p.pos+1] == 'u' {
					save := p.pos
					p.pos += 2
					r2 := p.hex4()
					if d := utf16.DecodeRune(r, r2); d != utf8.RuneError {
						r = d
					} else {
						p.pos = save
					}
				}
				sb.WriteRune(r)
			default:
				panic("bad escape")
			}
		default:
			sb.WriteByte(c)
			p.pos++
		}
	}
}

func (p *ojParser) hex4() rune {
	n, err := strconv.ParseUint(string(p.b[p.pos:p.pos+4]), 16, 32)
	if err != nil {
		panic("bad \\u escape")
	}
	p.pos += 4
	return rune(n)
}

// ---- accessors for the parsed trees (a missing key or a type mismatch gives nil / zero, like dict.get)

func ojGet(v any, k string) any {
	if o, ok := v.(*omap); ok && o != nil {
		r, _ := o.get(k)
		return r
	}
	return nil
}

func ojHas(v any, k string) bool {
	if o, ok := v.(*omap); ok && o != nil {
		return o.has(k)
	}
	return false
}

func ojList(v any) []any { l, _ := v.([]any); return l }

func ojStr(v any) string { s, _ := v.(string); return s }

func ojMap(v any) *omap { o, _ := v.(*omap); return o }

// ojTruthy is Python's bool() for the parsed values.
func ojTruthy(v any) bool {
	switch x := v.(type) {
	case nil:
		return false
	case bool:
		return x
	case int:
		return x != 0
	case float64:
		return x != 0
	case string:
		return x != ""
	case []any:
		return len(x) > 0
	case *omap:
		return x != nil && len(x.keys) > 0
	}
	return true
}

func ojInt(v any) int {
	switch x := v.(type) {
	case int:
		return x
	case float64:
		return int(x)
	}
	panic(fmt.Sprintf("int expected, got %T", v))
}

func ojFloats(v any) []float64 {
	l := ojList(v)
	out := make([]float64, len(l))
	for i, x := range l {
		out[i] = pyF(x)
	}
	return out
}
