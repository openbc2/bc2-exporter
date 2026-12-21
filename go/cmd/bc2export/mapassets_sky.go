package main

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"strconv"
)

// maDbx is the part of a dbx JSON node the builder reads (collect in build-sky-clouds.js).
type maDbx struct {
	Attrs struct {
		Name string `json:"name"`
		Ref  string `json:"ref"`
	} `json:"attrs"`
	Float32  *[]float64 `json:"float32"`
	Children []maDbx    `json:"children"`
	Text     *string    `json:"text"`
}

// maCollect: field / complex name -> []float32 (as float64), text or nested map; later duplicates win.
func maCollect(ch []maDbx) map[string]any {
	out := map[string]any{}
	for _, c := range ch {
		if c.Attrs.Name == "" {
			continue
		}
		switch {
		case c.Float32 != nil:
			v := make([]float64, len(*c.Float32))
			for i, f := range *c.Float32 {
				v[i] = float64(float32(f))
			}
			out[c.Attrs.Name] = v
		case len(c.Children) > 0:
			out[c.Attrs.Name] = maCollect(c.Children)
		case c.Text != nil:
			out[c.Attrs.Name] = *c.Text
		default:
			out[c.Attrs.Name] = c.Attrs.Ref
		}
	}
	return out
}

func maDbxInstance(buf []byte) ([]maDbx, error) {
	var j struct {
		Tree []maDbx `json:"tree"`
	}
	if err := json.Unmarshal(buf, &j); err != nil {
		return nil, err
	}
	if len(j.Tree) == 0 || len(j.Tree[0].Children) == 0 {
		return nil, fmt.Errorf("dbx json: no instance")
	}
	return j.Tree[0].Children[0].Children, nil
}

// maR6 is Number(v.toPrecision(7)).
func maR6(v float64) float64 {
	r, _ := strconv.ParseFloat(strconv.FormatFloat(v, 'e', 6, 64), 64)
	return r
}

func maNums(m map[string]any, k string) []float64 {
	v, ok := m[k].([]float64)
	if !ok {
		cpFail("sky-clouds: field %s is not numeric", k)
	}
	return v
}
func maFirst(m map[string]any, k string) float64 {
	v := maNums(m, k)
	if len(v) == 0 {
		cpFail("sky-clouds: field %s is empty", k)
	}
	return maR6(v[0])
}
func maArr(m map[string]any, k string, n int) []any {
	v := maNums(m, k)
	if len(v) > n {
		v = v[:n]
	}
	out := make([]any, len(v))
	for i, f := range v {
		out[i] = maR6(f)
	}
	return out
}
func maSub(m map[string]any, k string) map[string]any {
	v, ok := m[k].(map[string]any)
	if !ok {
		cpFail("sky-clouds: complex %s missing", k)
	}
	return v
}

func maRunSkyClouds(args []string) (err error) {
	defer func() {
		if r := recover(); r != nil {
			if e, ok := r.(cpErr); ok {
				err = e
				return
			}
			panic(r)
		}
	}()
	a, err := maParse("sky-clouds", args)
	if err != nil {
		return err
	}
	if a.mapID != "arica" {
		return fmt.Errorf("sky-clouds: only arica")
	}
	const w = "dbx/Weather/R_MP_06"
	pins := []struct {
		key string
		maSrc
	}{
		{"clouds", maSrc{rel: w + "/States/MP06_Default/MP06_Default_Clouds.dbx.json"}},
		{"state", maSrc{rel: w + "/States/MP06_Default.dbx.json"}},
		{"static", maSrc{rel: w + "/StaticData_MP_06/MP_06_Clouds.dbx.json"}},
		{"texture", maSrc{rel: "textures/Textures/Sky/test-s3.dds"}},
	}
	root := a.data + "/fe/arica"
	bufs := map[string][]byte{}
	for _, p := range pins {
		b, err := maReadSrc(root, p.maSrc)
		if err != nil {
			return err
		}
		bufs[p.key] = b
	}
	cl, err := maDbxInstance(bufs["clouds"])
	if err != nil {
		return err
	}
	st, err := maDbxInstance(bufs["state"])
	if err != nil {
		return err
	}
	sta, err := maDbxInstance(bufs["static"])
	if err != nil {
		return err
	}
	clouds, state := maCollect(cl), maCollect(st)
	vol, simple, pano := maSub(clouds, "VolumetricCloudPlane"), maSub(clouds, "SimpleCloudPlane"), maSub(clouds, "PanoramicCloudLayer")
	refOf := func(name string) any {
		for _, c := range sta {
			if c.Attrs.Name == name {
				if len(c.Children) > 0 && c.Children[0].Attrs.Ref != "" {
					return c.Children[0].Attrs.Ref
				}
				return nil
			}
		}
		return nil
	}
	var simpleRef any
	if r, _ := refOf("SimpleCloudPlane").(string); r != "" && r != "null" {
		simpleRef = r
	}
	var uvInf []any
	for _, k := range []string{"UV0WindInfluence", "UV1WindInfluence", "UV2WindInfluence", "UV3WindInfluence"} {
		uvInf = append(uvInf, maFirst(clouds, k))
	}
	var sources maObj
	for _, p := range pins {
		sources = append(sources, maKV{p.key, maObj{{"path", "EXP/" + p.rel}, {"bytes", len(bufs[p.key])}, {"sha256", maSha(bufs[p.key])}}})
	}
	manifest := maObj{
		{"version", 1},
		{"texture", maObj{{"file", "cloud-alpha.bin"}, {"size", 128}, {"format", "L8"}, {"source", "Textures/Sky/test-s3"}, {"ref", refOf("VolumetricCloudPlane")}}},
		{"wind", maArr(state, "Wind", 2)},
		{"uvWindInfluence", uvInf},
		{"uvOffsets", maObj{{"uv01", maArr(clouds, "UV01Offset", 4)}, {"uv23", maArr(clouds, "UV23Offset", 4)}}},
		{"linearMask", maObj{{"min", maFirst(clouds, "LinearMaskMin")}, {"max", maFirst(clouds, "LinearMaskMax")}, {"rotation", maFirst(clouds, "LinearMaskRotation")}}},
		{"distanceFadeRatio", maFirst(clouds, "DistanceFadeRatio")},
		{"volumetric", maObj{
			{"tiling", maArr(vol, "VolumetricLayerTiling", 2)}, {"ka", maFirst(vol, "Ka")}, {"kd", maFirst(vol, "Kd")}, {"kg", maFirst(vol, "Kg")}, {"ksc", maFirst(vol, "Ksc")}, {"krim", maFirst(vol, "Krim")},
			{"glowSize", maFirst(vol, "GlowSize")}, {"wrapAmount", maFirst(vol, "WrapAmount")},
			{"ambientThin", maArr(vol, "AmbientColorThin", 4)}, {"ambientDense", maArr(vol, "AmbientColorDense", 4)},
			{"levelLow", maFirst(vol, "LevelLow")}, {"levelMid", maFirst(vol, "LevelMid")}, {"levelHigh", maFirst(vol, "LevelHigh")}, {"parallaxScale", maFirst(vol, "ParallaxScale")},
			{"gradient", maArr(vol, "Gradient", 4)}, {"minSamples", maFirst(vol, "MinSamples")}, {"maxSamples", maFirst(vol, "MaxSamples")}, {"normalMipBias", maFirst(vol, "NormalMipBias")}, {"normalWrapBias", maFirst(vol, "NormalWrapBias")},
		}},
		{"simple", maObj{{"alphamap", simpleRef}, {"tiling", maArr(simple, "SimpleLayerTiling", 2)}, {"note", "Alphamap null: nothing to draw "}}},
		{"panorama", maObj{{"rotation", maFirst(pano, "Rotation")}, {"uvMaxY", maFirst(pano, "PanoramicUVMaxY")}}},
		{"sources", sources},
	}
	dds := bufs["texture"]
	if len(dds) < 128 || string(dds[:4]) != "DDS " {
		return fmt.Errorf("test-s3: not a DDS")
	}
	le := binary.LittleEndian
	h, wd, fl, bits, mask := le.Uint32(dds[12:]), le.Uint32(dds[16:]), le.Uint32(dds[80:]), le.Uint32(dds[88:]), le.Uint32(dds[92:])
	if wd != 128 || h != 128 || fl != 0x20000 || bits != 8 || mask != 0xff {
		return fmt.Errorf("test-s3: expected 128x128 L8, got %dx%d flags %d bits %d", wd, h, fl, bits)
	}
	return maEmit("sky-clouds", a, []maFile{
		{"arica/sky-clouds/cloud-alpha.bin", append([]byte(nil), dds[128:128+128*128]...)},
		{"arica/sky-clouds/manifest.json", []byte(maStringify(manifest) + "\n")},
	})
}
