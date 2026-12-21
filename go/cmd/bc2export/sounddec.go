package main

// The decoders of the sound step (export_sound.py, "decoder" part): Wave containers, SNS streams, EA-XAS and EALayer3 v2.
// EA-XAS and the stored PCM are reproduced bit for bit. The MPEG frames rebuilt from the EALayer3 granules are decoded by
// the vendored pure-Go decoder internal/mp3 (github.com/hajimehoshi/go-mp3 v0.3.4, Apache-2.0, with two fixes: MS stereo over all 576 lines, ffmpeg-style s16 rounding)

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io"

	"bc2export/internal/mp3"
)

var soundRateByWord14 = []int{48000, 44100, 32000, 24000, 22050, 16000, 12000, 11025}

const soundMetricFrames = 2_000_000

// ---- containers

type sItem struct {
	size, off int
	kind      byte // S stream, 4 stub, T table, 0 empty, ? other
}

type sWaveHdr struct {
	a, total, seg0, channels, seg2, f14 uint32
	items                               []sItem
}

func parseWave(d []byte) (*sWaveHdr, error) {
	base := 0
	if len(d) >= 8 && string(d[:8]) == "RES\x02Wave" {
		if len(d) < 0x40 {
			return nil, fmt.Errorf("RES prefix too short")
		}
		a, b := binary.LittleEndian.Uint32(d[0x38:]), binary.LittleEndian.Uint32(d[0x3c:])
		if int(a) != len(d)-0x40 || int(b) != len(d)-0x40 {
			return nil, fmt.Errorf("RES prefix sizes do not match")
		}
		base = 0x40
	}
	if len(d) < base+0x18 {
		return nil, fmt.Errorf("Wave header too short")
	}
	le := binary.LittleEndian
	w := &sWaveHdr{a: le.Uint32(d[base:]), total: le.Uint32(d[base+4:]), seg0: le.Uint32(d[base+8:]),
		channels: le.Uint32(d[base+12:]), seg2: le.Uint32(d[base+16:]), f14: le.Uint32(d[base+20:])}
	o := base + 0x18
	for o+4 <= len(d) {
		z := int(le.Uint32(d[o:]))
		if o+4+z > len(d) {
			return nil, fmt.Errorf("item at %#x of size %#x runs past the end (%#x)", o, z, len(d))
		}
		var kind byte
		switch {
		case z == 0:
			kind = '0'
		case z == 4: // checked first: the sample count may start with byte 0x48
			kind = '4'
		case d[o+4] == 0x48:
			kind = 'S'
		case d[o+4] == 0x01:
			kind = 'T'
		default:
			kind = '?'
		}
		w.items = append(w.items, sItem{z, o + 4, kind})
		o = (o + 4 + z + 3) &^ 3
	}
	return w, nil
}

type snsBlock struct{ off, size, samples int }

type snsInfo struct {
	version, codec, channels, rate, typ, loopFlag, samples int
	blocks                                                 []snsBlock
	codecName                                              string
}

func parseSns(h []byte) (*snsInfo, error) {
	if len(h) < 12 || h[0] != 0x48 || int(h[1])<<16|int(h[2])<<8|int(h[3]) != 12 {
		return nil, fmt.Errorf("no SNS header block")
	}
	w1, w2 := binary.BigEndian.Uint32(h[4:]), binary.BigEndian.Uint32(h[8:])
	info := &snsInfo{version: int(w1 >> 28), codec: int(w1>>24) & 15, channels: int(w1>>18)&63 + 1, rate: int(w1 & 0x3ffff),
		typ: int(w2 >> 30), loopFlag: int(w2>>29) & 1, samples: int(w2 & 0x1fffffff)}
	o := 12
	ended := false
	for o+4 <= len(h) && !ended {
		bid := h[o]
		sz := int(h[o+1])<<16 | int(h[o+2])<<8 | int(h[o+3])
		if sz < 4 || o+sz > len(h) {
			return nil, fmt.Errorf("bad block %#x size %#x at %#x", bid, sz, o)
		}
		switch bid {
		case 0x44:
			if sz < 8 {
				return nil, fmt.Errorf("short data block")
			}
			info.blocks = append(info.blocks, snsBlock{o, sz, int(binary.BigEndian.Uint32(h[o+4:]))})
		case 0x45:
			ended = true
		default:
			return nil, fmt.Errorf("unknown block %#x at %#x", bid, o)
		}
		o += sz
	}
	sum := 0
	for _, b := range info.blocks {
		sum += b.samples
	}
	if sum != info.samples {
		return nil, fmt.Errorf("block samples do not sum to the header sample count")
	}
	return info, nil
}

// ---- EA-XAS

var xasCoef = [4][2]int{{0, 0}, {240, 0}, {460, -208}, {392, -220}}

var xasLevels = func() (l [21][16]int) {
	for sh := 5; sh <= 20; sh++ {
		for n := 0; n < 16; n++ {
			v := n
			if n > 7 {
				v = n - 16
			}
			l[sh][n] = v * (1 << sh)
		}
	}
	return
}()

func clip16(v int) int {
	if v > 32767 {
		return 32767
	}
	if v < -32768 {
		return -32768
	}
	return v
}

// xasFrame decodes one 76-byte frame into out[0:128].
func xasFrame(b []byte, o int, out []int16) error {
	for g := 0; g < 4; g++ {
		p := o + g*4
		w0 := int(b[p]) | int(b[p+1])<<8
		w1 := int(b[p+2]) | int(b[p+3])<<8
		idx := w0 & 15
		if idx > 3 {
			return fmt.Errorf("XAS coefficient index %d", idx)
		}
		c1, c2 := xasCoef[idx][0], xasCoef[idx][1]
		h2 := w0 & 0xfff0
		if w0&0x8000 != 0 {
			h2 -= 0x10000
		}
		h1 := w1 & 0xfff0
		if w1&0x8000 != 0 {
			h1 -= 0x10000
		}
		levels := &xasLevels[20-(w1&15)]
		q := g * 32
		out[q] = int16(h2)
		out[q+1] = int16(h1)
		q += 2
		for r := o + 16 + g; r < o+76+g; r += 4 {
			byt := int(b[r])
			v := clip16((levels[byt>>4] + c1*h1 + c2*h2 + 128) >> 8)
			h2 = v
			w := clip16((levels[byt&15] + c1*v + c2*h1 + 128) >> 8)
			h1 = w
			out[q] = int16(v)
			out[q+1] = int16(w)
			q += 2
		}
	}
	return nil
}

func decodeXAS(h []byte, info *snsInfo) ([]int16, error) {
	ch := info.channels
	outs := make([][]int16, ch)
	var frame [128]int16
	for _, blk := range info.blocks {
		body := blk.size - 8
		frames := body / (76 * ch)
		if body%(76*ch) != 0 || frames*128 < blk.samples {
			return nil, fmt.Errorf("XAS block size %#x does not fit %d samples", blk.size, blk.samples)
		}
		marks := make([]int, ch)
		for c := range outs {
			marks[c] = len(outs[c])
		}
		for f := 0; f < frames; f++ {
			for c := 0; c < ch; c++ {
				if err := xasFrame(h, blk.off+8+(f*ch+c)*76, frame[:]); err != nil {
					return nil, err
				}
				outs[c] = append(outs[c], frame[:]...)
			}
		}
		for c := range outs {
			outs[c] = outs[c][:marks[c]+blk.samples]
		}
	}
	if ch == 1 {
		return outs[0], nil
	}
	out := make([]int16, ch*len(outs[0]))
	for c := 0; c < ch; c++ {
		for i, v := range outs[c] {
			out[i*ch+c] = v
		}
	}
	return out, nil
}

// ---- bit helpers

// getBits reads n (<= 64) bits starting at bit position pos, most significant bit first.
func getBits(b []byte, pos, n int) uint64 {
	var v uint64
	for n > 0 {
		avail := 8 - pos&7
		take := avail
		if n < take {
			take = n
		}
		bits := (uint64(b[pos>>3]) >> uint(avail-take)) & (1<<uint(take) - 1)
		v = v<<uint(take) | bits
		pos += take
		n -= take
	}
	return v
}

type bitWriter struct {
	buf []byte
	pos int
}

func (w *bitWriter) put(v uint64, n int) {
	for n > 0 {
		avail := 8 - w.pos&7
		take := avail
		if n < take {
			take = n
		}
		bits := byte(v>>uint(n-take)) & byte(1<<uint(take)-1)
		w.buf[w.pos>>3] |= bits << uint(avail-take)
		w.pos += take
		n -= take
	}
}

func (w *bitWriter) copyBits(src []byte, pos, n int) {
	for n > 0 {
		c := 32
		if n < c {
			c = n
		}
		w.put(getBits(src, pos, c), c)
		pos += c
		n -= c
	}
}

// ---- EALayer3 v2 (PCM variant)

type granule struct {
	vi, sri, cm, me, ch, gr int
	scfsi, main             [2]int
	side                    [2]uint64
	nbits                   int
	data                    []byte // frame payload (bit 0 = first bit of the head byte)
	bitStart                int    // first main-data bit in data
	pcm, pcmAt              int
}

func parseGranule(h []byte, fo int) (*granule, int, error) {
	if fo+2 > len(h) {
		return nil, 0, fmt.Errorf("truncated EA frame")
	}
	w := int(h[fo])<<8 | int(h[fo+1])
	size := w & 0xfff
	p := fo + 2
	pcm, common := 0, 0
	ext := w >> 15
	if ext != 0 {
		if p+4 > len(h) {
			return nil, 0, fmt.Errorf("truncated EA frame")
		}
		v := binary.BigEndian.Uint32(h[p:])
		mode, off := v>>30, (v>>20)&0x3ff
		pcm, common = int((v>>10)&0x3ff), int(v&0x3ff)
		p += 4
		if mode != 0 || off != 0 {
			return nil, 0, fmt.Errorf("EA frame with offset mode %d, offset %d", mode, off)
		}
	}
	end := fo + size
	if end > len(h) || end <= p {
		return nil, 0, fmt.Errorf("EA frame size out of range")
	}
	data := h[p:end]
	tot := (end - p) * 8
	pos := 0
	take := func(n int) (uint64, error) {
		if pos+n > tot {
			return 0, fmt.Errorf("EA frame bits run out")
		}
		v := getBits(data, pos, n)
		pos += n
		return v, nil
	}
	head, _ := take(8)
	if head == 0 {
		return nil, 0, fmt.Errorf("empty EA frame")
	}
	g := &granule{vi: int(head >> 6), sri: int(head>>4) & 3, cm: int(head>>2) & 3, me: int(head) & 3}
	mpeg1 := g.vi == 3
	g.ch = 2
	if g.cm == 3 {
		g.ch = 1
	}
	v, err := take(1)
	if err != nil {
		return nil, 0, err
	}
	g.gr = int(v)
	if mpeg1 && g.gr != 0 {
		for i := 0; i < g.ch; i++ {
			v, err := take(4)
			if err != nil {
				return nil, 0, err
			}
			g.scfsi[i] = int(v)
		}
	}
	sb := 51
	if mpeg1 {
		sb = 47
	}
	for i := 0; i < g.ch; i++ {
		m, err := take(12)
		if err != nil {
			return nil, 0, err
		}
		s, err := take(sb)
		if err != nil {
			return nil, 0, err
		}
		g.main[i], g.side[i] = int(m), s
	}
	g.nbits = g.main[0] + g.main[1]
	cm := (pos + g.nbits + 7) / 8
	hdr := 2
	if ext != 0 {
		hdr = 6
	}
	if hdr+cm+pcm*2*g.ch != size || (ext != 0 && common != cm) {
		return nil, 0, fmt.Errorf("EA frame sizes inconsistent")
	}
	g.data = data
	g.bitStart = pos
	g.pcm = pcm
	g.pcmAt = p + cm
	return g, size, nil
}

func silentGranule(like *granule) *granule {
	return &granule{vi: like.vi, sri: like.sri, cm: like.cm, me: like.me, ch: like.ch, gr: 1}
}

var mpegRates = map[int]map[int]int{
	3: {0: 44100, 1: 48000, 2: 32000},
	2: {0: 22050, 1: 24000, 2: 16000},
	0: {0: 11025, 1: 12000, 2: 8000},
}

// rebuildMpeg builds standard MPEG audio frames (top bitrate, bit reservoir for the rare frame that does not fit).
func rebuildMpeg(granules []*granule) (buf []byte, nframes, perFrame, rate int, err error) {
	c0 := granules[0]
	mpeg1 := c0.vi == 3
	rt, ok := mpegRates[c0.vi][c0.sri]
	if !ok {
		return nil, 0, 0, 0, fmt.Errorf("unsupported MPEG version %d / rate index %d", c0.vi, c0.sri)
	}
	rate = rt
	ch := c0.ch
	var groups [][]*granule
	var frame, side, reservoir int
	if mpeg1 {
		if len(granules)%2 != 0 {
			granules = append(append([]*granule{}, granules...), silentGranule(c0))
		}
		for i := 0; i < len(granules); i += 2 {
			groups = append(groups, granules[i:i+2])
		}
		frame = 144 * 320000 / rate
		side = 32
		if ch == 1 {
			side = 17
		}
		reservoir = 511
		perFrame = 1152
	} else {
		for _, g := range granules {
			groups = append(groups, []*granule{g})
		}
		frame = 72 * 160000 / rate
		side = 17
		if ch == 1 {
			side = 9
		}
		reservoir = 255
		perFrame = 576
	}
	pay := frame - 4 - side
	buf = make([]byte, frame*len(groups))
	wp := 0
	for gi, group := range groups {
		g0 := group[0]
		hdr := uint32(0x7ff)<<21 | uint32(g0.vi)<<19 | 1<<17 | 1<<16 | 14<<12 | uint32(g0.sri)<<10 | uint32(g0.cm)<<6 | uint32(g0.me)<<4 | 3<<2
		mbn := 0
		for _, g := range group {
			mbn += g.nbits
		}
		ln := (mbn + 7) / 8
		mw := &bitWriter{buf: make([]byte, ln)}
		for _, g := range group {
			mw.copyBits(g.data, g.bitStart, g.nbits)
		}
		mbytes := mw.buf
		here := gi * pay
		start := wp
		if here-reservoir > start {
			start = here - reservoir
		}
		if start+ln > here+pay {
			return nil, 0, 0, 0, fmt.Errorf("MPEG frame does not fit even with the bit reservoir")
		}
		sv := &bitWriter{buf: make([]byte, side)}
		begin := uint64(here - start)
		if mpeg1 {
			sn := 3
			if ch == 1 {
				sn = 5
			}
			sv.put(begin, 9)
			sv.put(0, sn)
			for i := 0; i < ch; i++ {
				sv.put(uint64(group[1].scfsi[i]), 4)
			}
			for _, g := range group {
				for i := 0; i < ch; i++ {
					sv.put(uint64(g.main[i]), 12)
					sv.put(g.side[i], 47)
				}
			}
		} else {
			sn := 2
			if ch == 1 {
				sn = 1
			}
			sv.put(begin, 8)
			sv.put(0, sn)
			for i := 0; i < ch; i++ {
				sv.put(uint64(g0.main[i]), 12)
				sv.put(g0.side[i], 51)
			}
		}
		if sv.pos != side*8 {
			return nil, 0, 0, 0, fmt.Errorf("side info size")
		}
		o := gi * frame
		binary.BigEndian.PutUint32(buf[o:], hdr)
		copy(buf[o+4:o+4+side], sv.buf)
		lp := start
		for i := 0; i < ln; {
			fi, ofs := lp/pay, lp%pay
			part := pay - ofs
			if ln-i < part {
				part = ln - i
			}
			bo := fi*frame + 4 + side + ofs
			copy(buf[bo:bo+part], mbytes[i:i+part])
			i += part
			lp += part
		}
		wp = start + ln
	}
	return buf, len(groups), perFrame, rate, nil
}

type plainReader struct{ r io.Reader }

func (p plainReader) Read(b []byte) (int, error) { return p.r.Read(b) }

// decodeMP3 returns interleaved stereo s16le (go-mp3 duplicates a mono channel).
func decodeMP3(data []byte, want int) ([]byte, error) {
	dec, err := mp3.NewDecoder(plainReader{bytes.NewReader(data)})
	if err != nil {
		return nil, err
	}
	out := make([]byte, 0, want)
	tmp := make([]byte, 64<<10)
	for {
		n, err := dec.Read(tmp)
		out = append(out, tmp[:n]...)
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}

type eal3Stats struct{ streams, pcmSamples, tailTrim int }

func decodeEAL3(h []byte, info *snsInfo) ([]int16, *eal3Stats, error) {
	chs := info.channels
	var streams [][]*granule
	var layout []int
	sumLayout := func() int {
		s := 0
		for _, l := range layout {
			s += l
		}
		return s
	}
	for _, blk := range info.blocks {
		p := blk.off + 8
		end := blk.off + blk.size
		rr := 0
		for p < end {
			g, fs, err := parseGranule(h, p)
			if err != nil {
				return nil, nil, err
			}
			if sumLayout() < chs { // the first round of the first block fixes the layout
				layout = append(layout, g.ch)
				streams = append(streams, nil)
				rr = len(layout) - 1
			}
			if g.ch != layout[rr] {
				return nil, nil, fmt.Errorf("stream layout changes")
			}
			if s := streams[rr]; len(s) > 0 && g.vi == 3 && g.gr == s[len(s)-1].gr {
				return nil, nil, fmt.Errorf("MPEG1 granule index does not alternate")
			}
			streams[rr] = append(streams[rr], g)
			if sumLayout() >= chs {
				rr = (rr + 1) % len(layout)
			}
			p += fs
		}
		if rr != 0 || sumLayout() != chs {
			return nil, nil, fmt.Errorf("block ends inside a granule round")
		}
	}
	st := &eal3Stats{streams: len(streams)}
	total := info.samples
	outs := make([][]int16, len(streams))
	for si, gr := range streams {
		lch := layout[si]
		mpegBytes, nframes, perFrame, rate, err := rebuildMpeg(gr)
		if err != nil {
			return nil, nil, err
		}
		if rate != info.rate {
			return nil, nil, fmt.Errorf("MPEG rate %d != SNS rate %d", rate, info.rate)
		}
		want := nframes * perFrame
		raw, err := decodeMP3(mpegBytes, want*4)
		if err != nil {
			return nil, nil, err
		}
		if len(raw) != want*4 {
			return nil, nil, fmt.Errorf("mp3 decoder returned %d samples, expected %d", len(raw)/4, want)
		}
		pcm := make([]int16, want*lch)
		for i := 0; i < want; i++ {
			pcm[i*lch] = int16(binary.LittleEndian.Uint16(raw[4*i:]))
			if lch == 2 {
				pcm[i*lch+1] = int16(binary.LittleEndian.Uint16(raw[4*i+2:]))
			}
		}
		for i, g := range gr {
			if g.pcm != 0 {
				base := i * 576 * lch
				n := g.pcm * lch
				if g.pcmAt+2*n > len(h) || base+n > len(pcm) {
					return nil, nil, fmt.Errorf("stored PCM out of range")
				}
				for k := 0; k < n; k++ {
					pcm[base+k] = int16(binary.BigEndian.Uint16(h[g.pcmAt+2*k:]))
				}
				st.pcmSamples += g.pcm
			}
		}
		if len(pcm)/lch < total {
			return nil, nil, fmt.Errorf("decoded %d samples, declared %d", len(pcm)/lch, total)
		}
		st.tailTrim = len(pcm)/lch - total
		outs[si] = pcm[:total*lch]
	}
	if len(outs) == 1 {
		return outs[0], st, nil
	}
	out := make([]int16, chs*total)
	c := 0
	for si, pcm := range outs {
		lch := layout[si]
		for k := 0; k < lch; k++ {
			for i := 0; i < total; i++ {
				out[i*chs+c] = pcm[i*lch+k]
			}
			c++
		}
	}
	return out, st, nil
}

func decodeSns(h []byte) ([]int16, *snsInfo, *eal3Stats, error) {
	info, err := parseSns(h)
	if err != nil {
		return nil, nil, nil, err
	}
	var pcm []int16
	var st *eal3Stats
	switch info.codec {
	case 4:
		pcm, err = decodeXAS(h, info)
		info.codecName = "EA-XAS"
	case 6:
		pcm, st, err = decodeEAL3(h, info)
		info.codecName = "EALayer3v2-PCM"
	default:
		return nil, nil, nil, errSoundRaw{fmt.Sprintf("codec nibble %d", info.codec)}
	}
	if err != nil {
		return nil, nil, nil, err
	}
	if len(pcm) != info.samples*info.channels {
		return nil, nil, nil, fmt.Errorf("decoded %d values for %d x %d", len(pcm), info.samples, info.channels)
	}
	return pcm, info, st, nil
}

// errSoundRaw is NotImplementedError: the entry stays raw instead of failing.
type errSoundRaw struct{ msg string }

func (e errSoundRaw) Error() string { return e.msg }
