package meshfmt

import (
	"math"
	"sort"
	"strconv"

	"bc2export/internal/glb"
)

// maxTris is MAX_TRIS of analyze_vertex_layouts.py.
const maxTris = 1500

// UVRow is the numbers of one UV candidate (the "uv" rows of subset_tests).
type UVRow struct {
	NonzeroArea float64
	HasIQR      bool    // log_density_iqr key present
	IQR         float64 // meaningful when HasIQR and !IQRNone
	IQRNone     bool
	HasRange    bool
	Min, Max    float64
	HasTDpdu    bool
	TDpdu       float64
	grads       []grad
}

type grad struct {
	t          [3]int
	n          [3]float64
	dpdu, dpdv [3]float64
	area, det  float64
}

// Tests is the dict returned by subset_tests: Vals holds every key except "uv" in Python insertion order
// (int, float64 or nil values), UV the per-slot rows in layout order.
type Tests struct {
	Vals  *glb.Obj
	UV    map[int]*UVRow
	UVOrd []int
	HasUV bool
}

// Float returns a numeric entry (ints widen) or def.
func (t *Tests) Float(key string, def float64) float64 {
	v, ok := t.Vals.Get(key)
	if !ok {
		return def
	}
	switch x := v.(type) {
	case int:
		return float64(x)
	case float64:
		return x
	}
	return def
}

// Has reports a key.
func (t *Tests) Has(key string) bool { return t.Vals.Has(key) }

// TangentUV is the UV offset the tangents follow, or -1 (None).
func (t *Tests) TangentUV() int {
	if v, ok := t.Vals.Get("tangent_uv"); ok {
		if i, ok := v.(int); ok {
			return i
		}
	}
	return -1
}

func roundN(v float64, digits int) float64 {
	if !finite(v) {
		return v
	}
	r, _ := strconv.ParseFloat(strconv.FormatFloat(v, 'f', digits, 64), 64)
	return r
}

// Round3 is Python round(v, 3).
func Round3(v float64) float64 { return roundN(v, 3) }

// quantile is one value of statistics.quantiles(data, n=4) (exclusive method); data must be sorted.
func quantile(data []float64, i int) float64 {
	const n = 4
	ld := len(data)
	m := ld + 1
	j := i * m / n
	if j < 1 {
		j = 1
	} else if j > ld-1 {
		j = ld - 1
	}
	delta := i*m - j*n
	return (float64(data[j-1]*float64(n-delta)) + float64(data[j]*float64(delta))) / n
}

func sortFloats(xs []float64) []float64 {
	out := append([]float64(nil), xs...)
	sort.Float64s(out)
	return out
}

// SubsetTests is subset_tests: numbers for one subset, computed on the subset's own triangles.
func SubsetTests(data []byte, sb *Subset, lay *Layout, positions [][3]float64, tris [][3]int, start int) *Tests {
	stride := sb.Stride
	out := &Tests{Vals: glb.NewObj(), UV: map[int]*UVRow{}}
	var good [][3]int
	for _, t := range tris {
		if t[0] != t[1] && t[0] != t[2] && t[1] != t[2] {
			good = append(good, t)
		}
	}
	stepG := len(good) / maxTris
	if stepG < 1 {
		stepG = 1
	}
	type face struct {
		t    [3]int
		n    [3]float64
		area float64
	}
	var faces []face
	for i := 0; i < len(good); i += stepG {
		t := good[i]
		a, b, c := positions[t[0]], positions[t[1]], positions[t[2]]
		n := Cross(Sub(b, a), Sub(c, a))
		area := math.Sqrt(Dot(n, n))
		if area > 1e-9 {
			faces = append(faces, face{t, [3]float64{n[0] / area, n[1] / area, n[2] / area}, area})
		}
	}
	out.Vals.Set("faces", len(faces))
	if len(faces) == 0 {
		return out
	}
	areas := make([]float64, len(faces))
	for i, f := range faces {
		areas[i] = f.area
	}
	areaTotal := PySum(areas)
	vec := func(v, o int) [3]float64 { return Half3(data, start+v*stride+o) }
	normOff := lay.Normal
	if normOff >= 0 {
		signed, absolute := 0.0, 0.0
		pos := 0
		for _, f := range faces {
			ds := make([]float64, 3)
			for k, v := range f.t {
				ds[k] = Dot(vec(v, normOff), f.n)
			}
			d := PySum(ds) / 3
			signed += float64(d * f.area)
			absolute += float64(math.Abs(d) * f.area)
			if d > 0 {
				pos++
			}
		}
		out.Vals.Set("n_signed", signed/areaTotal)
		out.Vals.Set("n_abs", absolute/areaTotal)
		out.Vals.Set("n_share_pos", float64(pos)/float64(len(faces)))
	}
	vstep := sb.Verts / 512
	if vstep < 1 {
		vstep = 1
	}
	for _, slot := range lay.UVSlots {
		off, kind := slot.Off, slot.Kind
		var grads []grad
		var density []float64
		uvAt := func(v int) [2]float64 {
			o := start + v*stride + off
			if kind == "half2" {
				return [2]float64{HalfAt(data, o), HalfAt(data, o+2)}
			}
			return [2]float64{F32At(data, o), F32At(data, o+4)}
		}
		for _, f := range faces {
			uv := [3][2]float64{uvAt(f.t[0]), uvAt(f.t[1]), uvAt(f.t[2])}
			ok := true
			for _, p := range uv {
				if !finite(p[0]) || !finite(p[1]) {
					ok = false
				}
			}
			if !ok {
				continue
			}
			du1, dv1 := uv[1][0]-uv[0][0], uv[1][1]-uv[0][1]
			du2, dv2 := uv[2][0]-uv[0][0], uv[2][1]-uv[0][1]
			det := float64(du1*dv2) - float64(du2*dv1)
			if math.Abs(det) < 1e-9 {
				continue
			}
			density = append(density, math.Log(math.Abs(det)/f.area))
			e1, e2 := Sub(positions[f.t[1]], positions[f.t[0]]), Sub(positions[f.t[2]], positions[f.t[0]])
			var a, b [3]float64
			for i := 0; i < 3; i++ {
				a[i] = (float64(dv2*e1[i]) - float64(dv1*e2[i])) / det
				b[i] = (float64(du1*e2[i]) - float64(du2*e1[i])) / det
			}
			dpdu, ok1 := Norm(a)
			dpdv, ok2 := Norm(b)
			if ok1 && ok2 {
				grads = append(grads, grad{f.t, f.n, dpdu, dpdv, f.area, det})
			}
		}
		row := &UVRow{NonzeroArea: float64(len(density)) / float64(len(faces))}
		if len(density) >= 2 {
			row.HasIQR = true
			if len(density) >= 4 {
				s := sortFloats(density)
				row.IQR = Round3(quantile(s, 3) - quantile(s, 1))
			} else {
				row.IQRNone = true
			}
		}
		var lo, hi float64
		have := false
		for i := 0; i < sb.Verts; i += vstep {
			p := uvAt(i)
			for _, x := range p {
				if !finite(x) {
					continue
				}
				if !have {
					lo, hi, have = x, x, true
					continue
				}
				if x < lo {
					lo = x
				}
				if x > hi {
					hi = x
				}
			}
		}
		if have {
			row.HasRange, row.Min, row.Max = true, lo, hi
		}
		if len(grads) > 0 {
			ga := make([]float64, len(grads))
			for i, g := range grads {
				ga[i] = g.area
			}
			tot := PySum(ga)
			if lay.Tangent >= 0 {
				su := 0.0
				for _, g := range grads {
					var sum [3]float64
					for i := 0; i < 3; i++ {
						xs := make([]float64, 3)
						for k, v := range g.t {
							xs[k] = vec(v, lay.Tangent)[i]
						}
						sum[i] = PySum(xs)
					}
					if x, ok := Norm(sum); ok {
						su += float64(math.Abs(Dot(x, g.dpdu)) * g.area)
					}
				}
				row.HasTDpdu, row.TDpdu = true, su/tot
			}
			row.grads = grads
		}
		out.UV[off] = row
		out.UVOrd = append(out.UVOrd, off)
	}
	// Which UV slot do the tangents follow?
	tdpdu := func(r *UVRow) float64 { // row.get("t_dpdu", 0)
		if r.HasTDpdu {
			return r.TDpdu
		}
		return 0
	}
	best := -1
	if lay.Tangent >= 0 {
		for _, off := range out.UVOrd {
			row := out.UV[off]
			if len(row.grads) > 0 && (best < 0 || tdpdu(row) > tdpdu(out.UV[best])) {
				best = off
			}
		}
	}
	if best >= 0 {
		out.Vals.Set("tangent_uv", best)
	} else {
		out.Vals.Set("tangent_uv", nil)
	}
	if best >= 0 {
		agreePosW, agreeTW, agreeB, total, sameT := 0, 0, 0, 0, 0
		for _, g := range out.UV[best].grads {
			for _, v := range g.t {
				nv, tv := vec(v, normOff), vec(v, lay.Tangent)
				sign := Dot(Cross(nv, tv), g.dpdv)
				if sign == 0 {
					continue
				}
				s := -1.0
				if sign > 0 {
					s = 1
				}
				total++
				if lay.PosKind == "half4" && HalfAt(data, start+v*stride+6) == s {
					agreePosW++
				}
				if HalfAt(data, start+v*stride+lay.Tangent+6) == s {
					agreeTW++
				}
				if Dot(tv, g.dpdu) > 0 {
					sameT++
				}
				if lay.Binormal >= 0 && (Dot(Cross(nv, tv), vec(v, lay.Binormal)) > 0) == (sign > 0) {
					agreeB++
				}
			}
		}
		if total > 0 {
			out.Vals.Set("hand_total", total)
			out.Vals.Set("hand_pos_w", float64(agreePosW)/float64(total))
			out.Vals.Set("hand_t_w", float64(agreeTW)/float64(total))
			out.Vals.Set("t_along_dpdu", float64(sameT)/float64(total))
			if lay.Binormal >= 0 {
				out.Vals.Set("hand_b", float64(agreeB)/float64(total))
			}
		}
	}
	if lay.Binormal >= 0 && normOff >= 0 && lay.Tangent >= 0 {
		var dots []float64
		var pos int
		for i := 0; i < sb.Verts; i += vstep {
			nv, tv, bv := vec(i, normOff), vec(i, lay.Tangent), vec(i, lay.Binormal)
			d := Dot(Cross(nv, tv), bv)
			dots = append(dots, math.Abs(d))
			if d > 0 {
				pos++
			}
		}
		out.Vals.Set("nxt_dot_b_abs", PySum(dots)/float64(len(dots)))
		out.Vals.Set("nxt_dot_b_pos", float64(pos)/float64(len(dots)))
	}
	if normOff >= 0 && lay.Tangent >= 0 {
		var dots []float64
		for i := 0; i < sb.Verts; i += vstep {
			dots = append(dots, math.Abs(Dot(vec(i, normOff), vec(i, lay.Tangent))))
		}
		out.Vals.Set("nt_abs", PySum(dots)/float64(len(dots)))
	}
	out.HasUV = true
	return out
}
