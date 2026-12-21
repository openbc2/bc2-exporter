package havok

import (
	"math"
	"testing"
)

func TestHullMassProperties(t *testing.T) {
	const body, name = 0x20, 0x200
	p := Packfile{
		D:       make([]byte, name+2),
		Version: "Havok-5.5.0-r1",
		local:   map[int]int{body + 0x70: name},
	}
	copy(p.D[name:], "h")
	if info := p.BodyInfo(body); info.Mass != 0 || info.UnitInertia != ([3]float64{}) {
		t.Fatalf("fixed hull mass properties: %+v", info)
	}

	for i, inv := range [4]float32{0.25, 0.125, 0.5, 0.0009765625} {
		le.PutUint32(p.D[body+0x190+4*i:], math.Float32bits(inv))
	}
	if info := p.BodyInfo(body); info.Mass != 1024 || info.UnitInertia != ([3]float64{4, 8, 2}) {
		t.Fatalf("dynamic hull mass properties: %+v", info)
	}

	copy(p.D[name:], "e")
	if info := p.BodyInfo(body); info.Mass != 0 || info.UnitInertia != ([3]float64{}) {
		t.Fatalf("detail body mass properties: %+v", info)
	}
}
