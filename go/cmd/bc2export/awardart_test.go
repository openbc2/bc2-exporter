package main

import "testing"

// One hand-built BC3 block: alpha end points 255 / 0 (8-value ramp), alpha indices 0, 1, 2 on the first three pixels;
// colour end points c0 = pure red (0xF800), c1 = pure blue (0x001F), colour indices 0, 1, 2, 3 on the first four pixels.
func TestDecodeBC3Block(t *testing.T) {
	blk := make([]byte, 16)
	blk[0], blk[1] = 255, 0
	v := uint64(0b010_001_000) // 3-bit alpha indices, pixel 0 in the low bits
	for i := 0; i < 6; i++ {
		blk[2+i] = byte(v >> (8 * i))
	}
	blk[8], blk[9] = 0x00, 0xF8
	blk[10], blk[11] = 0x1F, 0x00
	blk[12] = 0b11_10_01_00
	px, err := decodeBC3(blk, 4, 4)
	if err != nil {
		t.Fatal(err)
	}
	want := [][4]byte{
		{255, 0, 0, 255},
		{0, 0, 255, 0},
		{170, 0, 85, 219}, // colour 2 = (2 red + blue) / 3; alpha 2 = (6*255 + 0 + 3) / 7
		{85, 0, 170, 255}, // colour 3 = (red + 2 blue) / 3; alpha index 0
	}
	for i, w := range want {
		got := [4]byte{px[i*4], px[i*4+1], px[i*4+2], px[i*4+3]}
		if got != w {
			t.Errorf("pixel %d: got %v want %v", i, got, w)
		}
	}
	if _, err := decodeBC3(blk[:8], 4, 4); err == nil {
		t.Error("short data accepted")
	}
}

func TestAwardOutBig(t *testing.T) {
	if _, f := awardOut("awards/images/big/di01", true); f != "big/di01.png" {
		t.Errorf("--big: got %q", f)
	}
}

func TestAwardOut(t *testing.T) {
	for stem, want := range map[string]string{
		"awards/images/pins/p01":                                  "pins/p01.png",
		"awards/images/thumbs/pins/p01":                           "thumbs/pins/p01.png",
		"awards/images/big/di01":                                  "",
		"awards/images/token":                                     "misc/token.png",
		"awards/images/weapons/size1/m16":                         "weapons/size1/m16.png",
		"awards/images/weapons/size2/m16":                         "",
		"awards/images/items/size1/m136":                          "items/size1/m136.png",
		"awards/images/specializations/spec_weapon/size1/scopear": "specializations/spec_weapon/size1/scopear.png",
		"awards/images/specializations/spec_weapon/size2/scopear": "",
		"awards/images/levels/mp_001":                             "",
	} {
		if _, got := awardOut(stem, false); got != want {
			t.Errorf("%s: got %q want %q", stem, got, want)
		}
	}
}
