package shsurvey

import (
	"compress/gzip"
	"encoding/json"
	"errors"
	"math"
	"os"
	"strconv"
	"testing"
)

// The C runtime behind CPython's math.sin / cos / log2 / pow (UCRT on Windows) is not correctly rounded for every
// argument; pymath.go is. The test records how often the two differ and fails only above generous limits.
func TestPyMathAgainstPython(t *testing.T) {
	f, err := os.Open("testdata/mt.json.gz")
	if err != nil {
		t.Skip("no fixture")
	}
	defer f.Close()
	zr, _ := gzip.NewReader(f)
	var rows [][]any
	if err := json.NewDecoder(zr).Decode(&rows); err != nil {
		t.Fatal(err)
	}
	hx := func(v any) float64 { f, _ := strconv.ParseFloat(v.(string), 64); return f }
	var bad [5]int
	for _, r := range rows {
		a, bb, c := hx(r[0]), hx(r[1]), hx(r[2])
		chk := func(k int, got, want float64) {
			if math.Float64bits(got) != math.Float64bits(want) {
				bad[k]++
			}
		}
		chk(0, pyCos(a), hx(r[3]))
		chk(1, pySin(a), hx(r[4]))
		chk(2, pyLog2(bb), hx(r[5]))
		chk(3, pyPowPositive(2, c), hx(r[6]))
		chk(4, pyPowPositive(math.Abs(a), c), hx(r[7]))
	}
	t.Logf("%d rows, last-ulp differences from CPython (cos, sin, log2, exp2, pow): %v", len(rows), bad)
	limits := [5]int{len(rows) / 15, len(rows) / 15, len(rows) / 200, len(rows) / 200, len(rows) / 200}
	for i, n := range bad {
		if n > limits[i] {
			t.Errorf("function %d: %d differences", i, n)
		}
	}
}

func TestPyExceptions(t *testing.T) {
	cases := []struct {
		name string
		f    func()
		want error
	}{
		{"0**-1", func() { PyPow(0, -1) }, ErrZeroDivision},
		{"2**5000", func() { PyPow(2, 5000) }, ErrOverflow},
		{"log2(0)", func() { PyLog2(0) }, ErrValue},
		{"sqrt(-1)", func() { PySqrt(-1) }, ErrValue},
		{"cos(inf)", func() { PyCos(math.Inf(1)) }, ErrValue},
		{"floor(nan)", func() { PyFloor(math.NaN()) }, ErrValue},
		{"1/0", func() { PyDiv(1, 0) }, ErrZeroDivision},
	}
	for _, c := range cases {
		err := catch(c.f)
		if !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", c.name, err, c.want)
		}
	}
	if PyPow(0, 0) != 1 || PyPow(0, 2) != 0 || PyPow(2, 10) != 1024 || PyPow(4, 0.5) != 2 {
		t.Error("pow special values")
	}
	if !math.IsInf(PyPow(2, math.Inf(1)), 1) || PyPow(2, math.Inf(-1)) != 0 || PyPow(0.5, math.Inf(1)) != 0 {
		t.Error("pow infinite exponent")
	}
}

func TestEval(t *testing.T) {
	env := PythonHelpers(func(register int, u, v float64) [4]float64 { return [4]float64{u, v, float64(register), 1} })
	env["s8"] = &Vec{X: 0.25, Y: 0.5}
	env["uT3"] = 3
	cases := map[string]float64{
		"(-0.5)*s8.x+1e-05":                   -0.5*0.25 + 1e-05,
		"max(abs((-2.0)),clamp(5.0,0.0,1.0))": 2,
		"mix(0.0,10.0,0.25)":                  2.5,
		"tx(uT3,s8.x,s8.y).z":                 3,
		"rcp(0.0)":                            math.Inf(1),
		"dpow((-4.0),0.5)":                    2,
		"cmp((-1.0),1.0,2.0)":                 2,
		"slt(1.0,2.0)+sge(1.0,2.0)":           1,
		"(1.0+2.0)*(3.0-4.0)":                 -3,
		"exp2(3.0)+log2(8.0)":                 11,
		"fract(2.75)":                         0.75,
		"-(-1.0)":                             1,
	}
	for text, want := range cases {
		got, err := EvalFloat(text, env)
		if err != nil || got != want {
			t.Errorf("%s = %v (%v), want %v", text, got, err, want)
		}
	}
	if _, err := EvalFloat("1.0/0.0", env); !errors.Is(err, ErrZeroDivision) {
		t.Errorf("1/0: %v", err)
	}
	if err := Execute([]string{"float a = 2.0;", "vec4 b = tx(uT3,a,(a*2.0));", "float c = (b.y+a);"}, env); err != nil {
		t.Fatal(err)
	}
	if env["c"].(float64) != 6 {
		t.Errorf("c = %v", env["c"])
	}
}
