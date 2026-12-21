# common/ragdoll/ragdoll01.json (ragdoll-rust)

Regenerate: `go run ./cmd/bc2export ragdoll-rust --out <data>/rust` (from `go/`; `--game` found automatically, `--map arica`).
Reader: `go/internal/havok/ragdoll.go` (`ParseRagdoll`), writer: `go/cmd/bc2export/ragdollrust.go`, test: `ragdollrust_test.go` (`TestRagdollRust`, skips without the game).

## Source and layout

`Characters/Ragdolls/ragdoll01.res` (RagdollResource, Havok-5.5.0-r1 packfile, 32-bit LE), one `hkpPhysicsSystem` "Default Physics System"
(bodies array +0x8, constraints array +0x14). Data-section offsets (also the client memory layout, the original loads the file as is):

| object | field | offset | anchor |
|---|---|---|---|
| hkpRigidBody (0x250 apart from 0x170) | shape ptr / quality type / filter info | +0x10 / +0x2a / +0x2c | client RE, re:S1388, re:S2654 |
| | name ptr | +0x70 | client RE, re:S0293 |
| | material: response type, friction, restitution | +0x80 / +0x84 / +0x88 | Havok 5.5 hkpMaterial [P names] |
| | motion type | +0xd8 | hkpMotion at +0xd0 (client RE) |
| | rotation columns, position | +0xe0..+0x110, +0x110 | client RE |
| | object radius, linear / angular damping | +0x180 / +0x184 / +0x188 | hkMotionState [P names] |
| | max linear / angular velocity code, deactivation class | +0x18c / +0x18d / +0x18e | client RE (+0x18c) |
| | inverse inertia xyz, inverse mass | +0x190, +0x19c | re:S0293, client RE |
| hkpConstraintInstance (0x120 apart from 0x21d0) | data / child (A) / parent (B) / priority / name | +0x0c / +0x14 / +0x18 / +0x1c / +0x20 | re:S0293, client RE |
| hkpRagdollConstraintData | atoms: transforms 2 @0x10 (A frame +0x20, B frame +0x60), ragdoll motor 0x13 @0xa0, ang friction 0x11 @0xf0, twist 0x0f @0xfc, cone 0x10 @0x110, planes 0x10 @0x124, ball socket 5 @0x138 | | atom type ids re:S0293; tau at +0x10 of each limit = data +0x10c / +0x120 / +0x134 = the client override addresses |
| hkpLimitedHingeConstraintData | transforms 2 @0x10, ang motor 0x12 @0xa0, ang friction 0x11 @0xb4, ang limit 0x0e @0xc0 (min +4, max +8, tau +0xc = data +0xcc, the client override address), 2d ang 0x0c @0xd0, ball socket 5 @0xd4 | | same |

The reader checks the type word of every atom and stops on a mismatch.

## Checks of the 2026-12-05 export

- 14 bodies, 13 constraints (9 ragdoll, 4 limited hinge), tree = Hips root; Spine, UpLegs on Hips; Spine2 on Spine; Head, Shoulders on Spine2; Arm on Shoulder; ForeArm on Arm; Leg on UpLeg.
- child rotation * pivot in child + child position == parent rotation * pivot in parent + parent position: worst 1.4e-06 m (stop above 1e-5 m).
- 26 constraint frames and 14 body rotations orthonormal (worst 1.36e-06); every body origin on its ske01 bone origin (worst 2.8e-05 m; r_Spine -> Spine1, others the name without r_).
- Stored values the original overrides at runtime (re:S1392): tau 0.8 (ragdoll) / 1.0 (hinge) and quality type 4 are already stored (the writes change nothing); priority is stored 1 (runtime 2).

## Diff vs the JS tables of the earlier browser prototype

873 leaf values compared at the JS rounding (4 decimals: 5e-5, shapes 5e-6, angles 1e-3 deg). Every mass, damping, friction, restitution,
friction torque, tau, limit angle, axis, child / parent pair and capsule matches. 8 values differ in the JS 4th decimal: all 8 are the export value rounded to 5 decimals and then to 4 (JS double rounding), no data difference:

| value | export | JS |
|---|---|---|
| r_LeftUpLeg inertia y | 0.014651386 | 0.0146 |
| r_LeftShoulder inertia y, z | 0.006054415 | 0.006 |
| r_RightShoulder inertia y, z | 0.0060544196 / 0.006054419 | 0.006 |
| joint r_LeftUpLeg / r_RightUpLeg pivotInParent z | 0.041048 | 0.0411 |
| joint r_Spine2 pivotInParent y | 0.104146 | 0.1042 |
