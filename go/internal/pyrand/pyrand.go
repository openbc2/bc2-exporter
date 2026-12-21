// Package pyrand reproduces CPython 3.14's random.Random (Mersenne Twister)
// bit for bit for the methods the material tools use.
package pyrand

import (
	"math/big"
)

const (
	n         = 624
	m         = 397
	matrixA   = 0x9908b0df
	upperMask = 0x80000000
	lowerMask = 0x7fffffff
)

// Random is a Mersenne Twister generator compatible with random.Random.
type Random struct {
	mt    [n]uint32
	index int
}

// State is an opaque snapshot (random.Random.getstate equivalent).
type State struct {
	mt    [n]uint32
	index int
}

// New returns a generator seeded like random.Random(seed).
func New(seed int64) *Random {
	r := &Random{}
	r.Seed(seed)
	return r
}

// NewBig seeds from an arbitrary-size int (absolute value is used, as CPython does).
func NewBig(seed *big.Int) *Random {
	r := &Random{}
	r.SeedBig(seed)
	return r
}

// Seed reseeds with an int.
func (r *Random) Seed(seed int64) {
	var a uint64
	if seed < 0 {
		a = uint64(-(seed + 1)) + 1
	} else {
		a = uint64(seed)
	}
	r.SeedUint64(a)
}

// SeedUint64 reseeds with a non-negative int.
func (r *Random) SeedUint64(a uint64) {
	key := []uint32{uint32(a)}
	if a>>32 != 0 {
		key = append(key, uint32(a>>32))
	}
	r.initByArray(key)
}

// SeedBig reseeds with an arbitrary int (abs value, 32-bit little-endian words).
func (r *Random) SeedBig(seed *big.Int) {
	abs := new(big.Int).Abs(seed)
	var key []uint32
	mask := big.NewInt(0xffffffff)
	for abs.Sign() > 0 {
		key = append(key, uint32(new(big.Int).And(abs, mask).Uint64()))
		abs.Rsh(abs, 32)
	}
	if len(key) == 0 {
		key = []uint32{0}
	}
	r.initByArray(key)
}

func (r *Random) initGenrand(s uint32) {
	r.mt[0] = s
	for i := 1; i < n; i++ {
		r.mt[i] = 1812433253*(r.mt[i-1]^(r.mt[i-1]>>30)) + uint32(i)
	}
	r.index = n
}

func (r *Random) initByArray(key []uint32) {
	r.initGenrand(19650218)
	i, j := 1, 0
	k := n
	if len(key) > k {
		k = len(key)
	}
	for ; k > 0; k-- {
		r.mt[i] = (r.mt[i] ^ ((r.mt[i-1] ^ (r.mt[i-1] >> 30)) * 1664525)) + key[j] + uint32(j)
		i++
		j++
		if i >= n {
			r.mt[0] = r.mt[n-1]
			i = 1
		}
		if j >= len(key) {
			j = 0
		}
	}
	for k = n - 1; k > 0; k-- {
		r.mt[i] = (r.mt[i] ^ ((r.mt[i-1] ^ (r.mt[i-1] >> 30)) * 1566083941)) - uint32(i)
		i++
		if i >= n {
			r.mt[0] = r.mt[n-1]
			i = 1
		}
	}
	r.mt[0] = 0x80000000
	r.index = n
}

func (r *Random) genrand() uint32 {
	if r.index >= n {
		mag := [2]uint32{0, matrixA}
		var kk int
		var y uint32
		for kk = 0; kk < n-m; kk++ {
			y = (r.mt[kk] & upperMask) | (r.mt[kk+1] & lowerMask)
			r.mt[kk] = r.mt[kk+m] ^ (y >> 1) ^ mag[y&1]
		}
		for ; kk < n-1; kk++ {
			y = (r.mt[kk] & upperMask) | (r.mt[kk+1] & lowerMask)
			r.mt[kk] = r.mt[kk+m-n] ^ (y >> 1) ^ mag[y&1]
		}
		y = (r.mt[n-1] & upperMask) | (r.mt[0] & lowerMask)
		r.mt[n-1] = r.mt[m-1] ^ (y >> 1) ^ mag[y&1]
		r.index = 0
	}
	y := r.mt[r.index]
	r.index++
	y ^= y >> 11
	y ^= (y << 7) & 0x9d2c5680
	y ^= (y << 15) & 0xefc60000
	y ^= y >> 18
	return y
}

// Random returns the next float in [0, 1) (genrand_res53).
func (r *Random) Random() float64 {
	a := r.genrand() >> 5
	b := r.genrand() >> 6
	return (float64(a)*67108864.0 + float64(b)) * (1.0 / 9007199254740992.0)
}

// Uniform returns a + (b-a)*random().
func (r *Random) Uniform(a, b float64) float64 {
	// The explicit conversion stops Go from fusing the multiply-add into one FMA on arm64 (Python rounds the product first).
	return a + float64((b-a)*r.Random())
}

// GetRandBits returns k random bits, 0 <= k <= 64.
func (r *Random) GetRandBits(k int) uint64 {
	if k <= 0 {
		return 0
	}
	if k <= 32 {
		return uint64(r.genrand() >> uint(32-k))
	}
	var out uint64
	for shift := 0; k > 0; shift += 32 {
		w := r.genrand()
		if k < 32 {
			w >>= uint(32 - k)
		}
		out |= uint64(w) << uint(shift)
		k -= 32
	}
	return out
}

// RandBelow returns an int in [0, nn) (_randbelow_with_getrandbits); 0 if nn == 0.
func (r *Random) RandBelow(nn uint64) uint64 {
	if nn == 0 {
		return 0
	}
	k := 0
	for t := nn; t != 0; t >>= 1 {
		k++
	}
	v := r.GetRandBits(k)
	for v >= nn {
		v = r.GetRandBits(k)
	}
	return v
}

// Randint returns an int in [a, b] inclusive. Panics if a > b.
func (r *Random) Randint(a, b int64) int64 {
	if a > b {
		panic("pyrand: empty range for Randint")
	}
	width := uint64(b) - uint64(a) + 1 // wraps to 0 only for the full int64 range
	return int64(uint64(a) + r.RandBelow(width))
}

// Shuffle shuffles n items like random.shuffle, calling swap(i, j).
func (r *Random) Shuffle(count int, swap func(i, j int)) {
	for i := count - 1; i >= 1; i-- {
		j := int(r.RandBelow(uint64(i + 1)))
		swap(i, j)
	}
}

// ShuffleFloat64s shuffles a slice in place.
func (r *Random) ShuffleFloat64s(x []float64) {
	r.Shuffle(len(x), func(i, j int) { x[i], x[j] = x[j], x[i] })
}

// ShuffleInts shuffles a slice in place.
func (r *Random) ShuffleInts(x []int) {
	r.Shuffle(len(x), func(i, j int) { x[i], x[j] = x[j], x[i] })
}

// GetState snapshots the generator.
func (r *Random) GetState() State { return State{mt: r.mt, index: r.index} }

// SetState restores a snapshot.
func (r *Random) SetState(s State) { r.mt, r.index = s.mt, s.index }

