package main

// Port of scripts/lib/bvh.js (deterministic binned-SAH BVH). Every product is wrapped in float64() so that no
// fused multiply-add can change a result on any architecture.

import (
	"math"
	"sort"
)

const (
	cpBins     = 16
	cpMaxDepth = 48
)

type cpBvh struct {
	nodes     []uint32
	nodeCount int
	order     []uint32
	depth     int
}

func cpArea(x0, y0, z0, x1, y1, z1 float64) float64 {
	dx, dy, dz := x1-x0, y1-y0, z1-z0
	return 2 * (float64(dx*dy) + float64(dy*dz) + float64(dz*dx))
}

func cpF32Put(w []uint32, i int, v float64) { w[i] = math.Float32bits(float32(v)) }

// cpBuildBvh: boxes are n x 6 (min xyz, max xyz), float32-exact values.
func cpBuildBvh(boxes []float64, n, maxLeaf int) *cpBvh {
	if n < 1 {
		cpFail("empty BVH")
	}
	cen := make([]float64, n*3)
	for i := 0; i < n; i++ {
		for k := 0; k < 3; k++ {
			cen[i*3+k] = (boxes[i*6+k] + boxes[i*6+3+k]) * 0.5
		}
	}
	order := make([]uint32, n)
	for i := range order {
		order[i] = uint32(i)
	}
	words := make([]uint32, (2*n-1)*8)
	nodeCount, depthMax := 0, 0
	type task struct{ start, end, parent, depth int }
	stack := []task{{0, n, -1, 0}}
	tmp := make([]uint32, n)
	var binCount [cpBins]uint32
	var binBox [cpBins * 6]float64
	var rightArea [cpBins]float64
	var rightCount [cpBins]uint32
	inf := math.Inf(1)
	for len(stack) > 0 {
		t := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		start, end, parent, depth := t.start, t.end, t.parent, t.depth
		idx := nodeCount
		nodeCount++
		if depth > depthMax {
			depthMax = depth
		}
		if parent >= 0 {
			words[parent*8+6] = uint32(idx)
		}
		x0, y0, z0, x1, y1, z1 := inf, inf, inf, -inf, -inf, -inf
		cx0, cy0, cz0, cx1, cy1, cz1 := inf, inf, inf, -inf, -inf, -inf
		for s := start; s < end; s++ {
			p := int(order[s])
			b := p * 6
			if boxes[b] < x0 {
				x0 = boxes[b]
			}
			if boxes[b+1] < y0 {
				y0 = boxes[b+1]
			}
			if boxes[b+2] < z0 {
				z0 = boxes[b+2]
			}
			if boxes[b+3] > x1 {
				x1 = boxes[b+3]
			}
			if boxes[b+4] > y1 {
				y1 = boxes[b+4]
			}
			if boxes[b+5] > z1 {
				z1 = boxes[b+5]
			}
			c := p * 3
			if cen[c] < cx0 {
				cx0 = cen[c]
			}
			if cen[c+1] < cy0 {
				cy0 = cen[c+1]
			}
			if cen[c+2] < cz0 {
				cz0 = cen[c+2]
			}
			if cen[c] > cx1 {
				cx1 = cen[c]
			}
			if cen[c+1] > cy1 {
				cy1 = cen[c+1]
			}
			if cen[c+2] > cz1 {
				cz1 = cen[c+2]
			}
		}
		o := idx * 8
		cpF32Put(words, o, x0)
		cpF32Put(words, o+1, y0)
		cpF32Put(words, o+2, z0)
		cpF32Put(words, o+3, x1)
		cpF32Put(words, o+4, y1)
		cpF32Put(words, o+5, z1)
		count := end - start
		if count <= maxLeaf {
			words[o+6] = uint32(start)
			words[o+7] = uint32(count)
			continue
		}
		cmin := [3]float64{cx0, cy0, cz0}
		cmax := [3]float64{cx1, cy1, cz1}
		bestCost, bestAxis, bestBin := inf, -1, -1
		if depth < cpMaxDepth-2 {
			for axis := 0; axis < 3; axis++ {
				ext := cmax[axis] - cmin[axis]
				if !(ext > 0) {
					continue
				}
				scale := cpBins / ext
				binCount = [cpBins]uint32{}
				for b := 0; b < cpBins; b++ {
					binBox[b*6], binBox[b*6+1], binBox[b*6+2] = inf, inf, inf
					binBox[b*6+3], binBox[b*6+4], binBox[b*6+5] = -inf, -inf, -inf
				}
				for s := start; s < end; s++ {
					p := int(order[s])
					bin := int(math.Floor((cen[p*3+axis] - cmin[axis]) * scale))
					if bin >= cpBins {
						bin = cpBins - 1
					}
					binCount[bin]++
					bb, pb := bin*6, p*6
					for k := 0; k < 3; k++ {
						if boxes[pb+k] < binBox[bb+k] {
							binBox[bb+k] = boxes[pb+k]
						}
						if boxes[pb+3+k] > binBox[bb+3+k] {
							binBox[bb+3+k] = boxes[pb+3+k]
						}
					}
				}
				rx0, ry0, rz0, rx1, ry1, rz1, rc := inf, inf, inf, -inf, -inf, -inf, uint32(0)
				for b := cpBins - 1; b >= 1; b-- {
					if binCount[b] != 0 {
						bb := b * 6
						rx0, ry0, rz0 = math.Min(rx0, binBox[bb]), math.Min(ry0, binBox[bb+1]), math.Min(rz0, binBox[bb+2])
						rx1, ry1, rz1 = math.Max(rx1, binBox[bb+3]), math.Max(ry1, binBox[bb+4]), math.Max(rz1, binBox[bb+5])
						rc += binCount[b]
					}
					if rc != 0 {
						rightArea[b] = cpArea(rx0, ry0, rz0, rx1, ry1, rz1)
					} else {
						rightArea[b] = 0
					}
					rightCount[b] = rc
				}
				lx0, ly0, lz0, lx1, ly1, lz1, lc := inf, inf, inf, -inf, -inf, -inf, uint32(0)
				for b := 0; b < cpBins-1; b++ {
					if binCount[b] != 0 {
						bb := b * 6
						lx0, ly0, lz0 = math.Min(lx0, binBox[bb]), math.Min(ly0, binBox[bb+1]), math.Min(lz0, binBox[bb+2])
						lx1, ly1, lz1 = math.Max(lx1, binBox[bb+3]), math.Max(ly1, binBox[bb+4]), math.Max(lz1, binBox[bb+5])
						lc += binCount[b]
					}
					rcn := rightCount[b+1]
					if lc == 0 || rcn == 0 {
						continue
					}
					cost := float64(cpArea(lx0, ly0, lz0, lx1, ly1, lz1)*float64(lc)) + float64(rightArea[b+1]*float64(rcn))
					if cost < bestCost {
						bestCost, bestAxis, bestBin = cost, axis, b
					}
				}
			}
		}
		var mid int
		if bestAxis >= 0 {
			ext := cmax[bestAxis] - cmin[bestAxis]
			scale := cpBins / ext
			binOf := func(p int) int {
				bin := int(math.Floor((cen[p*3+bestAxis] - cmin[bestAxis]) * scale))
				if bin >= cpBins {
					bin = cpBins - 1
				}
				return bin
			}
			l := 0
			for s := start; s < end; s++ {
				p := order[s]
				if binOf(int(p)) <= bestBin {
					tmp[start+l] = p
					l++
				}
			}
			w := start + l
			for s := start; s < end; s++ {
				p := order[s]
				if binOf(int(p)) > bestBin {
					tmp[w] = p
					w++
				}
			}
			copy(order[start:end], tmp[start:end])
			mid = start + l
		} else {
			axis := 0
			for k := 1; k < 3; k++ {
				if cmax[k]-cmin[k] > cmax[axis]-cmin[axis] {
					axis = k
				}
			}
			part := order[start:end]
			sort.Slice(part, func(i, j int) bool {
				a, b := part[i], part[j]
				ca, cb := cen[int(a)*3+axis], cen[int(b)*3+axis]
				if ca != cb {
					return ca < cb
				}
				return a < b
			})
			mid = start + (count >> 1)
		}
		if mid == start || mid == end {
			cpFail("BVH split produced an empty side")
		}
		words[o+7] = 0
		stack = append(stack, task{mid, end, idx, depth + 1})
		stack = append(stack, task{start, mid, -1, depth + 1})
	}
	if depthMax > cpMaxDepth {
		cpFail("BVH depth %d > %d", depthMax, cpMaxDepth)
	}
	return &cpBvh{nodes: words[:nodeCount*8], nodeCount: nodeCount, order: order, depth: depthMax}
}
