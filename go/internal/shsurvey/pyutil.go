// Package shsurvey is a Go port of the prototype's tools/shader_survey (sym.py, emu.py, glsl_py.py, drive.py, fam.py,
// ext.py, surface.py): a symbolic and a numeric reader of D3DDisassemble ps_3_0 / vs_3_0 text and the code generator
// that turns a material's pixel shader into GLSL statements. It reproduces the Python text and float output exactly.
package shsurvey

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"bc2export/internal/glb"
)

// The three Python exceptions the callers tell apart (validate_materials.py catches exactly these around the
// execution of generated code; colour_less catches every exception of the interpreter).
var (
	ErrZeroDivision = errors.New("ZeroDivisionError")
	ErrOverflow     = errors.New("OverflowError")
	ErrValue        = errors.New("ValueError")
)

// pyPanic carries a Python exception through the parsing code; API functions recover it into an error.
type pyPanic struct{ err error }

func raise(format string, a ...any) { panic(pyPanic{fmt.Errorf(format, a...)}) }

func raiseErr(err error) { panic(pyPanic{err}) }

// catch runs f and returns the Python exception it raised, if any.
func catch(f func()) (err error) {
	defer func() {
		if r := recover(); r != nil {
			if p, ok := r.(pyPanic); ok {
				err = p.err
				return
			}
			panic(r)
		}
	}()
	f()
	return nil
}

// PyRepr is repr(float).
func PyRepr(f float64) string {
	switch {
	case math.IsNaN(f):
		return "nan"
	case math.IsInf(f, 1):
		return "inf"
	case math.IsInf(f, -1):
		return "-inf"
	}
	return glb.PyFloat(f)
}

// PyG4 is '%.4g' % f.
func PyG4(f float64) string {
	switch {
	case math.IsNaN(f):
		return "nan"
	case math.IsInf(f, 1):
		return "inf"
	case math.IsInf(f, -1):
		return "-inf"
	}
	return strconv.FormatFloat(f, 'g', 4, 64)
}

// PyRound is round(x, digits) for a float.
func PyRound(x float64, digits int) float64 {
	if math.IsNaN(x) || math.IsInf(x, 0) {
		return x
	}
	r, _ := strconv.ParseFloat(strconv.FormatFloat(x, 'f', digits, 64), 64)
	return r
}

// PyMax and PyMin are the two-argument builtins: the first argument wins unless the second compares strictly
// greater (smaller), which matters for nan and signed zeros.
func PyMax(a, b float64) float64 {
	if b > a {
		return b
	}
	return a
}

func PyMin(a, b float64) float64 {
	if b < a {
		return b
	}
	return a
}

// PySum is sum() of a list of floats in CPython 3.12+ (Neumaier compensated summation, start value int 0).
func PySum(xs ...float64) float64 {
	if len(xs) == 0 {
		return 0
	}
	var zero float64
	f := zero + xs[0]
	c := 0.0
	for _, x := range xs[1:] {
		t := f + x
		if math.Abs(f) >= math.Abs(x) {
			c += (f - t) + x
		} else {
			c += (x - t) + f
		}
		f = t
	}
	if c != 0 && !math.IsInf(c, 0) && !math.IsNaN(c) {
		f += c
	}
	return f
}

// PyIsClose is math.isclose(a, b) with the default tolerances.
func PyIsClose(a, b float64) bool {
	if a == b {
		return true
	}
	if math.IsInf(a, 0) || math.IsInf(b, 0) {
		return false
	}
	diff := math.Abs(b - a)
	return diff <= math.Abs(b)*1e-9 || diff <= math.Abs(a)*1e-9
}

// PyFloor is math.floor for the float-to-float uses here (the integer result is exactly representable).
func PyFloor(x float64) float64 {
	if math.IsNaN(x) {
		raiseErr(fmt.Errorf("%w: cannot convert float NaN to integer", ErrValue))
	}
	if math.IsInf(x, 0) {
		raiseErr(fmt.Errorf("%w: cannot convert float infinity to integer", ErrOverflow))
	}
	return math.Floor(x)
}

// PyRoundInt is float(round(x)) (round half to even).
func PyRoundInt(x float64) float64 {
	if math.IsNaN(x) {
		raiseErr(fmt.Errorf("%w: cannot convert float NaN to integer", ErrValue))
	}
	if math.IsInf(x, 0) {
		raiseErr(fmt.Errorf("%w: cannot convert float infinity to integer", ErrOverflow))
	}
	return math.RoundToEven(x)
}

// PyPow is x ** y for floats whose base is not negative (the callers take abs first).
func PyPow(x, y float64) float64 {
	switch {
	case x == 1 || y == 0:
		return 1
	case math.IsNaN(x) || math.IsNaN(y):
		return math.NaN()
	case math.IsInf(y, 0):
		ax := math.Abs(x)
		if ax == 1 {
			return 1
		}
		if (y > 0) == (ax > 1) {
			return math.Abs(y)
		}
		return 0
	case math.IsInf(x, 0):
		if y > 0 {
			return math.Inf(1)
		}
		return 0
	case x == 0:
		if y < 0 {
			raiseErr(fmt.Errorf("%w: zero to a negative power", ErrZeroDivision))
		}
		return 0
	}
	var r float64
	if x > 0 {
		r = pyPowPositive(x, y)
	} else {
		r = math.Pow(x, y) // negative base, integer exponent only (never reached with abs() bases)
	}
	if math.IsInf(r, 0) {
		raiseErr(fmt.Errorf("%w: pow result out of range", ErrOverflow))
	}
	return r
}

// PyCos, PySin: math.cos / math.sin (ValueError for infinities).
func PyCos(x float64) float64 {
	if math.IsInf(x, 0) {
		raiseErr(fmt.Errorf("%w: math domain error", ErrValue))
	}
	return pyCos(x)
}

func PySin(x float64) float64 {
	if math.IsInf(x, 0) {
		raiseErr(fmt.Errorf("%w: math domain error", ErrValue))
	}
	return pySin(x)
}

// PyLog2 is math.log2 (ValueError for x <= 0).
func PyLog2(x float64) float64 {
	if math.IsNaN(x) {
		return x
	}
	if x <= 0 {
		raiseErr(fmt.Errorf("%w: math domain error", ErrValue))
	}
	return pyLog2(x)
}

// PySqrt is math.sqrt.
func PySqrt(x float64) float64 {
	if x < 0 {
		raiseErr(fmt.Errorf("%w: math domain error", ErrValue))
	}
	return math.Sqrt(x)
}

// PyDiv is a / b (ZeroDivisionError for b == 0).
func PyDiv(a, b float64) float64 {
	if b == 0 {
		raiseErr(fmt.Errorf("%w: float division by zero", ErrZeroDivision))
	}
	return a / b
}

// Casefold approximates str.casefold for the material names (ASCII plus the sharp s).
func Casefold(s string) string {
	s = strings.ToLower(s)
	if strings.ContainsRune(s, 'ß') {
		s = strings.ReplaceAll(s, "ß", "ss")
	}
	return s
}

func isPySpace(r rune) bool {
	return unicode.IsSpace(r) || (r >= 0x1c && r <= 0x1f)
}

// pyStrip is str.strip().
func pyStrip(s string) string { return strings.TrimFunc(s, isPySpace) }

// pySplitLines is str.splitlines().
func pySplitLines(s string) []string {
	var out []string
	start := 0
	i := 0
	for i < len(s) {
		r, w := utf8.DecodeRuneInString(s[i:])
		brk := false
		next := i + w
		switch r {
		case '\n', '\v', '\f', 0x1c, 0x1d, 0x1e, 0x85, 0x2028, 0x2029:
			brk = true
		case '\r':
			brk = true
			if next < len(s) && s[next] == '\n' {
				next++
			}
		}
		if brk {
			out = append(out, s[start:i])
			start = next
		}
		i = next
	}
	if start < len(s) {
		out = append(out, s[start:])
	}
	return out
}

func isDigit(c byte) bool { return c >= '0' && c <= '9' }

func isLetter(c byte) bool { return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') }

// pyFloat parses float(text).
func pyFloat(s string) float64 {
	t := pyStrip(s)
	f, err := strconv.ParseFloat(strings.ReplaceAll(t, "_", ""), 64)
	if err != nil {
		var ne *strconv.NumError
		if errors.As(err, &ne) && ne.Err == strconv.ErrRange {
			return f
		}
		raiseErr(fmt.Errorf("%w: could not convert string to float: %q", ErrValue, s))
	}
	return f
}
