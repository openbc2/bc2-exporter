package dbx

import (
	"encoding/binary"
	"encoding/json"
	"math"
	"testing"
)

// build makes a tiny binary DBX: strings table + tree bytes.
func build(strs []string, tree []byte) []byte {
	var table []byte
	offs := make([]uint32, len(strs))
	for i, s := range strs {
		offs[i] = uint32(len(table))
		table = append(table, s...)
		table = append(table, 0)
	}
	treeOff := 24 + 4*len(strs) + len(table)
	b := make([]byte, 24, treeOff+len(tree))
	copy(b, "{binary}")
	binary.BigEndian.PutUint32(b[8:], uint32(treeOff))
	binary.BigEndian.PutUint32(b[16:], uint32(treeOff-24))
	binary.BigEndian.PutUint32(b[20:], uint32(len(strs)))
	for _, o := range offs {
		b = binary.BigEndian.AppendUint32(b, o)
	}
	b = append(b, table...)
	return append(b, tree...)
}

func sample() []byte {
	// strings: 0 "", 1 partition, 2 instance, 3 name, 4 Pos, 5 Flags, 6 ref, 7 Levels/X/Y, 8 Text, 9 hello \xe9, 10 Raw2, 11 id
	strs := []string{"", "partition", "instance", "name", "Pos", "Flags", "ref", "Levels/Foo/Bar", "Text", "h\"i\xe9", "Short", "Quad"}
	var t []byte
	t = append(t, 1, 0xA0, 0)             // <partition> element, 0 attrs, pad byte
	t = append(t, 2, 0xA2, 3, 7, 6, 7, 0) // <instance name=Levels/Foo/Bar ref=Levels/Foo/Bar>
	t = append(t, 4, 0x70, 2, 4)          // Pos: raw count 2 width 4
	t = binary.BigEndian.AppendUint32(t, math.Float32bits(1.5))
	t = binary.BigEndian.AppendUint32(t, math.Float32bits(float32(math.Inf(-1))))
	t = append(t, 10, 0x70, 2, 2, 0xff, 0xfe, 0, 7) // Short: int16 -2, 7
	t = append(t, 5, 0x60, 3, 1, 0, 1)              // Flags: bytes
	t = append(t, 8, 0x20, 9)                       // Text
	t = append(t, 0)                                // close instance
	t = append(t, 0)                                // close partition
	return build(strs, t)
}

func TestParseAndJSON(t *testing.T) {
	root, err := Parse(sample())
	if err != nil {
		t.Fatal(err)
	}
	if len(root.Children) != 1 || root.Children[0].Tag != "partition" {
		t.Fatalf("bad root %+v", root.Children)
	}
	inst := root.Children[0].Children[0]
	if v, _ := inst.Attr("ref"); v != "Levels/Foo/Bar" || len(inst.Children) != 4 {
		t.Fatalf("instance %+v", inst)
	}
	if refs := References(root); len(refs) != 1 || refs[0] != "levels/foo" {
		t.Fatalf("refs %v", refs)
	}
	js := AppendJSON(nil, root, "Levels/Foo.dbx", "a/b.fbrb")
	var got struct {
		GamePath string           `json:"game_path"`
		Tree     []map[string]any `json:"tree"`
	}
	if err := json.Unmarshal(js, &got); err != nil {
		t.Fatalf("invalid JSON: %v\n%s", err, js)
	}
	kids := got.Tree[0]["children"].([]any)[0].(map[string]any)["children"].([]any)
	pos := kids[0].(map[string]any)
	if pos["be_hex"] != "3fc00000ff800000" {
		t.Fatalf("be_hex %v", pos["be_hex"])
	}
	f := pos["float32"].([]any)
	if f[0].(float64) != 1.5 || f[1] != "-Inf" {
		t.Fatalf("float32 %v", f)
	}
	if i := pos["int32"].([]any); i[0].(float64) != 0x3fc00000 || i[1].(float64) != -8388608 {
		t.Fatalf("int32 %v", i)
	}
	if i := kids[1].(map[string]any)["int16"].([]any); i[0].(float64) != -2 || i[1].(float64) != 7 {
		t.Fatalf("int16 %v", i)
	}
	if kids[2].(map[string]any)["bytes_hex"] != "010001" {
		t.Fatalf("bytes %v", kids[2])
	}
	if kids[3].(map[string]any)["text"] != "h\"ié" {
		t.Fatalf("text %q", kids[3].(map[string]any)["text"])
	}
}

func TestFloatClean(t *testing.T) {
	// 0.1f32 is 0.100000001490116...; clean_float keeps 9 significant digits.
	n := &Node{Tag: "x", Kind: KindRaw, Count: 1, Width: 4}
	n.Raw = binary.BigEndian.AppendUint32(nil, math.Float32bits(0.1))
	js := string(appendNode(nil, n))
	want := `{"tag":"x","count":1,"width":4,"be_hex":"3dcccccd","float32":[0.100000001],"int32":[1036831949]}`
	if js != want {
		t.Fatalf("got %s want %s", js, want)
	}
}

func TestErrors(t *testing.T) {
	if _, err := Parse([]byte("nope")); err == nil {
		t.Fatal("expected error")
	}
	d := sample()
	if _, err := Parse(d[:len(d)-9]); err == nil {
		t.Fatal("expected error on truncated tree")
	}
	// unknown kind 3
	bad := build([]string{"", "a"}, []byte{1, 0x30})
	if _, err := Parse(bad); err == nil {
		t.Fatal("expected unknown kind error")
	}
}
