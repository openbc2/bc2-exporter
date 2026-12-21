package shsurvey

import (
	"math"
	"math/big"
	"sync"
)

// Correctly rounded sin, cos, log2 and pow. CPython calls the C runtime for these (UCRT on Windows) and the
// runtime's results are the correctly rounded ones for nearly every argument; Go's math package is off by one ulp
// for a quarter of the arguments. These routines evaluate in 192-bit big.Float and round once, so they agree with
// the runtime wherever the runtime is correctly rounded.

const bigPrec = 112

var (
	constOnce sync.Once
	bigLn2    *big.Float
	bigPi     *big.Float
)

func nf(prec uint) *big.Float { return new(big.Float).SetPrec(prec) }

func initConsts() {
	constOnce.Do(func() {
		const p = 1200
		// ln2 = 2 atanh(1/3)
		third := nf(p).Quo(nf(p).SetInt64(1), nf(p).SetInt64(3))
		z2 := nf(p).Mul(third, third)
		term := nf(p).Set(third)
		sum := nf(p).Set(third)
		for k := int64(1); k < 400; k++ {
			term.Mul(term, z2)
			sum.Add(sum, nf(p).Quo(term, nf(p).SetInt64(2*k+1)))
		}
		bigLn2 = nf(p).Mul(sum, nf(p).SetInt64(2))
		// pi = 16 atan(1/5) - 4 atan(1/239)
		atanInv := func(n int64) *big.Float {
			x := nf(p).Quo(nf(p).SetInt64(1), nf(p).SetInt64(n))
			x2 := nf(p).Mul(x, x)
			t := nf(p).Set(x)
			s := nf(p).Set(x)
			for k := int64(1); k < 600; k++ {
				t.Mul(t, x2)
				q := nf(p).Quo(t, nf(p).SetInt64(2*k+1))
				if k%2 == 1 {
					s.Sub(s, q)
				} else {
					s.Add(s, q)
				}
			}
			return s
		}
		a := atanInv(5)
		a.Mul(a, nf(p).SetInt64(16))
		b := atanInv(239)
		b.Mul(b, nf(p).SetInt64(4))
		bigPi = a.Sub(a, b)
	})
}

// bigExp returns e**x for |x| below about 1e4, with bigPrec bits.
func bigExp(x *big.Float) *big.Float {
	initConsts()
	p := uint(bigPrec + 32)
	k := nf(p).Quo(x, nf(p).Set(bigLn2))
	kf, _ := k.Float64()
	ki := int64(math.Round(kf))
	r := nf(p).Sub(x, nf(p).Mul(nf(p).SetInt64(ki), nf(p).Set(bigLn2)))
	// r / 2^8
	r.SetMantExp(r, -8)
	term := nf(p).SetInt64(1)
	sum := nf(p).SetInt64(1)
	for n := int64(1); n < 60; n++ {
		term.Mul(term, r)
		term.Quo(term, nf(p).SetInt64(n))
		sum.Add(sum, term)
		if negligible(term, sum, p) {
			break
		}
	}
	for i := 0; i < 8; i++ {
		sum.Mul(sum, sum)
	}
	return sum.SetMantExp(sum, int(ki))
}

// bigLog returns ln(x) for x > 0 finite.
func bigLog(x float64) *big.Float {
	initConsts()
	p := uint(bigPrec + 32)
	m, e := math.Frexp(x) // x = m * 2**e, m in [0.5,1)
	if m < 0.7071067811865476 {
		m *= 2
		e--
	}
	bm := nf(p).SetFloat64(m)
	one := nf(p).SetInt64(1)
	z := nf(p).Quo(nf(p).Sub(bm, one), nf(p).Add(bm, one))
	z2 := nf(p).Mul(z, z)
	term := nf(p).Set(z)
	sum := nf(p).Set(z)
	for k := int64(1); k < 120; k++ {
		term.Mul(term, z2)
		q := nf(p).Quo(term, nf(p).SetInt64(2*k+1))
		sum.Add(sum, q)
		if negligible(q, sum, p) {
			break
		}
	}
	sum.Mul(sum, nf(p).SetInt64(2))
	return sum.Add(sum, nf(p).Mul(nf(p).SetInt64(int64(e)), nf(p).Set(bigLn2)))
}

// reduceHalfPi returns r and the quadrant n mod 4 with x = n*pi/2 + r.
func reduceHalfPi(x float64) (*big.Float, int) {
	initConsts()
	_, e := math.Frexp(x)
	p := uint(bigPrec + 64)
	if e > 0 {
		p += uint(e)
	}
	halfPi := nf(p).Set(bigPi)
	halfPi.SetMantExp(halfPi, -1)
	bx := nf(p).SetFloat64(x)
	q := nf(p).Quo(bx, halfPi)
	// nearest integer
	half := nf(p).SetFloat64(0.5)
	if q.Sign() >= 0 {
		q.Add(q, half)
	} else {
		q.Sub(q, half)
	}
	qi, _ := q.Int(nil)
	r := nf(p).Sub(bx, nf(p).Mul(nf(p).SetInt(qi), halfPi))
	n := int(new(big.Int).And(qi, big.NewInt(3)).Int64())
	return r, n
}

func sinCosSeries(r *big.Float, cosine bool) *big.Float {
	p := r.Prec()
	r2 := nf(p).Mul(r, r)
	var term *big.Float
	var k int64
	if cosine {
		term = nf(p).SetInt64(1)
		k = 0
	} else {
		term = nf(p).Set(r)
		k = 1
	}
	sum := nf(p).Set(term)
	for i := 0; i < 80; i++ {
		term.Mul(term, r2)
		term.Quo(term, nf(p).SetInt64((k+1)*(k+2)))
		k += 2
		if i%2 == 0 {
			sum.Sub(sum, term)
		} else {
			sum.Add(sum, term)
		}
		if negligible(term, sum, p) {
			break
		}
	}
	return sum
}

func trigOK(x float64) bool { return !math.IsNaN(x) && !math.IsInf(x, 0) && math.Abs(x) < 1e15 }

// pyCos is math.cos for finite arguments (the caller handles inf and nan).
func pyCos(x float64) float64 {
	if !trigOK(x) {
		return math.Cos(x)
	}
	if x == 0 {
		return 1
	}
	r, n := reduceHalfPi(x)
	var v *big.Float
	switch n {
	case 0:
		v = sinCosSeries(r, true)
	case 1:
		v = sinCosSeries(r, false)
		v.Neg(v)
	case 2:
		v = sinCosSeries(r, true)
		v.Neg(v)
	default:
		v = sinCosSeries(r, false)
	}
	f, _ := v.Float64()
	return f
}

func pySin(x float64) float64 {
	if !trigOK(x) {
		return math.Sin(x)
	}
	if x == 0 {
		return x
	}
	r, n := reduceHalfPi(x)
	var v *big.Float
	switch n {
	case 0:
		v = sinCosSeries(r, false)
	case 1:
		v = sinCosSeries(r, true)
	case 2:
		v = sinCosSeries(r, false)
		v.Neg(v)
	default:
		v = sinCosSeries(r, true)
		v.Neg(v)
	}
	f, _ := v.Float64()
	return f
}

// pyLog2 is math.log2 for finite x > 0.
func pyLog2(x float64) float64 {
	if !(x > 0) || math.IsInf(x, 0) {
		return math.Log2(x)
	}
	if x == 1 {
		return 0
	}
	l := bigLog(x)
	l.Quo(l, nf(l.Prec()).Set(bigLn2))
	f, _ := l.Float64()
	return f
}

// pyPowPositive is x**y for finite x > 0 and finite y (the general case of C pow).
func pyPowPositive(x, y float64) float64 {
	if x == 1 || y == 0 {
		return 1
	}
	// exact cases keep the answer exact; the big path rounds correctly anyway
	if math.Abs(y) > 5000 || math.Abs(math.Log2(x)*y) > 1100 {
		return math.Pow(x, y)
	}
	l := bigLog(x)
	l.Mul(l, nf(l.Prec()).SetFloat64(y))
	v := bigExp(l)
	f, _ := v.Float64()
	return f
}

// negligible reports whether term cannot change sum at p bits.
func negligible(term, sum *big.Float, p uint) bool {
	if term.Sign() == 0 {
		return true
	}
	if sum.Sign() == 0 {
		return false
	}
	return term.MantExp(nil) < sum.MantExp(nil)-int(p)
}
