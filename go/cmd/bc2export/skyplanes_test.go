package main

import (
	"encoding/binary"
	"testing"
)

// A hand-made 8x8 DXT1 DDS with two mips: mip 1 (one block) must decode from the right offset, in both colour modes.
func TestSpDecodeMipDxt1(t *testing.T) {
	block := func(c0, c1 uint16, bits uint32) []byte {
		b := make([]byte, 8)
		binary.LittleEndian.PutUint16(b, c0)
		binary.LittleEndian.PutUint16(b[2:], c1)
		binary.LittleEndian.PutUint32(b[4:], bits)
		return b
	}
	mk := func(mip1 []byte) []byte {
		dds := make([]byte, 128)
		copy(dds, "DDS ")
		binary.LittleEndian.PutUint32(dds[12:], 8)
		binary.LittleEndian.PutUint32(dds[16:], 8)
		binary.LittleEndian.PutUint32(dds[28:], 2)
		copy(dds[84:], "DXT1")
		for i := 0; i < 4; i++ {
			dds = append(dds, block(0xffff, 0, 0)...)
		}
		return append(dds, mip1...)
	}
	// 4-colour mode: red, blue, index 2 = (2 red + blue) * 22 / 8, index 3 = (red + 2 blue) * 22 / 8 on the 5-bit values
	img, err := spDecodeMip(mk(block(0xf800, 0x001f, 0b11_10_01_00)), 1)
	if err != nil || img.w != 4 || img.h != 4 {
		t.Fatalf("decode: %v", err)
	}
	want := [][4]byte{{255, 0, 0, 255}, {0, 0, 255, 255}, {170, 0, 85, 255}, {85, 0, 170, 255}}
	for i, w := range want {
		if got := [4]byte(img.pix[i*4 : i*4+4]); got != w {
			t.Errorf("4-colour texel %d: got %v want %v", i, got, w)
		}
	}
	// 3-colour mode (c0 <= c1) was never compared with the capture: refused
	if _, err := spDecodeMip(mk(block(0x001f, 0xf800, 0)), 1); err == nil {
		t.Error("a 3-colour block must fail")
	}
	if _, err := spDecodeMip(mk(nil), 1); err == nil {
		t.Error("a short file must fail")
	}
}

// One DXT5 block: alpha values as the capture's readback has them for these end points (66, 51: the nominal 3/7 and 4/7
// steps round to 60 and 57), green by the GPU formula.
func TestSpDecodeMipDxt5(t *testing.T) {
	dds := make([]byte, 128)
	copy(dds, "DDS ")
	binary.LittleEndian.PutUint32(dds[12:], 4)
	binary.LittleEndian.PutUint32(dds[16:], 4)
	binary.LittleEndian.PutUint32(dds[28:], 1)
	copy(dds[84:], "DXT5")
	blk := make([]byte, 16)
	blk[0], blk[1] = 66, 51
	blk[2] = 0<<0 | 1<<3 | 4&3<<6 // alpha indices 0, 1, 4, 5
	blk[3] = 4>>2 | 5<<1
	binary.LittleEndian.PutUint16(blk[8:], 63<<5) // green 63
	binary.LittleEndian.PutUint16(blk[10:], 0)
	binary.LittleEndian.PutUint32(blk[12:], 0b11_10_01_00)
	img, err := spDecodeMip(append(dds, blk...), 0)
	if err != nil {
		t.Fatal(err)
	}
	want := [][4]byte{{0, 255, 0, 66}, {0, 0, 0, 51}, {0, 175, 0, 59}, {0, 80, 0, 58}}
	for i, w := range want {
		if got := [4]byte(img.pix[i*4 : i*4+4]); got != w {
			t.Errorf("texel %d: got %v want %v", i, got, w)
		}
	}
}
