// Package meshset reads the shader tables of a mesh set resource and the subset names of a MeshData resource.
// Port of export_tools/meshset.py.
package meshset

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"regexp"

	"bc2export/internal/fbrb"
)

var guidRe = regexp.MustCompile(`([\x20-\x7e]+/[0-9A-Fa-f]{8}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{12})\x00`)
var guidFull = regexp.MustCompile(`^[\x20-\x7e]+/[0-9A-Fa-f]{8}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{12}$`)

type Set struct {
	ID      string
	Shaders []string
}

type Lod struct {
	Slots int
	Sets  []Set
}

type Parsed struct {
	LodSettings string
	LodCount    int
	Lods        []Lod
}

func cstr(data []byte, pos int) (string, int, error) {
	end := bytes.IndexByte(data[pos:], 0)
	if end < 0 {
		return "", 0, fmt.Errorf("unterminated string at %d", pos)
	}
	return fbrb.Latin1(data[pos : pos+end]), pos + end + 1, nil
}

// ParseSet reads head (u32 0x2a, u8 0, lod settings path, u32 lod count) and the LOD blocks.
func ParseSet(data []byte) (*Parsed, error) {
	if len(data) < 6 || binary.LittleEndian.Uint32(data) != 0x2A || data[4] != 0 {
		return nil, fmt.Errorf("unexpected mesh set head")
	}
	settings, pos, err := cstr(data, 5)
	if err != nil {
		return nil, err
	}
	lodCount := int(binary.LittleEndian.Uint32(data[pos:]))
	pos += 4
	out := &Parsed{LodSettings: settings, LodCount: lodCount}
	for len(out.Lods) < lodCount {
		loc := guidRe.FindIndex(data[pos:])
		if loc == nil {
			return nil, fmt.Errorf("LOD block %d of %d not found", len(out.Lods), lodCount)
		}
		start := pos + loc[0]
		slots, sets := int(data[start-2]), int(data[start-1])
		pos = start
		lod := Lod{Slots: slots}
		for s := 0; s < sets; s++ {
			var name string
			name, pos, err = cstr(data, pos)
			if err != nil {
				return nil, err
			}
			if !guidFull.MatchString(name) {
				return nil, fmt.Errorf("set id expected, got %q", name)
			}
			shaders := make([]string, 0, slots)
			for k := 0; k < slots; k++ {
				var sh string
				sh, pos, err = cstr(data, pos)
				if err != nil {
					return nil, err
				}
				shaders = append(shaders, sh)
			}
			lod.Sets = append(lod.Sets, Set{name, shaders})
		}
		out.Lods = append(out.Lods, lod)
	}
	return out, nil
}

// SubsetNames returns the subset names of a MeshData resource in file order.
func SubsetNames(data []byte) ([]string, error) {
	if len(data) < 7 {
		return nil, fmt.Errorf("short MeshData")
	}
	count := int(data[6])
	pos := 7
	var out []string
	for i := 0; i < count; i++ {
		name, p, err := cstr(data, pos)
		if err != nil {
			return nil, err
		}
		if p+19 >= len(data) {
			return nil, fmt.Errorf("short MeshData subset %d", i)
		}
		paletteN := int(data[p+19])
		pos = p + 22 + 2*paletteN
		out = append(out, name)
	}
	return out, nil
}
