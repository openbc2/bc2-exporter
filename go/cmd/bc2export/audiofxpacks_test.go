package main

import (
	"encoding/binary"
	"encoding/json"
	"math"
	"sort"
	"testing"
)

// one DXT5 block: alpha 255 / 0 palette, every alpha index 0 (alpha 255), colour c0 = pure red, every colour index 0
func TestDecodeDxt5Block(t *testing.T) {
	buf := make([]byte, 128+16)
	copy(buf, "DDS ")
	binary.LittleEndian.PutUint32(buf[12:], 4)
	binary.LittleEndian.PutUint32(buf[16:], 4)
	copy(buf[0x54:], "DXT5")
	b := buf[128:]
	b[0], b[1] = 255, 0
	binary.LittleEndian.PutUint16(b[8:], 0xF800)
	img, err := decodeDxt5(buf)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 16; i++ {
		if got := img.pix[i*4 : i*4+4]; got[0] != 255 || got[1] != 0 || got[2] != 0 || got[3] != 255 {
			t.Fatalf("pixel %d = %v", i, got)
		}
	}
	// colour index 2 = (2*c0 + c1) / 3 -> 170 red; alpha index 2 (a0 > a1): (6*255 + 0) / 7 = 218.57 -> 219
	binary.LittleEndian.PutUint32(b[12:], 2<<0)
	b[2] = 2
	img, _ = decodeDxt5(buf)
	if img.pix[0] != 170 || img.pix[3] != 219 {
		t.Fatalf("interpolated pixel = %v", img.pix[:4])
	}
	if _, err := decodeDxt5(buf[:100]); err == nil {
		t.Fatal("short DDS accepted")
	}
}

func TestRocketFileOrder(t *testing.T) {
	want := []string{"BrushedMetal.dds", "DirtMaskRGB.dds", "launch.json", "OcRGB_RPG7.dds", "Projectile_Loop_Distant_01_Wave.wav",
		"Rocket_Trail_Loop_Distant_01_Wave.wav", "rocket.bin", "rocket.json", "RPG-7_fire_close_1_Wave.opus", "trail.json"}
	got := []string{"trail.json", "rocket.json", "Rocket_Trail_Loop_Distant_01_Wave.wav", "BrushedMetal.dds", "RPG-7_fire_close_1_Wave.opus", "launch.json",
		"rocket.bin", "OcRGB_RPG7.dds", "DirtMaskRGB.dds", "Projectile_Loop_Distant_01_Wave.wav"}
	sort.Slice(got, func(i, j int) bool { return rkLess(got[i], got[j]) })
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("order %v", got)
		}
	}
}

func TestRoundingHelpers(t *testing.T) {
	if r6(-2.5e-6) != -2e-6 || r6(0.1234565) != 0.123457 && r6(0.1234565) != 0.123456 || r6(math.Copysign(0, -1)) != 0 {
		t.Fatalf("r6: %v %v", r6(-2.5e-6), r6(0.1234565))
	}
	if asR6(3.7707) != 3.7707 || asR6(0.5000004) != 0.5 || asR6(0.0333333350) != 0.033333 {
		t.Fatalf("asR6")
	}
	if jsFixed2(12.345678) != "12.35" || jsFixed2(10) != "10" || jsFixed2(10.5) != "10.5" {
		t.Fatalf("jsFixed2 %s %s %s", jsFixed2(12.345678), jsFixed2(10), jsFixed2(10.5))
	}
	if asStrip("sound/x/y_wave/38c1bcc5-3411-48b6-88bb-a3b51a8a1906") != "sound/x/y_wave" {
		t.Fatal("asStrip")
	}
	if rkGuid("fx/a/b/e6d36570-ffad-4970-8318-278c4a1fbc22") != "e6d36570-ffad-4970-8318-278c4a1fbc22" {
		t.Fatal("rkGuid")
	}
}

// a GLB with a ZOnly primitive and one LOD0 triangle
func TestGlbMesh(t *testing.T) {
	var bin []byte
	f32 := func(v ...float32) {
		for _, x := range v {
			bin = binary.LittleEndian.AppendUint32(bin, math.Float32bits(x))
		}
	}
	f32(0, 0, 0, 1, 0, 0, 0, 1, 0) // positions, view 0
	f32(0, 0, 1, 0, 0, 1, 0, 0, 1) // normals, view 1
	f32(0, 0, 1, 0, 0, 1)          // uv, view 2
	for _, i := range []uint16{0, 1, 2} {
		bin = binary.LittleEndian.AppendUint16(bin, i)
	}
	doc := map[string]any{
		"asset": map[string]any{"extras": map[string]any{"game_path": "A/B"}},
		"accessors": []any{
			map[string]any{"bufferView": 0, "componentType": 5126, "count": 3, "type": "VEC3"},
			map[string]any{"bufferView": 1, "componentType": 5126, "count": 3, "type": "VEC3"},
			map[string]any{"bufferView": 2, "componentType": 5126, "count": 3, "type": "VEC2"},
			map[string]any{"bufferView": 3, "componentType": 5123, "count": 3, "type": "SCALAR"},
		},
		"bufferViews": []any{map[string]any{"byteOffset": 0}, map[string]any{"byteOffset": 36}, map[string]any{"byteOffset": 72}, map[string]any{"byteOffset": 96}},
		"meshes": []any{map[string]any{"primitives": []any{
			map[string]any{"attributes": map[string]any{"POSITION": 0, "NORMAL": 1, "TEXCOORD_0": 2}, "indices": 3, "extras": map[string]any{"lod": 0, "subset": "s|x"}},
			map[string]any{"attributes": map[string]any{"POSITION": 0}, "indices": 3, "extras": map[string]any{"lod": 0, "zonly": true}},
		}}},
	}
	js, _ := json.Marshal(doc)
	for len(js)%4 != 0 {
		js = append(js, ' ')
	}
	buf := binary.LittleEndian.AppendUint32(nil, 0x46546c67)
	buf = binary.LittleEndian.AppendUint32(buf, 2)
	buf = binary.LittleEndian.AppendUint32(buf, uint32(28+len(js)+len(bin)))
	buf = binary.LittleEndian.AppendUint32(buf, uint32(len(js)))
	buf = binary.LittleEndian.AppendUint32(buf, 0x4e4f534a)
	buf = append(buf, js...)
	buf = binary.LittleEndian.AppendUint32(buf, uint32(len(bin)))
	buf = binary.LittleEndian.AppendUint32(buf, 0x004e4942)
	buf = append(buf, bin...)
	m := glbMesh(buf)
	if m.gamePath != "A/B" || m.subset != "s|x" || len(m.pos) != 9 || m.pos[3] != 1 || len(m.nrm) != 9 || len(m.uv) != 6 || len(m.idx) != 3 || m.idx[2] != 2 {
		t.Fatalf("mesh %+v", m)
	}
}

func TestExplosionHelpers(t *testing.T) {
	d := rgbaDds(2, 3, make([]byte, 24))
	if len(d) != 128+24 || string(d[:4]) != "DDS " || binary.LittleEndian.Uint32(d[12:]) != 3 || binary.LittleEndian.Uint32(d[16:]) != 2 || binary.LittleEndian.Uint32(d[20:]) != 8 {
		t.Fatalf("rgbaDds header")
	}
	if got := exLacks.ReplaceAllString("dbx: dbx/levels/x/y.dbx.json lacks processor PtSpawnSpeed", "$1"); got != "lacks processor PtSpawnSpeed" {
		t.Fatal(got)
	}
	if mzKey("Specific/FX_Muzz_RU_Lmg_3P") != "fx_muzz_ru_lmg_3p" || mzFirearm.MatchString("em_x_Firearm_01") != true {
		t.Fatal("muzzle helpers")
	}
	if len(exDestruction) != 29 || len(exProps) != 3 || len(mzWeapons()) != 13 {
		t.Fatal("tables")
	}
}

func TestSlice3Helpers(t *testing.T) {
	// BIGF with one entry "a.apt" = "xyz"
	d := []byte("BIGF")
	d = binary.LittleEndian.AppendUint32(d, 0)
	d = binary.BigEndian.AppendUint32(d, 1)
	d = binary.BigEndian.AppendUint32(d, 0)
	d = binary.BigEndian.AppendUint32(d, 30)
	d = binary.BigEndian.AppendUint32(d, 3)
	d = append(d, "a.apt\x00"...)
	for len(d) < 30 {
		d = append(d, 0)
	}
	d = append(d, "xyz"...)
	f, err := bigfFiles(d)
	if err != nil || string(f["a.apt"]) != "xyz" {
		t.Fatalf("bigf %v %v", f, err)
	}
	if got := amCompact(om("a", []any{1, 2.5}, "b", nil, "c", "x")); got != `{"a":[1,2.5],"b":null,"c":"x"}` {
		t.Fatal(got)
	}
	if c := unpackColor(0xff000000); c[3] != 1 || c[0] != 0 {
		t.Fatal("unpackColor")
	}
	m := aptMul(m23{2, 0, 0, 2, 1, 1}, m23{1, 0, 0, 1, 3, 4})
	if p := aptApply(m, 0, 0); p[0] != 7 || p[1] != 9 {
		t.Fatalf("aptMul %v", p)
	}
	png := encodePng(2, 1, []byte{1, 2, 3, 4, 5, 6, 7, 8})
	if string(png[1:4]) != "PNG" || string(png[len(png)-8:len(png)-4]) != "IEND" {
		t.Fatal("png")
	}
	if scCss([4]float64{1, 0.5, 0, 0.30000001}) != "rgba(255,128,0,0.3)" {
		t.Fatal(scCss([4]float64{1, 0.5, 0, 0.30000001}))
	}
}
