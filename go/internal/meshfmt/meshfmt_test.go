package meshfmt

import (
	"encoding/binary"
	"math"
	"testing"
)

func TestHalf(t *testing.T) {
	cases := map[uint16]float64{
		0x0000: 0, 0x3c00: 1, 0xbc00: -1, 0x4000: 2, 0x3800: 0.5, 0x7bff: 65504, 0x0001: math.Ldexp(1, -24),
		0x0400: math.Ldexp(1, -14), 0x3555: 0.333251953125, 0xc500: -5, 0x7c00: math.Inf(1), 0xfc00: math.Inf(-1),
	}
	for bits, want := range cases {
		if got := Half(bits); got != want {
			t.Errorf("Half(%#x) = %v, want %v", bits, got, want)
		}
	}
	if !math.IsNaN(Half(0x7e00)) {
		t.Error("NaN")
	}
	if got := Half(0x8000); got != 0 || !math.Signbit(got) {
		t.Errorf("negative zero: %v", got)
	}
}

func TestPySum(t *testing.T) {
	// Python 3.12+: sum([0.1] * 10) == 1.0 (compensated), the plain loop gives 0.9999999999999999
	xs := make([]float64, 10)
	for i := range xs {
		xs[i] = 0.1
	}
	if got := PySum(xs); got != 1.0 {
		t.Errorf("PySum = %v", got)
	}
}

func TestRoundQuantile(t *testing.T) {
	if got := Round3(0.0625); got != 0.062 { // round-half-even on the exact binary value
		t.Errorf("Round3(0.0625) = %v", got)
	}
	if got := Round3(2.0005); got != 2.0 && got != 2.001 {
		t.Errorf("Round3(2.0005) = %v", got)
	}
	// statistics.quantiles([1,2,3,4,5,6,7,8], n=4) == [2.25, 4.5, 6.75]
	d := []float64{1, 2, 3, 4, 5, 6, 7, 8}
	if quantile(d, 1) != 2.25 || quantile(d, 2) != 4.5 || quantile(d, 3) != 6.75 {
		t.Errorf("quantiles: %v %v %v", quantile(d, 1), quantile(d, 2), quantile(d, 3))
	}
}

func TestParseMeshData(t *testing.T) {
	// one subset "a" (1 prim, 3 verts), stride 16, empty palette, then vb 48 bytes, ib 6 bytes, 16-bit indices
	var d []byte
	d = binary.LittleEndian.AppendUint32(d, 0) // mesh type
	d = binary.LittleEndian.AppendUint16(d, 7) // header u16
	d = append(d, 1)                           // subsets
	d = append(d, 'a', 0)
	for _, v := range []uint32{1, 3, 0, 0} { // prims, verts, first, voff
		d = binary.LittleEndian.AppendUint32(d, v)
	}
	d = append(d, 16, 0, 0, 0) // stride, prim type, field, palette n
	d = binary.LittleEndian.AppendUint16(d, 0)
	for _, v := range []uint32{48, 6, 0} {
		d = binary.LittleEndian.AppendUint32(d, v)
	}
	vb := make([]byte, 48)
	for i := 0; i < 3; i++ { // float3 positions
		binary.LittleEndian.PutUint32(vb[16*i:], math.Float32bits(float32(i)))
	}
	d = append(d, vb...)
	d = append(d, 0, 0, 1, 0, 2, 0)
	md := ParseMeshData(d)
	if md.IndexWidth != 2 || md.VBSize != 48 || len(md.Subsets) != 1 || md.Subsets[0].Name != "a" {
		t.Fatalf("parsed %+v", md)
	}
	tris, start, base := SubsetView(d, md, &md.Subsets[0])
	if len(tris) != 1 || tris[0] != [3]int{0, 1, 2} || start != md.VBOffset || base != 0 {
		t.Errorf("view %v %d %d", tris, start, base)
	}
}
