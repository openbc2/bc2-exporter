package main

import "testing"

func TestCutRankStrip(t *testing.T) {
	img := &rgbaImage{w: 80, h: 32, pix: make([]byte, 80*32*4)}
	rects := map[int][4]int{}
	ids := []int{10, 20, 30}
	for i, id := range ids {
		rects[id] = [4]int{i * 23, 0, 23, 23}
		for y := 0; y < 23; y++ {
			for x := 0; x < 23; x++ {
				o := (y*80 + i*23 + x) * 4
				img.pix[o], img.pix[o+1], img.pix[o+2], img.pix[o+3] = byte(40*i), 200, 100, 255
			}
		}
	}
	s, kind, err := cutRankStrip(img, rects, ids)
	if err != nil {
		t.Fatal(err)
	}
	if s.w != 69 || s.h != 23 || len(s.pix) != 69*23*4 {
		t.Fatalf("strip %dx%d", s.w, s.h)
	}
	if kind != "unknown" {
		t.Errorf("kind %s", kind)
	}
	for c := range ids {
		o := (11*s.w + c*23 + 11) * 4
		if s.pix[o] != byte(40*c) || s.pix[o+3] != 255 {
			t.Errorf("cell %d content wrong", c)
		}
	}
	if _, _, err := cutRankStrip(img, rects, []int{10, 99}); err == nil {
		t.Error("missing image accepted")
	}
	rects[40] = [4]int{0, 24, 23, 8}
	if _, _, err := cutRankStrip(img, rects, []int{40}); err == nil {
		t.Error("wrong size accepted")
	}
	empty := &rgbaImage{w: 23, h: 23, pix: make([]byte, 23*23*4)}
	if _, _, err := cutRankStrip(empty, map[int][4]int{1: {0, 0, 23, 23}}, []int{1}); err == nil {
		t.Error("empty cell accepted")
	}
}

func TestSbLabel(t *testing.T) {
	if sbLabel(0) != "rank_101" || sbLabel(27) != "rank_27" {
		t.Error("labels")
	}
}
