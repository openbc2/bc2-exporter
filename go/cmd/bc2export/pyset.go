package main

// Iteration order of a CPython set of floats. misc/index.json counts the occluder w values with Counter.update(set), and
// ties in the count are ordered by the order that update saw them, which is the set's iteration order (slot order).

import "math"

const (
	pyHashBits    = 61
	pyHashModulus = uint64(1)<<pyHashBits - 1
	pyLinProbes   = 9
	pyPerturb     = 5
)

// pyHashFloat is hash(x) of a finite float.
func pyHashFloat(v float64) int64 {
	if math.IsInf(v, 0) {
		if v > 0 {
			return 314159
		}
		return -314159
	}
	if math.IsNaN(v) {
		return 0
	}
	m, e := math.Frexp(v)
	sign := int64(1)
	if m < 0 {
		sign = -1
		m = -m
	}
	var x uint64
	for m != 0 {
		x = ((x << 28) & pyHashModulus) | x>>(pyHashBits-28)
		m *= 268435456.0
		e -= 28
		y := uint64(m)
		m -= float64(y)
		x += y
		if x >= pyHashModulus {
			x -= pyHashModulus
		}
	}
	var ee int
	if e >= 0 {
		ee = e % pyHashBits
	} else {
		ee = pyHashBits - 1 - ((-1 - e) % pyHashBits)
	}
	x = ((x << uint(ee)) & pyHashModulus) | x>>uint(pyHashBits-ee)
	h := int64(x) * sign
	if h == -1 {
		h = -2
	}
	return h
}

type pySlot struct {
	hash int64
	key  float64
	used bool
}

// pySetOrder returns the distinct values in the iteration order of set(values) built by adding them one by one.
func pySetOrder(values []float64) []float64 {
	table := make([]pySlot, 8)
	mask := uint64(7)
	fill := 0
	insertClean := func(t []pySlot, m uint64, h int64, k float64) {
		i := uint64(h) & m
		perturb := uint64(h)
		for {
			probes := 0
			if i+pyLinProbes <= m {
				probes = pyLinProbes
			}
			for p := 0; p <= probes; p++ {
				if !t[i+uint64(p)].used {
					t[i+uint64(p)] = pySlot{h, k, true}
					return
				}
			}
			perturb >>= pyPerturb
			i = (i*5 + 1 + perturb) & m
		}
	}
	for _, v := range values {
		h := pyHashFloat(v)
		i := uint64(h) & mask
		perturb := uint64(h)
		found, placed := false, false
		for !placed && !found {
			probes := 0
			if i+pyLinProbes <= mask {
				probes = pyLinProbes
			}
			for p := 0; p <= probes; p++ {
				s := &table[i+uint64(p)]
				if !s.used {
					*s = pySlot{h, v, true}
					placed = true
					break
				}
				if s.hash == h && s.key == v {
					found = true
					break
				}
			}
			if placed || found {
				break
			}
			perturb >>= pyPerturb
			i = (i*5 + 1 + perturb) & mask
		}
		if found {
			continue
		}
		fill++
		if uint64(fill)*5 < mask*3 {
			continue
		}
		minused := fill * 4
		newsize := 8
		for newsize <= minused {
			newsize <<= 1
		}
		nt := make([]pySlot, newsize)
		nm := uint64(newsize - 1)
		for _, s := range table {
			if s.used {
				insertClean(nt, nm, s.hash, s.key)
			}
		}
		table, mask = nt, nm
	}
	var out []float64
	for _, s := range table {
		if s.used {
			out = append(out, s.key)
		}
	}
	return out
}
