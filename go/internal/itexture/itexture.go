// Package itexture reads the ITexture header and writes the stored mips as a DDS file.
// Port of export_tools/texlib.py (header) and export_textures.py (DDS).
package itexture

import (
	"encoding/binary"
	"fmt"
)

const (
	HeaderSize = 0x5C
	mipSlots   = 15
)

// Info is the parsed header.
type Info struct {
	Version, Flag, Format, Field0C uint32
	Width, Height, Field18, Mips   int
	MipSizes                       []int
	Faces                          int
}

// FormatInfo: name in the index, DDS kind.
type FormatInfo struct{ Name, Kind string }

var Formats = map[uint32]FormatInfo{
	0:  {"DXT1", "DXT1"},
	1:  {"DXT3", "DXT3"},
	2:  {"DXT5", "DXT5"},
	9:  {"ARGB8 (bytes B G R A)", "BGRA8"},
	10: {"single 8-bit channel, row pitch at least 4", "L8"},
	13: {"RGBA16F", "RGBA16F"},
	18: {"DXT1, normal map", "DXT1"},
	19: {"DXT5, normal map", "DXT5"},
	20: {"DXT5, normal map, RGA layout", "DXT5"},
}

var le = binary.LittleEndian

// ReadHeader parses the 0x5C byte header.
func ReadHeader(data []byte) (Info, error) {
	var in Info
	if len(data) < HeaderSize {
		return in, fmt.Errorf("shorter than the header")
	}
	in.Version = le.Uint32(data[0:])
	in.Flag = le.Uint32(data[4:])
	in.Format = le.Uint32(data[8:])
	in.Field0C = le.Uint32(data[12:])
	in.Width = int(le.Uint32(data[16:]))
	in.Height = int(le.Uint32(data[20:]))
	in.Field18 = int(le.Uint32(data[24:]))
	in.Mips = int(le.Uint32(data[28:]))
	for i := 0; i < mipSlots; i++ {
		if i < in.Mips {
			in.MipSizes = append(in.MipSizes, int(le.Uint32(data[0x20+4*i:])))
		}
	}
	in.Faces = 1
	if in.Flag == 1 {
		in.Faces = 6
	}
	return in, nil
}

func MipDims(w, h, level int) (int, int) {
	return max(1, w>>level), max(1, h>>level)
}

const (
	ddsdCaps, ddsdHeight, ddsdWidth, ddsdPitch, ddsdPixelformat, ddsdMipmapcount, ddsdLinearsize = 0x1, 0x2, 0x4, 0x8, 0x1000, 0x20000, 0x80000
	ddpfAlphapixels, ddpfFourcc, ddpfRgb, ddpfLuminance                                          = 0x1, 0x4, 0x40, 0x20000
	ddscapsComplex, ddscapsTexture, ddscapsMipmap                                                = 0x8, 0x1000, 0x400000
	ddscaps2CubeAll                                                                              = 0x200 | 0x400 | 0x800 | 0x1000 | 0x2000 | 0x4000 | 0x8000
)

func put32(b []byte, v ...uint32) []byte {
	for _, x := range v {
		b = le.AppendUint32(b, x)
	}
	return b
}

func ddsHeader(kind string, width, height, mips int, cube bool) []byte {
	flags := uint32(ddsdCaps | ddsdHeight | ddsdWidth | ddsdPixelformat)
	caps := uint32(ddscapsTexture)
	if mips > 1 {
		flags |= ddsdMipmapcount
		caps |= ddscapsComplex | ddscapsMipmap
	}
	caps2 := uint32(0)
	if cube {
		caps |= ddscapsComplex
		caps2 = ddscaps2CubeAll
	}
	var pitch uint32
	var pixel []byte
	switch kind {
	case "DXT1", "DXT3", "DXT5":
		flags |= ddsdLinearsize
		per := 16
		if kind == "DXT1" {
			per = 8
		}
		pitch = uint32(max(1, (width+3)/4) * max(1, (height+3)/4) * per)
		pixel = put32(nil, 32, ddpfFourcc)
		pixel = append(pixel, kind...)
		pixel = put32(pixel, 0, 0, 0, 0, 0)
	case "BGRA8":
		flags |= ddsdPitch
		pitch = uint32(width * 4)
		pixel = put32(nil, 32, ddpfRgb|ddpfAlphapixels, 0, 32, 0xFF0000, 0xFF00, 0xFF, 0xFF000000)
	case "L8":
		flags |= ddsdPitch
		pitch = uint32(width)
		pixel = put32(nil, 32, ddpfLuminance, 0, 8, 0xFF, 0, 0, 0)
	case "RGBA16F":
		flags |= ddsdPitch
		pitch = uint32(width * 8)
		pixel = put32(nil, 32, ddpfFourcc, 113, 0, 0, 0, 0, 0)
	default:
		panic("unknown DDS kind " + kind)
	}
	head := []byte("DDS ")
	head = put32(head, 124, flags, uint32(height), uint32(width), pitch, 0, uint32(mips))
	head = append(head, make([]byte, 44)...)
	head = append(head, pixel...)
	head = put32(head, caps, caps2, 0, 0, 0)
	if len(head) != 128 {
		panic(fmt.Sprintf("DDS header %d bytes", len(head)))
	}
	return head
}

// ToDDS returns the DDS file. Payload mips are the stored ones unchanged, except format 10, whose rows lose their padding.
func ToDDS(data []byte, in Info) []byte {
	kind := Formats[in.Format].Kind
	head := ddsHeader(kind, in.Width, in.Height, in.Mips, in.Faces == 6)
	if in.Format != 10 {
		return append(head, data[HeaderSize:]...)
	}
	out := head
	chain := 0
	for _, s := range in.MipSizes {
		chain += s
	}
	for face := 0; face < in.Faces; face++ {
		at := HeaderSize + face*chain
		for level, size := range in.MipSizes {
			w, h := MipDims(in.Width, in.Height, level)
			pitch := (w + 3) &^ 3
			for y := 0; y < h; y++ {
				out = append(out, data[at+y*pitch:at+y*pitch+w]...)
			}
			at += size
		}
	}
	return out
}

// ExpectedDDSSize is 128 + faces * the mips a standard DDS reader consumes.
func ExpectedDDSSize(in Info) int {
	kind := Formats[in.Format].Kind
	total := 0
	for level := 0; level < in.Mips; level++ {
		w, h := MipDims(in.Width, in.Height, level)
		switch kind {
		case "DXT1":
			total += max(1, (w+3)/4) * max(1, (h+3)/4) * 8
		case "DXT3", "DXT5":
			total += max(1, (w+3)/4) * max(1, (h+3)/4) * 16
		case "BGRA8":
			total += w * h * 4
		case "L8":
			total += w * h
		case "RGBA16F":
			total += w * h * 8
		}
	}
	return 128 + in.Faces*total
}
