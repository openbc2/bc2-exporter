package main

// Impulse responses (export_sound.decode_ir): irf1 blocks of frequency-domain data -> PCM through an inverse FFT written the
// way the Python is (complex numbers, twiddles by complex powers, CPython's float sum()).

import (
	"encoding/binary"
	"fmt"
	"math"
	"strings"

	"bc2export/internal/meshfmt"
)

type cplx struct{ re, im float64 }

func cmul(a, b cplx) cplx {
	return cplx{float64(a.re*b.re) - float64(a.im*b.im), float64(a.re*b.im) + float64(a.im*b.re)}
}

func cadd(a, b cplx) cplx { return cplx{a.re + b.re, a.im + b.im} }
func csub(a, b cplx) cplx { return cplx{a.re - b.re, a.im - b.im} }

// cpowInt is CPython's complex ** int (k >= 0): repeated squaring up to 100, the polar form beyond.
func cpowInt(a cplx, k int) cplx {
	if k == 0 {
		return cplx{1, 0}
	}
	if k <= 100 {
		r := cplx{1, 0}
		p := a
		for mask := 1; mask > 0 && k >= mask; mask <<= 1 {
			if k&mask != 0 {
				r = cmul(r, p)
			}
			p = cmul(p, p)
		}
		return r
	}
	vabs := math.Hypot(a.re, a.im)
	l := math.Pow(vabs, float64(k))
	at := math.Atan2(a.im, a.re)
	phase := float64(at * float64(k))
	return cplx{l * math.Cos(phase), l * math.Sin(phase)}
}

func fftPy(in []cplx, inverse bool) []cplx {
	n := len(in)
	x := append([]cplx(nil), in...)
	j := 0
	for i := 1; i < n; i++ {
		b := n >> 1
		for j&b != 0 {
			j ^= b
			b >>= 1
		}
		j ^= b
		if i < j {
			x[i], x[j] = x[j], x[i]
		}
	}
	for m := 2; m <= n; m *= 2 {
		ang := 2 * math.Pi / float64(m)
		if !inverse {
			ang = -2 * math.Pi / float64(m)
		}
		wm := cplx{math.Cos(ang), math.Sin(ang)}
		half := m / 2
		tw := make([]cplx, half)
		for k := range tw {
			tw[k] = cpowInt(wm, k)
		}
		for k := 0; k < n; k += m {
			for q := 0; q < half; q++ {
				a := x[k+q]
				b := cmul(x[k+q+half], tw[q])
				x[k+q] = cadd(a, b)
				x[k+q+half] = csub(a, b)
			}
		}
	}
	return x
}

type irResult struct {
	channels, rate, frames, blocks int
	secondHalf, joinMean, scale    float64
	words                          *counterMap
	withinWord                     int
	unexplained                    string
}

func decodeIR(d []byte) ([]int16, *irResult, error) {
	if len(d) < 48 || string(d[:4]) != "irf1" {
		return nil, nil, fmt.Errorf("unexpected irf1 header")
	}
	be := binary.BigEndian
	ver, ch, frames, rate, b1, b2, nfft := int(be.Uint32(d[4:])), int(be.Uint32(d[8:])), int(be.Uint32(d[12:])), int(be.Uint32(d[16:])),
		int(be.Uint32(d[20:])), int(be.Uint32(d[24:])), int(be.Uint32(d[28:]))
	if ver != 1 || b1 != 1024 || b2 != 1024 || nfft != 2048 || ch < 1 {
		return nil, nil, fmt.Errorf("unexpected irf1 header")
	}
	parts := (frames + b1 - 1) / b1
	if len(d) != 48+parts*ch*4112 {
		return nil, nil, fmt.Errorf("size does not match 48 + blocks*channels*4112")
	}
	words := newCounterMap()
	wordBound := 0
	chans := make([][]float64, ch)
	var leak, energy float64
	vals := make([]int, 2048)
	for p := 0; p < parts*ch; p++ {
		o := 48 + p*4112
		word := int(be.Uint16(d[o:]))
		words.add(fmt.Sprintf("0x%04x", word))
		mx := 0
		for i := range vals {
			v := int(int16(be.Uint16(d[o+16+2*i:])))
			vals[i] = v
			if v < 0 {
				v = -v
			}
			if v > mx {
				mx = v
			}
		}
		if mx <= word {
			wordBound++
		}
		gain := 32768 / float64(word+1)
		X := make([]cplx, nfft)
		X[0] = cplx{float64(vals[0]), 0}
		X[nfft/2] = cplx{float64(vals[1]), 0}
		for k := 1; k < nfft/2; k++ {
			c := cplx{float64(vals[2*k]), float64(vals[2*k+1])}
			X[k] = c
			X[nfft-k] = cplx{c.re, -c.im}
		}
		fx := fftPy(X, true)
		y := make([]float64, nfft)
		for i, v := range fx {
			y[i] = float64(v.re*gain) / float64(nfft)
		}
		sq := make([]float64, b1)
		for i := 0; i < b1; i++ {
			sq[i] = float64(y[i] * y[i])
		}
		energy += meshfmt.PySum(sq)
		sq2 := make([]float64, nfft-b1)
		for i := b1; i < nfft; i++ {
			sq2[i-b1] = float64(y[i] * y[i])
		}
		leak += meshfmt.PySum(sq2)
		chans[p%ch] = append(chans[p%ch], y[:b1]...)
	}
	peak := 0.0
	for _, c := range chans {
		for _, v := range c {
			if a := math.Abs(v); a > peak {
				peak = a
			}
		}
	}
	scale := 1.0
	if peak != 0 {
		scale = 32000 / peak
	}
	out := make([]int16, ch*frames)
	for c := 0; c < ch; c++ {
		for i := 0; i < frames; i++ {
			v := math.RoundToEven(float64(chans[c][i] * scale))
			if v > 32767 {
				v = 32767
			}
			if v < -32768 {
				v = -32768
			}
			out[i*ch+c] = int16(v)
		}
	}
	var jumps []float64
	x := chans[0]
	for k := b1; k < frames-1; k += b1 {
		seg := x[k-b1 : k]
		ds := make([]float64, 0, b1-1)
		for i := 1; i < b1; i++ {
			ds = append(ds, math.Abs(seg[i]-seg[i-1]))
		}
		typ := meshfmt.PySum(ds) / float64(b1-1)
		if typ > 0 {
			jumps = append(jumps, math.Abs(x[k]-x[k-1])/typ)
		}
	}
	den := len(jumps)
	if den < 1 {
		den = 1
	}
	res := &irResult{channels: ch, rate: rate, frames: frames, blocks: parts, scale: scale, words: words, withinWord: wordBound,
		unexplained: strings.ToLower(fmt.Sprintf("%x", d[32:48]))}
	res.secondHalf = leak / math.Max(energy, 1e-30)
	res.joinMean = pyRound(meshfmt.PySum(jumps)/float64(den), 3)
	return out, res, nil
}

func (r *irResult) omap() *omap {
	return om("channels", r.channels, "rate", r.rate, "frames", r.frames, "blocks", r.blocks,
		"second_half_energy_fraction", r.secondHalf, "block_join_ratio_mean", r.joinMean, "scale_to_16bit", r.scale,
		"block_words", r.words.omap(), "blocks_with_bins_within_word", r.withinWord, "header_unexplained", r.unexplained)
}
