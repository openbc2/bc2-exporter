package glb

import (
	"bytes"
	"encoding/binary"
	"math"
	"testing"
)

func TestPyFloat(t *testing.T) {
	cases := map[float64]string{
		0: "0.0", 1: "1.0", -2.5: "-2.5", 0.1: "0.1", 100: "100.0", 1e15: "1000000000000000.0", 1e16: "1e+16",
		0.0001: "0.0001", 0.00001: "1e-05", 1.5e-7: "1.5e-07", 123456789.125: "123456789.125",
		float64(float32(0.3)): "0.30000001192092896", 1e22: "1e+22", 5e-324: "5e-324",
	}
	for in, want := range cases {
		if got := PyFloat(in); got != want {
			t.Errorf("PyFloat(%v) = %s, want %s", in, got, want)
		}
	}
	if got := PyFloat(math.Copysign(0, -1)); got != "-0.0" {
		t.Errorf("negative zero: %s", got)
	}
}

func TestString(t *testing.T) {
	got := string(Marshal("a\"b\\c\n\x01é"))
	if got != "\"a\\\"b\\\\c\\n\\u0001é\"" {
		t.Errorf("got %s", got)
	}
}

func TestWriteRead(t *testing.T) {
	g := New(NewObj("game_path", "x"))
	data := make([]byte, 0, 36)
	for _, f := range []float32{0, 0, 0, 1, 0, 0, 0, 1, 0} {
		data = binary.LittleEndian.AppendUint32(data, math.Float32bits(f))
	}
	pos := g.Accessor(data, FLOAT, "VEC3", 3, []float64{0, 0, 0}, []float64{1, 1, 0}, ARRAY_BUFFER)
	idx := g.Accessor([]byte{0, 0, 1, 0, 2, 0}, USHORT, "SCALAR", 3, nil, nil, ELEMENT_ARRAY_BUFFER)
	m := g.Mesh("m", []any{NewObj("attributes", NewObj("POSITION", pos), "indices", idx, "mode", 4)})
	n := g.Node("n", m, nil, nil, nil)
	g.Scene([]int{n})
	out := g.Bytes()
	if len(out)%4 != 0 {
		t.Fatal("not aligned")
	}
	doc, bin, err := Read(out)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(bin[:36], data) {
		t.Error("BIN differs")
	}
	root := doc.(map[string]any)
	if root["asset"].(map[string]any)["generator"] != Generator {
		t.Error("generator")
	}
	acc := root["accessors"].([]any)[1].(map[string]any)
	if acc["count"].(float64) != 3 || acc["componentType"].(float64) != USHORT {
		t.Errorf("accessor %v", acc)
	}
	if bv := root["bufferViews"].([]any)[1].(map[string]any); bv["byteOffset"].(float64) != 36 {
		t.Errorf("view %v", bv)
	}
	// no meshes: empty arrays are dropped
	e := New(nil)
	e.Scene(nil)
	if bytes.Contains(e.Bytes(), []byte("bufferViews")) {
		t.Error("empty array kept")
	}
}
