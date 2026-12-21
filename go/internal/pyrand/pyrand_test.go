package pyrand

import (
	"encoding/json"
	"math"
	"math/big"
	"os"
	"strconv"
	"testing"
)

type fixture struct {
	Seed    string
	Random  []string
	Randint []struct {
		A, B string
		V    []string
	}
	Shuffle [][]int
	Uniform []struct {
		A, B string
		V    []string
	}
	State struct {
		Pre  []string
		Next []string
	}
	Reseed []string
}

func hex(t *testing.T, s string) float64 {
	u, err := strconv.ParseUint(s, 16, 64)
	if err != nil {
		t.Fatal(err)
	}
	return math.Float64frombits(u)
}

func bigSeed(t *testing.T, s string) *big.Int {
	v, ok := new(big.Int).SetString(s, 10)
	if !ok {
		t.Fatal("bad seed", s)
	}
	return v
}

func i64(t *testing.T, s string) int64 {
	v, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func eq(t *testing.T, what string, got, want float64) {
	t.Helper()
	if math.Float64bits(got) != math.Float64bits(want) {
		t.Fatalf("%s: got %x want %x", what, math.Float64bits(got), math.Float64bits(want))
	}
}

func TestFixtures(t *testing.T) {
	raw, err := os.ReadFile("testdata/fixtures.json")
	if err != nil {
		t.Fatal(err)
	}
	var fx []fixture
	if err := json.Unmarshal(raw, &fx); err != nil {
		t.Fatal(err)
	}
	for _, c := range fx {
		seed := bigSeed(t, c.Seed)
		mk := func() *Random { return NewBig(seed) }
		r := mk()
		for i, w := range c.Random {
			eq(t, c.Seed+" random "+strconv.Itoa(i), r.Random(), hex(t, w))
		}
		if seed.IsInt64() {
			r := New(seed.Int64())
			eq(t, c.Seed+" New(int64)", r.Random(), hex(t, c.Random[0]))
		}
		r = mk()
		for _, ri := range c.Randint {
			a, b := i64(t, ri.A), i64(t, ri.B)
			for i, w := range ri.V {
				if got := r.Randint(a, b); got != i64(t, w) {
					t.Fatalf("seed %s randint(%d,%d)[%d]: got %d want %s", c.Seed, a, b, i, got, w)
				}
			}
		}
		r = mk()
		for i, want := range c.Shuffle {
			x := make([]int, len(want))
			for j := range x {
				x[j] = j
			}
			r.ShuffleInts(x)
			for j := range x {
				if x[j] != want[j] {
					t.Fatalf("seed %s shuffle %d: got %v want %v", c.Seed, i, x, want)
				}
			}
		}
		r = mk()
		for _, u := range c.Uniform {
			a, b := hex(t, u.A), hex(t, u.B)
			for i, w := range u.V {
				eq(t, "uniform "+strconv.Itoa(i), r.Uniform(a, b), hex(t, w))
			}
		}
		r = mk()
		for i := range c.State.Pre {
			eq(t, "pre", r.Random(), hex(t, c.State.Pre[i]))
		}
		st := r.GetState()
		for i, w := range c.State.Next {
			eq(t, "next", r.Random(), hex(t, w))
			_ = i
		}
		r.SetState(st)
		for _, w := range c.State.Next {
			eq(t, "restored", r.Random(), hex(t, w))
		}
		r = New(999)
		r.SeedBig(seed)
		for i, w := range c.Reseed {
			eq(t, "reseed "+strconv.Itoa(i), r.Random(), hex(t, w))
		}
	}
}
