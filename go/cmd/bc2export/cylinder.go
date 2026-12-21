package main

import "math"

// cylSegments is the number of sides of the polygon that stands for a hkpCylinderShape circle.
const cylSegments = 16

// cylinderPoints returns the 2*cylSegments core vertices of a hkpCylinderShape: two rings of radius cylRadius around
// the axis A-B, in the plane spanned by the stored perpendicular vectors (the convex radius is carried separately,
// as for boxes and convex hulls). The first ring lies at A, the second at B.
func cylinderPoints(a, b, perp1, perp2 [3]float64, cylRadius float64) []pt {
	pts := make([]pt, 0, 2*cylSegments)
	for _, c := range [2][3]float64{a, b} {
		for i := 0; i < cylSegments; i++ {
			t := 2 * math.Pi * float64(i) / cylSegments
			cs, sn := math.Cos(t)*cylRadius, math.Sin(t)*cylRadius
			pts = append(pts, pt{c[0] + cs*perp1[0] + sn*perp2[0], c[1] + cs*perp1[1] + sn*perp2[1], c[2] + cs*perp1[2] + sn*perp2[2]})
		}
	}
	return pts
}

// cylinderTriangles: side quads between the two rings plus both cap fans (triangles index cylinderPoints).
func cylinderTriangles() [][3]int {
	var tris [][3]int
	n := cylSegments
	for i := 0; i < n; i++ {
		j := (i + 1) % n
		tris = append(tris, [3]int{i, j, n + j}, [3]int{i, n + j, n + i})
	}
	for i := 1; i+1 < n; i++ {
		tris = append(tris, [3]int{0, i + 1, i}, [3]int{n, n + i, n + i + 1})
	}
	return tris
}
