package itexture

import (
	"encoding/binary"
	"testing"
)

func header(format uint32, w, h int, sizes ...int) []byte {
	b := make([]byte, HeaderSize)
	binary.LittleEndian.PutUint32(b[0:], 3)
	binary.LittleEndian.PutUint32(b[8:], format)
	binary.LittleEndian.PutUint32(b[16:], uint32(w))
	binary.LittleEndian.PutUint32(b[20:], uint32(h))
	binary.LittleEndian.PutUint32(b[28:], uint32(len(sizes)))
	for i, s := range sizes {
		binary.LittleEndian.PutUint32(b[0x20+4*i:], uint32(s))
	}
	return b
}

func TestDXT1(t *testing.T) {
	data := append(header(0, 8, 8, 32, 8), make([]byte, 40)...)
	in, err := ReadHeader(data)
	if err != nil || in.Faces != 1 || in.Mips != 2 {
		t.Fatalf("%+v %v", in, err)
	}
	dds := ToDDS(data, in)
	if len(dds) != ExpectedDDSSize(in) || len(dds) != 128+40 {
		t.Fatalf("size %d", len(dds))
	}
	if string(dds[:4]) != "DDS " || string(dds[84:88]) != "DXT1" {
		t.Fatal("header")
	}
}

func TestL8DropsPadding(t *testing.T) {
	// 2x2 L8: rows are stored with pitch 4; the 1x1 mip with pitch 4
	data := append(header(10, 2, 2, 8, 4), 1, 2, 9, 9, 3, 4, 9, 9, 5, 9, 9, 9)
	in, _ := ReadHeader(data)
	dds := ToDDS(data, in)
	want := []byte{1, 2, 3, 4, 5}
	if string(dds[128:]) != string(want) || len(dds) != ExpectedDDSSize(in) {
		t.Fatalf("%v", dds[128:])
	}
}

func TestShortHeader(t *testing.T) {
	if _, err := ReadHeader(make([]byte, 10)); err == nil {
		t.Fatal("want error")
	}
}
