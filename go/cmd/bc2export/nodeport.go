package main

// Node-tool port (w159): the three data tools the Rust game still needs, ported from the earlier browser prototype scripts (conquest,
// build-ladders.js, build-pane-crosswalk.js) so that building the game data needs no Node and no JS repo. Subcommands: conquest, ladders,
// pane-crosswalk (player steps of the same names). This file holds what the three share: the JS number helpers, the JSON writer that prints
// like JSON.stringify, the per-map table and the flag / error plumbing. Output is meant to equal the JS files byte for byte.

import (
	"crypto/sha256"
	"encoding/hex"
	"flag"
	"fmt"
	"math"
	"math/big"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

func init() {
	registerPort("conquest", runConquest)
	registerPort("ladders", runLadders)
	registerPort("pane-crosswalk", runPaneCrosswalk)
}

// npMap: what the tools know of one map (shared/maps.js bounds, scripts/lib/map-sources.js level). Only Arica so far: the other maps
// need their bounds (and Oasis its baseBoxes) copied from the JS tables when their steps are wanted.
type npMap struct {
	level  string
	bounds [4]float64 // minX, maxX, minZ, maxZ (shared/maps.js arica bounds: the verified release area)
}

var npMaps = map[string]npMap{
	"arica": {level: "MP_006CQ", bounds: [4]float64{148, 182, 96, 130}},
}

// ---- JS number helpers -------------------------------------------------------------------------------------------------------

// npRound is Math.round: halves go up (-2.5 -> -2).
func npRound(x float64) float64 {
	f := math.Floor(x)
	if x-f >= 0.5 {
		return f + 1
	}
	return f
}

func npR3(v float64) float64 { return npRound(v*1000) / 1000 }
func npR6(v float64) float64 { return npRound(v*1e6) / 1e6 }

// npR4 is `Number(v.toFixed(4)) + 0`: toFixed rounds the exact binary value, a tie goes to the larger n (so half up on |v|).
func npR4(v float64) float64 {
	if v == 0 || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	a := math.Abs(v)
	r := new(big.Rat).SetFloat64(a)
	r.Mul(r, big.NewRat(10000, 1))
	r.Add(r, big.NewRat(1, 2))
	n := new(big.Int).Div(r.Num(), r.Denom()) // floor for a positive rational
	out := new(big.Float).SetInt(n)
	f, _ := out.Float64()
	f /= 10000
	if v < 0 && f != 0 {
		f = -f
	}
	return f
}

// jsHypot is V8's Math.hypot (Kahan summation of (|x| / max)^2, times max); math.Hypot rounds differently in the last bit.
// The float64() conversions keep an arm64 build from fusing the multiply-add.
func jsHypot(v ...float64) float64 {
	max := 0.0
	for _, x := range v {
		if math.IsInf(x, 0) {
			return math.Inf(1)
		}
		if a := math.Abs(x); a > max {
			max = a
		}
	}
	if max == 0 {
		return 0
	}
	sum, comp := 0.0, 0.0
	for _, x := range v {
		n := math.Abs(x) / max
		summand := float64(n*n) - comp
		prelim := sum + summand
		comp = (prelim - sum) - summand
		sum = prelim
	}
	return math.Sqrt(sum) * max
}

// ---- JSON writer (JSON.stringify order and number format) ----------------------------------------------------------------------

type npField struct {
	k string
	v any
}
type npObj []npField
type npArr []any

func npNums(v ...float64) npArr {
	a := make(npArr, len(v))
	for i, x := range v {
		a[i] = x
	}
	return a
}

// npWrite prints v like JSON.stringify(v) (pretty = false) or JSON.stringify(v, null, 1) (pretty = true). Values: nil, bool, string, int,
// float64 (NaN / Inf print null like JS), npObj, npArr.
func npWrite(b *strings.Builder, v any, pretty bool, depth int) {
	nl := func(d int) {
		if pretty {
			b.WriteByte('\n')
			b.WriteString(strings.Repeat(" ", d))
		}
	}
	switch x := v.(type) {
	case nil:
		b.WriteString("null")
	case bool:
		b.WriteString(strconv.FormatBool(x))
	case string:
		cpJsString(b, x)
	case int:
		b.WriteString(strconv.Itoa(x))
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) { // JSON.stringify prints null
			b.WriteString("null")
			return
		}
		b.WriteString(cpJsNum(x))
	case npArr:
		if len(x) == 0 {
			b.WriteString("[]")
			return
		}
		b.WriteByte('[')
		for i, e := range x {
			if i > 0 {
				b.WriteByte(',')
			}
			nl(depth + 1)
			npWrite(b, e, pretty, depth+1)
		}
		nl(depth)
		b.WriteByte(']')
	case npObj:
		if len(x) == 0 {
			b.WriteString("{}")
			return
		}
		b.WriteByte('{')
		for i, f := range x {
			if i > 0 {
				b.WriteByte(',')
			}
			nl(depth + 1)
			cpJsString(b, f.k)
			b.WriteByte(':')
			if pretty {
				b.WriteByte(' ')
			}
			npWrite(b, f.v, pretty, depth+1)
		}
		nl(depth)
		b.WriteByte('}')
	default:
		cpFail("npWrite: unsupported %T", v)
	}
}

func npJSON(v any, pretty bool) string {
	var b strings.Builder
	npWrite(&b, v, pretty, 0)
	return b.String()
}

// ---- plumbing ---------------------------------------------------------------------------------------------------------------------

// npSafe runs f and turns any panic (cpFail, or a runtime error on a corrupt input file) into an error: the tools never crash on file contents.
func npSafe(f func()) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("%v", r)
		}
	}()
	f()
	return nil
}

func npSha(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

type npFlags struct {
	mapID, out, in, fe string
	m                  npMap
}

// npParse reads --map / --out / --in / --fe of a tool: inputs come from --in (default --out), the result goes to --out.
func npParse(name string, args []string) (*npFlags, error) {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	mapName := fs.String("map", "arica", "map id (arica)")
	out := fs.String("out", "", "data root; writes <out>/<map>/"+name+".json")
	in := fs.String("in", "", "data root of the inputs (default --out)")
	fe := fs.String("fe", "", "export tree root (default <in>/fe/<map>)")
	if err := fs.Parse(args); err != nil {
		return nil, err
	}
	if *out == "" {
		return nil, fmt.Errorf("%s: --out <data root> is required", name)
	}
	m, ok := npMaps[*mapName]
	if !ok {
		return nil, fmt.Errorf("%s: map %q is not ported yet (npMaps in nodeport.go)", name, *mapName)
	}
	f := &npFlags{mapID: *mapName, out: *out, in: *in, fe: *fe, m: m}
	if f.in == "" {
		f.in = f.out
	}
	if f.fe == "" {
		f.fe = filepath.Join(f.in, "fe", f.mapID)
	}
	return f, nil
}

// npWriteFile writes <out>/<map>/<name> through a temp file (the JS tools write atomically too).
func npWriteFile(f *npFlags, name, text string) error {
	dir := filepath.Join(f.out, f.mapID)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	path := filepath.Join(dir, name)
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(text), 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}
