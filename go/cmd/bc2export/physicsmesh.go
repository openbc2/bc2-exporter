package main

// LOD0 render-mesh bounds for the physics step: export_b_garage.mesh_chunks and parse_meshdata (the earlier export's
// reader), used only to compare a body's box with its mesh box. Malformed data panics; the caller recovers.

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math"
	"sort"
	"strings"

	"bc2export/internal/meshfmt"
)

var pmLE = binary.LittleEndian

type pmSubset struct {
	name      string
	positions []pt
	faces     [][3]int
	palette   []int
	start     int
	stride    int
}

type pmMesh struct {
	typ     uint32
	subsets []pmSubset
}

type pmHeader struct {
	name                      string
	prims, verts, first, voff int
	stride, prim              int
	palette                   []int
}

func pmF32(d []byte, o int) float64 { return float64(math.Float32frombits(pmLE.Uint32(d[o:]))) }

func pmPos(d []byte, o int, half bool) pt {
	if half {
		return pt{meshfmt.HalfAt(d, o), meshfmt.HalfAt(d, o+2), meshfmt.HalfAt(d, o+4)}
	}
	return pt{pmF32(d, o), pmF32(d, o+4), pmF32(d, o+8)}
}

func pmPositionIsHalf(vbuf []byte, headers []pmHeader) bool {
	marks, total := 0, 0
	step := func(h pmHeader) int {
		if s := h.verts / 64; s > 1 {
			return s
		}
		return 1
	}
	for _, h := range headers {
		for i := 0; i < h.verts; i += step(h) {
			total++
			a := h.voff + i*h.stride + 6
			if len(vbuf) >= a+2 && vbuf[a] == 0x00 && vbuf[a+1] == 0x3c {
				marks++
			}
		}
	}
	if total > 0 && float64(marks)/float64(total) >= 0.9 {
		return true
	}
	good, tot := 0, 0
	for _, h := range headers {
		for i := 0; i < h.verts; i += step(h) {
			p := pmPos(vbuf, h.voff+i*h.stride, false)
			for _, v := range p {
				tot++
				if !math.IsNaN(v) && !math.IsInf(v, 0) && (v == 0 || (1e-4 < math.Abs(v) && math.Abs(v) < 4096)) {
					good++
				}
			}
		}
	}
	if tot < 1 {
		tot = 1
	}
	return !(float64(good)/float64(tot) >= 0.98)
}

func pmParse(data []byte) (*pmMesh, []byte) {
	mesh := &pmMesh{typ: pmLE.Uint32(data)}
	count := int(data[6])
	_ = pmLE.Uint16(data[4:])
	pos := 7
	var headers []pmHeader
	for i := 0; i < count; i++ {
		end := bytes.IndexByte(data[pos:], 0)
		if end < 0 {
			panic("substring not found")
		}
		h := pmHeader{name: meshfmtLatin1(data[pos : pos+end])}
		pos += end + 1
		h.prims = int(pmLE.Uint32(data[pos:]))
		h.verts = int(pmLE.Uint32(data[pos+4:]))
		h.first = int(pmLE.Uint32(data[pos+8:]))
		h.voff = int(pmLE.Uint32(data[pos+12:]))
		h.stride = int(data[pos+16])
		h.prim = int(data[pos+17])
		palN := int(data[pos+19])
		palN2 := int(pmLE.Uint16(data[pos+20:]))
		pos += 22
		if palN != palN2 {
			panic(fmt.Sprintf("palette counts differ in %s", h.name))
		}
		for k := 0; k < palN; k++ {
			h.palette = append(h.palette, int(pmLE.Uint16(data[pos+2*k:])))
		}
		pos += 2 * palN
		headers = append(headers, h)
	}
	cand, found := 0, false
	limit := len(data) - 12
	if pos+(1<<20) < limit {
		limit = pos + (1 << 20)
	}
	var vb, ib, fmtv int
	for cand = pos; cand < limit; cand++ {
		vb, ib, fmtv = int(pmLE.Uint32(data[cand:])), int(pmLE.Uint32(data[cand+4:])), int(pmLE.Uint32(data[cand+8:]))
		if (fmtv == 0 || fmtv == 1) && cand+12+vb+ib == len(data) {
			found = true
			break
		}
	}
	if !found {
		panic("geometry payload not found")
	}
	vbuf := data[cand+12 : cand+12+vb]
	var indices []int
	if fmtv != 0 {
		for i := 0; i < ib/4; i++ {
			indices = append(indices, int(pmLE.Uint32(data[cand+12+vb+4*i:])))
		}
	} else {
		for i := 0; i < ib/2; i++ {
			indices = append(indices, int(pmLE.Uint16(data[cand+12+vb+2*i:])))
		}
	}
	halfByStride := map[int]bool{}
	for _, h := range headers {
		if _, ok := halfByStride[h.stride]; ok {
			continue
		}
		var same []pmHeader
		for _, o := range headers {
			if o.stride == h.stride {
				same = append(same, o)
			}
		}
		halfByStride[h.stride] = pmPositionIsHalf(vbuf, same)
	}
	for _, h := range headers {
		n := h.prims + 2
		if h.prim == 3 {
			n = h.prims * 3
		}
		lo, hi := h.first, h.first+n
		if lo > len(indices) {
			lo = len(indices)
		}
		if hi > len(indices) {
			hi = len(indices)
		}
		chunk := indices[lo:hi]
		base := 0
		if len(chunk) > 0 {
			mx, mn := chunk[0], chunk[0]
			for _, v := range chunk {
				if v > mx {
					mx = v
				}
				if v < mn {
					mn = v
				}
			}
			if mx >= h.verts {
				base = mn
				if mx-base >= h.verts {
					panic(fmt.Sprintf("index range too wide in %s", h.name))
				}
			}
		}
		start := h.voff + base*h.stride
		half := halfByStride[h.stride]
		positions := make([]pt, h.verts)
		for i := range positions {
			positions[i] = pmPos(vbuf, start+i*h.stride, half)
		}
		var faces [][3]int
		add := func(a, b, c int) {
			a, b, c = a-base, b-base, c-base
			if a != b && b != c && a != c {
				faces = append(faces, [3]int{a, b, c})
			}
		}
		if h.prim == 3 {
			for i := 0; i+2 < len(chunk); i += 3 {
				add(chunk[i], chunk[i+1], chunk[i+2])
			}
		} else {
			for i := 0; i < len(chunk)-2; i++ {
				if i%2 == 0 {
					add(chunk[i], chunk[i+1], chunk[i+2])
				} else {
					add(chunk[i+1], chunk[i], chunk[i+2])
				}
			}
		}
		mesh.subsets = append(mesh.subsets, pmSubset{h.name, positions, faces, h.palette, start, h.stride})
	}
	return mesh, vbuf
}

func meshfmtLatin1(b []byte) string {
	r := make([]rune, len(b))
	for i, c := range b {
		r[i] = rune(c)
	}
	return string(r)
}

type pmPart struct {
	name   string
	values []float64 // 18 floats or nil
}

func pmCompositeParts(set []byte) []pmPart {
	var parts []pmPart
	low := make([]byte, len(set))
	for i, c := range set {
		if c >= 'A' && c <= 'Z' {
			c += 32
		}
		low[i] = c
	}
	pos := 0
	for {
		i := bytes.Index(low[pos:], []byte("lod0|"))
		if i < 0 {
			return parts
		}
		hit := pos + i
		e := bytes.IndexByte(set[hit:], 0)
		if e < 0 {
			panic("substring not found")
		}
		end := hit + e
		p := pmPart{name: meshfmtLatin1(set[hit+5 : end])}
		if end+73 <= len(set) {
			p.values = make([]float64, 18)
			for k := range p.values {
				p.values[k] = pmF32(set, end+1+4*k)
			}
		}
		parts = append(parts, p)
		pos = end + 1
	}
}

func pmPartIDs(vbuf []byte, s *pmSubset) []int {
	n := len(s.positions)
	if len(s.palette) == 1 {
		ids := make([]int, n)
		for i := range ids {
			ids[i] = s.palette[0]
		}
		return ids
	}
	allowed := map[int]bool{}
	for _, p := range s.palette {
		allowed[p] = true
	}
	var best []int
	bestN := 0
	distinct := func(ids []int) int {
		m := map[int]bool{}
		for _, v := range ids {
			m[v] = true
		}
		return len(m)
	}
	for off := 12; off < s.stride-3; off += 4 {
		ids := make([]int, 0, n)
		ok := true
		for i := 0; i < n; i++ {
			a := s.start + i*s.stride + off
			lo, hi := a, a+4
			if lo > len(vbuf) {
				lo = len(vbuf)
			}
			if hi > len(vbuf) {
				hi = len(vbuf)
			}
			b := vbuf[lo:hi]
			same := len(b) > 0
			for _, c := range b {
				if c != b[0] {
					same = false
				}
			}
			if !same || !allowed[int(b[0])] {
				ok = false
				break
			}
			ids = append(ids, int(b[0]))
		}
		if ok && len(ids) > 0 {
			if best == nil || distinct(ids) > bestN {
				best, bestN = ids, distinct(ids)
			}
		}
	}
	if best == nil {
		panic(fmt.Sprintf("no part id field in %s", s.name))
	}
	return best
}

// lod0Bounds is lod0_bounds: the LOD0 render mesh's box of an object, or ok false when there is no such mesh or it has no points.
func lod0Bounds(st *store, stem string) (lo, hi []float64, ok bool) {
	meshStem := strings.TrimSuffix(stem, "_Havok") + "_Mesh"
	if !st.has(meshStem + "_lod0_data.res") {
		return nil, nil, false
	}
	data, err := st.read(meshStem + "_lod0_data.res")
	if err != nil {
		panic(err)
	}
	mesh, vbuf := pmParse(data)
	var parts []pmPart
	setPath := meshStem + ".res"
	if mesh.typ == 2 && st.has(setPath) {
		sd, err := st.read(setPath)
		if err != nil {
			panic(err)
		}
		parts = pmCompositeParts(sd)
	}
	var pts []pt
	for si := range mesh.subsets {
		s := &mesh.subsets[si]
		if strings.Contains(strings.ToLower(s.name), "zonly") || len(s.faces) == 0 {
			continue
		}
		if mesh.typ == 2 && len(parts) > 0 {
			ids := pmPartIDs(vbuf, s)
			set := map[int]bool{}
			var pids []int
			for _, id := range ids {
				if !set[id] {
					set[id] = true
					pids = append(pids, id)
				}
			}
			sort.Ints(pids)
			for _, pid := range pids {
				var values []float64
				if pid < len(parts) {
					values = parts[pid].values
				}
				keep := map[int]bool{}
				var chunk []pt
				for _, tri := range s.faces {
					if ids[tri[0]] == pid && ids[tri[1]] == pid && ids[tri[2]] == pid {
						for _, v := range tri {
							if !keep[v] {
								keep[v] = true
								p := s.positions[v]
								if values != nil {
									lin, t := values[6:15], values[15:18]
									p = pt{p[0]*lin[0] + p[1]*lin[3] + p[2]*lin[6] + t[0],
										p[0]*lin[1] + p[1]*lin[4] + p[2]*lin[7] + t[1],
										p[0]*lin[2] + p[1]*lin[5] + p[2]*lin[8] + t[2]}
								}
								chunk = append(chunk, p)
							}
						}
					}
				}
				pts = append(pts, chunk...)
			}
		} else {
			pts = append(pts, s.positions...)
		}
	}
	if len(pts) == 0 {
		return nil, nil, false
	}
	lo, hi = pxAabb(pts)
	return lo, hi, true
}
