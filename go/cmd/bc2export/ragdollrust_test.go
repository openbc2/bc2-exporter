package main

import (
	"math"
	"testing"
)

// TestRagdollRust decodes ragdoll01.res from the game archives: 14 bodies, 13 constraints, every pivot pair coincides to 1e-5 m,
// the joint tree of the audit report (A23) and the stored values the original's runtime overrides write over.
func TestRagdollRust(t *testing.T) {
	game, _, err := findGame("")
	if err != nil {
		t.Skip("game folder not found")
	}
	m, err := loadMap(game, "arica")
	if err != nil {
		t.Fatal(err)
	}
	st, err := openStore(game, t.TempDir(), m)
	if err != nil {
		t.Fatal(err)
	}
	p, r, err := ragdollLoad(st)
	if err != nil {
		t.Fatal(err)
	}
	sk, err := fppLoadSkeleton(st)
	if err != nil {
		t.Fatal(err)
	}
	ck, err := ragdollValidate(r, sk)
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Bodies) != 14 || len(r.Constraints) != 13 {
		t.Fatalf("%d bodies, %d constraints", len(r.Bodies), len(r.Constraints))
	}
	for i, d := range ck.pivotPerJoint {
		if d > ragdollPivotTol {
			t.Errorf("constraint %d: pivot error %g m", i, d)
		}
	}
	t.Logf("worst pivot error %.3g m, frame ortho %.3g, bone dist %.3g m", ck.worstPivot, ck.worstFrame, ck.worstBone)
	wantParent := map[string]string{
		"r_LeftUpLeg": "r_Hips", "r_RightUpLeg": "r_Hips", "r_Spine": "r_Hips", "r_LeftLeg": "r_LeftUpLeg", "r_RightLeg": "r_RightUpLeg",
		"r_Spine2": "r_Spine", "r_Head": "r_Spine2", "r_LeftShoulder": "r_Spine2", "r_RightShoulder": "r_Spine2",
		"r_LeftArm": "r_LeftShoulder", "r_RightArm": "r_RightShoulder", "r_LeftForeArm": "r_LeftArm", "r_RightForeArm": "r_RightArm",
	}
	hinges := 0
	for _, c := range r.Constraints {
		child, parent := r.Bodies[c.Child].Name, r.Bodies[c.Parent].Name
		if wantParent[child] != parent {
			t.Errorf("constraint %s -> %s", child, parent)
		}
		switch c.DataClass {
		case "hkpLimitedHingeConstraintData":
			hinges++
			if c.Hinge.TauFactor != float64(float32(1.0)) {
				t.Errorf("%s: hinge tau %v", child, c.Hinge.TauFactor)
			}
		case "hkpRagdollConstraintData":
			for _, tau := range []float64{c.Twist.TauFactor, c.Cone.TauFactor, c.Planes.TauFactor} {
				if tau != float64(float32(0.8)) {
					t.Errorf("%s: limit tau %v", child, tau)
				}
			}
		}
	}
	if hinges != 4 {
		t.Errorf("%d limited hinges, expected 4", hinges)
	}
	if m := 1 / r.Bodies[0].InverseMass; r.Bodies[0].Name != "r_Hips" || math.Abs(m-6) > 1e-4 {
		t.Errorf("body 0 %s mass %v", r.Bodies[0].Name, m)
	}
	if _, err := ragdollJSON(p, r, ck); err != nil {
		t.Fatal(err)
	}
}
