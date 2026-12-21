package main

// Partial and full export modes.
//
// full (--full): step 1 copies every winning archive entry to raw/ and later steps read their inputs from raw/ (as the Python
// export did). partial (default): step 1 writes only the raw files something outside the exporter reads (rawKept), and later
// steps read straight from the archives through the payload pool below. The step outputs are the same in both modes.

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"

	"bc2export/internal/fbrb"
	"bc2export/internal/havok"
)

// fullMode is set by --full (see main).
var fullMode bool

type poolEnt struct {
	once sync.Once
	pl   *fbrb.Payload
	err  error
	size int64              // bytes of the payload inflated into memory (0: stored, or read from its inflated file)
	used uint64             // the pool's clock at the last read
	read map[[2]uint32]bool // entries read through entry (offset, size): copied into kept when the payload is dropped
}

// keptKey names an entry copied out of a dropped payload: archive path, offset, size.
type keptKey struct {
	path      string
	off, size uint32
}

// payloadPool opens the payload of an archive once per process and shares it. A stored archive is read per entry. A compressed one
// is inflated on its first read: into a file of the run's inflate folder when the player gives one (openInflated: written once per
// run, read per entry by every step), else into memory. The payloads in memory add up to at most poolBudget bytes: past it the
// payload read longest ago is dropped (a caller still reading one keeps it alive until it is done). The entries that were read from
// a dropped payload stay as copies (kept, at most keptBudget bytes, the oldest copies go first), so that a step reading the same
// partitions again (a walk over many levels that share the common archives) does not inflate the archive again; any other entry
// inflates it again. Shared by every step of `all`.
type payloadPool struct {
	mu        sync.Mutex
	m         map[string]*poolEnt
	clock     uint64
	held      int64 // bytes of the payloads in memory
	kept      map[keptKey][]byte
	keptOrder []keptKey // insertion order of kept
	keptHeld  int64
}

// poolBudget: the inflated payloads the pool keeps in memory. A level's own archives with levels/mp_common (the largest, 560 MB)
// fit, as do Arica's (850 MB in all); less makes the Arica steps inflate the same archives again and again. keptBudget: the copies of
// read entries; the steps read a small part of the archives (the dbx partitions).
const (
	poolBudget = 1 << 30
	keptBudget = 256 << 20
)

var pool = &payloadPool{m: map[string]*poolEnt{}, kept: map[keptKey][]byte{}}

func (p *payloadPool) get(a *fbrb.Archive) (*fbrb.Payload, error) {
	p.mu.Lock()
	e := p.m[a.Path]
	if e == nil {
		e = &poolEnt{read: map[[2]uint32]bool{}}
		p.m[a.Path] = e
	}
	p.clock++
	e.used = p.clock
	p.mu.Unlock()
	e.once.Do(func() {
		if a.Compressed {
			if pl, ok := openInflated(a); ok {
				e.pl = pl
				return
			}
		}
		e.pl, e.err = a.OpenPayload()
		if e.err == nil && a.Compressed {
			p.mu.Lock()
			e.size = int64(a.PayloadTotal)
			p.held += e.size
			p.trim(e)
			p.mu.Unlock()
		}
	})
	return e.pl, e.err
}

// trim drops the payloads read longest ago until the pool holds at most poolBudget bytes; keep (the one just inflated) stays.
// The entries read from a dropped payload are copied into kept. Called with p.mu held.
func (p *payloadPool) trim(keep *poolEnt) {
	for p.held > poolBudget {
		var oldPath string
		var old *poolEnt
		for path, e := range p.m {
			if e == keep || e.size == 0 {
				continue
			}
			if old == nil || e.used < old.used {
				oldPath, old = path, e
			}
		}
		if old == nil {
			return
		}
		delete(p.m, oldPath)
		p.held -= old.size
		for r := range old.read {
			k := keptKey{oldPath, r[0], r[1]}
			if _, ok := p.kept[k]; ok {
				continue
			}
			b, err := old.pl.Read(&fbrb.Entry{Offset: r[0], Size: r[1]})
			if err != nil {
				continue
			}
			p.kept[k] = append([]byte(nil), b...)
			p.keptOrder = append(p.keptOrder, k)
			p.keptHeld += int64(r[1])
		}
		for p.keptHeld > keptBudget && len(p.keptOrder) > 0 {
			k := p.keptOrder[0]
			p.keptOrder = p.keptOrder[1:]
			p.keptHeld -= int64(len(p.kept[k]))
			delete(p.kept, k)
		}
	}
}

// entry returns the bytes of an entry; they may alias the pool's memory: do not modify them.
func (p *payloadPool) entry(a *fbrb.Archive, e *fbrb.Entry) ([]byte, error) {
	if !a.Compressed {
		pl, err := p.get(a)
		if err != nil {
			return nil, err
		}
		return pl.Read(e)
	}
	k := keptKey{a.Path, e.Offset, e.Size}
	p.mu.Lock()
	b, ok := p.kept[k]
	p.mu.Unlock()
	if ok {
		return b, nil
	}
	pl, err := p.get(a)
	if err != nil {
		return nil, err
	}
	b, err = pl.Read(e)
	if err != nil {
		return nil, err
	}
	p.mu.Lock()
	if ent := p.m[a.Path]; ent != nil && ent.pl == pl && ent.size > 0 {
		ent.read[[2]uint32{e.Offset, e.Size}] = true
	}
	p.mu.Unlock()
	return b, nil
}

// read returns a private copy of the entry (callers may modify it, as they could with a file read from raw/).
func (p *payloadPool) read(a *fbrb.Archive, e *fbrb.Entry) ([]byte, error) {
	b, err := p.entry(a, e)
	if err != nil {
		return nil, err
	}
	return append([]byte(nil), b...), nil
}

// inflateDirEnv names the folder the player gives its steps for the inflated payloads of the run (player.go creates and deletes it).
const inflateDirEnv = "BC2EXPORT_INFLATE_DIR"

// inflateBudget: the inflated payload files of a run add up to at most this many bytes (the archives of Arica, MP_006 and the weapon
// maps fit); past it a step inflates into memory.
const inflateBudget = 3 << 30

var inflateDir = os.Getenv(inflateDirEnv)

// openInflated is the payload of a compressed archive read from its inflated file in the run's inflate folder, written now when no
// step of the run wrote it yet. ok = false: no folder, the budget is spent, or the file could not be written (the caller inflates
// into memory, which also reports a damaged archive).
func openInflated(a *fbrb.Archive) (*fbrb.Payload, bool) {
	if inflateDir == "" {
		return nil, false
	}
	st, err := os.Stat(a.Path)
	if err != nil {
		return nil, false
	}
	key := sha256.Sum256([]byte(fmt.Sprintf("%s|%d|%d", strings.ToLower(a.Path), st.Size(), st.ModTime().UnixNano())))
	path := filepath.Join(inflateDir, hex.EncodeToString(key[:12])+".bin")
	if _, err := os.Stat(path); err != nil {
		if inflatedBytes()+int64(a.PayloadTotal) > inflateBudget {
			return nil, false
		}
		if !writeInflated(a, path) {
			return nil, false
		}
	}
	pl, err := a.OpenInflated(path)
	if err != nil {
		return nil, false
	}
	return pl, true
}

// writeInflated inflates a into path through a scratch file; a step that loses the race to another one uses the other's file.
func writeInflated(a *fbrb.Archive, path string) bool {
	tmp, err := os.CreateTemp(inflateDir, "part-*")
	if err != nil {
		return false
	}
	err = a.InflateTo(tmp)
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(tmp.Name())
		return false
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		os.Remove(tmp.Name())
		_, err = os.Stat(path)
		return err == nil
	}
	return true
}

// inflatedBytes is the size of the files in the inflate folder (finished and being written).
func inflatedBytes() int64 {
	ents, err := os.ReadDir(inflateDir)
	if err != nil {
		return 0
	}
	var n int64
	for _, e := range ents {
		if info, err := e.Info(); err == nil {
			n += info.Size()
		}
	}
	return n
}

var aimAnim = regexp.MustCompile(`^animations/weapons/handheld/[^/]+/3p/poses_.*aim_generatedaimanimation\.res$`)

// rawKept says whether partial mode writes this winning entry to raw/: the files that readers outside the exporter open
// (docs/reports/export-consumers-2026-11-21.md, raw section), derived by rule so that every map gets its own set:
//   - HavokPhysicsData resources anywhere (Objects/, Terrains/, Vegetation/ ...; the report's Havok packfiles; RagdollResource is not read outside) (the payload contains the packfile magic, as physics.go finds it);
//   - the terrain's <terrain>.Visual.res and MaskTileAtlas.res;
//   - the level's Dx9 and Dx11 shader databases (Dx10 has no outside reader);
//   - the 3P aim pose animations of the handheld weapons and Characters/Animations/3P/.
func rawKept(m *mapDef, name, typ string, data []byte) bool {
	n := strings.ToLower(strings.ReplaceAll(name, "\\", "/"))
	if typ == "HavokPhysicsData" && bytes.Contains(data, []byte(havok.Magic)) {
		return true
	}
	t := "terrains/" + strings.ToLower(m.Terrain) + "/"
	if strings.HasPrefix(n, t) && (strings.HasSuffix(n, ".visual.res") || strings.HasSuffix(n, "masktileatlas.res")) {
		return true
	}
	sh := "levels/" + strings.ToLower(m.Level) + "/shaders/"
	if n == sh+"dx11_single.res" || n == sh+"dx9_single.res" {
		return true
	}
	if aimAnim.MatchString(n) || strings.HasPrefix(n, "characters/animations/3p/") {
		return true
	}
	return false
}
