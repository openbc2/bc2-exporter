package main

// Incremental player runs. After a step succeeds, player writes its stamp to <out>/.bc2export/steps/<id>.json: the step's key
// (a hash of its code fingerprint, its command line, its inputs and the keys of the steps it needs) and the wall-clock window it
// ran in. The next run computes every key again and skips a step whose stamp has the same key and whose files are still there;
// a step whose key changed runs, and so does every step that needs it (its key holds theirs).
//
//   code    stepcode_gen.go (go generate; internal/stepcode): the steps's subcommand (and audio packs) as reached from its
//           roots, plus the core every step runs, plus the Go version the program was built with
//   inputs  the game folder's Dist and Package (every file: path, size, modification time; one fingerprint for every step that reads the game),
//           the --repo weapon tables (fpp / anim3p), the bot-bake program
//   files   <out>/.bc2export/files.json lists the files of both data sets after the run (size, modification time) with the steps
//           whose run window holds the modification time (with 6 steps at once a file may name several). A listed file that is
//           gone or was changed outside the steps that wrote it makes those steps run again, with the steps that need them.
//
// Working files: the export trees fe/<map> and set B's _work folder are deleted after a full run (playertrim.go); their steps
// (scratch steps) keep their stamp, marked trimmed, and run again only when a step that reads them runs (restore: same key,
// so the steps that need them do not run because of it).
//
// A stamp is deleted before its step starts and written (temp file + rename) only after it succeeded: an interrupted run
// leaves no stamp for the steps it did not finish, and the next run resumes there.

//go:generate go run ../stepcode

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"
)

// playerStateDir holds the stamps and the file list, below set A.
const playerStateDir = ".bc2export"

// playerSlack widens a step's run window when files are matched to steps (file systems with coarse modification times).
const playerSlack = 2 * time.Second

type stepStamp struct {
	ID      string            `json:"id"`
	Key     string            `json:"key"`
	Code    string            `json:"code"`
	Argv    []string          `json:"argv"`
	Inputs  map[string]string `json:"inputs,omitempty"`
	Needs   map[string]string `json:"needs,omitempty"`
	Start   int64             `json:"start_unix_ns"` // the run window (not part of the key)
	End     int64             `json:"end_unix_ns"`
	Trimmed bool              `json:"trimmed,omitempty"` // a scratch step whose files the trim deleted
}

// stepCode is the code fingerprint of a step: core, the Go version, and the units its command line runs.
func stepCode(s playerStep) (string, error) {
	var units []string
	if _, ok := stepCodeUnits["cmd:"+s.sub]; ok {
		units = append(units, "cmd:"+s.sub)
	} else if _, ok := stepCodeUnits["port:"+s.sub]; ok {
		units = append(units, "port:"+s.sub)
	} else {
		return "", fmt.Errorf("player: no code fingerprint for subcommand %q of step %s (run go generate in go/cmd/bc2export)", s.sub, s.id)
	}
	if s.sub == "audio" {
		packs := ""
		for i := 0; i+1 < len(s.args); i++ {
			if s.args[i] == "--only" {
				packs = s.args[i+1]
			}
		}
		if packs == "" {
			for u := range stepCodeUnits {
				if strings.HasPrefix(u, "audio:") {
					units = append(units, u)
				}
			}
		} else {
			for _, p := range strings.Split(packs, ",") {
				u := "audio:" + strings.TrimSpace(p)
				if _, ok := stepCodeUnits[u]; !ok {
					return "", fmt.Errorf("player: step %s names audio pack %q, which has no code fingerprint", s.id, p)
				}
				units = append(units, u)
			}
		}
	}
	sort.Strings(units)
	h := sha256.New()
	fmt.Fprintf(h, "core %s\ngo %s\n", stepCodeCore, runtime.Version())
	for _, u := range units {
		fmt.Fprintf(h, "%s %s\n", u, stepCodeUnits[u])
	}
	return hex.EncodeToString(h.Sum(nil))[:16], nil
}

// treeDigest fingerprints every file below dir by path, size and modification time ("" when dir is "").
func treeDigest(dir string) (string, error) {
	if dir == "" {
		return "", nil
	}
	h := sha256.New()
	n := 0
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(dir, p)
		fmt.Fprintf(h, "%s %d %d\n", strings.ToLower(filepath.ToSlash(rel)), info.Size(), info.ModTime().UnixNano())
		n++
		return nil
	})
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%d files %s", n, hex.EncodeToString(h.Sum(nil))[:16]), nil
}

// fileDigest fingerprints one file by path, size and modification time.
func fileDigest(p string) string {
	info, err := os.Stat(p)
	if err != nil {
		return p + " missing"
	}
	return fmt.Sprintf("%s %d %d", p, info.Size(), info.ModTime().UnixNano())
}

// stepInputs are the outside inputs of a step besides its command line.
type stepInputs struct {
	game, repo, botBake string
	extracts             string // digest of the --extracts override list (the embedded list is part of the step code)
}

// playerKeys fills in the stamp a successful run of every selected step would write (without the run window), in table
// order: the key of a step holds the keys of its needs. A need outside the selection (--only) counts with its stamp on disk.
func playerKeys(sel []playerStep, argv [][]string, in stepInputs, onDisk map[string]*stepStamp) ([]*stepStamp, error) {
	at := map[string]int{}
	out := make([]*stepStamp, len(sel))
	for i, s := range sel {
		code, err := stepCode(s)
		if err != nil {
			return nil, err
		}
		st := &stepStamp{ID: s.id, Code: code, Argv: argv[i], Inputs: map[string]string{}, Needs: map[string]string{}}
		if s.game {
			st.Inputs["game"] = in.game
		}
		if in.repo != "" && (s.sub == "fpp" || s.sub == "anim3p") {
			st.Inputs["repo"] = in.repo
		}
		if in.extracts != "" && s.sub == "extracts" {
			st.Inputs["extracts"] = in.extracts
		}
		if s.sub == "bot-bake" {
			st.Inputs["bot-bake"] = in.botBake
		}
		for _, n := range s.needs {
			if j, ok := at[n]; ok {
				st.Needs[n] = out[j].Key
			} else if d := onDisk[n]; d != nil {
				st.Needs[n] = d.Key
			} else {
				st.Needs[n] = "missing"
			}
		}
		b, err := json.Marshal(struct {
			Code   string
			Argv   []string
			Inputs map[string]string
			Needs  map[string]string
		}{st.Code, st.Argv, st.Inputs, st.Needs}) // maps marshal in key order
		if err != nil {
			return nil, err
		}
		sum := sha256.Sum256(b)
		st.Key = hex.EncodeToString(sum[:])[:32]
		out[i] = st
		at[s.id] = i
	}
	return out, nil
}

// scratchKind: "fe" for a step that writes into an export tree <out>/fe/<map> (trimmed after a full run), "work" for one that
// writes into set B's _work folder (deleted after a full run), "" for the others.
func scratchKind(s playerStep) string {
	for i := 0; i+1 < len(s.args); i++ {
		if s.args[i] != "--out" {
			continue
		}
		switch o := s.args[i+1]; {
		case strings.HasPrefix(o, "{out}/fe/"):
			return "fe"
		case strings.HasPrefix(o, "{work}"):
			return "work"
		}
	}
	return ""
}

type planAction int

const (
	planSkip    planAction = iota // up to date
	planRun                       // runs; the steps that need it run too
	planRestore                   // a scratch step run again for its files only (same key): the steps that need it do not run because of it
)

// planInput is what playerPlan decides from, one entry per selected step.
type planInput struct {
	want       []*stepStamp // the stamp this run would write (playerKeys)
	stamps     []*stepStamp // the stamp on disk (nil: none)
	forced     []bool       // --force, or picked by --only / --from
	damaged    []string     // files gone or changed outside the step: the reason, "" when none
	restore    []string     // files of a scratch step gone: the reason, "" when none
	restoreAll bool         // --keep-export / --dev: the whole export tree is wanted, trimmed scratch steps run again
}

// playerPlan decides per selected step whether it runs, and why. Pure: the tests drive it with made-up stamps.
func playerPlan(sel []playerStep, in planInput) ([]planAction, []string) {
	n := len(sel)
	act := make([]planAction, n)
	why := make([]string, n)
	at := map[string]int{}
	pending := make([]bool, n) // trimmed scratch steps: restored if a step that reads them runs
	for i, s := range sel {
		at[s.id] = i
		st := in.stamps[i]
		switch {
		case in.forced[i]:
			act[i], why[i] = planRun, "forced"
		case st == nil:
			act[i], why[i] = planRun, "no stamp (first run, or the last run stopped before it)"
		case st.Key != in.want[i].Key:
			act[i], why[i] = planRun, "changed: "+stampDiff(st, in.want[i])
		case in.damaged[i] != "":
			act[i], why[i] = planRun, in.damaged[i]
		}
		if act[i] == planRun {
			continue
		}
		for _, need := range s.needs {
			if j, ok := at[need]; ok && act[j] == planRun {
				act[i], why[i] = planRun, "needs "+need+", which runs"
				break
			}
		}
		if act[i] == planRun {
			continue
		}
		if in.restore[i] != "" {
			act[i], why[i] = planRestore, in.restore[i]
		} else if st.Trimmed && scratchKind(s) != "" {
			pending[i] = true
			if in.restoreAll && scratchKind(s) == "fe" {
				act[i], why[i] = planRestore, "restored: --keep-export / --dev keep the whole export tree"
			}
		}
	}
	// a running step needs the files of its scratch needs: restore them (needs come first in table order)
	for i := n - 1; i >= 0; i-- {
		if act[i] == planSkip || sel[i].report {
			continue
		}
		for _, need := range sel[i].needs {
			if j, ok := at[need]; ok && pending[j] && act[j] == planSkip {
				act[j], why[j] = planRestore, "restored: "+sel[i].id+" reads its files"
			}
		}
	}
	// a report step restores nothing: it is left out while a tree it needs stays trimmed
	for i, s := range sel {
		if !s.report || act[i] == planSkip {
			continue
		}
		for _, need := range s.needs {
			if j, ok := at[need]; ok && pending[j] && act[j] == planSkip {
				act[i], why[i] = planSkip, "report left out: the files of "+need+" were trimmed"
				break
			}
		}
	}
	return act, why
}

// stampDiff names what differs between the stamp on disk and the one this run would write, for the console.
func stampDiff(old, now *stepStamp) string {
	var d []string
	if old.Code != now.Code {
		d = append(d, "code")
	}
	if strings.Join(old.Argv, "\x00") != strings.Join(now.Argv, "\x00") {
		d = append(d, "command line")
	}
	for _, k := range stampKeys(now.Inputs, old.Inputs) {
		if old.Inputs[k] != now.Inputs[k] {
			d = append(d, k)
		}
	}
	var needs []string
	for _, k := range stampKeys(now.Needs, old.Needs) {
		if old.Needs[k] != now.Needs[k] {
			needs = append(needs, k)
		}
	}
	if len(needs) > 0 {
		d = append(d, "needs "+strings.Join(needs, " "))
	}
	if len(d) == 0 {
		return "stamp format"
	}
	return strings.Join(d, ", ")
}

func stampKeys(a, b map[string]string) []string {
	seen := map[string]bool{}
	var ks []string
	for _, m := range []map[string]string{a, b} {
		for k := range m {
			if !seen[k] {
				seen[k] = true
				ks = append(ks, k)
			}
		}
	}
	sort.Strings(ks)
	return ks
}

// --- the stamp files ---

func stampPath(out, id string) string { return filepath.Join(out, playerStateDir, "steps", id+".json") }

func loadStamps(out string) map[string]*stepStamp {
	m := map[string]*stepStamp{}
	dir := filepath.Join(out, playerStateDir, "steps")
	ents, err := os.ReadDir(dir)
	if err != nil {
		return m
	}
	for _, e := range ents {
		if !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		b, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			continue
		}
		var st stepStamp
		if json.Unmarshal(b, &st) != nil || st.ID+".json" != e.Name() {
			continue // a broken stamp is no stamp: the step runs
		}
		m[st.ID] = &st
	}
	return m
}

// writeJSONAtomic writes v to p through a temp file and a rename, so a crash leaves the old file or the new one.
func writeJSONAtomic(p string, v any) error {
	b, err := json.MarshalIndent(v, "", " ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(p), ".tmp-*")
	if err != nil {
		return err
	}
	if _, err := tmp.Write(append(b, '\n')); err != nil {
		tmp.Close()
		os.Remove(tmp.Name())
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	if err := os.Rename(tmp.Name(), p); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	return nil
}

// --- the file list ---

// fileRec is one file of the data sets: size, modification time, and the steps whose run window holds that time.
type fileRec struct {
	Size   int64    `json:"size"`
	Mtime  int64    `json:"mtime_unix_ns"`
	Owners []string `json:"owners,omitempty"`
}

// playerRoots are the folders the file list covers: "A" = set A, "B" = set B when it is not inside set A.
type playerRoots struct {
	a, b string
	work string // set B's _work folder, as a file list key prefix ("A:rust/_work/" or "B:_work/")
}

func newPlayerRoots(out, rust string) playerRoots {
	r := playerRoots{a: out}
	if rel, err := filepath.Rel(out, rust); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		r.work = "A:" + filepath.ToSlash(filepath.Join(rel, playerWorkDir)) + "/"
	} else {
		r.b = rust
		r.work = "B:" + playerWorkDir + "/"
	}
	return r
}

// scratchPath: a file of an export tree or of set B's _work folder.
func (r playerRoots) scratchPath(key string) bool {
	return strings.HasPrefix(key, "A:fe/") || strings.HasPrefix(key, r.work)
}

// walk lists every file of the data sets (keys "A:<rel>" / "B:<rel>", forward slashes), leaving out the state folder and
// the run's inflate folder.
func (r playerRoots) walk() (map[string]fileRec, error) {
	files := map[string]fileRec{}
	for _, root := range []struct{ tag, dir string }{{"A", r.a}, {"B", r.b}} {
		if root.dir == "" {
			continue
		}
		err := filepath.WalkDir(root.dir, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				if os.IsNotExist(err) {
					return nil
				}
				return err
			}
			rel, _ := filepath.Rel(root.dir, p)
			rel = filepath.ToSlash(rel)
			if d.IsDir() {
				if root.tag == "A" && (rel == playerStateDir || rel == "_inflate") {
					return filepath.SkipDir
				}
				return nil
			}
			info, err := d.Info()
			if err != nil {
				return nil // deleted while walking
			}
			files[root.tag+":"+rel] = fileRec{Size: info.Size(), Mtime: info.ModTime().UnixNano()}
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	return files, nil
}

func filesPath(out string) string { return filepath.Join(out, playerStateDir, "files.json") }

func loadFiles(out string) map[string]fileRec {
	m := map[string]fileRec{}
	b, err := os.ReadFile(filesPath(out))
	if err != nil {
		return m
	}
	if json.Unmarshal(b, &m) != nil {
		return map[string]fileRec{}
	}
	return m
}

// ownersAt: the steps whose run window (widened by playerSlack) holds t, sorted.
func ownersAt(t int64, stamps map[string]*stepStamp) []string {
	var o []string
	for id, st := range stamps {
		if st.Start != 0 && t >= st.Start-int64(playerSlack) && t <= st.End+int64(playerSlack) {
			o = append(o, id)
		}
	}
	sort.Strings(o)
	return o
}

// attribute gives every current file its owners: those of the list when the file is unchanged, else the steps whose run
// window holds its modification time.
func attribute(prev, cur map[string]fileRec, stamps map[string]*stepStamp) map[string]fileRec {
	out := make(map[string]fileRec, len(cur))
	for k, c := range cur {
		if p, ok := prev[k]; ok && p.Size == c.Size && p.Mtime == c.Mtime {
			c.Owners = p.Owners
		} else {
			c.Owners = ownersAt(c.Mtime, stamps)
		}
		out[k] = c
	}
	return out
}

// checkOutputs compares the file list of the last run with the files now. A listed file that is gone, or was changed by
// something other than a step that wrote it, makes its owners run again: damaged (with the steps that need them) for the
// steps of the data sets, restore for scratch steps whose files are in an export tree or _work. ran: the steps run since the
// list was written (their files may go or change). Returns step id -> reason.
func checkOutputs(prev, cur map[string]fileRec, stamps map[string]*stepStamp, ran map[string]bool, scratch map[string]bool, roots playerRoots) (damaged, restore map[string]string) {
	damaged, restore = map[string]string{}, map[string]string{}
	keys := make([]string, 0, len(prev))
	for k := range prev {
		keys = append(keys, k)
	}
	sort.Strings(keys) // the first file found is the reason shown
	for _, k := range keys {
		p := prev[k]
		c, ok := cur[k]
		if ok && c.Size == p.Size && c.Mtime == p.Mtime {
			continue
		}
		mine := false
		for _, o := range p.Owners {
			if ran[o] {
				mine = true
			}
		}
		if mine {
			continue // a step that wrote it ran again: the file is its own business
		}
		what := "gone"
		if ok {
			what = "changed"
			for _, w := range ownersAt(c.Mtime, stamps) {
				for _, o := range p.Owners {
					if w == o {
						mine = true // rewritten by the same step (its stamp is newer than the list: an interrupted run)
					}
				}
			}
			if mine {
				continue
			}
		}
		reason := "file " + what + ": " + k
		for _, o := range p.Owners {
			if scratch[o] {
				if _, seen := restore[o]; !seen {
					restore[o] = "restored: " + reason
				}
			} else if !roots.scratchPath(k) {
				if _, seen := damaged[o]; !seen {
					damaged[o] = reason
				}
			}
		}
	}
	return damaged, restore
}

// gameDigest fingerprints the parts of the game folder the steps read: Dist and Package (the archives, package.mft). The rest
// of the folder (logs, the anti-cheat and updater files, ...) changes when the game is played and does not count.
func gameDigest(game string) (string, error) {
	var parts []string
	for _, d := range []string{"Dist", "Package"} {
		dir := gamePath(game, d)
		if _, err := os.Stat(dir); err != nil {
			parts = append(parts, d+" none")
			continue
		}
		s, err := treeDigest(dir)
		if err != nil {
			return "", err
		}
		parts = append(parts, d+" "+s)
	}
	return strings.Join(parts, "; "), nil
}
