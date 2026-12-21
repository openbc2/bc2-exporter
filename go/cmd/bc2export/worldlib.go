package main

// Helpers of the world tools that read the step-1 dbx JSON the way the prototype's Python does (dynamic values with Python's int / float
// distinction) and write JSON like json.dumps(indent=1).

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf8"

	"bc2export/internal/glb"
)

// feWorldMarkers: the file each export step the world tools read writes last (dbx, level, terrain, textures, materials, meshes, anim).
var feWorldMarkers = []string{"_status/closure.json", "level.json", "terrain/terrain.json", "textures/index.json", "materials.json", "meshes/vertex_layouts.json", "anim/index.json"}

// feTreeMissing names the first marker an export tree lacks ("" = all there). The caller's --fe says the tree is finished
// (player: the step needs fe-<map>); this only catches a tree made by a shorter chain (nam_mp_002cq) or a missing one.
func feTreeMissing(dir string, markers []string) string {
	for _, m := range markers {
		if _, err := os.Stat(filepath.Join(dir, filepath.FromSlash(m))); err != nil {
			return m
		}
	}
	return ""
}

// ensureExport runs the dbx and level steps (and optionally the terrain step) into the scratch export folder once; with a reused
// tree (c.fe) it returns that tree and runs nothing.
func (c *worldCtx) ensureExport(terrain bool) (string, error) {
	if c.fe != "" {
		return c.fe, nil
	}
	exp := filepath.Join(c.tmp, "export")
	if !c.haveDbx {
		if err := runExport(c.game, c.mapName, exp, 0); err != nil {
			return "", err
		}
		if err := runLevel(c.game, c.mapName, exp); err != nil {
			return "", err
		}
		c.haveDbx = true
	}
	if terrain && !c.haveTerrain {
		if err := runTerrain(c.game, c.mapName, exp); err != nil {
			return "", err
		}
		c.haveTerrain = true
	}
	return exp, nil
}

// ---- JSON as Python reads it: ints stay ints, anything with a fraction or exponent is a float.

func decodePy(b []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, err
	}
	return pyNumbers(v), nil
}

func pyNumbers(v any) any {
	switch x := v.(type) {
	case json.Number:
		s := string(x)
		if strings.ContainsAny(s, ".eE") {
			f, _ := strconv.ParseFloat(s, 64)
			return f
		}
		i, err := strconv.ParseInt(s, 10, 64)
		if err != nil {
			f, _ := strconv.ParseFloat(s, 64)
			return f
		}
		return int(i)
	case []any:
		for i := range x {
			x[i] = pyNumbers(x[i])
		}
	case map[string]any:
		for k := range x {
			x[k] = pyNumbers(x[k])
		}
	}
	return v
}

func readPyJSON(path string) (any, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return decodePy(b)
}

func asMap(v any) map[string]any { m, _ := v.(map[string]any); return m }
func wlList(v any) []any         { l, _ := v.([]any); return l }
func asStr(v any) string         { s, _ := v.(string); return s }

func truthy(v any) bool {
	switch x := v.(type) {
	case nil:
		return false
	case int:
		return x != 0
	case float64:
		return x != 0
	case string:
		return x != ""
	case []any:
		return len(x) > 0
	case map[string]any:
		return len(x) > 0
	case *glb.Obj:
		return x != nil && x.Len() > 0
	}
	return true
}

func pyF(v any) float64 {
	switch x := v.(type) {
	case int:
		return float64(x)
	case float64:
		return x
	}
	panic(fmt.Sprintf("number expected, got %T", v))
}

// pyMul is Python's a * b for int and float.
func pyMul(a, b any) any {
	ai, aok := a.(int)
	bi, bok := b.(int)
	if aok && bok {
		return ai * bi
	}
	return pyF(a) * pyF(b)
}

// pyStr is str(v) for what the dbx fields hold.
func pyStr(v any) string {
	switch x := v.(type) {
	case nil:
		return "None"
	case string:
		return x
	case int:
		return strconv.Itoa(x)
	case float64:
		return glb.PyFloat(x)
	}
	return fmt.Sprint(v)
}

// ---- the effects' field reader (build_effects.py: scalar, fields, instances)

type fdict = map[string]any

type wdinst struct {
	kind string
	f    fdict
}

type dtable struct {
	order []string
	m     map[string]*wdinst
}

func (t *dtable) each(f func(guid string, in *wdinst)) {
	for _, g := range t.order {
		f(g, t.m[g])
	}
}

func (t *dtable) get(ref string) *wdinst {
	in, ok := t.m[strings.ToLower(ref)]
	if !ok {
		panic(fmt.Sprintf("KeyError: %s", ref))
	}
	return in
}

const unsetFloat = -431602080.0

func dbxScalar(node map[string]any) any {
	if f32, ok := node["float32"]; ok {
		var values []any
		for _, v := range wlList(f32) {
			switch x := v.(type) {
			case int:
				// the Go dbx step writes a whole float32 without ".0"; Python's file has a float there
				if math.Abs(float64(x)-unsetFloat) > 1 {
					values = append(values, float64(x))
				}
			case float64:
				if math.Abs(x-unsetFloat) > 1 {
					values = append(values, v)
				}
			}
		}
		if cnt, ok := node["count"].(int); ok && cnt == 1 {
			whole := wlList(node["int32"])[0].(int)
			if whole != 0 && (len(values) == 0 || math.Abs(pyF(values[0])) < 1e-30) {
				return whole
			}
			if len(values) > 0 {
				return values[0]
			}
			return 0
		}
		if values == nil {
			values = []any{}
		}
		return values
	}
	if h, ok := node["bytes_hex"].(string); ok {
		n, err := strconv.ParseInt(h, 16, 64)
		if err != nil {
			panic(err)
		}
		return int(n)
	}
	if a := asMap(node["attrs"]); a != nil {
		if r, ok := a["ref"]; ok {
			return r
		}
	}
	if t, ok := node["text"]; ok {
		return t
	}
	return ""
}

func dbxFields(inst map[string]any) fdict {
	out := fdict{}
	for _, ch := range wlList(inst["children"]) {
		child := ch.(map[string]any)
		name, _ := asMap(child["attrs"])["name"].(string)
		switch {
		case child["tag"] == "array":
			items := []any{}
			for _, it := range wlList(child["children"]) {
				items = append(items, asMap(asMap(it)["attrs"])["ref"])
			}
			out[name] = items
		case child["tag"] == "complex" && len(wlList(child["children"])) > 0:
			out[name] = dbxFields(child)
		default:
			out[name] = dbxScalar(child)
		}
	}
	return out
}

func dbxTree(doc any) []any {
	t := asMap(doc)["tree"]
	if l, ok := t.([]any); ok {
		return l
	}
	return []any{t}
}

func (c *worldCtx) dbxDoc(exp, gamePath string) (any, error) {
	if c.dbxCache == nil {
		c.dbxCache = map[string]any{}
	}
	p := filepath.Join(exp, "dbx", filepath.FromSlash(gamePath)+".dbx.json")
	key := strings.ToLower(p)
	if d, ok := c.dbxCache[key]; ok {
		return d, nil
	}
	b, err := readFoldFile(exp, "dbx/"+gamePath+".dbx.json")
	var d any
	if err == nil {
		d, err = decodePy(b)
	}
	if err != nil {
		return nil, fmt.Errorf("%s: %w", gamePath, err)
	}
	c.dbxCache[key] = d
	return d, nil
}

// dbxInstances is instances(export, game_path).
func (c *worldCtx) dbxInstances(exp, gamePath string) *dtable {
	doc, err := c.dbxDoc(exp, gamePath)
	if err != nil {
		panic(err)
	}
	t := &dtable{m: map[string]*wdinst{}}
	for _, root := range dbxTree(doc) {
		for _, ch := range wlList(asMap(root)["children"]) {
			child := ch.(map[string]any)
			if child["tag"] != "instance" {
				continue
			}
			a := asMap(child["attrs"])
			guid := strings.ToLower(a["guid"].(string))
			typ := a["type"].(string)
			if _, ok := t.m[guid]; !ok {
				t.order = append(t.order, guid)
			}
			t.m[guid] = &wdinst{kind: typ[strings.LastIndex(typ, ".")+1:], f: dbxFields(child)}
		}
	}
	return t
}

// ---- json.dumps(indent=1) of ordered objects

func wlDump(v any) []byte { return wlDumpAt(nil, v, 0) }

func wlDumpAt(b []byte, v any, level int) []byte {
	nl := func(l int) []byte { return append([]byte{'\n'}, bytes.Repeat([]byte{' '}, l)...) }
	switch x := v.(type) {
	case nil:
		return append(b, "null"...)
	case bool:
		if x {
			return append(b, "true"...)
		}
		return append(b, "false"...)
	case int:
		return strconv.AppendInt(b, int64(x), 10)
	case float64:
		switch {
		case math.IsNaN(x):
			return append(b, "NaN"...)
		case math.IsInf(x, 1):
			return append(b, "Infinity"...)
		case math.IsInf(x, -1):
			return append(b, "-Infinity"...)
		}
		return append(b, glb.PyFloat(x)...)
	case string:
		return wlASCII(b, x)
	case []string:
		l := make([]any, len(x))
		for i, s := range x {
			l[i] = s
		}
		return wlDumpAt(b, l, level)
	case []float64:
		l := make([]any, len(x))
		for i, s := range x {
			l[i] = s
		}
		return wlDumpAt(b, l, level)
	case []any:
		if len(x) == 0 {
			return append(b, "[]"...)
		}
		b = append(b, '[')
		for i, e := range x {
			if i > 0 {
				b = append(b, ',')
			}
			b = append(b, nl(level+1)...)
			b = wlDumpAt(b, e, level+1)
		}
		b = append(b, nl(level)...)
		return append(b, ']')
	case *glb.Obj:
		if x.Len() == 0 {
			return append(b, "{}"...)
		}
		b = append(b, '{')
		for i, kv := range x.KVs {
			if i > 0 {
				b = append(b, ',')
			}
			b = append(b, nl(level+1)...)
			b = wlASCII(b, kv.K)
			b = append(b, ": "...)
			b = wlDumpAt(b, kv.V, level+1)
		}
		b = append(b, nl(level)...)
		return append(b, '}')
	}
	panic(fmt.Sprintf("pyDump: cannot encode %T", v))
}

func wlASCII(b []byte, s string) []byte {
	b = append(b, '"')
	for i := 0; i < len(s); {
		r, w := utf8.DecodeRuneInString(s[i:])
		i += w
		switch {
		case r == '"':
			b = append(b, `\"`...)
		case r == '\\':
			b = append(b, `\\`...)
		case r == '\n':
			b = append(b, `\n`...)
		case r == '\r':
			b = append(b, `\r`...)
		case r == '\t':
			b = append(b, `\t`...)
		case r == '\b':
			b = append(b, `\b`...)
		case r == '\f':
			b = append(b, `\f`...)
		case r < 0x20 || r > 0x7e && r != 0x7f:
			if r > 0xffff {
				r -= 0x10000
				b = append(b, fmt.Sprintf(`\u%04x\u%04x`, 0xd800+(r>>10), 0xdc00+(r&0x3ff))...)
			} else {
				b = append(b, fmt.Sprintf(`\u%04x`, r)...)
			}
		default:
			b = append(b, byte(r))
		}
	}
	return append(b, '"')
}
