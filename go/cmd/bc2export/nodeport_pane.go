package main

// pane-crosswalk.json of one map: port of the earlier browser prototype (build + loadInputs), scripts/lib/pane-crosswalk.js
// (visiblePieces, paneFrame, testCentroid, buildCrosswalk), client/render/glass-pieces.js (glassPieces) and shared/collision/glass-digest.js.
// Inputs: <in>/<map>/collision-pack.bin (dpOpenPack), <in>/<map>/world/world.json + world.bin (world pack; writer worldobjects.go, glass batches
// carry "glass": true, positions / indices / matrices as byte offsets into world.bin: f32 x3, u32, f32 x16 per instance slot).
// All arithmetic is float64 over float32 inputs exactly like JS; products are wrapped in float64() so that an arm64 build does not fuse them.

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

const (
	pcSchema   = 3
	pcGrow     = 0.08
	pcMaxOff   = 0.04
	pcSideTol  = 0.001
	pcPlanar   = 0.99
	pcWordsPan = 2 // pane.records: instance, part
)

type pcV [3]float64

func pcDot(a, b pcV) float64 { return float64(a[0]*b[0]) + float64(a[1]*b[1]) + float64(a[2]*b[2]) }
func pcCross(a, b pcV) pcV {
	return pcV{float64(a[1]*b[2]) - float64(a[2]*b[1]), float64(a[2]*b[0]) - float64(a[0]*b[2]), float64(a[0]*b[1]) - float64(a[1]*b[0])}
}
func pcSub(a, b pcV) pcV { return pcV{a[0] - b[0], a[1] - b[1], a[2] - b[2]} }
func pcNorm(a pcV) pcV {
	l := jsHypot(a[0], a[1], a[2])
	if l > 0 {
		return pcV{a[0] / l, a[1] / l, a[2] / l}
	}
	return pcV{}
}

// ---- world.json / world.bin -----------------------------------------------------------------------------------------------------

type pcBatch struct {
	Glass     bool   `json:"glass"`
	Mesh      string `json:"mesh"`
	Vertices  int    `json:"vertices"`
	Indices   int    `json:"indices"`
	Instances []int  `json:"instances"`
	PosOff    int    `json:"positions_offset"`
	IdxOff    int    `json:"indices_offset"`
	MatOff    int    `json:"matrices_offset"`
}

type pcWorld struct {
	Batches    []pcBatch `json:"batches"`
	Placements []struct {
		Guid string `json:"guid"`
	} `json:"placements"`
}

func pcRange(bin []byte, off, n int, what string) []byte {
	if off < 0 || n < 0 || off+n > len(bin) {
		cpFail("pane crosswalk: %s outside world.bin", what)
	}
	return bin[off : off+n]
}

func pcF32s(b []byte) []float32 {
	out := make([]float32, len(b)/4)
	for i := range out {
		out[i] = math.Float32frombits(binary.LittleEndian.Uint32(b[4*i:]))
	}
	return out
}

func pcU32s(b []byte) []uint32 {
	out := make([]uint32, len(b)/4)
	for i := range out {
		out[i] = binary.LittleEndian.Uint32(b[4*i:])
	}
	return out
}

func pcPlacementGuid(w *pcWorld, p int) string {
	if p < 0 || p >= len(w.Placements) {
		cpFail("pane crosswalk: placement %d out of range", p)
	}
	return w.Placements[p].Guid
}

// pcGlassDigest is glassDigest(world, worldBin): sha256 over exactly the glass data the crosswalk reads, and the byte count hashed.
func pcGlassDigest(w *pcWorld, bin []byte) (size int, sha string) {
	var all bytes.Buffer
	for id, b := range w.Batches {
		if !b.Glass {
			continue
		}
		guids := make(npArr, len(b.Instances))
		for i, p := range b.Instances {
			guids[i] = strings.ToUpper(pcPlacementGuid(w, p))
		}
		inst := make(npArr, len(b.Instances))
		for i, p := range b.Instances {
			inst[i] = p
		}
		all.WriteString(npJSON(npArr{id, b.Mesh, b.Vertices, b.Indices, inst, guids}, false))
		all.Write(pcRange(bin, b.PosOff, b.Vertices*12, fmt.Sprintf("batch %d positions", id)))
		all.Write(pcRange(bin, b.IdxOff, b.Indices*4, fmt.Sprintf("batch %d indices", id)))
		all.Write(pcRange(bin, b.MatOff, len(b.Instances)*64, fmt.Sprintf("batch %d matrices", id)))
	}
	return all.Len(), npSha(all.Bytes())
}

// ---- glassPieces (client/render/glass-pieces.js) ------------------------------------------------------------------------------------

// pcGlassPieces: the connected pieces of a glass mesh (triangles sharing a corner, positions welded to a millimetre), each named by the
// lowest vertex index in it. Returns the name of every triangle.
func pcGlassPieces(pos []float32, idx []uint32) []int32 {
	nv := len(pos) / 3
	weld := map[[3]int64]int{}
	id := make([]int, nv)
	for v := 0; v < nv; v++ {
		k := [3]int64{int64(npRound(float64(pos[3*v]) * 1000)), int64(npRound(float64(pos[3*v+1]) * 1000)), int64(npRound(float64(pos[3*v+2]) * 1000))}
		g, ok := weld[k]
		if !ok {
			g = len(weld)
			weld[k] = g
		}
		id[v] = g
	}
	parent := make([]int, len(weld))
	for i := range parent {
		parent[i] = i
	}
	find := func(a int) int {
		for parent[a] != a {
			parent[a] = parent[parent[a]]
			a = parent[a]
		}
		return a
	}
	vid := func(t int) int {
		if int(idx[t]) >= nv {
			cpFail("pane crosswalk: glass index %d outside the vertices", idx[t])
		}
		return id[idx[t]]
	}
	for t := 0; t+2 < len(idx); t += 3 {
		a, b, c := find(vid(t)), find(vid(t+1)), find(vid(t+2))
		parent[b] = a
		parent[find(c)] = a
	}
	lowest := map[int]int32{}
	for t := range idx {
		r := find(vid(t))
		if cur, ok := lowest[r]; !ok || int32(idx[t]) < cur {
			lowest[r] = int32(idx[t])
		}
	}
	out := make([]int32, len(idx)/3)
	for t := range out {
		out[t] = lowest[find(vid(3*t))]
	}
	return out
}

// ---- visiblePieces ------------------------------------------------------------------------------------------------------------------

type pcPiece struct {
	guid, mesh         string
	label, batch, slot int
	placement          int
	centre             pcV
	tris               []pcV
	idx                int
}

// pcVisiblePieces: all visible glass pieces of the world (hidden instances = all-zero matrix skipped), batch, slot, label order.
func pcVisiblePieces(w *pcWorld, bin []byte) []*pcPiece {
	var out []*pcPiece
	for b, batch := range w.Batches {
		if !batch.Glass {
			continue
		}
		P := pcF32s(pcRange(bin, batch.PosOff, batch.Vertices*12, "positions"))
		I := pcU32s(pcRange(bin, batch.IdxOff, batch.Indices*4, "indices"))
		labels := pcGlassPieces(P, I)
		seen := map[int32]bool{}
		var names []int
		for _, l := range labels {
			if !seen[l] {
				seen[l] = true
				names = append(names, int(l))
			}
		}
		sort.Ints(names)
		for slot, placement := range batch.Instances {
			m := pcF32s(pcRange(bin, batch.MatOff+64*slot, 64, "matrices"))
			zero := true
			for _, x := range m {
				if x != 0 {
					zero = false
					break
				}
			}
			if zero {
				continue
			}
			per := map[int][]pcV{}
			for t := range labels {
				var x, y, z float64
				for k := 0; k < 3; k++ {
					v := int(I[3*t+k])
					if 3*v+2 >= len(P) {
						cpFail("pane crosswalk: glass index %d outside the vertices", v)
					}
					x += float64(P[3*v]) / 3
					y += float64(P[3*v+1]) / 3
					z += float64(P[3*v+2]) / 3
				}
				mm := func(i int) float64 { return float64(m[i]) }
				p := pcV{
					float64(mm(0)*x) + float64(mm(4)*y) + float64(mm(8)*z) + mm(12),
					float64(mm(1)*x) + float64(mm(5)*y) + float64(mm(9)*z) + mm(13),
					float64(mm(2)*x) + float64(mm(6)*y) + float64(mm(10)*z) + mm(14),
				}
				per[int(labels[t])] = append(per[int(labels[t])], p)
			}
			guid := strings.ToUpper(pcPlacementGuid(w, placement))
			for _, label := range names {
				tris := per[label]
				var c pcV
				for a := 0; a < 3; a++ {
					s := 0.0
					for _, p := range tris {
						s += p[a]
					}
					c[a] = s / float64(len(tris))
				}
				out = append(out, &pcPiece{guid: guid, mesh: batch.Mesh, label: label, batch: b, slot: slot, placement: placement, centre: c, tris: tris})
			}
		}
	}
	return out
}

// ---- pane frames --------------------------------------------------------------------------------------------------------------------

type pcFrame struct {
	guid, asset string
	part        *string
	n, u, v     pcV
	lo, hi      pcV
	planar      bool
	centre      pcV
}

// pcGuidText is guidTextOfInstance: the 16 guid bytes of an instance record as 8-4-4-4-12 upper hex, "-<suffix>" when flags bit 3 is set.
func pcGuidText(inst []uint32, i int) string {
	o := i * dpInstWords
	var raw [16]byte
	for k := 0; k < 4; k++ {
		binary.LittleEndian.PutUint32(raw[4*k:], inst[o+16+k])
	}
	h := strings.ToUpper(fmt.Sprintf("%x", raw[:]))
	t := h[:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:]
	if inst[o+14]&8 != 0 {
		t += "-" + strconv.FormatUint(uint64(inst[o+15]), 10)
	}
	return t
}

// pcBulletRoles is setRoles(policy, 'bullet', asset) of shared/collision/pack.js.
func pcBulletRoles(policy string, a dpPackAsset) []string {
	has := func(r string) bool { v, ok := a.Mesh[r]; return ok && v >= 0 }
	switch policy {
	case "e":
		if has("e") {
			return []string{"e"}
		}
		if has("h") {
			return []string{"h"}
		}
		return nil
	case "e+h":
		var out []string
		for _, r := range []string{"e", "h"} {
			if has(r) {
				out = append(out, r)
			}
		}
		return out
	}
	cpFail("pane crosswalk: unknown bulletSet %q", policy)
	return nil
}

// pcPaneFrame is paneFrame(pack, k): the world-space frame of one pack pane; nil when the part has no bullet-set triangle.
func pcPaneFrame(p *dpPack, k int) *pcFrame {
	inst, instF, pr := p.u32("inst.records"), p.f32("inst.records"), p.u32("pane.records")
	rec, verts, idxs, triSub, subs := p.u32("mesh.records"), p.f32("mesh.vertices"), p.u32("mesh.indices"), p.u16("mesh.triSubpart"), p.u32("mesh.subparts")
	i, part := int(pr[k*pcWordsPan]), int(pr[k*pcWordsPan+1])
	ai := int(inst[i*dpInstWords+12])
	if ai >= len(p.h.Assets) {
		cpFail("pane crosswalk: pane %d: asset %d out of range", k, ai)
	}
	asset := p.h.Assets[ai]
	var f [12]float64
	for c := range f {
		f[c] = float64(instF[i*dpInstWords+c])
	}
	var tris [][3]pcV
	for _, role := range pcBulletRoles(p.h.Policy.BulletSet, asset) {
		o := int(asset.Mesh[role]) * dpMeshWords
		vFirst, tFirst, tCount, sFirst := int(rec[o]), int(rec[o+2]), int(rec[o+3]), int(rec[o+6])
		for t := 0; t < tCount; t++ {
			w0 := subs[(sFirst+int(triSub[tFirst+t]))*2]
			if w0&dpNoPart != 0 || int(w0&0xffff) != part {
				continue
			}
			var tri [3]pcV
			for c := 0; c < 3; c++ {
				vi := (vFirst + int(idxs[(tFirst+t)*3+c])) * 3
				x, y, z := float64(verts[vi]), float64(verts[vi+1]), float64(verts[vi+2])
				tri[c] = pcV{
					float64(x*f[0]) + float64(y*f[3]) + float64(z*f[6]) + f[9],
					float64(x*f[1]) + float64(y*f[4]) + float64(z*f[7]) + f[10],
					float64(x*f[2]) + float64(y*f[5]) + float64(z*f[8]) + f[11],
				}
			}
			tris = append(tris, tri)
		}
	}
	if len(tris) == 0 {
		return nil
	}
	var ns []pcV
	for _, t := range tris {
		if n := pcNorm(pcCross(pcSub(t[1], t[0]), pcSub(t[2], t[0]))); n[0] != 0 || n[1] != 0 || n[2] != 0 {
			ns = append(ns, n)
		}
	}
	n0 := pcV{0, 1, 0}
	if len(ns) > 0 {
		n0 = ns[0]
	}
	var sum pcV
	for _, t := range tris {
		c := pcCross(pcSub(t[1], t[0]), pcSub(t[2], t[0]))
		s := 1.0
		if pcDot(c, n0) < 0 {
			s = -1
		}
		sum = pcV{sum[0] + float64(s*c[0]), sum[1] + float64(s*c[1]), sum[2] + float64(s*c[2])}
	}
	n := pcNorm(sum)
	minDot := 1.0
	for _, x := range ns {
		minDot = math.Min(minDot, math.Abs(pcDot(x, n)))
	}
	up := pcV{1, 0, 0}
	if math.Abs(n[1]) < 0.9 {
		up = pcV{0, 1, 0}
	}
	u := pcNorm(pcCross(up, n))
	v := pcCross(n, u)
	lo := pcV{math.Inf(1), math.Inf(1), math.Inf(1)}
	hi := pcV{math.Inf(-1), math.Inf(-1), math.Inf(-1)}
	for _, t := range tris {
		for _, pt := range t {
			q := pcV{pcDot(pt, u), pcDot(pt, v), pcDot(pt, n)}
			for a := 0; a < 3; a++ {
				lo[a] = math.Min(lo[a], q[a])
				hi[a] = math.Max(hi[a], q[a])
			}
		}
	}
	var centre pcV
	for a := 0; a < 3; a++ {
		mn, mx := math.Inf(1), math.Inf(-1)
		for _, t := range tris {
			for _, pt := range t {
				mn, mx = math.Min(mn, pt[a]), math.Max(mx, pt[a])
			}
		}
		centre[a] = (mn + mx) / 2
	}
	var partName *string
	if part < len(asset.Parts) {
		partName = asset.Parts[part].Name
	} else {
		cpFail("pane crosswalk: pane %d: part %d out of range", k, part)
	}
	return &pcFrame{guid: pcGuidText(inst, i), asset: asset.Path, part: partName, n: n, u: u, v: v, lo: lo, hi: hi, planar: minDot >= pcPlanar, centre: centre}
}

// pcTestCentroid is testCentroid(fr, p): inside the pane box (planar: in-plane exact + SIDE_TOL, normal axis grown by GROW; non planar:
// within GROW of the box on every axis) and the offset from the pane plane (planar) or the box (non planar).
func pcTestCentroid(fr *pcFrame, p pcV) (inside bool, offset float64) {
	q := pcV{pcDot(p, fr.u), pcDot(p, fr.v), pcDot(p, fr.n)}
	if fr.planar {
		side := q[0] >= fr.lo[0]-pcSideTol && q[0] <= fr.hi[0]+pcSideTol && q[1] >= fr.lo[1]-pcSideTol && q[1] <= fr.hi[1]+pcSideTol
		off := 0.0
		if q[2] < fr.lo[2] {
			off = fr.lo[2] - q[2]
		} else if q[2] > fr.hi[2] {
			off = q[2] - fr.hi[2]
		}
		return side && off <= pcGrow, off
	}
	d := 0.0
	for a := 0; a < 3; a++ {
		e := 0.0
		if q[a] < fr.lo[a] {
			e = fr.lo[a] - q[a]
		} else if q[a] > fr.hi[a] {
			e = q[a] - fr.hi[a]
		}
		d = math.Max(d, e)
	}
	return d <= pcGrow, d
}

var pcLampRe = regexp.MustCompile(`lamp(post|pole)`)

// ---- buildCrosswalk -------------------------------------------------------------------------------------------------------------------

type pcPaneRow struct {
	pane      int
	guid      string
	asset     *string
	part      *string
	inBounds  bool
	planar    *bool
	normal    *pcV
	centre    *pcV
	pieces    []npObj // sorted below through pcSortKey
	pieceKeys []pcSortKey
	notPane   bool
}

type pcSortKey struct {
	mesh, guid string
	label      int
}

type pcTouch struct {
	pane, inside, total int
	offset              float64
}

func pcVec(v *pcV) any {
	if v == nil {
		return nil
	}
	a := make(npArr, 3)
	for i := range v {
		a[i] = npR6(v[i])
	}
	return a
}

func pcStr(s *string) any {
	if s == nil {
		return nil
	}
	return *s
}

// pcBuild is buildCrosswalk({pack, world, worldBin, bounds}): the document fields up to notPanes, the lists, and the stop conditions.
func pcBuild(p *dpPack, w *pcWorld, bin []byte, bounds [4]float64) (body npObj, lists npObj, failures []string) {
	inB := func(c pcV) bool {
		return c[0] >= bounds[0] && c[0] <= bounds[1] && c[2] >= bounds[2] && c[2] <= bounds[3]
	}
	pieces := pcVisiblePieces(w, bin)
	byGuid := map[string][]*pcPiece{}
	for i, pc := range pieces {
		pc.idx = i
		byGuid[pc.guid] = append(byGuid[pc.guid], pc)
	}
	key := func(pc *pcPiece) string { return pc.guid + "|" + pc.mesh + "|" + strconv.Itoa(pc.label) }
	seenKeys := map[string]*pcPiece{}
	for _, pc := range pieces {
		k := key(pc)
		if first, dup := seenKeys[k]; dup {
			failures = append(failures, fmt.Sprintf("duplicate visible piece %s (batch %d slots %d and %d)", k, pc.batch, first.slot, pc.slot))
		} else {
			seenKeys[k] = pc
		}
	}
	paneRec := p.u32("pane.records")
	nPanes := len(paneRec) / pcWordsPan
	frames := make([]*pcFrame, nPanes)
	for k := range frames {
		frames[k] = pcPaneFrame(p, k)
	}
	// piece -> panes it touches
	touch := map[int][]pcTouch{}
	for k, fr := range frames {
		if fr == nil {
			continue
		}
		for _, pc := range byGuid[fr.guid] {
			inside, off := 0, 0.0
			for _, pt := range pc.tris {
				in, o := pcTestCentroid(fr, pt)
				if in {
					inside++
					if o > off {
						off = o
					}
				}
			}
			if inside == 0 {
				continue
			}
			touch[pc.idx] = append(touch[pc.idx], pcTouch{k, inside, len(pc.tris), off})
		}
	}
	inst := p.u32("inst.records")
	rows := make([]*pcPaneRow, nPanes)
	for k, fr := range frames {
		r := &pcPaneRow{pane: k}
		if fr != nil {
			asset, planar, n, c := fr.asset, fr.planar, fr.n, fr.centre
			r.guid, r.asset, r.part, r.inBounds, r.planar, r.normal, r.centre = fr.guid, &asset, fr.part, inB(fr.centre), &planar, &n, &c
		} else {
			r.guid = pcGuidText(inst, int(paneRec[k*pcWordsPan]))
		}
		rows[k] = r
	}
	type listRow struct{ obj npObj }
	ambiguous, partial, tooFar, unmapped := npArr{}, npArr{}, npArr{}, npArr{}
	var nAmb, nAmbIn, nUnmappedIn, nTooFar int
	pieceToPane := map[string]int{}
	for _, pc := range pieces {
		t, inBounds := touch[pc.idx], inB(pc.centre)
		if len(t) == 0 {
			unmapped = append(unmapped, npObj{{"guid", pc.guid}, {"mesh", pc.mesh}, {"label", pc.label}, {"inBounds", inBounds}, {"centre", pcVec(&pc.centre)}})
			nUnmappedIn += pcB2i(inBounds)
			continue
		}
		var full []pcTouch
		for _, x := range t {
			if x.inside == x.total {
				full = append(full, x)
			}
		}
		if len(t) > 1 || len(full) != 1 {
			var why string
			if len(t) > 1 {
				panes := make([]string, len(t))
				for i, x := range t {
					panes[i] = strconv.Itoa(x.pane)
				}
				why = fmt.Sprintf("centroids in %d panes (%s)", len(t), strings.Join(panes, ","))
			} else {
				why = fmt.Sprintf("only %d of %d centroids inside pane %d", t[0].inside, t[0].total, t[0].pane)
			}
			row := npObj{{"guid", pc.guid}, {"mesh", pc.mesh}, {"label", pc.label}, {"inBounds", inBounds}, {"why", why}}
			if len(t) > 1 {
				ambiguous = append(ambiguous, row)
			} else {
				partial = append(partial, row)
			}
			nAmb++
			nAmbIn += pcB2i(inBounds)
			if inBounds {
				failures = append(failures, fmt.Sprintf("in-bounds piece %s is ambiguous: %s", key(pc), why))
			}
			continue
		}
		m := full[0]
		pieceToPane[key(pc)] = m.pane
		rows[m.pane].pieces = append(rows[m.pane].pieces, npObj{{"guid", pc.guid}, {"mesh", pc.mesh}, {"label", pc.label}, {"batch", pc.batch}, {"slot", pc.slot}, {"placement", pc.placement}, {"offset", npR6(m.offset)}})
		rows[m.pane].pieceKeys = append(rows[m.pane].pieceKeys, pcSortKey{pc.mesh, pc.guid, pc.label})
		if m.offset > pcMaxOff {
			tooFar = append(tooFar, npObj{{"guid", pc.guid}, {"mesh", pc.mesh}, {"label", pc.label}, {"pane", m.pane}, {"offset", npR6(m.offset)}, {"inBounds", inBounds}})
			nTooFar++
			if inBounds {
				failures = append(failures, fmt.Sprintf("in-bounds piece %s -> pane %d: offset %s m > %s m", key(pc), m.pane, cpJsNum(npR6(m.offset)), cpJsNum(pcMaxOff)))
			}
		}
	}
	// pieces of a pane sorted by mesh, label, guid (the JS comparator; stable)
	for _, r := range rows {
		ord := make([]int, len(r.pieces))
		for i := range ord {
			ord[i] = i
		}
		cmp := func(a, c pcSortKey) int {
			switch {
			case a.mesh < c.mesh:
				return -1
			case a.mesh > c.mesh:
				return 1
			}
			if d := a.label - c.label; d != 0 {
				return d
			}
			if a.guid < c.guid {
				return -1
			}
			return 1
		}
		sort.SliceStable(ord, func(i, j int) bool { return cmp(r.pieceKeys[ord[i]], r.pieceKeys[ord[j]]) < 0 })
		sorted := make([]npObj, len(ord))
		for i, o := range ord {
			sorted[i] = r.pieces[o]
		}
		r.pieces = sorted
	}
	for _, r := range rows {
		if r.asset != nil && len(r.pieces) == 0 && pcLampRe.MatchString(*r.asset) && r.part != nil && *r.part == "Glass" {
			r.notPane = true
		}
	}
	lamp, noGlass, noFrame := npArr{}, npArr{}, npArr{}
	var nLamp, nLampIn, nNoGlass, nNoGlassIn, nInBoundsPanes, nInBoundsWithPieces, nWithPieces, nNonPlanar, nManyToOne, nManyToOneIn int
	notPanes := npArr{}
	maxIn, maxAll := 0.0, 0.0
	for _, r := range rows {
		if r.notPane {
			nLamp++
			nLampIn += pcB2i(r.inBounds)
			notPanes = append(notPanes, r.pane)
			lamp = append(lamp, npObj{{"pane", r.pane}, {"guid", r.guid}, {"asset", pcStr(r.asset)}, {"inBounds", r.inBounds}})
		}
		if len(r.pieces) == 0 && r.asset != nil && *r.asset != "" && !r.notPane {
			nNoGlass++
			nNoGlassIn += pcB2i(r.inBounds)
			noGlass = append(noGlass, npObj{{"pane", r.pane}, {"guid", r.guid}, {"asset", pcStr(r.asset)}, {"part", pcStr(r.part)}, {"inBounds", r.inBounds}, {"centre", pcVec(r.centre)}})
		}
		if r.asset == nil || *r.asset == "" {
			noFrame = append(noFrame, npObj{{"pane", r.pane}, {"guid", r.guid}})
		}
		if r.inBounds && !r.notPane {
			nInBoundsPanes++
			nInBoundsWithPieces += pcB2i(len(r.pieces) > 0)
			nManyToOneIn += pcB2i(len(r.pieces) > 1)
		}
		nWithPieces += pcB2i(len(r.pieces) > 0)
		nNonPlanar += pcB2i(r.planar != nil && !*r.planar && !r.notPane)
		nManyToOne += pcB2i(len(r.pieces) > 1)
		for _, pc := range r.pieces {
			off := pc[6].v.(float64)
			maxAll = math.Max(maxAll, off)
			if r.inBounds {
				maxIn = math.Max(maxIn, off)
			}
		}
	}
	nVisIn, nMappedIn := 0, 0
	for _, pc := range pieces {
		if inB(pc.centre) {
			nVisIn++
			if _, ok := pieceToPane[key(pc)]; ok {
				nMappedIn++
			}
		}
	}
	summary := npObj{
		{"packPanesRaw", nPanes}, {"lampNotPanes", nLamp}, {"lampNotPanesInBounds", nLampIn}, {"packPanes", nPanes - nLamp}, {"packPanesInBounds", nInBoundsPanes},
		{"packPanesInBoundsWithPieces", nInBoundsWithPieces}, {"packPanesWithPieces", nWithPieces}, {"packPanesNoVisibleGlass", nNoGlass},
		{"packPanesNoVisibleGlassInBounds", nNoGlassIn}, {"nonPlanarPanes", nNonPlanar}, {"visiblePieces", len(pieces)}, {"visiblePiecesInBounds", nVisIn},
		{"mappedPieces", len(pieceToPane)}, {"mappedPiecesInBounds", nMappedIn}, {"unmappedPieces", len(unmapped)}, {"unmappedPiecesInBounds", nUnmappedIn},
		{"ambiguousPieces", nAmb}, {"ambiguousInBounds", nAmbIn}, {"offsetOverMax", nTooFar}, {"maxOffsetInBounds", npR6(maxIn)}, {"maxOffsetAll", npR6(maxAll)},
		{"manyToOnePanes", nManyToOne}, {"manyToOnePanesInBounds", nManyToOneIn},
	}
	paneOut := make(npArr, len(rows))
	for k, r := range rows {
		pcs := make(npArr, len(r.pieces))
		for i, o := range r.pieces {
			pcs[i] = o
		}
		var planar any
		if r.planar != nil {
			planar = *r.planar
		}
		o := npObj{{"pane", r.pane}, {"guid", r.guid}, {"asset", pcStr(r.asset)}, {"part", pcStr(r.part)}, {"inBounds", r.inBounds}, {"planar", planar}, {"normal", pcVec(r.normal)}, {"centre", pcVec(r.centre)}, {"pieces", pcs}}
		if r.notPane {
			o = append(o, npField{"notPane", true})
		}
		paneOut[k] = o
	}
	glassBatches := npObj{}
	for id, b := range w.Batches {
		if b.Glass {
			glassBatches = append(glassBatches, npField{strconv.Itoa(id), npObj{{"mesh", b.Mesh}, {"vertices", b.Vertices}, {"indices", b.Indices}}})
		}
	}
	body = npObj{
		{"schema", pcSchema}, {"glassBatches", glassBatches},
		{"params", npObj{{"growM", pcGrow}, {"maxOffsetM", pcMaxOff}, {"sideTolM", pcSideTol}, {"planarDot", pcPlanar},
			{"bounds", npObj{{"minX", bounds[0]}, {"maxX", bounds[1]}, {"minZ", bounds[2]}, {"maxZ", bounds[3]}}}}},
		{"summary", summary}, {"panes", paneOut}, {"notPanes", notPanes},
	}
	lists = npObj{{"lampNotPanes", lamp}, {"noVisibleGlass", noGlass}, {"noFrame", noFrame}, {"unmappedPieces", unmapped}, {"ambiguous", ambiguous}, {"partialPieces", partial}, {"tooFar", tooFar}}
	return body, lists, failures
}

func pcB2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

// pcDoc is build() of build-pane-crosswalk.js: the file text (compact JSON + newline) or the stop conditions as an error.
func pcDoc(f *npFlags, packBytes, worldJSON, worldBin []byte) string {
	pack := dpOpenPack(packBytes)
	var w pcWorld
	if err := json.Unmarshal(worldJSON, &w); err != nil {
		cpFail("pane crosswalk: world.json: %v", err)
	}
	size, gsha := pcGlassDigest(&w, worldBin)
	body, lists, failures := pcBuild(pack, &w, worldBin, f.m.bounds)
	if len(failures) > 0 {
		shown := failures
		if len(shown) > 20 {
			shown = shown[:20]
		}
		cpFail("%d stop condition(s), nothing written: %s", len(failures), strings.Join(shown, "; "))
	}
	doc := append(body,
		npField{"tool", npObj{{"name", "build-pane-crosswalk"}, {"version", 2}, {"by", "scripts/build-pane-crosswalk.js"}}},
		npField{"inputs", npObj{
			{"data/" + f.mapID + "/collision-pack.bin", npObj{{"size", len(packBytes)}, {"sha256", npSha(packBytes)}}},
			{"world/glass", npObj{{"size", size}, {"sha256", gsha}}},
		}},
		npField{"lists", lists})
	return npJSON(doc, false) + "\n"
}

func runPaneCrosswalk(args []string) error {
	f, err := npParse("pane-crosswalk", args)
	if err != nil {
		return err
	}
	dir := filepath.Join(f.in, f.mapID)
	var files [3][]byte
	for i, name := range []string{"collision-pack.bin", filepath.Join("world", "world.json"), filepath.Join("world", "world.bin")} {
		if files[i], err = os.ReadFile(filepath.Join(dir, name)); err != nil {
			return fmt.Errorf("pane crosswalk not usable: %v", err)
		}
	}
	var text string
	if err := npSafe(func() { text = pcDoc(f, files[0], files[1], files[2]) }); err != nil {
		return fmt.Errorf("pane crosswalk not usable: %v", err)
	}
	if err := npWriteFile(f, "pane-crosswalk.json", text); err != nil {
		return err
	}
	fmt.Printf("pane-crosswalk: %s: %d bytes -> %s/pane-crosswalk.json\n", f.mapID, len(text), filepath.Join(f.out, f.mapID))
	return nil
}
