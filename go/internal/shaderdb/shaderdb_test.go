package shaderdb

import "testing"

func TestParseRejectsGarbage(t *testing.T) {
	if _, err := Parse([]byte{1, 2, 3, 4, 5, 6, 7, 8, 9}); err == nil {
		t.Fatal("want error")
	}
	if _, err := Parse(nil); err == nil {
		t.Fatal("want error on empty input")
	}
}

func TestCTab(t *testing.T) {
	// version token, then a comment token holding a CTAB with one sampler "sampler_X" at register 3
	le := func(v uint32) []byte { return []byte{byte(v), byte(v >> 8), byte(v >> 16), byte(v >> 24)} }
	name := []byte("sampler_X\x00")
	const base = 28 // CTAB header size after the "CTAB" tag
	info := append([]byte{}, le(base)...)
	_ = info
	ctab := []byte{}
	ctab = append(ctab, le(28)...) // size
	ctab = append(ctab, le(0)...)  // creator
	ctab = append(ctab, le(0)...)  // version
	ctab = append(ctab, le(1)...)  // constants
	ctab = append(ctab, le(28)...) // info offset
	ctab = append(ctab, le(0)...)  // flags
	ctab = append(ctab, le(0)...)  // target
	nameOff := 28 + 20
	ctab = append(ctab, le(uint32(nameOff))...)
	ctab = append(ctab, 3, 0, 3, 0, 1, 0, 0, 0) // set 3, register 3, count 1, pad
	ctab = append(ctab, le(0)...)
	ctab = append(ctab, le(0)...)
	ctab = append(ctab, name...)
	body := append([]byte("CTAB"), ctab...)
	for len(body)%4 != 0 {
		body = append(body, 0)
	}
	code := append(le(0xFFFF0300), le(0xFFFE|uint32(len(body)/4)<<16)...)
	code = append(code, body...)
	got := CTab(code)
	if e, ok := got[[2]int{3, 3}]; !ok || e.Name != "sampler_X" || e.Count != 1 {
		t.Fatalf("%v", got)
	}
}

// The KORD / XM312 glass row 0x020191 takes the DX9 path: blend ONE / INVSRCALPHA, alpha test with ref 0, no depth write
// (re:S2653); an unread bit fails.
func TestDecodeState(t *testing.T) {
	s, err := DecodeState(0x20191, 127)
	if err != nil {
		t.Fatal(err)
	}
	if !s.Blend || s.SrcBlend != "one" || s.DstBlend != "invsrcalpha" || !s.AlphaTest || s.AlphaRefUsed != 0 || s.DepthWrite != "off" {
		t.Fatalf("%+v", s)
	}
	for _, bad := range []uint32{0x8, 0x200, 0x1000000} {
		if _, err := DecodeState(0x180|bad, 127); err == nil {
			t.Fatalf("flags %#x: want error", 0x180|bad)
		}
	}
}
