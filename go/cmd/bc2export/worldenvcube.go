package main

// objects_orig.json `env_probes` (format 4): the level's static env probes, the cube the original programs sample as
// `outdoorLightReflectionEnvmap` (PS sampler, dim cube). Data [C]: every WorldRender.StaticEnvmapEntityData of the level dbx
// (dbx/levels/<level>.dbx.json; Arica: one, Transform translation (126.35, 86.12, 157.52), InfluenceRadiusInner 7000 / Outer 10000,
// StaticEnvmap -> terrains/mp_006/textures/mp06_envmap). The cube texture goes into the objects' texture folder through the same
// library as the row textures (solTextures.use: the ITexture payload as a DDS, itexture.ToDDS writes the six faces face-major with
// DDSCAPS2_CUBEMAP_ALLFACES; the .res sRGB bit in `orig_textures[].srgb`). Readers: OpenBC2 bc2-data soldiers.rs `load_objects`
// (env probe), dds.rs `parse_dds_cube`.

import (
	"encoding/binary"
	"fmt"
	"strings"
)

// ddsCaps2Cubemap: DDSCAPS2_CUBEMAP (DDS header u32 at byte 112, itexture.go ddscaps2CubeAll).
const ddsCaps2Cubemap = 0x200

func worldEnvProbes(c *worldCtx, olib *solTextures) (out []any, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("env probes: %v", r)
		}
	}()
	out = []any{}
	ms, ok := cpMapSources[strings.ToLower(c.mapName)]
	if !ok {
		fmt.Printf("  objects-orig: no level source for %s, no env probes\n", c.mapName)
		return out, nil
	}
	exp, err := c.ensureExport(false)
	if err != nil {
		return nil, err
	}
	src := newCpSources(exp)
	data, ok := src.find("dbx/levels/" + ms.level + ".dbx.json")
	if !ok {
		return nil, fmt.Errorf("level dbx %s missing in %s", ms.level, exp)
	}
	idx := cpIndexPartition(data)
	for _, n := range idx.ordered {
		if n.attr("type") != "WorldRender.StaticEnvmapEntityData" {
			continue
		}
		ref, st := n.ref("StaticEnvmap")
		if st != 2 {
			fmt.Printf("  objects-orig: env probe %s without a StaticEnvmap\n", n.attr("guid"))
			continue
		}
		// a texture ref is <game path>/<guid>
		path := ref
		if i := strings.LastIndex(ref, "/"); i > 0 {
			path = ref[:i]
		}
		row := olib.row(path)
		if row == nil {
			return nil, fmt.Errorf("env probe %s: texture %s not in the archives", n.attr("guid"), path)
		}
		if len(row.dds) < 128 || binary.LittleEndian.Uint32(row.dds[112:])&ddsCaps2Cubemap == 0 {
			return nil, fmt.Errorf("env probe %s: texture %s is not a cube map", n.attr("guid"), path)
		}
		tex, err := olib.use(path)
		if err != nil {
			return nil, err
		}
		m := cpTransform16(n, "env probe "+n.attr("guid"))
		radius := func(name string) float64 {
			f := n.field(name)
			if f == nil || len(f.Float32) != 1 {
				cpFail("env probe %s: %s is not one float", n.attr("guid"), name)
			}
			return float64(f.Float32[0])
		}
		inner, outer := radius("InfluenceRadiusInner"), radius("InfluenceRadiusOuter")
		size := binary.LittleEndian.Uint32(row.dds[16:])
		mips := binary.LittleEndian.Uint32(row.dds[28:])
		fmt.Printf("objects-orig: env probe %s at (%.2f, %.2f, %.2f), radius %g / %g: %s (%s cube, %d px, %d mips, srgb %v)\n",
			n.attr("guid"), m[12], m[13], m[14], inner, outer, path, row.kind, size, mips, row.srgb)
		out = append(out, om("texture", tex, "position", []float64{m[12], m[13], m[14]}, "radius_inner", inner, "radius_outer", outer))
	}
	return out, nil
}
