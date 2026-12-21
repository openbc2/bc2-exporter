package main

// fpp parts "textures" (the knife / c4 / defibrillator / motionsensor / mortarstrike texture copies) and "fpp-textures" (data/common/fpp-textures:
// weapon normal maps + two reflection cubes). Ports of build-{knife,c4,defib,motionsensor}-texture.js and build-fpp-textures.js.
// The DDS files are the texture step's decode (itexture.ToDDS) of the ITexture in the game archives; the old export's copy is
// not read. fpp-textures takes its file list from weapons/weapon-source-pins.json (section fppTextures; embedded, --repo: the
// engine's copy). The per-material table (which normal map a material samples, decode, UV set, tiling) is game code
// (the earlier browser prototype WEAPON_NORMALS), not in the manifest. No size / sha256 of a game file is compared: the sizes and hashes in the outputs are measured.

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math"
	"strings"

	"bc2export/internal/itexture"
)

type fppOut struct {
	rel  string // below the data root
	data []byte
}

// ddsOf is the DDS of the ITexture "<game path>" (no .res / .dds), case-insensitive.
func (c *fppCtx) ddsOf(game string) ([]byte, error) {
	data, err := c.store.read(game + ".res")
	if err != nil {
		return nil, err
	}
	info, err := itexture.ReadHeader(data)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", game, err)
	}
	return itexture.ToDDS(data, info), nil
}

type fppTexRow struct {
	pack, rel string // pack folder below common/fpp; rel below Textures/
}

// ddsHead is the DDS of Textures/<rel> with the format (FourCC) and mip count of its header.
func (c *fppCtx) ddsHead(rel string) (d []byte, format string, mips int, err error) {
	if d, err = c.ddsOf(fppGamePath(rel)); err != nil {
		return nil, "", 0, err
	}
	if len(d) < 128 || string(d[:4]) != "DDS " {
		return nil, "", 0, fmt.Errorf("%s: not a DDS", rel)
	}
	return d, string(d[84:88]), int(binary.LittleEndian.Uint32(d[28:])), nil
}

func fppTexturesTables() (tex [][]fppTexRow, provNames []string, titles []string) {
	knife := []fppTexRow{
		{"knife", "Weapons/Handheld/Knife/Knife_S.dds"},
		{"knife", "_GENERAL/Nm_General_003.dds"},
	}
	c4 := []fppTexRow{
		{"c4_explosives", "Weapons/Handheld/C4_Explosives/C4_Explosives_D.dds"},
		{"c4_explosives", "Weapons/Handheld/C4_Explosives/C4_Explosives_N.dds"},
		{"c4_detonator", "_Weapons/Nm_C4_Detonator.dds"},
		{"c4_detonator", "_Weapons/OcRGB_C4_Detonator.dds"},
		{"c4_detonator", "_GENERAL/Nm_General_004.dds"},
	}
	defib := []fppTexRow{{"defibrillator", "_Weapons/OcRGB_Defibrillator.dds"}}
	sensor := []fppTexRow{
		{"motionsensor", "_Weapons/Nm_MotionSensor.dds"},
		{"motionsensor", "_Weapons/OcRGB_MotionSensor.dds"},
		{"motionsensor", "_GENERAL/Nm_General_004.dds"},
	}
	// Recon mortar binoculars (pack mortarstrike): the Binoculars_Mesh _Rubber / _Metal / _Plastic shaders sample LaserDesignator_C / _D;
	// the zoom tube (LaserDesignatorScope_Mesh, shader Scope/Shaders/tube) samples FineDetail_N / roughness / specular.
	mortar := []fppTexRow{
		{"mortarstrike", "Weapons/Handheld/LaserDesignator/LaserDesignator_C.dds"},
		{"mortarstrike", "Weapons/Handheld/LaserDesignator/LaserDesignator_D.dds"},
		{"mortarstrike", "Weapons/Handheld/Scope/FineDetail_N.dds"},
		{"mortarstrike", "Weapons/Handheld/Scope/roughness.dds"},
		{"mortarstrike", "Weapons/Handheld/Scope/specular.dds"},
	}
	// Engineer repair tool PWR-700 (pack powertool): the Plastic / FlatMetal / Rubber shaders sample PowerTool_C (the colour map; sampler_Texture / sampler_Detail3).
	// Nm_General_002 ships in fpp-textures, DirtMaskRGB with the weapon pack.
	power := []fppTexRow{{"powertool", "Weapons/Handheld/PowerTool/PowerTool_C.dds"}}
	// M136 (BrushedMetal / Composite / Fabrics / Plastic) and the shared composite wrapping its Composite shader samples.
	m136 := []fppTexRow{
		{"us_at_m136", "Weapons/Handheld/US_at_M136/US_at_M136_C.dds"},
		{"us_at_m136", "Weapons/Handheld/US_at_M136/US_at_M136_D.dds"},
		{"us_at_m136", "Weapons/Handheld/US_at_M136/US_at_M136_N.dds"},
		{"us_at_m136", "Weapons/Shared/CompositeWrapping_D.dds"},
		{"us_at_m136", "Weapons/Shared/CompositeWrapping_NM.dds"},
	}
	// Hand grenade normal map; M1911 / Thompson (Beach weapons: their textures live next to the mesh, a full game path).
	beach := []fppTexRow{
		{"grenade", "Weapons/Handheld/HandGrenade/HandGrenade_NM.dds"},
		{"m1911a1", "/Objects/Weapons/Handheld/Beach/M1911A1/Textures/US_M1911A1_Pistol_CM.dds"},
		{"m1911a1", "/Objects/Weapons/Handheld/Beach/M1911A1/Textures/US_M1911A1_Pistol_NM.dds"},
		{"thompson", "/Objects/Weapons/Handheld/Beach/Thompson/textures/US_Thompson_CM.dds"},
		{"m1garand", "/Objects/Weapons/Handheld/Beach/M1Garand/Textures/US_Garand_CM.dds"},
	}
	return [][]fppTexRow{knife, c4, defib, sensor, mortar, power, m136, beach},
		[]string{"PROVENANCE-fpp-knife-texture.md", "PROVENANCE-fpp-c4-texture.md", "PROVENANCE-fpp-defibrillator-texture.md", "PROVENANCE-fpp-motionsensor-texture.md", "PROVENANCE-fpp-mortarstrike-texture.md", "PROVENANCE-fpp-powertool-texture.md", "PROVENANCE-fpp-m136-texture.md", "PROVENANCE-fpp-beach-texture.md"},
		[]string{"fpp-knife textures", "fpp-c4 textures", "fpp-defibrillator texture", "fpp-motionsensor textures", "fpp-mortarstrike textures", "fpp-powertool texture", "fpp-m136 textures", "fpp-grenade / M1911 / Thompson / Garand textures"}
}

// fppGamePath is the game path of a texture row: rel below Textures/, or a full path when rel starts with "/".
func fppGamePath(rel string) string {
	if strings.HasPrefix(rel, "/") {
		return strings.TrimSuffix(rel[1:], ".dds")
	}
	return "Textures/" + strings.TrimSuffix(rel, ".dds")
}

// fppPartTextures builds the four small texture sets.
func fppPartTextures(c *fppCtx, out, repo string) ([]fppOut, error) {
	tabs, provs, titles := fppTexturesTables()
	var res []fppOut
	for i, tab := range tabs {
		var rows []string
		for _, r := range tab {
			d, format, mips, err := c.ddsHead(r.rel)
			if err != nil {
				return nil, err
			}
			name := r.rel[strings.LastIndex(r.rel, "/")+1:]
			res = append(res, fppOut{"common/fpp/" + r.pack + "/" + name, d})
			rows = append(rows, fmt.Sprintf("| game `%s` | %d | `%s` | fpp/%s/%s | %dx%d %s, %d mips |", fppGamePath(r.rel), len(d), sha256Of(d), r.pack, name,
				binary.LittleEndian.Uint32(d[16:]), binary.LittleEndian.Uint32(d[12:]), format, mips))
		}
		md := fmt.Sprintf("# %s provenance\n\nDerived. Regenerate: `bc2export fpp --only textures` (bc2-exporter). Byte copies of the DDS decode of the game's ITexture (no conversion), standing read permission.\n\n| input (read-only) | bytes | sha256 | output | DDS |\n|---|---|---|---|---|\n%s\n", titles[i], strings.Join(rows, "\n"))
		res = append(res, fppOut{"common/" + provs[i], []byte(md)})
	}
	return res, nil
}

// ---- fpp-textures

// fppTextureList is section fppTextures of weapon-source-pins.json: the game paths ("Textures/_Weapons/Nm_PKM.dds") of the
// textures to ship, in file order (the embedded list holds paths only; a size and sha256 after a path, as in the engine's file, are not read).
func fppTextureList(repo string) ([]string, error) {
	raw, err := weaponsFile(repo, "weapon-source-pins.json")
	if err != nil {
		return nil, err
	}
	var m struct {
		FppTextures []string `json:"fppTextures"`
	}
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, err
	}
	var out []string
	for _, s := range m.FppTextures {
		f := strings.Fields(s)
		if len(f) == 0 {
			return nil, fmt.Errorf("texture line %q", s)
		}
		out = append(out, f[0])
	}
	return out, nil
}

// fppCube: a DXT1 cube map of the game and the mip shipped as raw RGBA8; size and mip count come from the DDS header.
type fppCube struct {
	out, rel string
	mip      int
	size     int // set from the header
	mips     int
}

var fppCubes = []fppCube{
	{out: "mp06_EnvMap.bin", rel: "Terrains/MP_006/Textures/mp06_EnvMap.dds", mip: 2},
	{out: "EnvMap_Color01.bin", rel: "Textures/_ATLAS/EnvMap_Color01.dds", mip: 1},
}

func fppDxtBytes(n int) int { q := max(1, n>>2); return q * q * 8 }

func fppC565(v int) [3]float64 {
	return [3]float64{float64((v>>11)&31) * 255 / 31, float64((v>>5)&63) * 255 / 63, float64(v&31) * 255 / 31}
}

// fppDecodeCubeMip is decodeCubeMip: one mip of a DXT1 cube as RGBA8 (JS Math.round on the double palette values).
func fppDecodeCubeMip(dds []byte, cb *fppCube) ([]byte, error) {
	if len(dds) < 128 || string(dds[:4]) != "DDS " {
		return nil, fmt.Errorf("%s: not a DDS", cb.rel)
	}
	cb.size, cb.mips = int(binary.LittleEndian.Uint32(dds[16:])), int(binary.LittleEndian.Uint32(dds[28:]))
	if cb.size <= 0 || cb.size > 4096 || cb.mip >= cb.mips || cb.mips > 13 {
		return nil, fmt.Errorf("%s: unexpected cube header (%d px, %d mips)", cb.rel, cb.size, cb.mips)
	}
	faceBytes := 0
	for m := 0; m < cb.mips; m++ {
		faceBytes += fppDxtBytes(cb.size >> m)
	}
	if len(dds) < 128+6*faceBytes || string(dds[84:88]) != "DXT1" {
		return nil, fmt.Errorf("unexpected cube DDS layout")
	}
	skip := 0
	for m := 0; m < cb.mip; m++ {
		skip += fppDxtBytes(cb.size >> m)
	}
	s := cb.size >> cb.mip
	out := make([]byte, 6*s*s*4)
	rnd := func(x float64) byte { return byte(math.Floor(x + 0.5)) }
	for f := 0; f < 6; f++ {
		off := 128 + f*faceBytes + skip
		bw := max(1, s>>2)
		for by := 0; by < bw; by++ {
			for bx := 0; bx < bw; bx++ {
				p := off + (by*bw+bx)*8
				v0, v1 := int(binary.LittleEndian.Uint16(dds[p:])), int(binary.LittleEndian.Uint16(dds[p+2:]))
				bits := binary.LittleEndian.Uint32(dds[p+4:])
				a, b := fppC565(v0), fppC565(v1)
				pal := [4][3]float64{a, b}
				for i := 0; i < 3; i++ {
					if v0 > v1 {
						pal[2][i] = (2*a[i] + b[i]) / 3
						pal[3][i] = (a[i] + 2*b[i]) / 3
					} else {
						pal[2][i] = (a[i] + b[i]) / 2
						pal[3][i] = 0
					}
				}
				for py := 0; py < 4; py++ {
					for px := 0; px < 4; px++ {
						x, y := bx*4+px, by*4+py
						if x >= s || y >= s {
							continue
						}
						col := pal[(bits>>(2*uint(py*4+px)))&3]
						o := f*s*s*4 + (y*s+x)*4
						out[o], out[o+1], out[o+2], out[o+3] = rnd(col[0]), rnd(col[1]), rnd(col[2]), 255
					}
				}
			}
		}
	}
	return out, nil
}

func fppPartTextures2(c *fppCtx, out, repo string) ([]fppOut, error) {
	pins, err := fppTextureList(repo)
	if err != nil {
		return nil, err
	}
	type listed struct {
		name   string
		bytes  int
		sha    string
		source string
	}
	var res []fppOut
	var files []listed
	seen := map[string]bool{}
	for _, p := range pins {
		d, err := c.ddsOf(strings.TrimSuffix(p, ".dds"))
		if err != nil {
			return nil, fmt.Errorf("source %s: %w", p, err)
		}
		name := p[strings.LastIndex(p, "/")+1:]
		if seen[name] {
			return nil, fmt.Errorf("duplicate basename %s", name)
		}
		seen[name] = true
		res = append(res, fppOut{"common/fpp-textures/" + name, d})
		files = append(files, listed{name, len(d), sha256Of(d), "textures/" + p})
	}
	var cubes []string
	for _, cb := range fppCubes {
		cb := cb
		src, err := c.ddsOf(strings.TrimSuffix(cb.rel, ".dds"))
		if err != nil {
			return nil, fmt.Errorf("source %s: %w", cb.rel, err)
		}
		buf, err := fppDecodeCubeMip(src, &cb)
		if err != nil {
			return nil, err
		}
		res = append(res, fppOut{"common/fpp-textures/" + cb.out, buf})
		files = append(files, listed{cb.out, len(buf), sha256Of(buf), fmt.Sprintf("textures/%s (DXT1 cube, mip %d decoded to RGBA8)", cb.rel, cb.mip)})
		cubes = append(cubes, fmt.Sprintf("  %s: {\n   \"file\": %s,\n   \"size\": %d,\n   \"faces\": \"+x,-x,+y,-y,+z,-z\",\n   \"format\": \"rgba8 raw, 6 faces concatenated, no colour conversion\",\n   \"sourceSize\": %d,\n   \"sourceMip\": %d\n  }",
			string(fppJSONStr(nil, strings.TrimSuffix(cb.out, ".bin"))), string(fppJSONStr(nil, cb.out)), cb.size>>cb.mip, cb.size, cb.mip))
	}
	// manifest.json = JSON.stringify({version, files, cubes}, null, 1) + "\n"
	var m bytes.Buffer
	m.WriteString("{\n \"version\": 1,\n \"files\": [\n")
	for i, f := range files {
		if i > 0 {
			m.WriteString(",\n")
		}
		fmt.Fprintf(&m, "  {\n   \"name\": %s,\n   \"bytes\": %d,\n   \"sha256\": %s,\n   \"source\": %s\n  }", fppJSONStr(nil, f.name), f.bytes, fppJSONStr(nil, f.sha), fppJSONStr(nil, f.source))
	}
	m.WriteString("\n ],\n \"cubes\": {\n")
	m.WriteString(strings.Join(cubes, ",\n"))
	m.WriteString("\n }\n}\n")
	res = append(res, fppOut{"common/fpp-textures/manifest.json", m.Bytes()})
	total := 0
	var rows []string
	for _, f := range files {
		total += f.bytes
		rows = append(rows, fmt.Sprintf("| %s | %d | %s | %s |", f.name, f.bytes, f.sha, f.source))
	}
	md := fmt.Sprintf("# data/common/fpp-textures provenance\n\nGenerated by `bc2export fpp --only fpp-textures` (bc2-exporter; deterministic, no timestamps). Derived data.\nSource: the ITexture entries of the game archives (DDS decode), the path list of weapons/weapon-source-pins.json section fppTextures (embedded in bc2export; nothing is compared with a pin, the bytes / sha256 below are those of the files written). The `source` column keeps the old export's relative path.\nWhy: the first-person weapon shaders sample their own normal maps, the ammo normal map and (M60 Fabrics) Dt_Cloth_02. Which texture a weapon material samples (decode xy = DXT1 / wy = DXT5nm, UV set, tiling) is game code: client/weapon-material-table.js WEAPON_NORMALS.\nServed at `/map/fpp-textures/<name>` (generic pack loader, no gateway code).\nTotal %d files, %d bytes (excluding manifest.json and this file).\n\n| file | bytes | sha256 | source (below EXP) |\n|---|---|---|---|\n%s\n", len(files), total, strings.Join(rows, "\n"))
	res = append(res, fppOut{"common/fpp-textures/PROVENANCE.md", []byte(md)})
	return res, nil
}
