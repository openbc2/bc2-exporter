package main

// Readers used by the unit tests to verify what the exporter's writers produce (writeWav, pngBytes).

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"fmt"
	"io"
)

// pngPixels returns IHDR, PLTE and the inflated IDAT data of a PNG: what its pixels are, whatever the zlib stream looks like.
func pngPixels(b []byte) (ihdr, plte, pix []byte, err error) {
	if len(b) < 8 || string(b[:8]) != "\x89PNG\r\n\x1a\n" {
		return nil, nil, nil, fmt.Errorf("not a PNG")
	}
	var idat []byte
	for pos := 8; pos+8 <= len(b); {
		n := int(binary.BigEndian.Uint32(b[pos:]))
		tag := string(b[pos+4 : pos+8])
		if pos+12+n > len(b) {
			return nil, nil, nil, fmt.Errorf("truncated PNG")
		}
		body := b[pos+8 : pos+8+n]
		switch tag {
		case "IHDR":
			ihdr = body
		case "PLTE":
			plte = body
		case "IDAT":
			idat = append(idat, body...)
		}
		pos += 12 + n
	}
	zr, err := zlib.NewReader(bytes.NewReader(idat))
	if err != nil {
		return nil, nil, nil, err
	}
	pix, err = io.ReadAll(zr)
	return ihdr, plte, pix, err
}

type wavParts struct {
	ch, rate int
	pcm      []int16
	other    []byte // every byte but the PCM data
}

func parseWavFile(d []byte) *wavParts {
	if len(d) < 12 || string(d[:4]) != "RIFF" {
		return nil
	}
	le := binary.LittleEndian
	p := &wavParts{}
	o := 12
	for o+8 <= len(d) {
		tag, z := string(d[o:o+4]), int(le.Uint32(d[o+4:]))
		if o+8+z > len(d) {
			return nil
		}
		if tag == "data" {
			p.pcm = make([]int16, z/2)
			for i := range p.pcm {
				p.pcm[i] = int16(le.Uint16(d[o+8+2*i:]))
			}
		} else {
			if tag == "fmt " && z >= 8 {
				p.ch, p.rate = int(le.Uint16(d[o+10:])), int(le.Uint32(d[o+12:]))
			}
			p.other = append(p.other, d[o:o+8+z]...)
		}
		o += 8 + z + (z & 1)
	}
	if p.ch == 0 {
		return nil
	}
	return p
}
