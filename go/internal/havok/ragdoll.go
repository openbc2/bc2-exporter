package havok

// Ragdoll packfiles (raw/Characters/Ragdolls/ragdoll01.res, a RagdollResource): one hkpPhysicsSystem with the rigid bodies and the
// constraint instances of the soldier ragdoll. The original loads the file as is (memory layout = file layout, re:S2639), so every offset below is also a client memory offset. Anchors:
//   - re:S0293: bodies 0x250 apart, inverse inertia +0x190, inverse mass +0x19c; constraint
//     instances: data +0x0c, entity A (child) +0x14, entity B (parent) +0x18; atom type ids of both data classes.
//   - re:S1388, re:S1392 (re:S2640): physics system bodies +0x8/+0xc, constraints +0x14/+0x18;
//     body +0x2a quality type byte (set to 4), +0x2c collision filter info, +0x70 name, +0xd0 motion, +0xe0 rotation, +0x110
//     position, +0x18c max linear velocity byte (set to 27.78 as hkUFloat8); instance +0x1c priority byte (set to 2); the runtime
//     writes the angular limit tau factors at ragdoll data +0x10c / +0x120 / +0x134 and limited hinge data +0xcc, which pins the
//     atom offsets used here (ragdollTau / hingeTau).
//   - The remaining field names follow the Havok 5.5 class layout (hkpMaterial, hkMotionState, the constraint atoms); the reader
//     checks every atom type word, so a shifted layout stops the export instead of producing numbers.

import (
	"fmt"
	"math"
)

// Atom type ids of hkpConstraintAtom (re:S0293).
const (
	atomSetLocalTransforms = 2
	atomBallSocket         = 5
	atom2dAng              = 0x0c
	atomAngLimit           = 0x0e
	atomTwistLimit         = 0x0f
	atomConeLimit          = 0x10
	atomAngFriction        = 0x11
	atomAngMotor           = 0x12
	atomRagdollMotor       = 0x13
)

// Constraint data type (constraint data vtable +0x10 in the exe): 7 ragdoll, 2 limited hinge.
const (
	RagdollDataClass = "hkpRagdollConstraintData"
	HingeDataClass   = "hkpLimitedHingeConstraintData"
)

// Atom offsets inside the constraint data objects (data +0x10 = first atom).
const (
	atomsAt = 0x10
	// hkpRagdollConstraintData
	ragMotorAt    = 0xa0
	ragFrictionAt = 0xf0
	ragTwistAt    = 0xfc
	ragConeAt     = 0x110
	ragPlanesAt   = 0x124
	ragBallAt     = 0x138
	// hkpLimitedHingeConstraintData
	hingeMotorAt    = 0xa0
	hingeFrictionAt = 0xb4
	hingeLimitAt    = 0xc0
	hinge2dAngAt    = 0xd0
	hingeBallAt     = 0xd4
)

// Frame is one constraint space: the three axis columns and the origin (the pivot), expressed in the body's local frame.
type Frame struct {
	Axes  [3][3]float64 // Axes[i] = column i
	Pivot [3]float64
}

// RagdollBody is one hkpRigidBody with every stored field the ragdoll port reads.
type RagdollBody struct {
	Offset              int
	Name                string
	Shape               int
	ShapeData           *Shape // the parsed shape (a capsule for ragdoll01)
	QualityType         int    // +0x2a, u16 (the exe writes 4 there as a u16)
	CollisionFilterInfo uint32 // +0x2c
	ResponseType        int8   // hkpMaterial +0x80
	Friction            float64
	Restitution         float64
	MotionType          uint8 // hkpMotion +0xd8
	Rotation            [3][3]float64
	Position            [3]float64
	ObjectRadius        float64 // hkMotionState +0x180
	LinearDamping       float64 // +0x184
	AngularDamping      float64 // +0x188
	MaxLinearVelocity   uint8   // +0x18c, hkUFloat8 code
	MaxAngularVelocity  uint8   // +0x18d, hkUFloat8 code
	DeactivationClass   uint8   // +0x18e
	InverseInertia      [3]float64
	InverseMass         float64
}

// Friction is an hkpAngFrictionConstraintAtom.
type Friction struct {
	Enabled           bool
	FirstFrictionAxis uint8
	NumFrictionAxes   uint8
	MaxFrictionTorque float64
}

// AngLimit is a twist (axes = twist, ref), cone or planes limit (axes = twist axis in A, ref axis in B; Mode = angle measurement mode).
type AngLimit struct {
	Enabled          bool
	AxisA, AxisB     uint8
	Mode             uint8
	MemOffsetToAngle uint8
	Min, Max         float64 // radians
	TauFactor        float64
}

// HingeLimit is an hkpAngLimitConstraintAtom.
type HingeLimit struct {
	Enabled   bool
	LimitAxis uint8
	Min, Max  float64 // radians
	TauFactor float64
}

// RagdollConstraint is one hkpConstraintInstance with its data.
type RagdollConstraint struct {
	Offset     int
	Name       string
	Child      int // index into Ragdoll.Bodies (entity A)
	Parent     int // entity B
	Priority   uint8
	DataOffset int
	DataClass  string
	UserData   uint32
	InChild    Frame // transformA
	InParent   Frame // transformB
	// both classes
	MotorEnabled bool
	MotorPtrs    []int // the motor pointer slots (-1 = none)
	Friction     Friction
	// ragdoll
	Twist, Cone, Planes AngLimit
	// limited hinge
	Hinge            HingeLimit
	FreeRotationAxis uint8 // hkp2dAngConstraintAtom
}

// Ragdoll is the physics system of a ragdoll packfile in its stored order.
type Ragdoll struct {
	SystemOffset int
	SystemName   string
	Bodies       []RagdollBody
	Constraints  []RagdollConstraint
}

func (p *Packfile) u8(o int) uint8 { return p.D[p.start+o] }
func (p *Packfile) i8(o int) int8  { return int8(p.D[p.start+o]) }
func (p *Packfile) u16(o int) int  { return int(le.Uint16(p.D[p.start+o:])) }

func (p *Packfile) atom(data, at, want int) int {
	if got := p.u16(data + at); got != want {
		fail("%s at %#x: atom at +%#x has type %#x, expected %#x", p.Virt[data], data, at, got, want)
	}
	return data + at
}

func (p *Packfile) frame(o int) Frame {
	var f Frame
	for i := 0; i < 3; i++ {
		f.Axes[i] = p.f3(o + 16*i)
	}
	f.Pivot = p.f3(o + 48)
	return f
}

func (p *Packfile) angLimit(a int) AngLimit {
	return AngLimit{Enabled: p.u8(a+2) != 0, AxisA: p.u8(a + 3), AxisB: p.u8(a + 4), Mode: p.u8(a + 5), MemOffsetToAngle: p.u8(a + 6),
		Min: p.F1(a + 8), Max: p.F1(a + 12), TauFactor: p.F1(a + 16)}
}

func (p *Packfile) friction(a int) Friction {
	return Friction{Enabled: p.u8(a+2) != 0, FirstFrictionAxis: p.u8(a + 3), NumFrictionAxes: p.u8(a + 4), MaxFrictionTorque: p.F1(a + 8)}
}

func (p *Packfile) ragdollBody(o int) RagdollBody {
	if c := p.Virt[o]; c != "hkpRigidBody" {
		fail("physics system body at %#x is %q", o, c)
	}
	b := RagdollBody{Offset: o, Shape: p.Ptr(o + 0x10)}
	b.Name = p.Cstr(p.mustPtr(o + 0x70))
	b.ShapeData = p.ParseShape(b.Shape)
	b.QualityType = p.u16(o + 0x2a)
	b.CollisionFilterInfo = p.U32(o + 0x2c)
	b.ResponseType = p.i8(o + 0x80)
	b.Friction = p.F1(o + 0x84)
	b.Restitution = p.F1(o + 0x88)
	b.MotionType = p.u8(o + 0xd8)
	for i := 0; i < 3; i++ {
		b.Rotation[i] = p.f3(o + 0xe0 + 16*i)
	}
	b.Position = p.f3(o + 0x110)
	b.ObjectRadius = p.F1(o + 0x180)
	b.LinearDamping = p.F1(o + 0x184)
	b.AngularDamping = p.F1(o + 0x188)
	b.MaxLinearVelocity = p.u8(o + 0x18c)
	b.MaxAngularVelocity = p.u8(o + 0x18d)
	b.DeactivationClass = p.u8(o + 0x18e)
	b.InverseInertia = p.f3(o + 0x190)
	b.InverseMass = p.F1(o + 0x19c)
	if !(b.InverseMass > 0) || math.IsInf(b.InverseMass, 1) {
		fail("body %s: inverse mass %v", b.Name, b.InverseMass)
	}
	for _, v := range b.InverseInertia {
		if !(v > 0) || math.IsInf(v, 1) {
			fail("body %s: inverse inertia %v", b.Name, b.InverseInertia)
		}
	}
	return b
}

func (p *Packfile) ragdollConstraint(o int, bodyIndex map[int]int) RagdollConstraint {
	if c := p.Virt[o]; c != "hkpConstraintInstance" {
		fail("physics system constraint at %#x is %q", o, c)
	}
	c := RagdollConstraint{Offset: o, Priority: p.u8(o + 0x1c)}
	if at := p.Ptr(o + 0x20); at >= 0 {
		c.Name = p.Cstr(at)
	}
	child, ok := bodyIndex[p.mustPtr(o+0x14)]
	if !ok {
		fail("constraint at %#x: entity A is not a system body", o)
	}
	parent, ok := bodyIndex[p.mustPtr(o+0x18)]
	if !ok {
		fail("constraint at %#x: entity B is not a system body", o)
	}
	c.Child, c.Parent = child, parent
	d := p.mustPtr(o + 0x0c)
	c.DataOffset, c.DataClass, c.UserData = d, p.Virt[d], p.U32(d+8)
	t := p.atom(d, atomsAt, atomSetLocalTransforms)
	c.InChild = p.frame(t + 0x10)
	c.InParent = p.frame(t + 0x50)
	switch c.DataClass {
	case RagdollDataClass:
		m := p.atom(d, ragMotorAt, atomRagdollMotor)
		c.MotorEnabled = p.u8(m+2) != 0
		for i := 0; i < 3; i++ {
			c.MotorPtrs = append(c.MotorPtrs, p.Ptr(m+0x40+4*i))
		}
		c.Friction = p.friction(p.atom(d, ragFrictionAt, atomAngFriction))
		c.Twist = p.angLimit(p.atom(d, ragTwistAt, atomTwistLimit))
		// The twist atom has no mode byte: AxisA = twist axis, AxisB = ref axis, then padding.
		c.Twist.Mode, c.Twist.MemOffsetToAngle = 0, 0
		c.Cone = p.angLimit(p.atom(d, ragConeAt, atomConeLimit))
		c.Planes = p.angLimit(p.atom(d, ragPlanesAt, atomConeLimit))
		p.atom(d, ragBallAt, atomBallSocket)
	case HingeDataClass:
		m := p.atom(d, hingeMotorAt, atomAngMotor)
		c.MotorEnabled = p.u8(m+2) != 0
		c.MotorPtrs = append(c.MotorPtrs, p.Ptr(m+0x10))
		c.Friction = p.friction(p.atom(d, hingeFrictionAt, atomAngFriction))
		l := p.atom(d, hingeLimitAt, atomAngLimit)
		c.Hinge = HingeLimit{Enabled: p.u8(l+2) != 0, LimitAxis: p.u8(l + 3), Min: p.F1(l + 4), Max: p.F1(l + 8), TauFactor: p.F1(l + 12)}
		c.FreeRotationAxis = p.u8(p.atom(d, hinge2dAngAt, atom2dAng) + 2)
		p.atom(d, hingeBallAt, atomBallSocket)
	default:
		fail("constraint at %#x: data class %q", o, c.DataClass)
	}
	return c
}

// ParseRagdoll reads the one hkpPhysicsSystem of a ragdoll packfile: bodies and constraints in the system's array order.
func (p *Packfile) ParseRagdoll() (r *Ragdoll, err error) {
	defer func() {
		if x := recover(); x != nil {
			if e, ok := x.(Error); ok {
				err = e
				return
			}
			err = fmt.Errorf("%v", x)
		}
	}()
	systems := p.OfClass("hkpPhysicsSystem")
	if len(systems) != 1 {
		fail("%d hkpPhysicsSystem objects, expected 1", len(systems))
	}
	s := systems[0]
	r = &Ragdoll{SystemOffset: s}
	if at := p.Ptr(s + 0x38); at >= 0 {
		r.SystemName = p.Cstr(at)
	}
	bodiesAt, nBodies := p.Array(s + 0x8)
	consAt, nCons := p.Array(s + 0x14)
	bodyIndex := map[int]int{}
	for i := 0; i < nBodies; i++ {
		o := p.mustPtr(bodiesAt + 4*i)
		bodyIndex[o] = i
		r.Bodies = append(r.Bodies, p.ragdollBody(o))
	}
	for i := 0; i < nCons; i++ {
		r.Constraints = append(r.Constraints, p.ragdollConstraint(p.mustPtr(consAt+4*i), bodyIndex))
	}
	// every object of the two classes is in the system
	if n := len(p.OfClass("hkpRigidBody")); n != nBodies {
		fail("%d hkpRigidBody objects, the system lists %d", n, nBodies)
	}
	if n := len(p.OfClass("hkpConstraintInstance")); n != nCons {
		fail("%d hkpConstraintInstance objects, the system lists %d", n, nCons)
	}
	return r, nil
}
