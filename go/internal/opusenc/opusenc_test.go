package opusenc

import (
	"bytes"
	"math"
	"sync"
	"testing"
)

func sine(rate, ch, frames int) *PCM {
	s := make([]int16, frames*ch)
	for i := 0; i < frames; i++ {
		v := int16(12000 * math.Sin(2*math.Pi*440*float64(i)/float64(rate)) * math.Exp(-float64(i)/float64(rate)))
		for c := 0; c < ch; c++ {
			s[i*ch+c] = v
		}
	}
	return &PCM{Rate: rate, Channels: ch, Samples: s}
}

func TestRoundTripLengthAndDeterminism(t *testing.T) {
	for _, tc := range []struct{ rate, ch int }{{48000, 2}, {48000, 1}, {24000, 1}, {44100, 2}} {
		p := sine(tc.rate, tc.ch, tc.rate*3/2+123)
		a, err := Encode(p, Options{})
		if err != nil {
			t.Fatal(err)
		}
		var wg sync.WaitGroup
		outs := make([][]byte, 4)
		for i := range outs {
			wg.Add(1)
			go func() { defer wg.Done(); outs[i], _ = Encode(p, Options{}) }()
		}
		wg.Wait()
		for i, b := range outs {
			if !bytes.Equal(a, b) {
				t.Fatalf("%d Hz: run %d differs", tc.rate, i)
			}
		}
		d, err := Decode(a)
		if err != nil {
			t.Fatal(err)
		}
		want := (len(p.Samples) / tc.ch) * 48000 / tc.rate
		got := len(d.Samples) / d.Channels
		if d.Channels != tc.ch || math.Abs(float64(got-want)) > 2 {
			t.Fatalf("%d Hz %d ch: decoded %d frames x %d ch, want %d x %d", tc.rate, tc.ch, got, d.Channels, want, tc.ch)
		}
	}
}

func TestParseWAVRejects(t *testing.T) {
	if _, err := ParseWAV([]byte("nope")); err == nil {
		t.Fatal("accepted garbage")
	}
}
