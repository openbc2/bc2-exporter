package main

// Correctly rounded acos / atan2 for the fpp sanity numbers: Python's math.acos / atan2 call the C library, whose results are
// within one ulp (almost always correctly rounded); Go's math.Acos loses about 1e-16 absolute near 1, which shows in the 12th
// digit of an angle of a tenth of a degree. These are computed with big.Float (300 bits) and rounded once.

import (
	"math"
	"math/big"
)

const fppPrec = 300

func fppBig(x float64) *big.Float { return new(big.Float).SetPrec(fppPrec).SetFloat64(x) }

// fppAsinBig is asin(z) for 0 <= z <= 0.75 by its Taylor series.
func fppAsinBig(z *big.Float) *big.Float {
	sum := new(big.Float).SetPrec(fppPrec).Set(z)
	z2 := new(big.Float).SetPrec(fppPrec).Mul(z, z)
	term := new(big.Float).SetPrec(fppPrec).Set(z) // z^(2n+1) * (2n)! / (4^n n!^2)
	eps := new(big.Float).SetPrec(fppPrec).SetMantExp(big.NewFloat(1), -fppPrec)
	for n := 1; n < 2000; n++ {
		// term_n = term_{n-1} * z2 * (2n-1)/(2n)
		term.Mul(term, z2)
		term.Mul(term, new(big.Float).SetPrec(fppPrec).SetInt64(int64(2*n-1)))
		term.Quo(term, new(big.Float).SetPrec(fppPrec).SetInt64(int64(2*n)))
		add := new(big.Float).SetPrec(fppPrec).Quo(term, new(big.Float).SetPrec(fppPrec).SetInt64(int64(2*n+1)))
		sum.Add(sum, add)
		if add.Cmp(eps) < 0 {
			break
		}
	}
	return sum
}

// fppAcos is math.acos(x) for 0 <= x <= 1, correctly rounded.
func fppAcos(x float64) float64 {
	if x >= 1 {
		return 0
	}
	if x < 0 || math.IsNaN(x) {
		return math.Acos(x)
	}
	// acos x = 2 asin(sqrt((1-x)/2)); 1-x is exact for x in [0.5, 1], in big.Float it is exact anyway
	z2 := new(big.Float).SetPrec(fppPrec).Sub(big.NewFloat(1).SetPrec(fppPrec), fppBig(x))
	z2.Quo(z2, fppBig(2))
	z := new(big.Float).SetPrec(fppPrec).Sqrt(z2)
	r := fppAsinBig(z)
	r.Mul(r, fppBig(2))
	f, _ := r.Float64()
	return f
}

// fppAtanBig is atan(x) for any x >= 0 (two halvings, then the series).
func fppAtanBig(x *big.Float) *big.Float {
	one := new(big.Float).SetPrec(fppPrec).SetInt64(1)
	halvings := 0
	for i := 0; i < 4; i++ { // atan x = 2 atan(x / (1 + sqrt(1 + x^2)))
		t := new(big.Float).SetPrec(fppPrec).Mul(x, x)
		t.Add(t, one)
		t.Sqrt(t)
		t.Add(t, one)
		x = new(big.Float).SetPrec(fppPrec).Quo(x, t)
		halvings++
	}
	sum := new(big.Float).SetPrec(fppPrec).Set(x)
	x2 := new(big.Float).SetPrec(fppPrec).Mul(x, x)
	pow := new(big.Float).SetPrec(fppPrec).Set(x)
	eps := new(big.Float).SetPrec(fppPrec).SetMantExp(big.NewFloat(1), -fppPrec)
	for n := 1; n < 4000; n++ {
		pow.Mul(pow, x2)
		add := new(big.Float).SetPrec(fppPrec).Quo(pow, new(big.Float).SetPrec(fppPrec).SetInt64(int64(2*n+1)))
		if n%2 == 1 {
			sum.Sub(sum, add)
		} else {
			sum.Add(sum, add)
		}
		if add.Cmp(eps) < 0 {
			break
		}
	}
	return sum.Mul(sum, new(big.Float).SetPrec(fppPrec).SetInt64(1<<uint(halvings)))
}

// fppAtan2 is math.atan2(y, x) for x > 0.
func fppAtan2(y, x float64) float64 {
	if x <= 0 || y == 0 {
		return math.Atan2(y, x)
	}
	r := new(big.Float).SetPrec(fppPrec).Quo(fppBig(math.Abs(y)), fppBig(x))
	f, _ := fppAtanBig(r).Float64()
	if y < 0 {
		return -f
	}
	return f
}
