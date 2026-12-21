package main

// Geometry helpers of export_physics.py (convex hull, flat polygon, boxes) and Python's math.dist.

import (
	"math"
	"sort"
)

type pt = [3]float64

func pxSub(a, b pt) pt { return pt{a[0] - b[0], a[1] - b[1], a[2] - b[2]} }

func pxCross(a, b pt) pt {
	return pt{a[1]*b[2] - a[2]*b[1], a[2]*b[0] - a[0]*b[2], a[0]*b[1] - a[1]*b[0]}
}

func pxDot(a, b pt) float64 { return a[0]*b[0] + a[1]*b[1] + a[2]*b[2] }

// pxAabb is aabb_of: per axis the first minimum and first maximum (Python's min/max keep the first of equal values).
func pxAabb(points []pt) (lo, hi []float64) {
	lo, hi = make([]float64, 3), make([]float64, 3)
	for k := 0; k < 3; k++ {
		lo[k], hi[k] = points[0][k], points[0][k]
		for _, p := range points {
			if p[k] < lo[k] {
				lo[k] = p[k]
			}
			if p[k] > hi[k] {
				hi[k] = p[k]
			}
		}
	}
	return
}

// pxHull is convex_hull: triangles wound outward and the indices not on the hull; ok false when the points are flat.
func pxHull(verts []pt) (faces [][3]int, off []int, ok bool) {
	const eps = 1e-6
	n := len(verts)
	side := func(t [3]int, p pt) float64 {
		return pxDot(pxCross(pxSub(verts[t[1]], verts[t[0]]), pxSub(verts[t[2]], verts[t[0]])), pxSub(p, verts[t[0]]))
	}
	if n < 4 {
		return nil, nil, false
	}
	span := 0.0
	for k := 0; k < 3; k++ {
		lo, hi := verts[0][k], verts[0][k]
		for _, v := range verts {
			if v[k] < lo {
				lo = v[k]
			}
			if v[k] > hi {
				hi = v[k]
			}
		}
		if k == 0 || hi-lo > span {
			span = hi - lo
		}
	}
	if span == 0 {
		span = 1.0
	}
	tol := eps * span * span * span
	a := 0
	argmax := func(key func(i int) float64) int {
		best, bi := key(0), 0
		for i := 1; i < n; i++ {
			if v := key(i); v > best {
				best, bi = v, i
			}
		}
		return bi
	}
	b := argmax(func(i int) float64 { d := pxSub(verts[i], verts[a]); return pxDot(d, d) })
	ab := pxSub(verts[b], verts[a])
	c := argmax(func(i int) float64 { d := pxCross(ab, pxSub(verts[i], verts[a])); return pxDot(d, d) })
	d := argmax(func(i int) float64 { return math.Abs(side([3]int{a, b, c}, verts[i])) })
	if math.Abs(side([3]int{a, b, c}, verts[d])) <= tol {
		return nil, nil, false
	}
	if side([3]int{a, b, c}, verts[d]) > 0 {
		faces = [][3]int{{a, c, b}, {a, b, d}, {b, c, d}, {c, a, d}}
	} else {
		faces = [][3]int{{a, b, c}, {a, d, b}, {b, d, c}, {c, d, a}}
	}
	for i := 0; i < n; i++ {
		if i == a || i == b || i == c || i == d {
			continue
		}
		visible := make([]bool, len(faces))
		any := false
		for fi, f := range faces {
			if side(f, verts[i]) > tol {
				visible[fi] = true
				any = true
			}
		}
		if !any {
			continue
		}
		var keys [][2]int
		seen := map[[2]int]bool{}
		for fi, f := range faces {
			if !visible[fi] {
				continue
			}
			for _, e := range [][2]int{{f[0], f[1]}, {f[1], f[2]}, {f[2], f[0]}} {
				if !seen[e] {
					seen[e] = true
					keys = append(keys, e)
				}
			}
		}
		kept := faces[:0:0]
		for fi, f := range faces {
			if !visible[fi] {
				kept = append(kept, f)
			}
		}
		faces = kept
		for _, e := range keys {
			if !seen[[2]int{e[1], e[0]}] {
				faces = append(faces, [3]int{e[0], e[1], i})
			}
		}
	}
	used := map[int]bool{}
	for _, f := range faces {
		for _, i := range f {
			used[i] = true
		}
	}
	for i := 0; i < n; i++ {
		if !used[i] {
			off = append(off, i)
		}
	}
	return faces, off, true
}

// pxFlatPolygon is flat_polygon: a fan over the 2D hull in both windings, or nil if the points are collinear.
func pxFlatPolygon(verts []pt) [][3]int {
	drop := 0
	var span [3]float64
	for k := 0; k < 3; k++ {
		lo, hi := verts[0][k], verts[0][k]
		for _, v := range verts {
			if v[k] < lo {
				lo = v[k]
			}
			if v[k] > hi {
				hi = v[k]
			}
		}
		span[k] = hi - lo
		if span[k] < span[drop] {
			drop = k
		}
	}
	var u, v int
	first := true
	for k := 0; k < 3; k++ {
		if k != drop {
			if first {
				u, first = k, false
			} else {
				v = k
			}
		}
	}
	order := make([]int, len(verts))
	for i := range order {
		order[i] = i
	}
	sort.SliceStable(order, func(x, y int) bool {
		a, b := verts[order[x]], verts[order[y]]
		if a[u] != b[u] {
			return a[u] < b[u]
		}
		return a[v] < b[v]
	})
	turn := func(a, b, c int) float64 {
		return (verts[b][u]-verts[a][u])*(verts[c][v]-verts[a][v]) - (verts[b][v]-verts[a][v])*(verts[c][u]-verts[a][u])
	}
	var lower, upper []int
	for _, i := range order {
		for len(lower) >= 2 && turn(lower[len(lower)-2], lower[len(lower)-1], i) <= 0 {
			lower = lower[:len(lower)-1]
		}
		lower = append(lower, i)
	}
	for k := len(order) - 1; k >= 0; k-- {
		i := order[k]
		for len(upper) >= 2 && turn(upper[len(upper)-2], upper[len(upper)-1], i) <= 0 {
			upper = upper[:len(upper)-1]
		}
		upper = append(upper, i)
	}
	ring := append(append([]int{}, lower[:len(lower)-1]...), upper[:len(upper)-1]...)
	if len(ring) < 3 {
		return nil
	}
	var tris [][3]int
	for k := 1; k < len(ring)-1; k++ {
		tris = append(tris, [3]int{ring[0], ring[k], ring[k+1]})
	}
	out := append([][3]int{}, tris...)
	for _, t := range tris {
		out = append(out, [3]int{t[0], t[2], t[1]})
	}
	return out
}

// pxDist is math.dist for 3-vectors, CPython 3.12+ (vector_norm with lossless squaring and a differential correction).
func pxDist(p, q []float64) float64 {
	vec := make([]float64, len(p))
	max := 0.0
	nan := false
	for i := range p {
		x := math.Abs(p[i] - q[i])
		vec[i] = x
		if math.IsNaN(x) {
			nan = true
		}
		if x > max {
			max = x
		}
	}
	return pyVectorNorm(vec, max, nan)
}

func dlMul(x, y float64) (hi, lo float64) {
	z := x * y
	return z, math.FMA(x, y, -z)
}

func dlFastSum(a, b float64) (hi, lo float64) {
	x := a + b
	return x, (a - x) + b
}

func pyVectorNorm(vec []float64, max float64, nan bool) float64 {
	if math.IsInf(max, 0) {
		return max
	}
	if nan {
		return math.NaN()
	}
	if max == 0.0 || len(vec) <= 1 {
		return max
	}
	_, maxE := math.Frexp(max)
	if maxE < -1023 {
		const dblMin = 2.2250738585072014e-308
		for i := range vec {
			vec[i] /= dblMin
		}
		return dblMin * pyVectorNorm(vec, max/dblMin, nan)
	}
	scale := math.Ldexp(1.0, -maxE)
	csum, frac1, frac2 := 1.0, 0.0, 0.0
	for _, x := range vec {
		x *= scale
		phi, plo := dlMul(x, x)
		shi, slo := dlFastSum(csum, phi)
		csum = shi
		frac1 += plo
		frac2 += slo
	}
	h := math.Sqrt(csum - 1.0 + (frac1 + frac2))
	phi, plo := dlMul(-h, h)
	shi, slo := dlFastSum(csum, phi)
	csum = shi
	frac1 += plo
	frac2 += slo
	x := csum - 1.0 + (frac1 + frac2)
	h += x / (2.0 * h)
	return h / scale
}
