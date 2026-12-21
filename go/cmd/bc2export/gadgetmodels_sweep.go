package main

// sensor-sweep (build-sensor-sweep.js), see gadgetmodels.go.

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"bytes"
	"compress/zlib"
	"hash/crc32"
	"strings"
)

func gmPngChunk(typ string, data []byte) []byte {
	out := make([]byte, 12+len(data))
	binary.BigEndian.PutUint32(out, uint32(len(data)))
	copy(out[4:], typ)
	copy(out[8:], data)
	binary.BigEndian.PutUint32(out[8+len(data):], crc32.ChecksumIEEE(out[4:8+len(data)]))
	return out
}

func gmEncodePng(w, h int, rgba []byte) []byte {
	raw := make([]byte, (w*4+1)*h)
	for y := 0; y < h; y++ {
		copy(raw[y*(w*4+1)+1:], rgba[y*w*4:(y+1)*w*4])
	}
	ihdr := make([]byte, 13)
	binary.BigEndian.PutUint32(ihdr, uint32(w))
	binary.BigEndian.PutUint32(ihdr[4:], uint32(h))
	ihdr[8], ihdr[9] = 8, 6
	var out []byte
	out = append(out, 137, 80, 78, 71, 13, 10, 26, 10)
	out = append(out, gmPngChunk("IHDR", ihdr)...)
	out = append(out, gmPngChunk("IDAT", gmDeflate(raw))...)
	return append(out, gmPngChunk("IEND", nil)...)
}

func gmFld(n map[string]any, k string) map[string]any {
	ch, _ := n["children"].([]any)
	for _, c := range ch {
		m, _ := c.(map[string]any)
		if at, _ := m["attrs"].(map[string]any); at != nil && at["name"] == k {
			return m
		}
	}
	return nil
}

func gmNums(n map[string]any, k string) []float64 {
	l, _ := n[k].([]any)
	out := make([]float64, len(l))
	for i, v := range l {
		out[i], _ = v.(float64)
	}
	return out
}

func gmRunSensorSweep(args []string) error {
	a, err := gmParse("sensor-sweep", args)
	if err != nil {
		return err
	}
	const (
		icon   = "UIHudIcon_MotionRadarSweep"
		aw, ah = 1024, 512
		frames = 10
		fw     = 48
	)
	dds, err := gmRead(a.fe, "textures/Menu/minimap/icons0.dds")
	if err != nil {
		return err
	}
	if len(dds) < 128+aw*ah*4 {
		return fmt.Errorf("icons0.dds: %d bytes, too short for 1024x512 at 32 bpp", len(dds))
	}
	u32 := func(o int) uint32 { return binary.LittleEndian.Uint32(dds[o:]) }
	if u32(12) != ah || u32(16) != aw || u32(88) != 32 || u32(84) != 0 {
		return fmt.Errorf("icons0.dds: not 1024x512 uncompressed 32 bpp")
	}
	dbx, err := gmRead(a.fe, "dbx/Menu/minimap/icons_data.dbx.json")
	if err != nil {
		return err
	}
	var doc struct {
		Tree []any `json:"tree"`
	}
	if err := json.Unmarshal(dbx, &doc); err != nil {
		return err
	}
	inst := map[string]map[string]any{}
	var order []string
	var walk func(n map[string]any)
	walk = func(n map[string]any) {
		if n["tag"] == "instance" {
			at, _ := n["attrs"].(map[string]any)
			guid := strings.ToLower(fmt.Sprint(at["guid"]))
			if _, ok := inst[guid]; !ok {
				order = append(order, guid)
			}
			inst[guid] = n
		}
		ch, _ := n["children"].([]any)
		for _, c := range ch {
			if m, ok := c.(map[string]any); ok {
				walk(m)
			}
		}
	}
	walk(map[string]any{"children": doc.Tree})
	var group map[string]any
	for _, guid := range order {
		n := inst[guid]
		at, _ := n["attrs"].(map[string]any)
		if f := gmFld(n, "Icon"); at["type"] == "UI.UIAnimatedTextureGroup" && f != nil && f["text"] == icon {
			group = n
			break
		}
	}
	if group == nil {
		return fmt.Errorf("%s not in icons_data.dbx.json", icon)
	}
	width, height, fps := gmNums(gmFld(group, "Width"), "int32"), gmNums(gmFld(group, "Height"), "int32"), gmNums(gmFld(group, "FrameRate"), "int32")
	var rects [][4]int
	fr, _ := gmFld(group, "Frames")["children"].([]any)
	for _, c := range fr {
		ref := strings.ToLower(fmt.Sprint(c.(map[string]any)["attrs"].(map[string]any)["ref"]))
		uv := gmNums(gmFld(inst[ref], "UVRect"), "float32")
		rects = append(rects, [4]int{int(gmRound(uv[0] * aw)), int(gmRound(uv[1] * ah)), int(gmRound(uv[2] * aw)), int(gmRound(uv[3] * ah))})
	}
	if len(rects) != frames || width[0] != 96 || height[0] != 96 || fps[0] != 20 {
		return fmt.Errorf("unexpected sweep group")
	}
	strip := make([]byte, frames*fw*fw*4)
	for i, r := range rects {
		x0, y0, x1, y1 := r[0], r[1], r[2], r[3]
		if x1-x0 != fw || y1-y0 != fw {
			return fmt.Errorf("frame %d: rect %dx%d, expected %dx%d", i+1, x1-x0, y1-y0, fw, fw)
		}
		for y := 0; y < fw; y++ {
			for x := 0; x < fw; x++ {
				s := 128 + ((y0+y)*aw+x0+x)*4
				o := (y*frames*fw + i*fw + x) * 4 // BGRA -> RGBA
				strip[o], strip[o+1], strip[o+2], strip[o+3] = dds[s+2], dds[s+1], dds[s], dds[s+3]
			}
		}
	}
	return gmWriteAll(a, "sensor-sweep", []gmOut{{"minimap/sensor-sweep.png", gmEncodePng(frames*fw, fw, strip)}})
}

// gmDeflate is a zlib stream at best compression (the Go standard library's own encoder).
func gmDeflate(raw []byte) []byte {
	var b bytes.Buffer
	w, _ := zlib.NewWriterLevel(&b, zlib.BestCompression)
	w.Write(raw)
	w.Close()
	return b.Bytes()
}
