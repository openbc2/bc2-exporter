package main

// JavaScript-style canonical JSON for the collision pack header (shared/collision/pack.js canonicalJson):
// object keys sorted by UTF-16 code unit, no whitespace, numbers printed as JavaScript prints them.

import (
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"unicode/utf16"
)

// cpUnits compares two strings by UTF-16 code units (JavaScript's default sort / < on strings).
func cpCmp(a, b string) int {
	ascii := true
	for i := 0; i < len(a) && ascii; i++ {
		ascii = a[i] < 0x80
	}
	for i := 0; i < len(b) && ascii; i++ {
		ascii = b[i] < 0x80
	}
	if ascii {
		return strings.Compare(a, b)
	}
	x, y := utf16.Encode([]rune(a)), utf16.Encode([]rune(b))
	for i := 0; i < len(x) && i < len(y); i++ {
		if x[i] != y[i] {
			if x[i] < y[i] {
				return -1
			}
			return 1
		}
	}
	switch {
	case len(x) < len(y):
		return -1
	case len(x) > len(y):
		return 1
	}
	return 0
}

// cpJsNum is Number.prototype.toString for a finite double.
func cpJsNum(v float64) string {
	if v == 0 {
		return "0"
	}
	neg := v < 0
	if neg {
		v = -v
	}
	e := strconv.FormatFloat(v, 'e', -1, 64) // d.ddddde+XX
	mant, expS, _ := strings.Cut(e, "e")
	exp, _ := strconv.Atoi(expS)
	digits := strings.Replace(mant, ".", "", 1)
	k := len(digits)
	n := exp + 1
	var s string
	switch {
	case k <= n && n <= 21:
		s = digits + strings.Repeat("0", n-k)
	case 0 < n && n <= 21:
		s = digits[:n] + "." + digits[n:]
	case -6 < n && n <= 0:
		s = "0." + strings.Repeat("0", -n) + digits
	default:
		ex := n - 1
		sign := "+"
		if ex < 0 {
			sign = "-"
			ex = -ex
		}
		if k == 1 {
			s = digits + "e" + sign + strconv.Itoa(ex)
		} else {
			s = digits[:1] + "." + digits[1:] + "e" + sign + strconv.Itoa(ex)
		}
	}
	if neg {
		s = "-" + s
	}
	return s
}

func cpJsString(b *strings.Builder, s string) {
	b.WriteByte('"')
	for _, r := range s {
		switch {
		case r == '"':
			b.WriteString(`\"`)
		case r == '\\':
			b.WriteString(`\\`)
		case r == '\b':
			b.WriteString(`\b`)
		case r == '\f':
			b.WriteString(`\f`)
		case r == '\n':
			b.WriteString(`\n`)
		case r == '\r':
			b.WriteString(`\r`)
		case r == '\t':
			b.WriteString(`\t`)
		case r < 0x20:
			fmt.Fprintf(b, `\u%04x`, r)
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
}

// cpCanon writes v: nil, bool, string, int, uint32, float64, []any, map[string]any.
func cpCanon(b *strings.Builder, v any) {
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
	case uint32:
		b.WriteString(strconv.FormatUint(uint64(x), 10))
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) {
			panic(cpErr("non-finite number in header"))
		}
		b.WriteString(cpJsNum(x))
	case []any:
		b.WriteByte('[')
		for i, e := range x {
			if i > 0 {
				b.WriteByte(',')
			}
			cpCanon(b, e)
		}
		b.WriteByte(']')
	case map[string]any:
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Slice(keys, func(i, j int) bool { return cpCmp(keys[i], keys[j]) < 0 })
		b.WriteByte('{')
		for i, k := range keys {
			if i > 0 {
				b.WriteByte(',')
			}
			cpJsString(b, k)
			b.WriteByte(':')
			cpCanon(b, x[k])
		}
		b.WriteByte('}')
	default:
		panic(cpErr(fmt.Sprintf("canonical json: unsupported %T", v)))
	}
}

func cpCanonical(v any) string {
	var b strings.Builder
	cpCanon(&b, v)
	return b.String()
}

// cpF32Short is the shortest decimal that round-trips a float32 (as a double): collpack f32Short.
func cpF32Short(x float64) float64 {
	if math.IsNaN(x) || math.IsInf(x, 0) {
		panic(cpErr(fmt.Sprintf("non-finite float %v", x)))
	}
	for p := 1; p <= 9; p++ {
		v, _ := strconv.ParseFloat(strconv.FormatFloat(x, 'e', p-1, 64), 64)
		if float64(float32(v)) == x {
			return v
		}
	}
	return x
}

type cpErr string

func (e cpErr) Error() string { return string(e) }

func cpFail(format string, a ...any) { panic(cpErr(fmt.Sprintf(format, a...))) }
