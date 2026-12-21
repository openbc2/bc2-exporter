package main

// `bc2export fpp --game <dir> --map arica --out <data root> [--weapon id,id] [--repo <older checkout, maintainers only>]`: the first-person
// weapon packs, straight from the game archives (port of scripts/build-fpp-weapon.js). Writes, per weapon,
//   <out>/common/fpp/<id>/{geometry.json,geometry.bin,poses.json,poses.bin}   (zoom-clip sets <id>_scoped:
//   <out>/common/fpp-optics/scoped/<base>/{poses.json,poses.bin}) and <out>/common/PROVENANCE-fpp-<id>.md.
// Inputs: the weapon archive (Dist/win32/async/weapon, else Package/async/weapon), the map's archives for ske01, the FP arms
// mesh, the Firing dbx (muzzle) and the knife / grenade / ... meshes, and the embedded weapons/*.json tables (--repo: optional dev override, the engine's copies).
// Game files are not compared with pinned sizes / hashes: another game build or language exports too.

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"bc2export/internal/dbx"
	"bc2export/internal/fbrb"
	"bc2export/internal/glb"
)

const fppCap = 8 * 1024 * 1024 // PACK_CAP_BYTES

type fppCtx struct {
	game  string
	store *store
	sk    *fppSkeleton
	mu    sync.Mutex // exportStem of the meshes step is run one stem at a time
	arms  []*fppSub
	armsE error
	armsO sync.Once
	orig  *origDraws // `--orig`: each pack also gets its original draws (origdraw.go)
}

// FppOrigDump is the `--orig` shader dump folder ("" = no original draws).
var FppOrigDump string

func (c *fppCtx) withOrig(mapName string) error {
	if FppOrigDump == "" {
		return nil
	}
	o, err := newOrigDraws(c.game, mapName, FppOrigDump, c.store)
	c.orig = o
	return err
}

func newFppCtx(game, mapName string) (*fppCtx, error) {
	m, err := loadMap(game, mapName)
	if err != nil {
		return nil, err
	}
	s, err := openStore(game, os.TempDir(), m)
	if err != nil {
		return nil, err
	}
	sk, err := fppLoadSkeleton(s)
	if err != nil {
		return nil, err
	}
	return &fppCtx{game: game, store: s, sk: sk}, nil
}

func (c *fppCtx) armGeometry() ([]*fppSub, error) {
	c.armsO.Do(func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		data, err := fppGlbOf(c.store, fppArmStem)
		if err != nil {
			c.armsE = err
			return
		}
		c.arms, c.armsE = fppGlbGeometry(data, "arms", c.sk, fppArmTriangles, fppArmSubsets, false)
		fppSetStem(c.arms, fppArmStem)
	})
	return c.arms, c.armsE
}

// ---- weapon archive

func fppArchivePath(game, name string) (string, error) {
	for _, d := range []string{"Dist/win32/async/weapon", "Package/async/weapon"} {
		p := filepath.Join(game, filepath.FromSlash(d), name)
		if _, err := os.Stat(p); err == nil {
			return p, nil
		}
	}
	return "", fmt.Errorf("archive %s not found in Dist/win32/async/weapon or Package/async/weapon", name)
}

func sha256Of(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }

type fppResource struct {
	name   string
	bytes  int
	sha256 string
	data   []byte
}

type fppBuilt struct {
	files    map[string][]byte // geometry.json ... below the pack folder
	order    []string
	prov     string
	resNames []string
	pack     []*fppPack
	subs     []*fppSub
	archive  string
	// the weapon archive as read (PROVENANCE)
	archiveBytes int
	archiveSha   string
	payloadTotal uint32
	notes        []string
}

func fppClipNames(w *fppSpec) []string {
	var out []string
	for _, c := range w.Clips {
		dir := w.ClipDir
		if len(c) > 2 {
			dir = c[2]
		}
		out = append(out, dir+c[1]+".res")
	}
	return out
}

// buildFpp bakes one weapon; it never panics.
func (c *fppCtx) buildFpp(w *fppSpec) (res *fppBuilt, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("%s: %v", w.ID, r)
		}
	}()
	path, err := fppArchivePath(c.game, w.archiveName())
	if err != nil {
		return nil, err
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	arc, err := fbrb.Open(path)
	if err != nil {
		return nil, err
	}
	if !arc.Compressed {
		return nil, fmt.Errorf("%s: archive %s is not compressed", w.ID, w.archiveName())
	}
	pl, err := arc.OpenPayload()
	if err != nil {
		return nil, err
	}
	defer pl.Close()
	byName := map[string]*fbrb.Entry{}
	plOf := map[*fbrb.Entry]*fbrb.Payload{}
	for i := range arc.Entries {
		e := &arc.Entries[i]
		if e.Live() {
			if _, ok := byName[strings.ToLower(e.Name)]; !ok {
				byName[strings.ToLower(e.Name)] = e
				plOf[e] = pl
			}
		}
	}
	// meshArchive: a weapon whose mesh sits in the Package copy of the archive (G3: the Dist archive has the clips only); entries the main archive lacks are read from there
	if w.MeshArchive != "" {
		marcPath := filepath.Join(c.game, "Package", "async", "weapon", w.MeshArchive)
		if strings.Contains(w.MeshArchive, "/") { // a path below Dist/win32 (Thompson: levels/mp_common/level-00.fbrb holds the mesh, the weapon archive only the clips)
			marcPath = filepath.Join(c.game, "Dist", "win32", filepath.FromSlash(w.MeshArchive))
		}
		marc, err := fbrb.Open(marcPath)
		if err != nil {
			return nil, err
		}
		// through the shared pool: the level archive (560 MB inflated) is read once per process, not once per weapon and worker
		mpl, err := pool.get(marc)
		if err != nil {
			return nil, err
		}
		for i := range marc.Entries {
			e := &marc.Entries[i]
			if e.Live() {
				if _, ok := byName[strings.ToLower(e.Name)]; !ok {
					byName[strings.ToLower(e.Name)] = e
					plOf[e] = mpl
				}
			}
		}
	}
	clipNames := fppClipNames(w)
	wanted := append([]string{}, clipNames...)
	var meshes []fppMeshRef
	if w.Mesh != nil {
		meshes = append(meshes, *w.Mesh)
	}
	meshes = append(meshes, w.ExtraMeshes...)
	for _, m := range meshes {
		wanted = append(wanted, m.Set, m.Data)
	}
	blobs := map[string][]byte{}
	built := &fppBuilt{archive: w.archiveName(), resNames: wanted, archiveBytes: len(raw), archiveSha: sha256Of(raw), payloadTotal: arc.PayloadTotal}
	for _, n := range wanted {
		e := byName[strings.ToLower(n)]
		if e == nil {
			return nil, fmt.Errorf("%s: resource %s is not in %s", w.ID, n, w.archiveName())
		}
		b, err := plOf[e].Read(e)
		if err != nil {
			return nil, err
		}
		blobs[n] = b
	}
	sk := c.sk
	// clips
	var clips []*fppClip
	var keys []string
	for i, n := range clipNames {
		clips = append(clips, fppParseClip(n, blobs[n], false, sk))
		keys = append(keys, w.Clips[i][0])
	}
	for _, jc := range w.JSONClips {
		stem := strings.TrimSuffix(strings.TrimPrefix(jc.Path, "$EXPORT/anim/"), ".json") + ".res"
		e := c.store.info(stem)
		if e == nil {
			return nil, fmt.Errorf("%s: clip %s not in the archives", w.ID, stem)
		}
		b, err := c.store.read(stem)
		if err != nil {
			return nil, err
		}
		clips = append(clips, fppParseClip(e.Name, b, true, sk))
		keys = append(keys, jc.Key)
	}
	// identity channels must equal the bind (gate of the Python)
	for _, cl := range clips {
		for bi := range sk.bones {
			b := &sk.bones[bi]
			tr := cl.tracks[b.name]
			if tr == nil {
				continue
			}
			bind := [3][]float64{b.pos[:], b.ori[:], b.ss[:]}
			for ch, cu := range tr {
				if cu == nil || !cu.ident {
					continue
				}
				d := 0.0
				for k, x := range bind[ch] {
					d = max(d, math.Abs(x-fppIdent[ch][k]))
				}
				if ch == 1 {
					d2 := 0.0
					for k, x := range bind[ch] {
						d2 = max(d2, math.Abs(x+fppIdent[ch][k]))
					}
					d = min(d, d2)
				}
				if d > 1e-6 {
					return nil, fmt.Errorf("%s: identity semantics would change the output (%s %s)", w.ID, cl.name, b.name)
				}
			}
		}
	}
	// the key decides the rate (Fire clips at 60 Hz)
	for i, cl := range clips {
		built.pack = append(built.pack, fppBake(cl, keys[i], sk, w.MaxFrames))
	}
	// muzzle
	var muzzle map[string]any
	if fd := w.firingDbx(); fd != "" {
		muzzle, err = c.muzzleOf(fd, w)
		if err != nil {
			return nil, err
		}
	}
	if w.firingDbx() != "" && muzzle == nil && !w.Gadget && !w.ClipsOnly {
		return nil, fmt.Errorf("%s: no FireEffects1p muzzle flash in %s", w.ID, w.firingDbx())
	}
	if muzzle != nil {
		fb := sk.bones[sk.byName["jntWpn_Flash"]].parent
		if sk.bones[fb].name != "jntWpn_1" {
			return nil, fmt.Errorf("%s: flash joint parent is %s", w.ID, sk.bones[fb].name)
		}
	}
	if w.ClipsOnly {
		files := fppEncodePoses(w, built.pack, sk)
		built.setFiles(files, []string{"poses.json", "poses.bin"})
		built.prov = fppProvenance(w, built, blobs, nil)
		return built, nil
	}
	// geometry
	arms, err := c.armGeometry()
	if err != nil {
		return nil, err
	}
	var wsubs []*fppSub
	if w.MeshGlb != nil {
		c.mu.Lock()
		data, err := fppGlbOf(c.store, w.glbStem())
		c.mu.Unlock()
		if err != nil {
			return nil, err
		}
		wsubs, err = fppGlbGeometry(data, "weapon", sk, w.ExpectWeapon.TotalTriangles, w.ExpectWeapon.Subsets, w.MultiBoneWeapon)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", w.ID, err)
		}
		fppSetStem(wsubs, w.glbStem())
	} else {
		for _, m := range meshes {
			subs, err := fppMeshGeometry(blobs[m.Set], blobs[m.Data], sk)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", w.ID, err)
			}
			fppSetStem(subs, strings.TrimSuffix(m.Set, ".res"))
			wsubs = append(wsubs, subs...)
		}
		n := 0
		for _, s := range wsubs {
			n += s.tris()
		}
		if w.ExpectWeapon != nil && (len(wsubs) != w.ExpectWeapon.Subsets || n != w.ExpectWeapon.TotalTriangles) {
			fmt.Printf("  warning: %s: weapon geometry %d subsets / %d triangles (the table expects %d / %d)\n", w.ID, len(wsubs), n, w.ExpectWeapon.Subsets, w.ExpectWeapon.TotalTriangles)
		}
	}
	built.subs = append(append([]*fppSub{}, arms...), wsubs...)
	if err := c.fppGates(w, built, clips, keys); err != nil {
		return nil, err
	}
	files := fppEncodeGeometry(w, built.subs, sk, muzzle)
	for k, v := range fppEncodePoses(w, built.pack, sk) {
		files[k] = v
	}
	total := 0
	for _, v := range files {
		total += len(v)
	}
	if total > fppCap {
		return nil, fmt.Errorf("%s: pack is %d bytes, cap %d", w.ID, total, fppCap)
	}
	built.setFiles(files, []string{"geometry.json", "geometry.bin", "poses.json", "poses.bin"})
	built.prov = fppProvenance(w, built, blobs, muzzle)
	return built, nil
}

func (b *fppBuilt) setFiles(files map[string][]byte, order []string) {
	b.files, b.order = files, order
}

// muzzleOf reads FireEffects1p of the Firing dbx: the offset of the muzzle-flash effect, in the flash joint's parent space.
func (c *fppCtx) muzzleOf(name string, w *fppSpec) (map[string]any, error) {
	e := c.store.info(name)
	if e == nil {
		return nil, fmt.Errorf("%s: dbx %s not in the archives", w.ID, name)
	}
	data, err := c.store.read(name)
	if err != nil {
		return nil, err
	}
	root, err := dbx.Parse(data)
	if err != nil {
		return nil, fmt.Errorf("%s: dbx %s: %v", w.ID, name, err)
	}
	doc := &jdoc{}
	if err := json.Unmarshal(dbx.AppendJSON(nil, root, e.Name, e.Archive), doc); err != nil {
		return nil, err
	}
	var find func(n *jnode) *jnode
	find = func(n *jnode) *jnode {
		if n.Tag == "array" && n.Attrs["name"] == "FireEffects1p" {
			return n
		}
		for _, ch := range n.Children {
			if r := find(ch); r != nil {
				return r
			}
		}
		return nil
	}
	var arr *jnode
	for _, n := range doc.Tree {
		if arr = find(n); arr != nil {
			break
		}
	}
	if arr == nil {
		return nil, nil // a gadget has no FireEffects1p: no muzzle
	}
	named := func(n *jnode, field string) *jnode {
		for _, x := range n.Children {
			if x.Attrs["name"] == field {
				return x
			}
		}
		return nil
	}
	for _, ch := range arr.Children {
		ef := named(ch, "Effect")
		if ef == nil {
			return nil, fmt.Errorf("%s: FireEffects1p entry without Effect", w.ID)
		}
		ref := ef.Attrs["ref"]
		if !strings.Contains(ref, "muzzleflashes") {
			continue
		}
		off := named(ch, "Offset")
		if off == nil || len(off.BeHex) < 24 {
			return nil, fmt.Errorf("%s: muzzle Offset missing", w.ID)
		}
		raw, _ := hex.DecodeString(off.BeHex[:24])
		offs := make([]float64, 3)
		for i := range offs {
			offs[i] = float64(math.Float32frombits(binary.BigEndian.Uint32(raw[4*i:])))
		}
		parts := strings.Split(ref, "/")
		return map[string]any{"parent": "jntWpn_1", "offset": offs, "effect": parts[len(parts)-2],
			"source": fppBase(name) + ".json FireEffects1p[muzzle].Offset"}, nil
	}
	return nil, nil
}

// fppGates: the cheap gates of the Python (inverse bind of the skeleton, finite geometry, joints in range).
func (c *fppCtx) fppGates(w *fppSpec, b *fppBuilt, clips []*fppClip, keys []string) error {
	for _, s := range b.subs {
		n := len(s.pos) / 3
		if len(s.nrm) != 3*n || len(s.joints) != 4*n || len(s.weights) != 4*n {
			return fmt.Errorf("%s: subset %s array lengths", w.ID, s.name)
		}
		for _, i := range s.idx {
			if int(i) >= n {
				return fmt.Errorf("%s: subset %s index out of range", w.ID, s.name)
			}
		}
		for _, j := range s.joints {
			if int(j) >= len(c.sk.bones) {
				return fmt.Errorf("%s: subset %s joint out of range", w.ID, s.name)
			}
		}
		for _, v := range s.pos {
			if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) {
				return fmt.Errorf("%s: subset %s non-finite position", w.ID, s.name)
			}
		}
	}
	return nil
}

// ---- encoding (json.dumps(indent=2, sort_keys=True) + "\n", binary arrays 4-aligned)

type fppBin struct{ b []byte }

func (f *fppBin) align() {
	for len(f.b)%4 != 0 {
		f.b = append(f.b, 0)
	}
}

func (f *fppBin) arr(code string, width, comps, nvals int, put func(i int)) map[string]any {
	f.align()
	off := len(f.b)
	for i := 0; i < nvals; i++ {
		put(i)
	}
	return map[string]any{"byteOffset": off, "byteLength": nvals * width, "componentType": code, "components": comps, "count": nvals / comps}
}

func (f *fppBin) f32(v []float32, comps int) map[string]any {
	return f.arr("f", 4, comps, len(v), func(i int) { f.b = binary.LittleEndian.AppendUint32(f.b, math.Float32bits(v[i])) })
}

func fppFloats32(v []float32) []float32 { return v }

func fppEncodeGeometry(w *fppSpec, subs []*fppSub, sk *fppSkeleton, muzzle map[string]any) map[string][]byte {
	bin := &fppBin{}
	var subsets []any
	for _, s := range subs {
		m := map[string]any{"source": s.source, "name": s.name, "shader_reference": s.shader}
		m["positions"] = bin.f32(s.pos, 3)
		m["normals"] = bin.f32(s.nrm, 3)
		uvs := map[string]any{}
		for i, k := range s.uvNames {
			uvs[k] = bin.f32(s.uvs[i], 2)
		}
		m["uvs"] = uvs
		m["joints"] = bin.arr("H", 2, 4, len(s.joints), func(i int) { bin.b = binary.LittleEndian.AppendUint16(bin.b, s.joints[i]) })
		m["weights"] = bin.arr("B", 1, 4, len(s.weights), func(i int) { bin.b = append(bin.b, s.weights[i]) })
		m["indices"] = bin.arr("I", 4, 1, len(s.idx), func(i int) { bin.b = binary.LittleEndian.AppendUint32(bin.b, s.idx[i]) })
		subsets = append(subsets, m)
	}
	var bones []any
	for _, b := range sk.bones {
		bones = append(bones, map[string]any{"name": b.name, "parent": b.parent,
			"bind": map[string]any{"flags": b.flags, "position": b.pos[:], "orientation": b.ori[:], "scale_shear": b.ss[:]}, "inverse_bind_column_major": b.inv[:]})
	}
	geo := map[string]any{"format": "t02b-offline-skin-1", "binary": "geometry.bin", "endianness": "little",
		"space":        "Original ske01 model coordinates; Y up. Column-vector T R S; no camera conversion.",
		"skinning":     "sum(byteWeight/255 * animatedWorld[joint] * inverseBind[joint] * position)",
		"normals":      "Bind normals only; texture/material closure not validated.",
		"uv_semantics": "Arm TEXCOORD names preserved; weapon source offsets retained without guessing material assignments (uv array order = vertex layout order).",
		"bones":        bones, "subsets": subsets}
	if muzzle != nil {
		geo["muzzle"] = muzzle
	}
	return map[string][]byte{"geometry.json": fppJSON(geo), "geometry.bin": bin.b}
}

func fppEncodePoses(w *fppSpec, packs []*fppPack, sk *fppSkeleton) map[string][]byte {
	bin := &fppBin{}
	var cm []any
	for _, p := range packs {
		ts := make([]any, len(p.times))
		for i, t := range p.times {
			ts[i] = t
		}
		cm = append(cm, map[string]any{"name": p.name, "duration": p.duration, "times": ts, "poses": bin.f32(p.values, 1), "frames": len(p.times)})
	}
	pm := map[string]any{"format": "t02b-offline-poses-3", "binary": "poses.bin", "endianness": "little", "bones": len(sk.bones), "weapon": w.ID,
		"layout":         "frame-major, skeleton-order, px py pz qx qy qz qw float32; quaternions normalized with hemisphere continuity",
		"sampling":       fmt.Sprintf("30 Hz (60 Hz for clips whose key contains Fire) plus exact serialized endpoint; clips no longer than one step get only start/end; <= %d frames/clip", w.MaxFrames),
		"channel_policy": "Absent track: bind; DaIdentity: mathematical identity. Equivalent to bind fallback within 1e-6 on every identity channel of these exact inputs.",
		"scale_shear":    "Identity in sampled poses; maximum omitted component checked <1e-6; original bind scale/shear retained in geometry metadata.",
		"purpose":        "Cosmetic offline presentation only; not a gameplay timer or native playback equivalence claim", "clips": cm}
	return map[string][]byte{"poses.json": fppJSON(pm), "poses.bin": bin.b}
}

// fppJSON is json.dumps(v, indent=2, sort_keys=True, allow_nan=False) + "\n" (ensure_ascii).
func fppJSON(v any) []byte {
	var b []byte
	b = fppJSONValue(b, v, 0)
	return append(b, '\n')
}

func fppJSONStr(b []byte, s string) []byte {
	b = append(b, '"')
	for _, r := range s {
		switch {
		case r == '"':
			b = append(b, `\"`...)
		case r == '\\':
			b = append(b, `\\`...)
		case r == '\n':
			b = append(b, `\n`...)
		case r == '\r':
			b = append(b, `\r`...)
		case r == '\t':
			b = append(b, `\t`...)
		case r < 0x20 || r > 0x7e:
			if r > 0xffff {
				r -= 0x10000
				b = append(b, fmt.Sprintf(`\u%04x\u%04x`, 0xd800+(r>>10), 0xdc00+(r&0x3ff))...)
			} else {
				b = append(b, fmt.Sprintf(`\u%04x`, r)...)
			}
		default:
			b = append(b, byte(r))
		}
	}
	return append(b, '"')
}

func fppJSONList(b []byte, n, depth int, item func(b []byte, i int) []byte) []byte {
	if n == 0 {
		return append(b, "[]"...)
	}
	pad := strings.Repeat("  ", depth+1)
	b = append(b, "[\n"...)
	for i := 0; i < n; i++ {
		if i > 0 {
			b = append(b, ",\n"...)
		}
		b = append(b, pad...)
		b = item(b, i)
	}
	b = append(b, '\n')
	b = append(b, strings.Repeat("  ", depth)...)
	return append(b, ']')
}

func fppJSONValue(b []byte, v any, depth int) []byte {
	switch x := v.(type) {
	case nil:
		return append(b, "null"...)
	case bool:
		if x {
			return append(b, "true"...)
		}
		return append(b, "false"...)
	case int:
		return fmt.Appendf(b, "%d", x)
	case int64:
		return fmt.Appendf(b, "%d", x)
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) {
			panic("non-finite float")
		}
		return append(b, glb.PyFloat(x)...)
	case string:
		return fppJSONStr(b, x)
	case []float64:
		return fppJSONList(b, len(x), depth, func(b []byte, i int) []byte { return fppJSONValue(b, x[i], depth+1) })
	case []any:
		return fppJSONList(b, len(x), depth, func(b []byte, i int) []byte { return fppJSONValue(b, x[i], depth+1) })
	case map[string]any:
		if len(x) == 0 {
			return append(b, "{}"...)
		}
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		pad := strings.Repeat("  ", depth+1)
		b = append(b, "{\n"...)
		for i, k := range keys {
			if i > 0 {
				b = append(b, ",\n"...)
			}
			b = append(b, pad...)
			b = fppJSONStr(b, k)
			b = append(b, ": "...)
			b = fppJSONValue(b, x[k], depth+1)
		}
		b = append(b, '\n')
		b = append(b, strings.Repeat("  ", depth)...)
		return append(b, '}')
	}
	panic(fmt.Sprintf("fppJSON: cannot encode %T", v))
}

// ---- PROVENANCE

func fppProvenance(w *fppSpec, b *fppBuilt, blobs map[string][]byte, muzzle map[string]any) string {
	var sb strings.Builder
	title := fmt.Sprintf("fpp-%s provenance (W5a)", w.ID)
	if w.ClipsOnly {
		title = fmt.Sprintf("fpp-optic zoom clips of %s provenance (B3)", fppBaseID(w.ID))
	}
	fmt.Fprintf(&sb, "# %s\n\nDerived. Regenerate: `bc2export fpp --weapon %s` (bc2-exporter). Presentation only, never a gameplay timer.\n", title, w.ID)
	fmt.Fprintf(&sb, " The archive is read in memory; no raw original resource is written anywhere.\n\n")
	fmt.Fprintf(&sb, "## Inputs (read-only; size and sha256 measured in this run, not compared with a pin)\nGame archive `%s` (%d bytes, sha256 `%s`, payload %d bytes uncompressed); skeleton Characters/Skeletons/ske01.res", w.archiveName(), b.archiveBytes, b.archiveSha, b.payloadTotal)
	if !w.ClipsOnly {
		fmt.Fprintf(&sb, "; arms mesh %s", fppArmStem)
		if w.MeshGlb != nil {
			fmt.Fprintf(&sb, "; weapon mesh %s", w.glbStem())
		}
		if d := w.firingDbx(); d != "" {
			fmt.Fprintf(&sb, "; muzzle dbx %s", d)
		}
	}
	sb.WriteString("\n\nResources inside the archive (streamed in memory, not copied):\n| entry | bytes | sha256 |\n|---|---|---|\n")
	for _, n := range b.resNames {
		fmt.Fprintf(&sb, "| %s | %d | `%s` |\n", n, len(blobs[n]), sha256Of(blobs[n]))
	}
	fmt.Fprintf(&sb, "\n## Outputs (data/%s/)\n| file | bytes | sha256 |\n|---|---|---|\n", w.outDir())
	total := 0
	for _, n := range b.order {
		fmt.Fprintf(&sb, "| %s | %d | `%s` |\n", n, len(b.files[n]), sha256Of(b.files[n]))
		total += len(b.files[n])
	}
	fmt.Fprintf(&sb, "\nTotal %d bytes (cap %d).\n\n## Clips\n| client key | archive resource | duration s | frames | Hz |\n|---|---|---|---|---|\n", total, fppCap)
	for _, p := range b.pack {
		fmt.Fprintf(&sb, "| %s | %s | %.6f | %d | %d |\n", p.key, fppBase(p.name), p.duration, len(p.times), int(fppRate(p.key)))
	}
	if !w.ClipsOnly {
		v, t := 0, 0
		for _, s := range b.subs {
			v += len(s.pos) / 3
			t += s.tris()
		}
		fmt.Fprintf(&sb, "\n## Subsets (%d vertices, %d triangles; ZOnly pass excluded)\n| source | subset | shader reference | vertices | triangles | uv arrays |\n|---|---|---|---|---|---|\n", v, t)
		for _, s := range b.subs {
			names := append([]string{}, s.uvNames...)
			sort.Strings(names)
			fmt.Fprintf(&sb, "| %s | %s | `%s` | %d | %d | %s |\n", s.source, s.name, s.shader, len(s.pos)/3, s.tris(), strings.Join(names, ", "))
		}
	}
	return sb.String()
}

// ---- run

func runFpp(game, mapName, out, repo, only string, workers int) error {
	start := time.Now()
	specs, _, err := loadFppSpecs(repo)
	if err != nil {
		return err
	}
	def, err := fppDefaultIDs(repo, specs)
	if err != nil {
		return err
	}
	ids, err := fppSelect(specs, def, only)
	if err != nil {
		return err
	}
	c, err := newFppCtx(game, mapName)
	if err == nil {
		err = c.withOrig(mapName)
	}
	if err != nil {
		return err
	}
	fmt.Printf("fpp: archives open in %.1fs\n", time.Since(start).Seconds())
	if workers <= 0 {
		workers = min(4, runtime.NumCPU())
	}
	type result struct {
		err error
		dur time.Duration
		n   int
	}
	results := make([]result, len(ids))
	var wg sync.WaitGroup
	var mu sync.Mutex
	next := 0
	for k := 0; k < workers; k++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				mu.Lock()
				i := next
				next++
				mu.Unlock()
				if i >= len(ids) {
					return
				}
				w := specs[ids[i]]
				t0 := time.Now()
				b, err := c.buildFpp(w)
				if err == nil {
					dir := filepath.Join(out, filepath.FromSlash(w.outDir()))
					err = os.MkdirAll(dir, 0o755)
					for _, n := range b.order {
						if err == nil {
							err = os.WriteFile(filepath.Join(dir, n), b.files[n], 0o644)
							results[i].n += len(b.files[n])
						}
					}
					if err == nil {
						err = os.WriteFile(filepath.Join(out, "common", w.provName()), []byte(b.prov), 0o644)
					}
					if err == nil && c.orig != nil && len(b.subs) > 0 {
						var drawn, total int
						drawn, total, err = c.orig.writePack(dir, b.subs)
						fmt.Printf("fpp %-28s orig draws %d of %d subsets\n", w.ID, drawn, total)
					}
				}
				results[i].err, results[i].dur = err, time.Since(t0)
				if err != nil {
					fmt.Printf("fpp %-28s FAILED %v\n", w.ID, err)
				} else {
					fmt.Printf("fpp %-28s %9d bytes  %.2fs\n", w.ID, results[i].n, results[i].dur.Seconds())
				}
			}
		}()
	}
	wg.Wait()
	failed := 0
	for _, r := range results {
		if r.err != nil {
			failed++
		}
	}
	fmt.Printf("fpp: %d weapons, %d failed, %.1fs\n", len(ids), failed, time.Since(start).Seconds())
	if s := c.orig.TexSummary(); s != "" {
		fmt.Println(s)
	}
	if failed > 0 {
		return fmt.Errorf("%d weapons failed", failed)
	}
	return nil
}
