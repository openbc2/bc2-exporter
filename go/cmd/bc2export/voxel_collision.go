package main

// Port of the earlier browser prototype (+ client/render/collision.js constants and glass-pieces.js):
// the voxel collision pack data/<map>/world/collision.json + collision.bin, byte-identical to the JS builder.
//   bc2export world-collision --map <id> --data <data root> [--out <data root>] [--workers n]
// reads <data>/<map>/world/{world,destruction,terrain}.{json,bin}, writes <out>/<map>/world/collision.{json,bin}.
// All JS numeric semantics are kept: float64 arithmetic (explicit float64() so no fused multiply-add), Float32Array storage
// (groundH, matrices, instance boxes), V8's Math.hypot, Math.round (ties up). Tiles and prototypes are computed on goroutines
// but merged in the JS order (pane ids come from a sequential pre-pass), so the output does not depend on the schedule.

import (
	"encoding/binary"
	"encoding/json"
	"flag"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

func init() { registerPort("world-collision", vxRunWorldCollision) }

const (
	vxLeaf      = 0.25
	vxHalf      = vxLeaf / 2
	vxPlanar    = 0.88
	vxTile      = 64
	vxGroundMrg = 400
)

// ---------- JS numeric helpers ----------

func vxRound(x float64) float64 { // Math.round: ties toward +Infinity
	if math.IsNaN(x) || math.IsInf(x, 0) {
		return x
	}
	r := math.Floor(x)
	if x-r >= 0.5 {
		r++
	}
	return r
}

// vxHypot is V8's Math.hypot (scaled, Kahan-summed) for the given arguments.
func vxHypot(v ...float64) float64 {
	var abs [3]float64
	max := 0.0
	nan := false
	for i, x := range v {
		if math.IsNaN(x) {
			nan = true
			continue
		}
		a := math.Abs(x)
		abs[i] = a
		if a > max {
			max = a
		}
	}
	if math.IsInf(max, 1) {
		return max
	}
	if nan {
		return math.NaN()
	}
	if max == 0 {
		return 0
	}
	sum, comp := 0.0, 0.0
	for i := range v {
		n := abs[i] / max
		summand := float64(n*n) - comp
		pre := sum + summand
		comp = (pre - sum) - summand
		sum = pre
	}
	return math.Sqrt(sum) * max
}

func vxHypot3(a, b, c float64) float64 {
	var abs [3]float64
	abs[0], abs[1], abs[2] = math.Abs(a), math.Abs(b), math.Abs(c)
	max := 0.0
	nan := false
	for i := 0; i < 3; i++ {
		if math.IsNaN(abs[i]) {
			nan = true
			abs[i] = 0
		} else if abs[i] > max {
			max = abs[i]
		}
	}
	if math.IsInf(max, 1) {
		return max
	}
	if nan {
		return math.NaN()
	}
	if max == 0 {
		return 0
	}
	sum, comp := 0.0, 0.0
	for i := 0; i < 3; i++ {
		n := abs[i] / max
		summand := float64(n*n) - comp
		pre := sum + summand
		comp = (pre - sum) - summand
		sum = pre
	}
	return math.Sqrt(sum) * max
}

func vxSignOr1(a float64) float64 { // Math.sign(a || 1)
	if a == 0 || math.IsNaN(a) {
		return 1
	}
	if a < 0 {
		return -1
	}
	return 1
}

// vxPackLeaf is packLeaf: leaf word from a normal, plane offset, layer; octants when there is no plane.
func vxPackLeaf(n [3]float64, offset float64, layer int, plane bool, octants int) uint32 {
	if !plane {
		return uint32(octants&255) | uint32(layer)<<24
	}
	s := math.Abs(n[0]) + math.Abs(n[1]) + math.Abs(n[2])
	u, v := n[0]/s, n[1]/s
	if n[2] < 0 {
		a := u
		u = (1 - math.Abs(v)) * vxSignOr1(a)
		v = (1 - math.Abs(a)) * vxSignOr1(v)
	}
	q := func(x float64) uint32 {
		r := math.Max(0, math.Min(255, vxRound((x*0.5+0.5)*255)))
		if math.IsNaN(r) {
			return 0
		}
		return uint32(r)
	}
	o := math.Max(-127, math.Min(127, vxRound((offset/vxLeaf)*127)))
	var ob uint32
	if !math.IsNaN(o) {
		ob = uint32(int32(o)) & 255
	}
	return q(u) | q(v)<<8 | ob<<16 | uint32(layer)<<24 | 1<<26
}

// ---------- leaf accumulator ----------

type vxSlot struct {
	cov        [6]float64
	sum        [3]float64
	clu        [14]float64
	cnt        uint32
	pan        int32
	ix, iy, iz int32
	lay, oct   uint8
}

type vxExtra struct {
	ok   bool
	a, b uint32
}

type vxLeaves struct {
	keys  []int32
	words []uint32
	panes []int32
	extra []vxExtra
}

type vxAcc struct {
	slots   []vxSlot
	idx     map[int64]int32
	lastKey int64
	lastS   int32
}

func vxNewAcc() *vxAcc { return &vxAcc{idx: make(map[int64]int32, 1<<12), lastKey: -1, lastS: -1} }

func (a *vxAcc) reset() {
	a.slots = a.slots[:0]
	clear(a.idx)
	a.lastKey, a.lastS = -1, -1
}

func (a *vxAcc) add(x, y, z, nx, ny, nz float64, layer int, pane int32) {
	ix, iy, iz := int64(math.Floor(x/vxLeaf)), int64(math.Floor(y/vxLeaf)), int64(math.Floor(z/vxLeaf))
	key := (ix + 32768) + 65536*((iz+32768)+65536*(iy+8192))
	var si int32
	if key == a.lastKey {
		si = a.lastS
	} else {
		s, ok := a.idx[key]
		if !ok {
			s = int32(len(a.slots))
			a.slots = append(a.slots, vxSlot{pan: -1, ix: int32(ix), iy: int32(iy), iz: int32(iz)})
			a.idx[key] = s
		}
		si = s
		a.lastKey, a.lastS = key, s
	}
	s := &a.slots[si]
	s.cov[0] += float64(nx * nx)
	s.cov[1] += float64(ny * ny)
	s.cov[2] += float64(nz * nz)
	s.cov[3] += float64(nx * ny)
	s.cov[4] += float64(nx * nz)
	s.cov[5] += float64(ny * nz)
	s.sum[0] += x
	s.sum[1] += y
	s.sum[2] += z
	s.cnt++
	s.lay |= 1 << uint(layer)
	if x-float64(ix)*vxLeaf >= vxHalf {
		s.oct |= 1
	}
	if y-float64(iy)*vxLeaf >= vxHalf {
		s.oct |= 2
	}
	if z-float64(iz)*vxLeaf >= vxHalf {
		s.oct |= 4
	}
	if layer == 2 && s.pan < 0 {
		s.pan = pane
	}
	c := &s.clu
	cl := 0
	if c[6] != 0 {
		a1 := math.Abs(float64(nx*c[0])+float64(ny*c[1])+float64(nz*c[2])) / vxHypot3(c[0], c[1], c[2])
		if c[13] == 0 {
			if a1 < 0.87 {
				cl = 1
			}
		} else {
			a2 := math.Abs(float64(nx*c[7])+float64(ny*c[8])+float64(nz*c[9])) / vxHypot3(c[7], c[8], c[9])
			if !(a1 >= a2) {
				cl = 1
			}
		}
	}
	o := 7 * cl
	sign := 1.0
	if float64(nx*c[o])+float64(ny*c[o+1])+float64(nz*c[o+2]) < 0 {
		sign = -1
	}
	c[o] += sign * nx
	c[o+1] += sign * ny
	c[o+2] += sign * nz
	c[o+3] += x
	c[o+4] += y
	c[o+5] += z
	c[o+6]++
}

func (a *vxAcc) finish(out *vxLeaves) {
	for si := range a.slots {
		s := &a.slots[si]
		n := float64(s.cnt)
		m00, m11, m22, m01, m02, m12 := s.cov[0], s.cov[1], s.cov[2], s.cov[3], s.cov[4], s.cov[5]
		var e [3]float64
		switch {
		case m00 >= m11 && m00 >= m22:
			e = [3]float64{1, 0.1, 0.1}
		case m11 >= m22:
			e = [3]float64{0.1, 1, 0.1}
		default:
			e = [3]float64{0.1, 0.1, 1}
		}
		lambda := 0.0
		for it := 0; it < 40; it++ {
			f0 := float64(m00*e[0]) + float64(m01*e[1]) + float64(m02*e[2])
			f1 := float64(m01*e[0]) + float64(m11*e[1]) + float64(m12*e[2])
			f2 := float64(m02*e[0]) + float64(m12*e[1]) + float64(m22*e[2])
			lambda = vxHypot3(f0, f1, f2)
			if lambda < 1e-12 {
				break
			}
			e = [3]float64{f0 / lambda, f1 / lambda, f2 / lambda}
		}
		layer := 1
		if s.lay&1 != 0 {
			layer = 0
		} else if s.lay&4 != 0 {
			layer = 2
		}
		plane := lambda/n >= vxPlanar
		cx, cy, cz := (float64(s.ix)+0.5)*vxLeaf, (float64(s.iy)+0.5)*vxLeaf, (float64(s.iz)+0.5)*vxLeaf
		offset := 0.0
		if plane {
			offset = float64(e[0]*(s.sum[0]/n-cx)) + float64(e[1]*(s.sum[1]/n-cy)) + float64(e[2]*(s.sum[2]/n-cz))
		}
		out.keys = append(out.keys, s.ix, s.iy, s.iz)
		out.words = append(out.words, vxPackLeaf(e, offset, layer, plane, int(s.oct)))
		if layer == 2 {
			out.panes = append(out.panes, s.pan)
		} else {
			out.panes = append(out.panes, -1)
		}
		var ex vxExtra
		if !plane && s.clu[13] != 0 {
			var w [2]uint32
			for j, o := range [2]int{0, 7} {
				c := s.clu[o : o+7]
				l := vxHypot3(c[0], c[1], c[2])
				m := c[6]
				nn := [3]float64{c[0] / l, c[1] / l, c[2] / l}
				off := float64(nn[0]*(c[3]/m-cx)) + float64(nn[1]*(c[4]/m-cy)) + float64(nn[2]*(c[5]/m-cz))
				w[j] = vxPackLeaf(nn, off, layer, true, 255)
			}
			ex = vxExtra{true, w[0], w[1]}
		}
		out.extra = append(out.extra, ex)
	}
}

// ---------- triangle sampling ----------

type vxSampler struct {
	acc            *vxAcc
	tiled          bool
	x0, x1, z0, z1 float64
	g              *vxGround
	layer          int
	pane           int32
}

func (sm *vxSampler) put(x, y, z, nx, ny, nz float64) {
	if sm.tiled {
		if x < sm.x0 || x >= sm.x1 || z < sm.z0 || z >= sm.z1 || y < sm.g.at(x, z)-1 {
			return
		}
	}
	sm.acc.add(x, y, z, nx, ny, nz, sm.layer, sm.pane)
}

// sample is sampleTriangle (clip only when sm.tiled); returns the number of samples.
func (sm *vxSampler) sample(A, B, C *[3]float64) int {
	if sm.tiled {
		if math.Max(A[0], math.Max(B[0], C[0])) < sm.x0 || math.Min(A[0], math.Min(B[0], C[0])) >= sm.x1 ||
			math.Max(A[2], math.Max(B[2], C[2])) < sm.z0 || math.Min(A[2], math.Min(B[2], C[2])) >= sm.z1 {
			return 0
		}
	}
	ab := [3]float64{B[0] - A[0], B[1] - A[1], B[2] - A[2]}
	ac := [3]float64{C[0] - A[0], C[1] - A[1], C[2] - A[2]}
	nx := float64(ab[1]*ac[2]) - float64(ab[2]*ac[1])
	ny := float64(ab[2]*ac[0]) - float64(ab[0]*ac[2])
	nz := float64(ab[0]*ac[1]) - float64(ab[1]*ac[0])
	area2 := vxHypot3(nx, ny, nz)
	if area2 < 1e-10 {
		return 0
	}
	nx /= area2
	ny /= area2
	nz /= area2
	lab, lac := vxHypot3(ab[0], ab[1], ab[2]), vxHypot3(ac[0], ac[1], ac[2])
	if math.Max(lab, lac) > 200 {
		return 0
	}
	nu := int(math.Max(1, math.Ceil(lab/vxHalf)))
	nw := int(math.Max(1, math.Ceil(lac/vxHalf)))
	n := 0
	for u := 0; u <= nu; u++ {
		fu := float64(u) / float64(nu)
		for w := 0; w <= nw; w++ {
			fw := float64(w) / float64(nw)
			if fu+fw > 1+1e-9 {
				break
			}
			sm.put(A[0]+float64(ab[0]*fu)+float64(ac[0]*fw), A[1]+float64(ab[1]*fu)+float64(ac[1]*fw), A[2]+float64(ab[2]*fu)+float64(ac[2]*fw), nx, ny, nz)
			n++
		}
	}
	nb := int(math.Max(1, math.Ceil(vxHypot3(C[0]-B[0], C[1]-B[1], C[2]-B[2])/vxHalf)))
	for k := 1; k < nb; k++ {
		f := float64(k) / float64(nb)
		sm.put(B[0]+float64(C[0]-B[0])*f, B[1]+float64(C[1]-B[1])*f, B[2]+float64(C[2]-B[2])*f, nx, ny, nz)
		n++
	}
	return n
}

// ---------- ground ----------

type vxGround struct {
	x0, z0, y0 int
	cell       int
	nx, nz     int
	h          []float32
}

func (g *vxGround) at(x, z float64) float64 {
	i, k := vxRound((x-float64(g.x0))/float64(g.cell)), vxRound((z-float64(g.z0))/float64(g.cell))
	if i < 0 || k < 0 || i >= float64(g.nx) || k >= float64(g.nz) {
		return math.Inf(-1)
	}
	return float64(g.h[int(k)*g.nx+int(i)])
}

func (g *vxGround) raster(pos []float32, idx []uint32) {
	p := func(v uint32, a int) float64 { return float64(pos[3*int(v)+a]) }
	cell := float64(g.cell)
	for t := 0; t+2 < len(idx); t += 3 {
		a, b, c := idx[t], idx[t+1], idx[t+2]
		ax, az, bx, bz, cx, cz := p(a, 0), p(a, 2), p(b, 0), p(b, 2), p(c, 0), p(c, 2)
		i0 := math.Max(0, math.Ceil((math.Min(ax, math.Min(bx, cx))-float64(g.x0))/cell))
		i1 := math.Min(float64(g.nx-1), math.Floor((math.Max(ax, math.Max(bx, cx))-float64(g.x0))/cell))
		j0 := math.Max(0, math.Ceil((math.Min(az, math.Min(bz, cz))-float64(g.z0))/cell))
		j1 := math.Min(float64(g.nz-1), math.Floor((math.Max(az, math.Max(bz, cz))-float64(g.z0))/cell))
		if i0 > i1 || j0 > j1 {
			continue
		}
		det := float64((bz-cz)*(ax-cx)) + float64((cx-bx)*(az-cz))
		if math.Abs(det) < 1e-9 {
			continue
		}
		ay, by, cy := p(a, 1), p(b, 1), p(c, 1)
		for j := int(j0); j <= int(j1); j++ {
			for i := int(i0); i <= int(i1); i++ {
				x, z := float64(g.x0)+float64(i)*cell, float64(g.z0)+float64(j)*cell
				l1 := (float64((bz-cz)*(x-cx)) + float64((cx-bx)*(z-cz))) / det
				l2 := (float64((cz-az)*(x-cx)) + float64((ax-cx)*(z-cz))) / det
				l3 := 1 - l1 - l2
				if l1 < -1e-6 || l2 < -1e-6 || l3 < -1e-6 {
					continue
				}
				y := float64(l1*ay) + float64(l2*by) + float64(l3*cy)
				k := j*g.nx + i
				if y > float64(g.h[k]) {
					g.h[k] = float32(y)
				}
			}
		}
	}
}

// ---------- inputs ----------

type vxWorldBatch struct {
	Glass        bool   `json:"glass"`
	Category     string `json:"category"`
	Mesh         string `json:"mesh"`
	Vertices     int    `json:"vertices"`
	Indices      int    `json:"indices"`
	PositionsOff int    `json:"positions_offset"`
	IndicesOff   int    `json:"indices_offset"`
	MatricesOff  int    `json:"matrices_offset"`
	Instances    []int  `json:"instances"`
}

type vxWorldJSON struct {
	Batches []vxWorldBatch `json:"batches"`
}

type vxDestBP struct {
	Parts []struct {
		States []*int `json:"states"`
	} `json:"parts"`
	Meshes []struct {
		Batches map[string][]int `json:"batches"`
	} `json:"meshes"`
	Always []int `json:"always"`
	Rubble *struct {
		Batch int `json:"batch"`
	} `json:"rubble"`
	Edges *struct {
		MatricesOff int   `json:"matrices_offset"`
		Mesh        []int `json:"mesh"`
	} `json:"edges"`
}

type vxDestJSON struct {
	Placements map[string]struct {
		Blueprint int `json:"blueprint"`
		Set       int `json:"set"`
	} `json:"placements"`
	Blueprints []vxDestBP     `json:"blueprints"`
	Batches    []vxWorldBatch `json:"batches"`
	EdgeMeshes *[]struct {
		Batch int `json:"batch"`
	} `json:"edge_meshes"`
}

type vxTerrainJSON struct {
	Vertices     int `json:"vertices"`
	Indices      int `json:"indices"`
	PositionsOff int `json:"positions_offset"`
	IndicesOff   int `json:"indices_offset"`
	Water        struct {
		Vertices     int `json:"vertices"`
		Indices      int `json:"indices"`
		PositionsOff int `json:"positions_offset"`
		IndicesOff   int `json:"indices_offset"`
	} `json:"water"`
}

func vxF32s(buf []byte, off, n int) []float32 {
	out := make([]float32, n)
	for i := range out {
		out[i] = math.Float32frombits(binary.LittleEndian.Uint32(buf[off+4*i:]))
	}
	return out
}

func vxU32s(buf []byte, off, n int) []uint32 {
	out := make([]uint32, n)
	for i := range out {
		out[i] = binary.LittleEndian.Uint32(buf[off+4*i:])
	}
	return out
}

func vxReadPair(dir, stem string, meta any) ([]byte, error) {
	j, err := os.ReadFile(filepath.Join(dir, stem+".json"))
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(j, meta); err != nil {
		return nil, fmt.Errorf("%s.json: %v", stem, err)
	}
	return os.ReadFile(filepath.Join(dir, stem+".bin"))
}

// glassPieces: connected pieces of a glass mesh named by their lowest vertex index.
func vxGlassPieces(pos []float32, idx []uint32) []int32 {
	nv := len(pos) / 3
	weld := make(map[[3]int64]int32)
	id := make([]int32, nv)
	for v := 0; v < nv; v++ {
		k := [3]int64{int64(vxRound(float64(pos[3*v]) * 1000)), int64(vxRound(float64(pos[3*v+1]) * 1000)), int64(vxRound(float64(pos[3*v+2]) * 1000))}
		w, ok := weld[k]
		if !ok {
			w = int32(len(weld))
			weld[k] = w
		}
		id[v] = w
	}
	parent := make([]int32, len(weld))
	for i := range parent {
		parent[i] = int32(i)
	}
	find := func(a int32) int32 {
		for parent[a] != a {
			parent[a] = parent[parent[a]]
			a = parent[a]
		}
		return a
	}
	for t := 0; t+2 < len(idx); t += 3 {
		a, b, c := find(id[idx[t]]), find(id[idx[t+1]]), find(id[idx[t+2]])
		parent[b] = a
		parent[find(c)] = a
	}
	lowest := make([]int32, len(weld))
	for i := range lowest {
		lowest[i] = math.MaxInt32
	}
	for t := 0; t < len(idx); t++ {
		r := find(id[idx[t]])
		if int32(idx[t]) < lowest[r] {
			lowest[r] = int32(idx[t])
		}
	}
	out := make([]int32, len(idx)/3)
	for t := range out {
		out[t] = lowest[find(id[idx[3*t]])]
	}
	return out
}

func vxLocalBox(P []float32) [6]float64 { // lo xyz, hi xyz
	b := [6]float64{math.Inf(1), math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1), math.Inf(-1)}
	for i := 0; i+2 < len(P); i += 3 {
		for a := 0; a < 3; a++ {
			v := float64(P[i+a])
			b[a] = math.Min(b[a], v)
			b[a+3] = math.Max(b[a+3], v)
		}
	}
	return b
}

func vxWorldBox(m *[16]float32, lb [6]float64) [6]float64 {
	box := [6]float64{math.Inf(1), math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1), math.Inf(-1)}
	var mm [16]float64
	for i := range mm {
		mm[i] = float64(m[i])
	}
	for c := 0; c < 8; c++ {
		x, y, z := lb[0], lb[1], lb[2]
		if c&1 != 0 {
			x = lb[3]
		}
		if c&2 != 0 {
			y = lb[4]
		}
		if c&4 != 0 {
			z = lb[5]
		}
		p := [3]float64{
			float64(mm[0]*x) + float64(mm[4]*y) + float64(mm[8]*z) + mm[12],
			float64(mm[1]*x) + float64(mm[5]*y) + float64(mm[9]*z) + mm[13],
			float64(mm[2]*x) + float64(mm[6]*y) + float64(mm[10]*z) + mm[14],
		}
		for a := 0; a < 3; a++ {
			box[a] = math.Min(box[a], p[a])
			box[a+3] = math.Max(box[a+3], p[a])
		}
	}
	return box
}

func vxMat(buf []byte, off int) [16]float32 {
	var m [16]float32
	for i := range m {
		m[i] = math.Float32frombits(binary.LittleEndian.Uint32(buf[off+4*i:]))
	}
	return m
}

func vxLayerOf(b *vxWorldBatch) int {
	switch {
	case b.Glass:
		return 2
	case b.Category == "vegetation":
		return 1
	}
	return 0
}

type vxItem struct {
	b         int
	pos       []float32
	idx       []uint32
	layer     int
	mats      [][16]float32 // per slot, widened
	mat64     [][16]float64
	count     int
	triLabel  []int32 // per triangle: index into labels (nil unless glass)
	labels    []int32 // distinct piece names in first-appearance order
	placement []int
	boxes     [][6]float64
	paneIDs   []int32 // slot*len(labels)+label -> pane id (-1 not assigned)
}

type vxPaneKey struct{ b, slot, label int }

// vxLabelIndex numbers the distinct labels of per-triangle piece names in first-appearance order.
func vxLabelIndex(pieces []int32) (tri []int32, labels []int32) {
	m := map[int32]int32{}
	tri = make([]int32, len(pieces))
	for t, l := range pieces {
		li, ok := m[l]
		if !ok {
			li = int32(len(labels))
			m[l] = li
			labels = append(labels, l)
		}
		tri[t] = li
	}
	return
}

type vxProto struct {
	key      string
	pos      []float32
	idx      []uint32
	layer    int
	triLabel []int32
	labels   []int32
	box      [6]float64
	leaves   vxLeaves
	samples  int
}

type vxInstance struct {
	info [6]int32
	m    [16]float32
	box  [6]float64
	p    int // proto index
}

func vxRunWorldCollision(args []string) error {
	fs := flag.NewFlagSet("world-collision", flag.ExitOnError)
	mapName := fs.String("map", "arica", "map id")
	data := fs.String("data", "", "data root with <map>/world/{world,destruction,terrain}.*")
	out := fs.String("out", "", "output data root (default = -data)")
	workers := fs.Int("workers", runtime.NumCPU(), "goroutines")
	fs.Parse(args)
	if *data == "" {
		return fmt.Errorf("world-collision: --data <data root> is required")
	}
	if *out == "" {
		*out = *data
	}
	inDir := filepath.Join(*data, *mapName, "world")
	outDir := filepath.Join(*out, *mapName, "world")
	t0 := time.Now()
	logf := func(f string, a ...any) { fmt.Printf("[%.1f s] %s\n", time.Since(t0).Seconds(), fmt.Sprintf(f, a...)) }
	bin, meta, err := vxBuildWorldCollision(*mapName, inDir, *workers, logf)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(outDir, "collision.bin"), bin, 0o644); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(outDir, "collision.json"), []byte(meta), 0o644)
}

func vxParallel(n, workers int, fn func(i int)) {
	var next atomic.Int64
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				i := int(next.Add(1) - 1)
				if i >= n {
					return
				}
				fn(i)
			}
		}()
	}
	wg.Wait()
}

func vxBuildWorldCollision(mapName, dir string, workers int, logf func(string, ...any)) ([]byte, string, error) {
	if workers < 1 {
		workers = 1
	}
	var world vxWorldJSON
	worldBuf, err := vxReadPair(dir, "world", &world)
	if err != nil {
		return nil, "", err
	}
	var dest vxDestJSON
	var destBuf []byte
	hasDest := true
	if destBuf, err = vxReadPair(dir, "destruction", &dest); err != nil {
		hasDest = false
		fmt.Println("No destruction.json: every object goes in the base, nothing changes with the replay.")
	}
	dynamic := map[int]bool{}
	var placementKeys []int
	if hasDest {
		for k := range dest.Placements {
			n, err := strconv.Atoi(k)
			if err != nil || n < 0 || strconv.Itoa(n) != k {
				return nil, "", fmt.Errorf("destruction.json: non-index placement key %q", k)
			}
			placementKeys = append(placementKeys, n)
			dynamic[n] = true
		}
		sort.Ints(placementKeys)
	}
	placementMatrix := map[int][16]float32{}
	for bi := range world.Batches {
		batch := &world.Batches[bi]
		for s, number := range batch.Instances {
			if _, ok := placementMatrix[number]; !ok {
				placementMatrix[number] = vxMat(worldBuf, batch.MatricesOff+64*s)
			}
		}
	}

	var items []*vxItem
	ext := [6]float64{math.Inf(1), math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1), math.Inf(-1)}
	for b := range world.Batches {
		batch := &world.Batches[b]
		if batch.Category == "backdrop" && !batch.Glass || batch.Category == "invisible" && !batch.Glass {
			continue
		}
		it := &vxItem{b: b, layer: vxLayerOf(batch), count: len(batch.Instances), placement: batch.Instances}
		it.pos = vxF32s(worldBuf, batch.PositionsOff, batch.Vertices*3)
		it.idx = vxU32s(worldBuf, batch.IndicesOff, batch.Indices)
		if batch.Glass {
			it.triLabel, it.labels = vxLabelIndex(vxGlassPieces(it.pos, it.idx))
			it.paneIDs = make([]int32, it.count*len(it.labels))
			for i := range it.paneIDs {
				it.paneIDs[i] = -1
			}
		}
		it.mats = make([][16]float32, it.count)
		it.mat64 = make([][16]float64, it.count)
		it.boxes = make([][6]float64, it.count)
		lb := vxLocalBox(it.pos)
		for s := 0; s < it.count; s++ {
			it.mats[s] = vxMat(worldBuf, batch.MatricesOff+64*s)
			zero := true
			for i, x := range it.mats[s] {
				it.mat64[s][i] = float64(x)
				if x != 0 {
					zero = false
				}
			}
			if zero {
				it.boxes[s] = [6]float64{1, 1, 1, 0, 0, 0}
				continue
			}
			box := vxWorldBox(&it.mats[s], lb)
			if box[3]-box[0] < 1000 && box[5]-box[2] < 1000 {
				for a := 0; a < 3; a++ {
					ext[a] = math.Min(ext[a], box[a])
					ext[a+3] = math.Max(ext[a+3], box[a+3])
				}
			}
			it.boxes[s] = box
		}
		items = append(items, it)
	}
	logf("%d batches, objects from %v to %v, %d destructible placements", len(items), ext[:3], ext[3:], len(dynamic))

	// ground
	var terrain vxTerrainJSON
	terrainBuf, err := vxReadPair(dir, "terrain", &terrain)
	if err != nil {
		return nil, "", err
	}
	G := &vxGround{cell: 1, x0: int(math.Floor(ext[0] - vxGroundMrg)), z0: int(math.Floor(ext[2] - vxGroundMrg))}
	G.nx = int(math.Ceil((ext[3]+vxGroundMrg-float64(G.x0))/float64(G.cell))) + 1
	G.nz = int(math.Ceil((ext[5]+vxGroundMrg-float64(G.z0))/float64(G.cell))) + 1
	G.h = make([]float32, G.nx*G.nz)
	for i := range G.h {
		G.h[i] = -1e4
	}
	G.raster(vxF32s(terrainBuf, terrain.PositionsOff, terrain.Vertices*3), vxU32s(terrainBuf, terrain.IndicesOff, terrain.Indices))
	G.raster(vxF32s(terrainBuf, terrain.Water.PositionsOff, terrain.Water.Vertices*3), vxU32s(terrainBuf, terrain.Water.IndicesOff, terrain.Water.Indices))
	gMin := math.Inf(1)
	for _, h := range G.h {
		if float64(h) > -1e4 && float64(h) < gMin {
			gMin = float64(h)
		}
	}
	G.y0 = int(math.Floor(gMin))
	heights := make([]uint16, len(G.h))
	for k, h := range G.h {
		if float64(h) > -1e4 {
			heights[k] = uint16(math.Min(65534, vxRound((float64(h)-float64(G.y0))*100)))
		} else {
			heights[k] = 65535
		}
	}
	logf("ground %d x %d at %d m", G.nx, G.nz, G.cell)

	// pane ids: sequential pre-pass in JS order (tile, item, slot, triangle)
	var paneTable [][3]int
	tx0, tx1 := int(math.Floor(ext[0]/vxTile)), int(math.Floor(ext[3]/vxTile))
	tz0, tz1 := int(math.Floor(ext[2]/vxTile)), int(math.Floor(ext[5]/vxTile))
	type tileXY struct{ tx, tz int }
	var tiles []tileXY
	for tz := tz0; tz <= tz1; tz++ {
		for tx := tx0; tx <= tx1; tx++ {
			tiles = append(tiles, tileXY{tx, tz})
		}
	}
	overlaps := func(bx *[6]float64, X0, Z0, X1, Z1 float64) bool {
		return !(bx[0] > X1 || bx[3] < X0 || bx[2] > Z1 || bx[5] < Z0)
	}
	for _, t := range tiles {
		X0, Z0 := float64(t.tx*vxTile), float64(t.tz*vxTile)
		X1, Z1 := X0+vxTile, Z0+vxTile
		for _, it := range items {
			if it.triLabel == nil {
				continue
			}
			for s := 0; s < it.count; s++ {
				if dynamic[it.placement[s]] || !overlaps(&it.boxes[s], X0, Z0, X1, Z1) {
					continue
				}
				for li, l := range it.labels {
					p := &it.paneIDs[s*len(it.labels)+li]
					if *p < 0 {
						*p = int32(len(paneTable))
						paneTable = append(paneTable, [3]int{it.b, s, int(l)})
					}
				}
			}
		}
	}

	// the base, tiles in parallel
	results := make([]vxLeaves, len(tiles))
	var totalSamples atomic.Int64
	var pool sync.Pool
	pool.New = func() any { return vxNewAcc() }
	vxParallel(len(tiles), workers, func(ti int) {
		t := tiles[ti]
		X0, Z0 := float64(t.tx*vxTile), float64(t.tz*vxTile)
		X1, Z1 := X0+vxTile, Z0+vxTile
		acc := pool.Get().(*vxAcc)
		acc.reset()
		sm := &vxSampler{acc: acc, tiled: true, x0: X0, x1: X1, z0: Z0, z1: Z1, g: G}
		var A, B, C [3]float64
		samples := 0
		for _, it := range items {
			nl := len(it.labels)
			for s := 0; s < it.count; s++ {
				if dynamic[it.placement[s]] || !overlaps(&it.boxes[s], X0, Z0, X1, Z1) {
					continue
				}
				m := &it.mat64[s]
				sm.layer = it.layer
				tr := func(v uint32, o *[3]float64) {
					x, y, z := float64(it.pos[3*v]), float64(it.pos[3*v+1]), float64(it.pos[3*v+2])
					o[0] = float64(m[0]*x) + float64(m[4]*y) + float64(m[8]*z) + m[12]
					o[1] = float64(m[1]*x) + float64(m[5]*y) + float64(m[9]*z) + m[13]
					o[2] = float64(m[2]*x) + float64(m[6]*y) + float64(m[10]*z) + m[14]
				}
				for t := 0; t < len(it.idx); t += 3 {
					tr(it.idx[t], &A)
					tr(it.idx[t+1], &B)
					tr(it.idx[t+2], &C)
					sm.pane = -1
					if it.triLabel != nil {
						sm.pane = it.paneIDs[s*nl+int(it.triLabel[t/3])]
					}
					samples += sm.sample(&A, &B, &C)
				}
			}
		}
		if len(acc.slots) > 0 {
			acc.finish(&results[ti])
		}
		totalSamples.Add(int64(samples))
		pool.Put(acc)
	})
	base := vxLeaves{}
	for i := range results {
		base.keys = append(base.keys, results[i].keys...)
		base.words = append(base.words, results[i].words...)
		base.panes = append(base.panes, results[i].panes...)
		base.extra = append(base.extra, results[i].extra...)
		results[i] = vxLeaves{}
	}
	samples := int(totalSamples.Load())
	logf("base: %d leaves, %.1f M samples", len(base.words), float64(samples)/1e6)

	// prototypes and instances (requests in JS order, leaves computed afterwards in parallel)
	var protos []*vxProto
	protoOf := map[string]int{}
	getProto := func(key string, pos []float32, idx []uint32, layer int, glass bool) int {
		if p, ok := protoOf[key]; ok {
			return p
		}
		pr := &vxProto{key: key, pos: pos, idx: idx, layer: layer, box: vxLocalBox(pos)}
		if glass {
			pr.triLabel, pr.labels = vxLabelIndex(vxGlassPieces(pos, idx))
		}
		protos = append(protos, pr)
		protoOf[key] = len(protos) - 1
		return len(protos) - 1
	}
	var insts []vxInstance
	addInst := func(proto int, placement int, kind int, key int, wb, ws int, m [16]float32) {
		insts = append(insts, vxInstance{info: [6]int32{int32(proto + 1), int32(placement), int32(kind), int32(key), int32(wb), int32(ws)}, m: m, box: vxWorldBox(&m, protos[proto].box), p: proto})
	}
	for _, it := range items {
		for s := 0; s < it.count; s++ {
			if !dynamic[it.placement[s]] {
				continue
			}
			zero := true
			for _, x := range it.mats[s] {
				if x != 0 {
					zero = false
				}
			}
			if zero {
				continue
			}
			p := getProto(fmt.Sprintf("w%d", it.b), it.pos, it.idx, it.layer, it.triLabel != nil)
			addInst(p, it.placement[s], 0, -1, it.b, s, it.mats[s])
		}
	}
	noMatrix := 0
	if hasDest {
		dmesh := func(b int) (string, []float32, []uint32, int, bool) {
			batch := &dest.Batches[b]
			return fmt.Sprintf("d%d", b), vxF32s(destBuf, batch.PositionsOff, batch.Vertices*3), vxU32s(destBuf, batch.IndicesOff, batch.Indices), vxLayerOf(batch), batch.Glass
		}
		proto := func(b int) int {
			if p, ok := protoOf[fmt.Sprintf("d%d", b)]; ok {
				return p
			}
			key, P, I, layer, glass := dmesh(b)
			return getProto(key, P, I, layer, glass)
		}
		mul := func(a, b [16]float32) [16]float32 {
			var o [16]float32
			for c := 0; c < 4; c++ {
				for r := 0; r < 4; r++ {
					s := 0.0
					for k := 0; k < 4; k++ {
						s += float64(float64(a[k*4+r]) * float64(b[c*4+k]))
					}
					o[c*4+r] = float32(s)
				}
			}
			return o
		}
		for _, number := range placementKeys {
			record := dest.Placements[strconv.Itoa(number)]
			if record.Blueprint < 0 {
				continue
			}
			m, ok := placementMatrix[number]
			if !ok {
				noMatrix++
				continue
			}
			bp := &dest.Blueprints[record.Blueprint]
			var meshes []int
			seen := map[int]bool{}
			addMesh := func(x int) {
				if !seen[x] {
					seen[x] = true
					meshes = append(meshes, x)
				}
			}
			for _, x := range bp.Always {
				addMesh(x)
			}
			for _, part := range bp.Parts {
				for _, st := range part.States {
					if st != nil {
						addMesh(*st)
					}
				}
			}
			for _, mesh := range meshes {
				for _, b := range bp.Meshes[mesh].Batches[strconv.Itoa(record.Set)] {
					addInst(proto(b), number, 1, b, -1, -1, m)
				}
			}
			if bp.Rubble != nil {
				addInst(proto(bp.Rubble.Batch), number, 2, bp.Rubble.Batch, -1, -1, m)
			}
			if bp.Edges != nil && dest.EdgeMeshes != nil {
				for i, e := range bp.Edges.Mesh {
					b := (*dest.EdgeMeshes)[e].Batch
					local := vxMat(destBuf, bp.Edges.MatricesOff+64*i)
					addInst(proto(b), number, 3, i, -1, -1, mul(m, local))
				}
			}
		}
	}

	// leaves of the prototypes
	vxParallel(len(protos), workers, func(pi int) {
		pr := protos[pi]
		acc := vxNewAcc()
		sm := &vxSampler{acc: acc, layer: pr.layer}
		var A, B, C [3]float64
		for t := 0; t+2 < len(pr.idx); t += 3 {
			for k, o := range [3]*[3]float64{&A, &B, &C} {
				v := pr.idx[t+k]
				o[0], o[1], o[2] = float64(pr.pos[3*v]), float64(pr.pos[3*v+1]), float64(pr.pos[3*v+2])
			}
			sm.pane = -1
			if pr.triLabel != nil {
				sm.pane = pr.triLabel[t/3]
			}
			pr.samples += sm.sample(&A, &B, &C)
		}
		acc.finish(&pr.leaves)
	})
	kept := insts[:0]
	for _, in := range insts {
		if len(protos[in.p].leaves.words) > 0 {
			kept = append(kept, in)
		}
	}
	insts = kept
	for _, p := range protos {
		samples += p.samples
	}
	logf("%d prototypes, %d instances (%d destructible placements without a world instance)", len(protos), len(insts), noMatrix)

	// grids to arrays
	grids := make([]*vxGrid, 1+len(protos))
	vxParallel(len(grids), workers, func(k int) {
		if k == 0 {
			grids[0] = vxPack(&base)
		} else {
			grids[k] = vxPack(&protos[k-1].leaves)
		}
	})

	// files
	type part struct {
		name  string
		count int
		size  int
		put   func(b []byte)
	}
	var parts []part
	addU := func(name string, v any) {
		switch a := v.(type) {
		case []uint16:
			parts = append(parts, part{name, len(a), 2 * len(a), func(b []byte) {
				for i, x := range a {
					binary.LittleEndian.PutUint16(b[2*i:], x)
				}
			}})
		case []int16:
			parts = append(parts, part{name, len(a), 2 * len(a), func(b []byte) {
				for i, x := range a {
					binary.LittleEndian.PutUint16(b[2*i:], uint16(x))
				}
			}})
		case []uint32:
			parts = append(parts, part{name, len(a), 4 * len(a), func(b []byte) {
				for i, x := range a {
					binary.LittleEndian.PutUint32(b[4*i:], x)
				}
			}})
		case []int32:
			parts = append(parts, part{name, len(a), 4 * len(a), func(b []byte) {
				for i, x := range a {
					binary.LittleEndian.PutUint32(b[4*i:], uint32(x))
				}
			}})
		case []float32:
			parts = append(parts, part{name, len(a), 4 * len(a), func(b []byte) {
				for i, x := range a {
					binary.LittleEndian.PutUint32(b[4*i:], math.Float32bits(x))
				}
			}})
		}
	}
	addU("heights", heights)
	var js strings.Builder
	num := func(v float64) { js.WriteString(cpJsNum(v)) }
	str := func(s string) { cpJsString(&js, s) }
	ext2 := make([]float64, 6)
	for i, x := range ext {
		ext2[i] = vxRound(x*100) / 100
	}
	js.WriteString(`{"version":2,"map":`)
	str(mapName)
	js.WriteString(`,"leaf":0.25,"source":"tools/build_collision.mjs","layers":["solid","vegetation","glass"],"kinds":["pristine","part","rubble","edge"],"extent":[`)
	for i, x := range ext2 {
		if i > 0 {
			js.WriteByte(',')
		}
		num(x)
	}
	fmt.Fprintf(&js, `],"ground":{"x0":%d,"z0":%d,"y0":%d,"cell":%d,"nx":%d,"nz":%d},"grids":[`, G.x0, G.z0, G.y0, G.cell, G.nx, G.nz)
	centres := func(L *vxLeaves, count int) [][3]float64 {
		s := make([][4]float64, count)
		for i, p := range L.panes {
			if p < 0 {
				continue
			}
			for a := 0; a < 3; a++ {
				s[p][a] += (float64(L.keys[3*i+a]) + 0.5) * vxLeaf
			}
			s[p][3]++
		}
		out := make([][3]float64, count)
		for i, v := range s {
			for a := 0; a < 3; a++ {
				out[i][a] = vxRound((v[a]/math.Max(1, v[3]))*100) / 100
			}
		}
		return out
	}
	for k, g := range grids {
		if k > 0 {
			js.WriteByte(',')
		}
		name := "base"
		if k > 0 {
			name = protos[k-1].key
		}
		js.WriteString(`{"name":`)
		str(name)
		names := []string{"bricks", "masks", "first", "extraFirst", "leaves", "extra", "paneLeaf", "paneId"}
		arrs := []any{g.bricks, g.masks, g.first, g.extraFirst, g.leaves, g.extra, g.paneLeaf, g.paneID}
		for i, n := range names {
			pn := fmt.Sprintf("g%d.%s", k, n)
			addU(pn, arrs[i])
			js.WriteString(`,"` + n + `":"` + pn + `"`)
		}
		js.WriteString(`,"panes":[`)
		if k == 0 {
			c := centres(&base, len(paneTable))
			for i, p := range paneTable {
				if i > 0 {
					js.WriteByte(',')
				}
				fmt.Fprintf(&js, `[%d,%d,%d,`, p[0], p[1], p[2])
				num(c[i][0])
				js.WriteByte(',')
				num(c[i][1])
				js.WriteByte(',')
				num(c[i][2])
				fmt.Fprintf(&js, `,%d]`, world.Batches[p[0]].Instances[p[1]])
			}
		} else {
			pr := protos[k-1]
			c := centres(&pr.leaves, len(pr.labels))
			for i, l := range pr.labels {
				if i > 0 {
					js.WriteByte(',')
				}
				fmt.Fprintf(&js, `[%d,`, l)
				num(c[i][0])
				js.WriteByte(',')
				num(c[i][1])
				js.WriteByte(',')
				num(c[i][2])
				js.WriteByte(']')
			}
		}
		js.WriteString(`]}`)
	}
	js.WriteString(`],"glassBatches":{`)
	first := true
	for b := range world.Batches {
		if world.Batches[b].Glass {
			if !first {
				js.WriteByte(',')
			}
			first = false
			fmt.Fprintf(&js, `"%d":%d`, b, world.Batches[b].PositionsOff)
		}
	}
	fmt.Fprintf(&js, `},"instances":%d`, len(insts))
	info := make([]int32, 0, 6*len(insts))
	mats := make([]float32, 0, 16*len(insts))
	boxes := make([]float32, 0, 6*len(insts))
	for _, in := range insts {
		info = append(info, in.info[:]...)
		mats = append(mats, in.m[:]...)
		for _, x := range in.box {
			boxes = append(boxes, float32(x))
		}
	}
	addU("instanceInfo", info)
	addU("instanceMatrix", mats)
	addU("instanceBox", boxes)
	offset := 0
	offs := make([]int, len(parts))
	for i, p := range parts {
		offset = (offset + 7) / 8 * 8
		offs[i] = offset
		fmt.Fprintf(&js, `,"%s":{"offset":%d,"count":%d}`, p.name, offset, p.count)
		offset += p.size
	}
	js.WriteByte('}')
	binOut := make([]byte, offset)
	for i, p := range parts {
		p.put(binOut[offs[i]:])
	}
	all, planes := 0, 0
	for _, g := range grids {
		all += len(g.leaves)
		for _, w := range g.leaves {
			planes += int(w>>26) & 1
		}
	}
	logf("%d leaves in %d grids (%d %% with a plane), %d base panes, %.1f M samples; collision.bin %.1f MB", all, len(grids), int(vxRound(float64(planes)/float64(all)*100)), len(paneTable), float64(samples)/1e6, float64(offset)/1e6)
	return binOut, js.String(), nil
}

type vxGrid struct {
	bricks                                  []int16
	masks, first, extraFirst, leaves, extra []uint32
	paneLeaf, paneID                        []uint32
}

func vxPack(L *vxLeaves) *vxGrid {
	N := len(L.words)
	type rec struct {
		key int64
		i   int32
	}
	recs := make([]rec, N)
	local := make([]uint16, N)
	for i := 0; i < N; i++ {
		ix, iy, iz := L.keys[3*i], L.keys[3*i+1], L.keys[3*i+2]
		bk := int64(ix>>3+2048) + 4096*(int64(iz>>3+2048)+4096*int64(iy>>3+2048))
		local[i] = uint16((ix & 7) + 8*((iy&7)+8*(iz&7)))
		recs[i] = rec{bk*512 + int64(local[i]), int32(i)}
	}
	slices.SortFunc(recs, func(a, b rec) int {
		switch {
		case a.key < b.key:
			return -1
		case a.key > b.key:
			return 1
		}
		return 0
	})
	g := &vxGrid{leaves: make([]uint32, N)}
	rank := 0
	var curMask int
	for r := 0; r < N; r++ {
		i := int(recs[r].i)
		bk := recs[r].key >> 9
		if r == 0 || bk != recs[r-1].key>>9 {
			g.bricks = append(g.bricks, int16(L.keys[3*i]>>3), int16(L.keys[3*i+1]>>3), int16(L.keys[3*i+2]>>3), 0)
			g.masks = append(g.masks, make([]uint32, 16)...)
			curMask = len(g.masks) - 16
			g.first = append(g.first, uint32(r))
			g.extraFirst = append(g.extraFirst, uint32(len(g.extra)/2))
			rank = 0
		}
		g.masks[curMask+int(local[i]>>5)] |= 1 << (local[i] & 31)
		g.leaves[r] = L.words[i]
		if L.extra[i].ok {
			g.leaves[r] = g.leaves[r] | uint32(rank)<<8 | 1<<27
			rank++
			g.extra = append(g.extra, L.extra[i].a, L.extra[i].b)
		}
		if L.panes[i] >= 0 {
			g.paneLeaf = append(g.paneLeaf, uint32(r))
			g.paneID = append(g.paneID, uint32(L.panes[i]))
		}
	}
	return g
}
