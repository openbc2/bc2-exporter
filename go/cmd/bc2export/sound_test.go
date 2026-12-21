package main

import (
	"bytes"
	"encoding/binary"
	"math"
	"os"
	"testing"
)

func TestSoundBitWriterRoundTrip(t *testing.T) {
	w := &bitWriter{buf: make([]byte, 16)}
	w.put(0x5, 3)
	w.put(0x1234567890abc, 51)
	w.put(0x3, 2)
	w.copyBits([]byte{0xa5, 0x5a}, 3, 11)
	if got := getBits(w.buf, 0, 3); got != 0x5 {
		t.Fatalf("3 bits: %x", got)
	}
	if got := getBits(w.buf, 3, 51); got != 0x1234567890abc {
		t.Fatalf("51 bits: %x", got)
	}
	if got := getBits(w.buf, 54, 2); got != 3 {
		t.Fatalf("2 bits: %x", got)
	}
	if got, want := getBits(w.buf, 56, 11), getBits([]byte{0xa5, 0x5a}, 3, 11); got != want {
		t.Fatalf("copied bits: %x want %x", got, want)
	}
}

func TestSoundParseWave(t *testing.T) {
	d := make([]byte, 0x18)
	binary.LittleEndian.PutUint32(d[4:], 1000) // total
	binary.LittleEndian.PutUint32(d[12:], 2)   // channels
	d = binary.LittleEndian.AppendUint32(d, 0) // empty item
	d = binary.LittleEndian.AppendUint32(d, 4) // stub
	d = binary.LittleEndian.AppendUint32(d, 1000)
	w, err := parseWave(d)
	if err != nil {
		t.Fatal(err)
	}
	if w.total != 1000 || w.channels != 2 || len(w.items) != 2 || w.items[0].kind != '0' || w.items[1].kind != '4' {
		t.Fatalf("%+v", w)
	}
	if _, err := parseWave(append(d[:0x18:0x18], 9, 0, 0, 0)); err == nil {
		t.Fatal("an item that runs past the end must fail")
	}
}

func TestSoundXasFrame(t *testing.T) {
	// coefficient index 0, history 0x1230 / 0x4560, shift nibble 0 (level shift 20): every row decodes the nibble * 2^20 >> 8
	b := make([]byte, 76)
	for g := 0; g < 4; g++ {
		binary.LittleEndian.PutUint16(b[g*4:], 0x1230)
		binary.LittleEndian.PutUint16(b[g*4+2:], 0x4560)
	}
	b[16] = 0x10 // group 0, first row: high nibble 1, low nibble 0
	var out [128]int16
	if err := xasFrame(b, 0, out[:]); err != nil {
		t.Fatal(err)
	}
	if out[0] != 0x1230 || out[1] != 0x4560 || out[2] != 4096 || out[3] != 0 {
		t.Fatalf("%v", out[:6])
	}
	b[0] = 4 // coefficient index 4 does not exist
	if err := xasFrame(b, 0, out[:]); err == nil {
		t.Fatal("expected an error")
	}
}

func TestSoundMetricsAndWav(t *testing.T) {
	pcm := []int16{0, 100, -100, 32767, -32768, 5, 6, 7}
	m := soundMetrics(pcm, 1, nil)
	if v, _ := m.get("peak"); v != 32768 {
		t.Fatalf("peak %v", v)
	}
	if v, _ := m.get("clipped"); v != 2 {
		t.Fatalf("clipped %v", v)
	}
	path := t.TempDir() + "/x.wav"
	if err := writeWav(path, pcm[:3], 1, 48000, &[2]int{0, 3}); err != nil {
		t.Fatal(err)
	}
	p := parseWavFile(soundTestRead(t, path))
	if p == nil || p.ch != 1 || p.rate != 48000 || len(p.pcm) != 3 || p.pcm[2] != -100 {
		t.Fatalf("%+v", p)
	}
}

func soundTestRead(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestSoundComplexPower(t *testing.T) {
	wm := cplx{math.Cos(2 * math.Pi / 64), math.Sin(2 * math.Pi / 64)}
	// 64th power of the primitive root is 1; the squaring path (k <= 100) and the polar path (k > 100) must agree on it
	for _, k := range []int{64, 128} {
		p := cpowInt(wm, k)
		if math.Abs(p.re-1) > 1e-12 || math.Abs(p.im) > 1e-12 {
			t.Fatalf("k=%d: %v", k, p)
		}
	}
}

func TestSoundFFTInverse(t *testing.T) {
	// the inverse transform of a single bin is a complex exponential: bin 1 of 8 -> cos(2*pi*n/8)
	x := make([]cplx, 8)
	x[1] = cplx{1, 0}
	x[7] = cplx{1, 0}
	y := fftPy(x, true)
	for n := range y {
		want := 2 * math.Cos(2*math.Pi*float64(n)/8)
		if math.Abs(y[n].re-want) > 1e-12 || math.Abs(y[n].im) > 1e-12 {
			t.Fatalf("n=%d: %v want %v", n, y[n], want)
		}
	}
}

func TestSoundRebuildMpegSilence(t *testing.T) {
	g := &granule{vi: 3, sri: 1, cm: 3, ch: 1, gr: 0}
	g2 := &granule{vi: 3, sri: 1, cm: 3, ch: 1, gr: 1}
	buf, n, per, rate, err := rebuildMpeg([]*granule{g, g2})
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 || per != 1152 || rate != 48000 || len(buf) != 144*320000/48000 {
		t.Fatalf("%d %d %d %d", n, per, rate, len(buf))
	}
	if !bytes.HasPrefix(buf, []byte{0xff, 0xfb, 0xe4}) { // sync, MPEG1 layer 3 no CRC, 320 kbit/s, 48 kHz
		t.Fatalf("header % x", buf[:4])
	}
	raw, err := decodeMP3(buf, 1152*4)
	if err != nil || len(raw) != 1152*4 {
		t.Fatalf("decode: %d %v", len(raw), err)
	}
}
