package main

// The soldier ragdoll of the Rust port (OpenBC2, wave 57 ragdoll):
//   <out>/common/ragdoll/ragdoll01.json            the 14 rigid bodies + 13 constraints of raw/Characters/Ragdolls/ragdoll01.res
//                                                  (Havok 5.5 packfile, internal/havok/ragdoll.go), as stored, radians and metres
//   <out>/common/ragdoll/PROVENANCE-ragdollrust.md
// Run: bc2export ragdoll-rust --out <data root> [--game <dir>] [--map arica].
// Replaces the hand-pasted JS tables (of the earlier browser prototype). The export stops
// unless every constraint passes the pivot check (child body * pivot in child == parent body * pivot in parent, 1e-5 m) and
// every body origin sits on a ske01 bone origin.

import (
	"bytes"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strconv"

	"flag"

	"bc2export/internal/havok"
)

func init() { registerPort("ragdoll-rust", runRagdollRust) }

const (
	ragdollRes      = "Characters/Ragdolls/ragdoll01.res"
	ragdollPivotTol = 1e-5 // metres
	ragdollBoneTol  = 1e-4 // metres, body origin vs ske01 bone origin (float32 data of two files)
)

// f32 is a float32 value as its shortest decimal (JSON).
func ragF32(x float64) float64 {
	v, _ := strconv.ParseFloat(strconv.FormatFloat(x, 'g', -1, 32), 64)
	return v
}

func ragVec(v [3]float64) []any { return []any{ragF32(v[0]), ragF32(v[1]), ragF32(v[2])} }

func ragFrameJSON(f havok.Frame) *omap {
	return om("axes", []any{ragVec(f.Axes[0]), ragVec(f.Axes[1]), ragVec(f.Axes[2])}, "pivot", ragVec(f.Pivot))
}

// ragApply is body rotation (columns) * p + body position.
func ragApply(rot [3][3]float64, pos, p [3]float64) [3]float64 {
	var out [3]float64
	for r := 0; r < 3; r++ {
		out[r] = rot[0][r]*p[0] + rot[1][r]*p[1] + rot[2][r]*p[2] + pos[r]
	}
	return out
}

func ragDist(a, b [3]float64) float64 {
	return math.Sqrt((a[0]-b[0])*(a[0]-b[0]) + (a[1]-b[1])*(a[1]-b[1]) + (a[2]-b[2])*(a[2]-b[2]))
}

// ragOrthoErr is the largest |C^T C - I| entry of three columns.
func ragOrthoErr(c [3][3]float64) float64 {
	worst := 0.0
	for i := 0; i < 3; i++ {
		for j := 0; j < 3; j++ {
			dot := c[i][0]*c[j][0] + c[i][1]*c[j][1] + c[i][2]*c[j][2]
			want := 0.0
			if i == j {
				want = 1.0
			}
			worst = math.Max(worst, math.Abs(dot-want))
		}
	}
	return worst
}

// ragBoneOrigin is the model-space origin of a ske01 bone: the point that its InverseWorldTransform maps to zero
// (Granny row-vector 4x4: p * M3 + t = 0, t = row 3).
func ragBoneOrigin(inv [16]float64) ([3]float64, bool) {
	// solve A x = -t with A[j][i] = inv[4*i+j]
	var a [3][3]float64
	var rhs [3]float64
	for j := 0; j < 3; j++ {
		for i := 0; i < 3; i++ {
			a[j][i] = inv[4*i+j]
		}
		rhs[j] = -inv[12+j]
	}
	det := a[0][0]*(a[1][1]*a[2][2]-a[1][2]*a[2][1]) - a[0][1]*(a[1][0]*a[2][2]-a[1][2]*a[2][0]) + a[0][2]*(a[1][0]*a[2][1]-a[1][1]*a[2][0])
	if math.Abs(det) < 1e-12 {
		return [3]float64{}, false
	}
	var x [3]float64
	for k := 0; k < 3; k++ {
		m := a
		for r := 0; r < 3; r++ {
			m[r][k] = rhs[r]
		}
		d := m[0][0]*(m[1][1]*m[2][2]-m[1][2]*m[2][1]) - m[0][1]*(m[1][0]*m[2][2]-m[1][2]*m[2][0]) + m[0][2]*(m[1][0]*m[2][1]-m[1][1]*m[2][0])
		x[k] = d / det
	}
	return x, true
}

// ragdollCheck holds the validation numbers of one export.
type ragdollCheck struct {
	worstPivot    float64 // m, over the 13 constraints
	worstFrame    float64 // largest |C^T C - I| of the 26 constraint frames
	worstBodyRot  float64 // same for the 14 body rotations
	worstBone     float64 // m, body origin vs its ske01 bone
	bones         []string
	parents       []int // body index of the parent body, -1 for the root
	pivotPerJoint []float64
}

// ragdollValidate checks the decoded system; an error stops the export.
func ragdollValidate(r *havok.Ragdoll, sk *fppSkeleton) (*ragdollCheck, error) {
	ck := &ragdollCheck{parents: make([]int, len(r.Bodies))}
	for i := range ck.parents {
		ck.parents[i] = -1
	}
	for _, b := range r.Bodies {
		ck.worstBodyRot = math.Max(ck.worstBodyRot, ragOrthoErr(b.Rotation))
	}
	for ci, c := range r.Constraints {
		a, b := r.Bodies[c.Child], r.Bodies[c.Parent]
		d := ragDist(ragApply(a.Rotation, a.Position, c.InChild.Pivot), ragApply(b.Rotation, b.Position, c.InParent.Pivot))
		ck.pivotPerJoint = append(ck.pivotPerJoint, d)
		ck.worstPivot = math.Max(ck.worstPivot, d)
		if d > ragdollPivotTol {
			return ck, fmt.Errorf("constraint %d (%s -> %s): pivots %.3g m apart", ci, a.Name, b.Name, d)
		}
		ck.worstFrame = math.Max(ck.worstFrame, math.Max(ragOrthoErr(c.InChild.Axes), ragOrthoErr(c.InParent.Axes)))
		// the original builds its skeleton as "body i > 0 = child of constraint i - 1"; the JSON notes promise that order
		if c.Child != ci+1 || c.Parent >= c.Child {
			return ck, fmt.Errorf("constraint %d (%s -> %s): not in root-first order (child must be body %d, parent before it)", ci, a.Name, b.Name, ci+1)
		}
		if ck.parents[c.Child] != -1 {
			return ck, fmt.Errorf("body %s is the child of two constraints", a.Name)
		}
		ck.parents[c.Child] = c.Parent
	}
	roots := 0
	for _, p := range ck.parents {
		if p == -1 {
			roots++
		}
	}
	if roots != 1 || len(r.Constraints) != len(r.Bodies)-1 {
		return ck, fmt.Errorf("%d bodies, %d constraints, %d roots: not a tree", len(r.Bodies), len(r.Constraints), roots)
	}
	if ck.worstFrame > 1e-4 || ck.worstBodyRot > 1e-4 {
		return ck, fmt.Errorf("frames not orthonormal: constraint %.3g, body %.3g", ck.worstFrame, ck.worstBodyRot)
	}
	// The bone a body sits on: the ske01 bone whose bind origin is the body origin. Of several bones on one point (a bone
	// and its zero-length helpers) the one named like the body without "r_" wins, else the first in ske01 order.
	for _, b := range r.Bodies {
		best, bestD := "", math.Inf(1)
		want := b.Name
		if len(want) > 2 && want[:2] == "r_" {
			want = want[2:]
		}
		for _, bone := range sk.bones {
			o, ok := ragBoneOrigin(bone.inv)
			if !ok {
				continue
			}
			d := ragDist(o, b.Position)
			if d > ragdollBoneTol {
				continue
			}
			if best == "" || bone.name == want {
				best, bestD = bone.name, d
			}
		}
		if best == "" {
			return ck, fmt.Errorf("body %s: no ske01 bone origin within %g m of %v", b.Name, ragdollBoneTol, b.Position)
		}
		ck.bones = append(ck.bones, best)
		ck.worstBone = math.Max(ck.worstBone, bestD)
	}
	return ck, nil
}

func ragAngLimit(l havok.AngLimit, cone bool) *omap {
	o := om("enabled", l.Enabled)
	if cone {
		o.set("twist_axis_in_child", int(l.AxisA))
		o.set("ref_axis_in_parent", int(l.AxisB))
		o.set("angle_measurement_mode", int(l.Mode))
		o.set("mem_offset_to_angle_offset", int(l.MemOffsetToAngle))
	} else {
		o.set("twist_axis", int(l.AxisA))
		o.set("ref_axis", int(l.AxisB))
	}
	o.set("min", ragF32(l.Min))
	o.set("max", ragF32(l.Max))
	o.set("tau_factor", ragF32(l.TauFactor))
	return o
}

func ragdollJSON(p *havok.Packfile, r *havok.Ragdoll, ck *ragdollCheck) ([]byte, error) {
	var bodies []any
	for i, b := range r.Bodies {
		s := b.ShapeData
		if s.Cls != "hkpCapsuleShape" {
			return nil, fmt.Errorf("body %s: shape %s, expected hkpCapsuleShape", b.Name, s.Cls)
		}
		var parent any
		if ck.parents[i] >= 0 {
			parent = r.Bodies[ck.parents[i]].Name
		}
		inertia := []any{}
		for _, v := range b.InverseInertia {
			inertia = append(inertia, ragF32(1/v))
		}
		bodies = append(bodies, om(
			"index", i,
			"name", b.Name,
			"bone", ck.bones[i],
			"parent", parent,
			"offset", b.Offset,
			"position", ragVec(b.Position),
			"rotation", []any{ragVec(b.Rotation[0]), ragVec(b.Rotation[1]), ragVec(b.Rotation[2])},
			"inverse_mass", ragF32(b.InverseMass),
			"mass", ragF32(1/b.InverseMass),
			"inverse_inertia", ragVec(b.InverseInertia),
			"inertia", inertia,
			"friction", ragF32(b.Friction),
			"restitution", ragF32(b.Restitution),
			"linear_damping", ragF32(b.LinearDamping),
			"angular_damping", ragF32(b.AngularDamping),
			"object_radius", ragF32(b.ObjectRadius),
			"response_type", int(b.ResponseType),
			"quality_type", b.QualityType,
			"motion_type", int(b.MotionType),
			"collision_filter_info", b.CollisionFilterInfo,
			"max_linear_velocity_code", int(b.MaxLinearVelocity),
			"max_angular_velocity_code", int(b.MaxAngularVelocity),
			"deactivation_class", int(b.DeactivationClass),
			"shape", om("type", "capsule", "radius", ragF32(s.Radius), "a", ragVec(s.A), "b", ragVec(s.B)),
		))
	}
	var cons []any
	for i, c := range r.Constraints {
		motors := []any{}
		for _, m := range c.MotorPtrs {
			motors = append(motors, m >= 0)
		}
		o := om(
			"index", i,
			"name", c.Name,
			"child", r.Bodies[c.Child].Name,
			"parent", r.Bodies[c.Parent].Name,
			"child_index", c.Child,
			"parent_index", c.Parent,
		)
		switch c.DataClass {
		case havok.RagdollDataClass:
			o.set("type", "ragdoll")
		case havok.HingeDataClass:
			o.set("type", "limitedHinge")
		}
		o.set("priority", int(c.Priority))
		o.set("offset", c.Offset)
		o.set("data_offset", c.DataOffset)
		o.set("in_child", ragFrameJSON(c.InChild))
		o.set("in_parent", ragFrameJSON(c.InParent))
		o.set("motor", om("enabled", c.MotorEnabled, "has_motor", motors))
		o.set("friction", om("enabled", c.Friction.Enabled, "first_axis", int(c.Friction.FirstFrictionAxis),
			"num_axes", int(c.Friction.NumFrictionAxes), "max_torque", ragF32(c.Friction.MaxFrictionTorque)))
		if c.DataClass == havok.RagdollDataClass {
			o.set("twist", ragAngLimit(c.Twist, false))
			o.set("cone", ragAngLimit(c.Cone, true))
			o.set("planes", ragAngLimit(c.Planes, true))
		} else {
			o.set("hinge", om("enabled", c.Hinge.Enabled, "axis", int(c.Hinge.LimitAxis), "min", ragF32(c.Hinge.Min),
				"max", ragF32(c.Hinge.Max), "tau_factor", ragF32(c.Hinge.TauFactor)))
			o.set("free_rotation_axis", int(c.FreeRotationAxis))
		}
		o.set("pivot_error_m", ragF32(ck.pivotPerJoint[i]))
		cons = append(cons, o)
	}
	notes := []any{
		"Source: " + ragdollRes + " (RagdollResource, " + p.Version + " packfile, 32-bit LE), read by internal/havok/ragdoll.go; every value as stored (float32 as its shortest decimal); mass / inertia = 1 / the stored inverse.",
		"Units: metres, kilograms, radians (all limit angles), N m (friction max_torque). Order: the hkpPhysicsSystem arrays; body i > 0 is the child of constraint i - 1 in this file (the original builds its skeleton the same way, re:S2618).",
		"Frames: rotation / axes are 3 columns (axes[k] = column k); model space = rotation * local + position. in_child = Havok transformA (body A = child), in_parent = transformB (body B = parent), both in body-local space; pivot = the frame origin.",
		"Ragdoll limits: twist about column twist_axis (0) with ref_axis (1); cone = half angle in max (min -100 = unused), measured between the child's column twist_axis_in_child and the parent's column ref_axis_in_parent; planes = min / max about ref_axis_in_parent (1). Limited hinge: hinge axis = column axis (0), limit min / max.",
		"bone = the ske01 bone whose bind origin is the body origin (checked to 1e-4 m); parent = the parent body of the constraint tree.",
		"Validation: child rotation * in_child.pivot + child position == parent rotation * in_parent.pivot + parent position for every constraint (pivot_error_m, stop above 1e-5 m); frames orthonormal.",
		"Runtime overrides of the original, NOT in this file (re:S1388, re:S1392, re:S2619): ragdoll twist / cone / planes tau_factor := 0.8 and hinge tau_factor := 1.0 (a constant of the original); every constraint priority := 2; every body quality type := 4 and max linear velocity := 27.78 (hkUFloat8); per soldier inverse mass x 1.5 (runtime mass = mass / 1.5, [P] direction); collision filter info := 0x20 * (i + 1) | group << 16 | 9. The file already stores tau 0.8 / 1.0 and quality type 4 (those writes change nothing); it stores priority 1, max linear velocity code 127 and filter info 0.",
		"motion_type 2 / 4 = Havok sphere / box inertia motion (2 on the bodies with an isotropic inertia), [P] names. Field names follow the Havok 5.5 layout [P]; the offsets are anchored by RE of the original (re:S0293) and checked by the atom type words.",
	}
	doc := om("version", 1, "source", ragdollRes, "havok_version", p.Version, "system_name", r.SystemName, "units", om("length", "m", "mass", "kg", "angle", "rad", "torque", "N m"),
		"notes", notes, "bodies", bodies, "constraints", cons)
	return append(pyDump(doc, true), '\n'), nil
}

// ragdollLoad reads and decodes the ragdoll packfile of a store.
func ragdollLoad(st *store) (*havok.Packfile, *havok.Ragdoll, error) {
	e := st.info(ragdollRes)
	if e == nil {
		return nil, nil, fmt.Errorf("%s: not in the archives", ragdollRes)
	}
	if e.Type != "RagdollResource" {
		return nil, nil, fmt.Errorf("%s: type %s, expected RagdollResource", ragdollRes, e.Type)
	}
	d, err := st.read(ragdollRes)
	if err != nil {
		return nil, nil, err
	}
	base := bytes.Index(d, []byte(havok.Magic))
	if base < 0 {
		return nil, nil, fmt.Errorf("%s: no packfile magic", ragdollRes)
	}
	p, err := havok.Open(d, base)
	if err != nil {
		return nil, nil, fmt.Errorf("%s: %w", ragdollRes, err)
	}
	r, err := p.ParseRagdoll()
	if err != nil {
		return nil, nil, fmt.Errorf("%s: %w", ragdollRes, err)
	}
	return p, r, nil
}

func runRagdollRust(args []string) error {
	fs := flag.NewFlagSet("ragdoll-rust", flag.ExitOnError)
	game := fs.String("game", "", "game folder (default: found automatically)")
	mapName := fs.String("map", "arica", "map whose archives are read")
	out := fs.String("out", "", "data root (receives common/ragdoll/)")
	fs.Parse(args)
	if *out == "" {
		return fmt.Errorf("ragdoll-rust: --out is required")
	}
	gameDir, _, err := findGame(*game)
	if err != nil {
		return err
	}
	m, err := loadMap(gameDir, *mapName)
	if err != nil {
		return err
	}
	scratch, err := os.MkdirTemp("", "bc2-ragdoll-rust-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(scratch)
	st, err := openStore(gameDir, scratch, m)
	if err != nil {
		return err
	}
	p, r, err := ragdollLoad(st)
	if err != nil {
		return err
	}
	sk, err := fppLoadSkeleton(st)
	if err != nil {
		return err
	}
	ck, err := ragdollValidate(r, sk)
	if err != nil {
		return fmt.Errorf("ragdoll-rust: %w", err)
	}
	js, err := ragdollJSON(p, r, ck)
	if err != nil {
		return err
	}
	prov := bt(fmt.Sprintf(`# data/common/ragdoll provenance (ragdollrust)

Generated by §bc2export ragdoll-rust --out <data root> --map %s§ (bc2-exporter, ragdollrust.go + internal/havok/ragdoll.go; deterministic, no timestamps).
Read from the game archives (%s, %s). Why: the soldier ragdoll bodies, capsules and joint limits for the Rust port, replacing the
hand-pasted JS tables (of the earlier browser prototype).
Checks: %d bodies, %d constraints; worst pivot error %.3g m (stop above %g); worst frame orthonormality %.3g; body origin vs ske01 bone %.3g m.

| file | bytes | sha256 | source |
|---|---|---|---|
| ragdoll01.json | %d | %s | %s |
`, *mapName, ragdollRes, p.Version, len(r.Bodies), len(r.Constraints), ck.worstPivot, ragdollPivotTol, ck.worstFrame, ck.worstBone, len(js), sha256Hex(js), ragdollRes))
	dir := filepath.Join(*out, "common", "ragdoll")
	if err := writeFileMk(filepath.Join(dir, "ragdoll01.json"), js); err != nil {
		return err
	}
	if err := writeFileMk(filepath.Join(dir, "PROVENANCE-ragdollrust.md"), []byte(prov)); err != nil {
		return err
	}
	fmt.Printf("[ragdoll-rust] common/ragdoll/ragdoll01.json %d bytes: %d bodies, %d constraints, worst pivot error %.3g m, worst frame ortho %.3g, worst bone dist %.3g m\n",
		len(js), len(r.Bodies), len(r.Constraints), ck.worstPivot, ck.worstFrame, ck.worstBone)
	return nil
}
