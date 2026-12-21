package main

// objects-orig format 7: the broken building pieces on the original programs. The destruction pack next to the world pack
// (<world pack>/../destruction, written by destrpack.go) holds the swap part meshes (parts-index.json + parts.bin: per asset and set the
// non-glass batches of each viewer part, the `always` batches and the `wreck` state batches) and the collapse meshes (collapse.json +
// collapse.bin: per asset the rubble batch = the clip mesh baked at its last pose, and the clip batch = the same mesh at rest with one
// bone byte per vertex). Their vertex streams are their own copies (destrpack.go takePartBatch, worldobjectsdestr.go addRuins), so each
// batch is expanded on its own (ooExpand: the world step's lod0 primitive pairing, over the batch's own arrays) into `part_batches`:
// {kind part|always|wreck|rubble|clip, asset, set, part, index, mesh, vertices, elements_offset, draws}, elements in the batch's vertex
// order after the vehicles in the binary (identical element blocks written once). The Rust side matches them to its swap / collapse
// scene meshes by (kind, asset, set, part, index) and splits the clip per bone itself (the clip pieces reuse the clip batch's elements).
// The rubble pairs through the clip batch (same primitives, same vertex order; its own positions are posed) and its records are posed
// by the clip's last frame (ooRubblePose). The cut pieces (world meshes split per part in Rust) need nothing here: they reuse the world
// batch's elements.
// Format 8 adds kind `edge`: the jagged wall-hole edge meshes of edges.json (asset = the mesh `stem`, set 0, part -1, index = position in
// `meshes`), after all format 7 jobs (the format 7 entries and their offsets stay as they were).

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// ooWhy is one subset left out of the original draws: its coverage kind and the detail.
type ooWhy struct{ kind, text string }

// ooPose turns the record of batch vertex v (dst: ooSlots float4, decoded by decl from a record with the fields attrs) after the node
// translation and before the position check; "" or why not.
type ooPose func(v int, dst []float32, decl []t2Decl, attrs []maAttr) string

// ooExpanded is what ooExpand made of one batch: the elements (vertices x ooSlots float4), the draws, the subsets left out (why) and,
// when the whole batch is left out, batchKind / batchWhy.
type ooExpanded struct {
	elems               []float32
	draws               []any
	why                 []ooWhy
	batchKind, batchWhy string
}

// ooExpand expands the subsets `want` of one world.json-shaped batch (b and wl: the same entry in both readers; offsets into bin, named
// binName in the reasons) into b.Vertices x ooSlots float4 in the batch's vertex order, with their draws. Each subset is paired with its
// lod0 primitive of the mesh GLB over the arrays `pair` (nil: the batch's own), its records decoded by the row's declaration, moved by the
// node translation (and pose when not nil) and checked against the batch's positions.
func ooExpand(c *worldCtx, glbs map[string]*ooGlb, orig *origDraws, olib *solTextures, dbKeys []string, b *ooBatch, wl *wlBatch, bin []byte,
	binName string, pair *wlWorldArrays, want []int, pose ooPose) (ooExpanded, error) {
	var ex ooExpanded
	if b.IndicesOffset+b.Indices*4 > len(bin) || b.PositionsOffset+b.Vertices*12 > len(bin) {
		return ex, fmt.Errorf("buffers outside %s", binName)
	}
	f32at := func(off int) float32 { return math.Float32frombits(binary.LittleEndian.Uint32(bin[off:])) }
	g := glbs[b.Mesh]
	if g == nil {
		data, err := c.glbMeshFile(b.Mesh)
		if err != nil {
			ex.batchKind, ex.batchWhy = "mesh GLB", err.Error()
			return ex, nil
		}
		g = &ooGlb{}
		if g.ma, err = maReadGlb(data); err != nil {
			ex.batchKind, ex.batchWhy = "mesh GLB", err.Error()
			return ex, nil
		}
		if msg := wlTry(func() { g.wl = wlReadGlb(data) }); msg != "" {
			ex.batchKind, ex.batchWhy = "mesh GLB", msg
			return ex, nil
		}
		glbs[b.Mesh] = g
	}
	prims, err := ooPrims(g.ma)
	if err != nil {
		ex.batchKind, ex.batchWhy = "mesh GLB", err.Error()
		return ex, nil
	}
	// the batch is not the lod0 primitives back to back: the world build (worldobjects.go batch.add) keeps the initial-state,
	// non-glass primitives with triangles, drops degenerate triangles, renumbers the vertices in first-use order and bakes the node
	// matrix into the positions. Each subset is paired with its primitive as world-lod does (wlSameSubset: name, shader, the
	// renumbered indices and the baked positions); its vertices base.. are the primitive's records in first-use order (`used`).
	var lod0 []*wlPrim
	var pairs []ooPair
	msg := wlTry(func() {
		lod0 = wlLodPrimitives(g.wl, 0)
		arrays := pair
		if arrays == nil {
			arrays = wlWorldArraysOf(bin, wl)
		}
		pairs = ooPairSubsets(arrays, wl.Subsets, lod0)
	})
	if msg == "" && len(lod0) != len(prims) {
		msg = fmt.Sprintf("%d lod0 primitives in one reader, %d in the other", len(lod0), len(prims))
	}
	if msg != "" {
		ex.batchKind, ex.batchWhy = "lod0 primitives", msg
		return ex, nil
	}
	elems := make([]float32, b.Vertices*ooSlots*4)
	declOf := map[int]string{} // prim -> decl of its decoded records
	for _, si := range want {
		s := b.Subsets[si]
		if *s.Db < 0 || *s.Db >= len(dbKeys) || s.First+s.Count > b.Indices {
			return ex, fmt.Errorf("subset %d out of range", si)
		}
		pi, base := pairs[si].prim, pairs[si].base
		if pi < 0 {
			ex.why = append(ex.why, ooWhy{"no lod0 primitive", fmt.Sprintf("subset %d (%s) matches no lod0 primitive", si, wl.Subsets[si].Name)})
			continue
		}
		p := prims[pi]
		if p.subset != lod0[pi].prim.Extras.Subset {
			return ex, fmt.Errorf("primitive %d is %q in one reader, %q in the other", pi, p.subset, lod0[pi].prim.Extras.Subset)
		}
		if p.raw == nil {
			ex.why = append(ex.why, ooWhy{"no raw records", fmt.Sprintf("subset %d: no raw records", si)})
			continue
		}
		// the row (and its textures) the Rust resolver takes: the first colour-pass Standard row of the vs objectRow picks
		dbKey, row, decl, form, w := orig.objectRow(dbKeys[*s.Db], p.stride, p.attrs)
		if row == nil {
			ex.why = append(ex.why, ooWhy{"no row: " + ooDigits.ReplaceAllString(w, "N"), fmt.Sprintf("subset %d %s (stride %d): %s", si, dbKeys[*s.Db], p.stride, w)})
			continue
		}
		sig := fmt.Sprint(decl)
		if have, ok := declOf[pi]; ok && have != sig {
			ex.why = append(ex.why, ooWhy{"declaration conflict", fmt.Sprintf("subset %d: primitive %d already decoded by another declaration", si, pi)})
			continue
		}
		if _, ok := declOf[pi]; !ok {
			el, ok := origElements(p.raw, p.stride, decl, ooSlots)
			if !ok {
				ex.why = append(ex.why, ooWhy{"records do not decode", fmt.Sprintf("subset %d: records do not decode by the declaration", si)})
				continue
			}
			used := lod0[pi].derived().used
			// the node matrix: identity, or a translation added to the position element; a rotation / scale would turn the normal and
			// tangent elements as well, which this step does not do
			m := lod0[pi].matrix
			if !ooTranslationOnly(m) {
				ex.why = append(ex.why, ooWhy{"node matrix not a translation", fmt.Sprintf("subset %d: node matrix %v is not a translation", si, m)})
				continue
			}
			posSlot := -1
			for _, d := range decl {
				if d.offset == 0 {
					posSlot = d.index
				}
			}
			if posSlot < 0 {
				ex.why = append(ex.why, ooWhy{"no position at offset 0", fmt.Sprintf("subset %d: the declaration reads no position at offset 0", si)})
				continue
			}
			// the part index (x of the byte element) must address the form's boneMatrices registers: past them the vertex shader reads
			// a register the Rust path leaves 0 and the vertex collapses to clip (0, 0, 0, 0) (w90 dark triangle)
			if w := ooPartsInRange(el, used, decl, form); w != "" {
				ex.why = append(ex.why, ooWhy{"part index past boneMatrices", fmt.Sprintf("subset %d: %s", si, w)})
				continue
			}
			// the record's position (+ the node translation, + the pose) is the batch's vertex
			bad := 0
			poseWhy := ""
			for i, v := range used {
				src := el[v*ooSlots*4 : (v+1)*ooSlots*4]
				dst := elems[(base+i)*ooSlots*4 : (base+i+1)*ooSlots*4]
				copy(dst, src)
				for k := 0; k < 3; k++ {
					dst[posSlot*4+k] = float32(float64(src[posSlot*4+k]) + m[12+k])
				}
				if pose != nil && poseWhy == "" {
					poseWhy = pose(base+i, dst, decl, p.attrs)
				}
				for k := 0; k < 3; k++ {
					w := f32at(b.PositionsOffset + ((base+i)*3+k)*4)
					if math.Abs(float64(w)-float64(dst[posSlot*4+k])) > 1e-3 {
						bad++
						break
					}
				}
			}
			if poseWhy != "" {
				ex.why = append(ex.why, ooWhy{"pose", fmt.Sprintf("subset %d: %s", si, poseWhy)})
				continue
			}
			if bad > 0 {
				ex.why = append(ex.why, ooWhy{"positions differ from " + binName, fmt.Sprintf("subset %d: %d of %d record positions differ from %s (position slot %d)", si, bad, len(used), binName, posSlot)})
				continue
			}
			declOf[pi] = sig
		}
		if err := origTextures(olib, row); err != nil {
			return ex, err
		}
		ex.draws = append(ex.draws, om("first", s.First, "count", s.Count, "db_key", dbKey, "vs", row.vsDB))
	}
	ex.elems = elems
	return ex, nil
}

// ---- the destruction pack's batches

// opBatch is one destruction pack batch entry in both readers (world.json shape, offsets into that pack's binary).
type opBatch struct {
	oo ooBatch
	wl wlBatch
	// per subset: the shader the placement resolved (`placed`), checked against the db key the subset's `db` names
	placed []string
}

func opReadBatch(raw json.RawMessage) (*opBatch, error) {
	b := &opBatch{}
	if err := json.Unmarshal(raw, &b.oo); err != nil {
		return nil, err
	}
	if err := json.Unmarshal(raw, &b.wl); err != nil {
		return nil, err
	}
	var placed struct {
		Subsets []struct {
			Placed string `json:"placed"`
		} `json:"subsets"`
	}
	if err := json.Unmarshal(raw, &placed); err != nil {
		return nil, err
	}
	for _, s := range placed.Subsets {
		b.placed = append(b.placed, s.Placed)
	}
	if len(b.wl.Subsets) != len(b.oo.Subsets) || len(b.placed) != len(b.oo.Subsets) {
		return nil, fmt.Errorf("subsets differ between the readers")
	}
	return b, nil
}

type opPartsIndex struct {
	Schema      int `json:"schema"`
	BinaryBytes int `json:"binaryBytes"`
	Assets      map[string]struct {
		Sets map[string]struct {
			Parts  [][]json.RawMessage `json:"parts"`
			Always []json.RawMessage   `json:"always"`
			Wreck  [][]json.RawMessage `json:"wreck"`
		} `json:"sets"`
	} `json:"assets"`
}

type opCollapse struct {
	Schema      int `json:"schema"`
	BinaryBytes int `json:"binaryBytes"`
	Assets      map[string]struct {
		Rubble struct {
			Batch json.RawMessage `json:"batch"`
		} `json:"rubble"`
		Clip struct {
			Batch       json.RawMessage `json:"batch"`
			Frames      int             `json:"frames"`
			Bones       int             `json:"bones"`
			PosesOffset int             `json:"posesOffset"`
		} `json:"clip"`
	} `json:"assets"`
}

// opEdges is edges.json (destrpack.go:1401 edgesDoc): the edge mesh batches; the blueprints (instances, links) are the Rust client's.
type opEdges struct {
	Schema      int `json:"schema"`
	BinaryBytes int `json:"binaryBytes"`
	Meshes      []struct {
		Stem  string          `json:"stem"`
		Batch json.RawMessage `json:"batch"`
	} `json:"meshes"`
}

// opJob is one batch to export: its key fields, the batch, the binary and (rubble) the pairing arrays and the pose.
type opJob struct {
	kind, asset    string
	set, part, idx int
	b              *opBatch
	bin            []byte
	binName        string
	pair           *wlWorldArrays
	pose           ooPose
	// after the pose: why the rubble's records are not usable (the normal check), "" = fine
	after func() string
}

func opSortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func opSortedSets[V any](m map[string]V) ([]int, error) {
	var out []int
	for k := range m {
		n, err := strconv.Atoi(k)
		if err != nil {
			return nil, fmt.Errorf("set %q is not a number", k)
		}
		out = append(out, n)
	}
	sort.Ints(out)
	return out, nil
}

// ooQuatRotate turns v by the unit quaternion q (x y z w).
func ooQuatRotate(q [4]float64, v [3]float64) [3]float64 {
	// t = 2 q.xyz x v; v' = v + w t + q.xyz x t
	t := [3]float64{2 * (q[1]*v[2] - q[2]*v[1]), 2 * (q[2]*v[0] - q[0]*v[2]), 2 * (q[0]*v[1] - q[1]*v[0])}
	c := [3]float64{q[1]*t[2] - q[2]*t[1], q[2]*t[0] - q[0]*t[2], q[0]*t[1] - q[1]*t[0]}
	return [3]float64{v[0] + q[3]*t[0] + c[0], v[1] + q[3]*t[1] + c[1], v[2] + q[3]*t[2] + c[2]}
}

// ooUnsignedNorm: declaration types whose lanes decode to 0..1 (a direction in them is stored biased, x * 0.5 + 0.5).
func ooUnsignedNorm(typ string) bool {
	return typ == "UBYTE4N" || typ == "D3DCOLOR" || typ == "USHORT2N" || typ == "USHORT4N"
}

// ooDirectionField: the record field is a direction the pose turns (normal, tangent, binormal), by its attribute_map name.
func ooDirectionField(name string) bool {
	n := strings.ToLower(name)
	return strings.Contains(n, "normal") || strings.Contains(n, "tangent")
}

// ooRubblePose poses the clip's rest records by its last frame (the rubble batch = the clip mesh at clip.skin(duration),
// worldobjectsdestr.go:1141-1145 objPosed: position and normal turned by the vertex's bone): the position element becomes the rubble's
// own position (the pose of the stored last frame is checked against it, 1 cm), every element on a direction field (attribute_map name
// normal / tangent / binormal) is turned by the bone's rotation (unsigned-normalized types biased: x * 2 - 1 and back). The normal
// element is checked against the clip's int8 normals before and the rubble's after the turn; the counts are returned by `check`.
func ooRubblePose(bones []byte, poses []float32, nBones int, clip, rubble *wlWorldArrays) (ooPose, func() (int, int, int, []string)) {
	checked, restBad, posedBad := 0, 0, 0
	fields := map[string]bool{}
	pose := func(v int, dst []float32, decl []t2Decl, attrs []maAttr) string {
		if v >= len(bones) || int(bones[v]) >= nBones {
			return fmt.Sprintf("vertex %d has no bone", v)
		}
		bone := int(bones[v])
		o := bone * 7
		t := [3]float64{float64(poses[o]), float64(poses[o+1]), float64(poses[o+2])}
		q := [4]float64{float64(poses[o+3]), float64(poses[o+4]), float64(poses[o+5]), float64(poses[o+6])}
		for _, e := range decl {
			at := e.index * 4
			if e.offset == 0 {
				rest := [3]float64{float64(dst[at]), float64(dst[at+1]), float64(dst[at+2])}
				r := ooQuatRotate(q, rest)
				for k := 0; k < 3; k++ {
					want := float64(rubble.positions[v*3+k])
					if math.Abs(r[k]+t[k]-want) > 0.01 {
						return fmt.Sprintf("vertex %d: the last frame puts the record at %.3f, the rubble has %.3f (axis %d)", v, r[k]+t[k], want, k)
					}
					dst[at+k] = float32(want)
				}
				continue
			}
			field := ""
			for _, a := range attrs {
				if a.offset == e.offset {
					field = a.name
				}
			}
			if !ooDirectionField(field) {
				continue
			}
			fields[fmt.Sprintf("%s %s @%d", field, e.typ, e.offset)] = true
			d := [3]float64{float64(dst[at]), float64(dst[at+1]), float64(dst[at+2])}
			if ooUnsignedNorm(e.typ) {
				for k := range d {
					d[k] = d[k]*2 - 1
				}
			}
			r := ooQuatRotate(q, d)
			isNormal := strings.Contains(strings.ToLower(field), "normal") && !strings.Contains(strings.ToLower(field), "binormal")
			if isNormal {
				checked++
				if ooDot8(d, clip.normals[v*3:v*3+3]) < 0.9 {
					restBad++
				}
				if ooDot8(r, rubble.normals[v*3:v*3+3]) < 0.9 {
					posedBad++
				}
			}
			for k := 0; k < 3; k++ {
				x := r[k]
				if ooUnsignedNorm(e.typ) {
					x = x*0.5 + 0.5
				}
				dst[at+k] = float32(x)
			}
		}
		return ""
	}
	check := func() (int, int, int, []string) {
		return checked, restBad, posedBad, opSortedKeys(fields)
	}
	return pose, check
}

// ooDot8 is the cosine between d and an int8 normal (0 when either is zero).
func ooDot8(d [3]float64, n []int8) float64 {
	m := [3]float64{float64(n[0]), float64(n[1]), float64(n[2])}
	ld := math.Sqrt(d[0]*d[0] + d[1]*d[1] + d[2]*d[2])
	lm := math.Sqrt(m[0]*m[0] + m[1]*m[1] + m[2]*m[2])
	if ld == 0 || lm == 0 {
		return 0
	}
	return (d[0]*m[0] + d[1]*m[1] + d[2]*m[2]) / (ld * lm)
}

// worldObjectsOrigParts exports the destruction pack's batches (format 7 `part_batches`, elements appended to bin) and returns the
// entries, the batches / subsets left out (`part_batches_skipped`) and prints the coverage per kind.
func worldObjectsOrigParts(c *worldCtx, glbs map[string]*ooGlb, orig *origDraws, olib *solTextures, dbKeys []string, bin *[]byte) ([]any, []any, error) {
	dir := filepath.Join(filepath.Dir(filepath.Clean(c.pack)), "destruction")
	read := func(name string) ([]byte, error) { return os.ReadFile(filepath.Join(dir, name)) }
	pj, err := read("parts-index.json")
	if err != nil {
		return nil, nil, err
	}
	pbin, err := read("parts.bin")
	if err != nil {
		return nil, nil, err
	}
	cj, err := read("collapse.json")
	if err != nil {
		return nil, nil, err
	}
	cbin, err := read("collapse.bin")
	if err != nil {
		return nil, nil, err
	}
	var pidx opPartsIndex
	if err := json.Unmarshal(pj, &pidx); err != nil {
		return nil, nil, fmt.Errorf("parts-index.json: %v", err)
	}
	var col opCollapse
	if err := json.Unmarshal(cj, &col); err != nil {
		return nil, nil, fmt.Errorf("collapse.json: %v", err)
	}
	if pidx.Schema != 1 || pidx.BinaryBytes != len(pbin) || col.Schema != 1 || col.BinaryBytes != len(cbin) {
		return nil, nil, fmt.Errorf("%s: schema / binary size not the destrpack.go ones", dir)
	}
	fmt.Printf("objects-orig: destruction pack %s\n", dir)

	// the jobs in the Rust loader's order (bc2-data destruction.rs load_swap: assets by path, sets ascending, parts, always, wreck;
	// load_collapse: assets by path)
	var jobs []opJob
	for _, path := range opSortedKeys(pidx.Assets) {
		a := pidx.Assets[path]
		sets, err := opSortedSets(a.Sets)
		if err != nil {
			return nil, nil, fmt.Errorf("parts-index.json %s: %v", path, err)
		}
		for _, setNo := range sets {
			set := a.Sets[strconv.Itoa(setNo)]
			add := func(kind string, part, idx int, raw json.RawMessage) error {
				b, err := opReadBatch(raw)
				if err != nil {
					return fmt.Errorf("parts-index.json %s set %d %s %d/%d: %v", path, setNo, kind, part, idx, err)
				}
				jobs = append(jobs, opJob{kind: kind, asset: path, set: setNo, part: part, idx: idx, b: b, bin: pbin, binName: "parts.bin"})
				return nil
			}
			for part, list := range set.Parts {
				for i, raw := range list {
					if err := add("part", part, i, raw); err != nil {
						return nil, nil, err
					}
				}
			}
			for i, raw := range set.Always {
				if err := add("always", -1, i, raw); err != nil {
					return nil, nil, err
				}
			}
			for part, list := range set.Wreck {
				for i, raw := range list {
					if err := add("wreck", part, i, raw); err != nil {
						return nil, nil, err
					}
				}
			}
		}
	}
	for _, path := range opSortedKeys(col.Assets) {
		a := col.Assets[path]
		clip, err := opReadBatch(a.Clip.Batch)
		if err != nil {
			return nil, nil, fmt.Errorf("collapse.json %s clip: %v", path, err)
		}
		rubble, err := opReadBatch(a.Rubble.Batch)
		if err != nil {
			return nil, nil, fmt.Errorf("collapse.json %s rubble: %v", path, err)
		}
		jobs = append(jobs, opJob{kind: "clip", asset: path, part: -1, b: clip, bin: cbin, binName: "collapse.bin"})
		rj := opJob{kind: "rubble", asset: path, part: -1, b: rubble, bin: cbin, binName: "collapse.bin"}
		// the rubble pairs through the clip (same primitives through the same batch build: same subsets, same indices)
		var bonesAt struct {
			BonesOffset int `json:"bones_offset"`
		}
		if err := json.Unmarshal(a.Clip.Batch, &bonesAt); err != nil {
			return nil, nil, fmt.Errorf("collapse.json %s clip: %v", path, err)
		}
		why := ""
		var clipArr, rubbleArr *wlWorldArrays
		if msg := wlTry(func() {
			clipArr = wlWorldArraysOf(cbin, &clip.wl)
			rubbleArr = wlWorldArraysOf(cbin, &rubble.wl)
		}); msg != "" {
			why = msg
		}
		if why == "" && (clip.oo.Vertices != rubble.oo.Vertices || len(clipArr.indices) != len(rubbleArr.indices)) {
			why = "the rubble and the clip differ in vertex or index count"
		}
		if why == "" {
			for i := range clipArr.indices {
				if clipArr.indices[i] != rubbleArr.indices[i] {
					why = fmt.Sprintf("index %d differs between the rubble and the clip", i)
					break
				}
			}
		}
		if why == "" {
			for si := range clip.wl.Subsets {
				cs, rs := clip.wl.Subsets[si], rubble.wl.Subsets[si]
				if cs != rs || *clip.oo.Subsets[si].Db != *rubble.oo.Subsets[si].Db {
					why = fmt.Sprintf("subset %d differs between the rubble and the clip", si)
					break
				}
			}
		}
		nb := a.Clip.Bones
		poseAt := a.Clip.PosesOffset + (a.Clip.Frames-1)*nb*28
		if why == "" && (a.Clip.Frames < 2 || nb <= 0 || nb > 255 || poseAt+nb*28 > len(cbin) || bonesAt.BonesOffset+clip.oo.Vertices > len(cbin)) {
			why = "clip frames / bones / poses outside collapse.bin"
		}
		if why != "" {
			rj.pose = func(int, []float32, []t2Decl, []maAttr) string { return why }
		} else {
			poses := wlSliceF32(cbin, poseAt, nb*7)
			bones := cbin[bonesAt.BonesOffset : bonesAt.BonesOffset+clip.oo.Vertices]
			pose, check := ooRubblePose(bones, poses, nb, clipArr, rubbleArr)
			rj.pair, rj.pose = clipArr, pose
			asset := path
			rj.after = func() string {
				n, restBad, posedBad, fields := check()
				fmt.Printf("objects-orig: rubble %s: posed by the last of %d frames; direction fields %v; normals checked %d, off the clip's %d, off the rubble's %d\n",
					asset, a.Clip.Frames, fields, n, restBad, posedBad)
				if n == 0 || restBad*20 > n || posedBad*20 > n {
					return fmt.Sprintf("normal elements do not match the batch normals (%d checked, %d off at rest, %d off posed)", n, restBad, posedBad)
				}
				return ""
			}
		}
		jobs = append(jobs, rj)
	}
	// format 8: the edge meshes (edges.json `meshes[i].batch`, destrpack.go:622-650: the destruction.json edge batch rebased into
	// edges.bin), after every earlier job so the format 7 output stays a prefix; key = kind edge, asset = the mesh's `stem`, index i
	ej, err := read("edges.json")
	if err != nil {
		return nil, nil, err
	}
	ebin, err := read("edges.bin")
	if err != nil {
		return nil, nil, err
	}
	var edges opEdges
	if err := json.Unmarshal(ej, &edges); err != nil {
		return nil, nil, fmt.Errorf("edges.json: %v", err)
	}
	if edges.Schema != 1 || edges.BinaryBytes != len(ebin) {
		return nil, nil, fmt.Errorf("%s: edges.json schema / binary size not the destrpack.go ones", dir)
	}
	for i, m := range edges.Meshes {
		b, err := opReadBatch(m.Batch)
		if err != nil {
			return nil, nil, fmt.Errorf("edges.json mesh %d (%s): %v", i, m.Stem, err)
		}
		jobs = append(jobs, opJob{kind: "edge", asset: m.Stem, part: -1, idx: i, b: b, bin: ebin, binName: "edges.bin"})
	}

	// coverage per kind: batches with draws / batches, drawn subsets / subsets; skip reasons per kind
	type opCover struct{ batches, onOrig, subsets, drawn int }
	cover := map[string]*opCover{}
	skipKinds := map[string]int{}
	written := map[[32]byte]int{}
	out := []any{}
	skipped := []any{}
	for _, j := range jobs {
		b := &j.b.oo
		cv := cover[j.kind]
		if cv == nil {
			cv = &opCover{}
			cover[j.kind] = cv
		}
		cv.batches++
		label := fmt.Sprintf("%s %s set %d part %d #%d", j.kind, j.asset, j.set, j.part, j.idx)
		skipOne := func(kind, text string, subsets int) {
			fmt.Printf("  objects-orig: %s %s: %s\n", label, b.Mesh, text)
			skipped = append(skipped, om("kind", j.kind, "asset", j.asset, "set", j.set, "part", j.part, "index", j.idx, "mesh", b.Mesh, "why_kind", kind, "why", text, "subsets", subsets))
			skipKinds[j.kind+": "+kind] += subsets
		}
		var want []int
		for si, s := range b.Subsets {
			if !j.b.wl.drawnIn(si) {
				continue
			}
			cv.subsets++
			if s.Db == nil {
				skipOne("no shader db index", fmt.Sprintf("subset %d without a db index", si), 1)
				continue
			}
			if *s.Db < 0 || *s.Db >= len(dbKeys) {
				return nil, nil, fmt.Errorf("%s: subset %d db %d outside world.json db_keys", label, si, *s.Db)
			}
			// the destruction pack keeps world.json's db numbers (destrpack.go copies the destruction.json subsets): its key ends in the placed shader
			key, placed := strings.ToLower(dbKeys[*s.Db]), strings.ToLower(j.b.placed[si])
			if placed == "" || !strings.HasSuffix(key, placed) {
				skipOne("db key is not the placed shader", fmt.Sprintf("subset %d: db key %s, placed %q", si, dbKeys[*s.Db], j.b.placed[si]), 1)
				continue
			}
			want = append(want, si)
		}
		if len(want) == 0 {
			continue
		}
		ex, err := ooExpand(c, glbs, orig, olib, dbKeys, b, &j.b.wl, j.bin, j.binName, j.pair, want, j.pose)
		if err != nil {
			return nil, nil, fmt.Errorf("%s: %v", label, err)
		}
		if ex.batchKind != "" {
			skipOne(ex.batchKind, ex.batchWhy, len(want))
			continue
		}
		if j.after != nil {
			if w := j.after(); w != "" {
				skipOne("rubble normals", w, len(want))
				continue
			}
		}
		for _, w := range ex.why {
			skipOne(w.kind, w.text, 1)
		}
		if len(ex.draws) == 0 {
			continue
		}
		var block []byte
		for _, f := range ex.elems {
			block = binary.LittleEndian.AppendUint32(block, math.Float32bits(f))
		}
		sum := sha256.Sum256(block)
		offset, ok := written[sum]
		if !ok {
			offset = len(*bin)
			*bin = append(*bin, block...)
			written[sum] = offset
		}
		cv.onOrig++
		cv.drawn += len(ex.draws)
		out = append(out, om("kind", j.kind, "asset", j.asset, "set", j.set, "part", j.part, "index", j.idx, "mesh", b.Mesh,
			"vertices", b.Vertices, "elements_offset", offset, "draws", ex.draws))
	}
	for _, kind := range []string{"part", "always", "wreck", "clip", "rubble", "edge"} {
		cv := cover[kind]
		if cv == nil {
			continue
		}
		fmt.Printf("objects-orig: part batches (%s): %d of %d on the original programs, %d of %d drawn subsets\n", kind, cv.onOrig, cv.batches, cv.drawn, cv.subsets)
	}
	for _, k := range opSortedKeys(skipKinds) {
		fmt.Printf("objects-orig: part batches skipped (%s): %d subsets\n", k, skipKinds[k])
	}
	fmt.Printf("objects-orig: part batches: %d exported, %d distinct element blocks\n", len(out), len(written))
	return out, skipped, nil
}
