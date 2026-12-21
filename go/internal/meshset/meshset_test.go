package meshset

import (
	"bytes"
	"encoding/binary"
	"testing"
)

func TestParseSet(t *testing.T) {
	var b bytes.Buffer
	binary.Write(&b, binary.LittleEndian, uint32(0x2A))
	b.WriteByte(0)
	b.WriteString("Systems/Lod\x00")
	binary.Write(&b, binary.LittleEndian, uint32(1))
	b.Write([]byte{2, 1}) // slots, sets
	b.WriteString("Objects/A_Mesh/3B0BFA0F-FCD8-11DD-86D1-C27E9DEF6DA0\x00")
	b.WriteString("shaders/one\x00shaders/two\x00")
	p, err := ParseSet(b.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if p.LodCount != 1 || p.Lods[0].Slots != 2 || p.Lods[0].Sets[0].Shaders[1] != "shaders/two" {
		t.Fatalf("%+v", p)
	}
}

func TestSubsetNames(t *testing.T) {
	var b bytes.Buffer
	b.Write([]byte{0, 0, 0, 0, 0, 0, 2}) // type, u16, count
	for _, n := range []string{"a|b", "c"} {
		b.WriteString(n + "\x00")
		b.Write(make([]byte, 22)) // palette count (byte 19) is 0
	}
	names, err := SubsetNames(b.Bytes())
	if err != nil || len(names) != 2 || names[0] != "a|b" || names[1] != "c" {
		t.Fatalf("%v %v", names, err)
	}
}
