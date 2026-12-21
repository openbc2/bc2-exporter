package shsurvey

import (
	"fmt"
	"io/fs"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"

	"bc2export/internal/pyrand"
)

// drive.py: the shader dump (index.txt, materials/*.txt, shaders/ps_*.txt, vs_*.txt) and the questions the material
// tools ask of it. Python keeps its answers in module-level caches; a Dump keeps them per dump.

// Dump is a shader dump folder (drive.D). Paths passed to its methods are relative to it, as in Python
// (`drive.D + path`): "materials/x.txt", "shaders/ps_0001.txt".
type Dump struct {
	FS fs.FS

	mu          sync.Mutex
	depthOnly   map[string]bool
	colourLess  map[string]bool
	alphaWriten map[string]bool
	idx         map[string]IndexEntry
}

// NewDump wraps an fs.FS rooted at the dump folder (for example os.DirFS(".../world/shader_dump")).
func NewDump(fsys fs.FS) *Dump {
	return &Dump{FS: fsys, depthOnly: map[string]bool{}, colourLess: map[string]bool{}, alphaWriten: map[string]bool{}}
}

// ReadFile is open(D + path, encoding='utf-8').read().
func (d *Dump) ReadFile(path string) (string, error) {
	b, err := fs.ReadFile(d.FS, path)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

// ReadShader reads shaders/<file>.
func (d *Dump) ReadShader(file string) (string, error) { return d.ReadFile("shaders/" + file) }

// IndexEntry is one row of index(): (materials file, material name).
type IndexEntry struct {
	File     string
	Material string
}

// Index is drive.index(): casefolded material name -> entry (a later row replaces an earlier one).
func (d *Dump) Index() (map[string]IndexEntry, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.idx != nil {
		return d.idx, nil
	}
	text, err := d.ReadFile("index.txt")
	if err != nil {
		return nil, err
	}
	rows := map[string]IndexEntry{}
	lines := pySplitLines(text)
	if len(lines) > 0 {
		lines = lines[1:]
	}
	for _, ln := range lines {
		p := strings.Split(ln, "\t")
		if len(p) < 6 {
			return nil, fmt.Errorf("IndexError: index.txt row %q", ln)
		}
		rows[Casefold(p[5])] = IndexEntry{File: p[4], Material: p[5]}
	}
	d.idx = rows
	return rows, nil
}

// TexEntry is one texture of a material row: (game path, ctab sampler name).
type TexEntry struct {
	Path string
	Ctab string
}

// MaterialRow is one row dict of parse_material. PS and VS are "" for None. Tex keeps insertion order in TexOrder.
type MaterialRow struct {
	Row      int
	Variant  string
	PS, VS   string
	Tex      map[int]TexEntry
	TexOrder []int
	Flags    string
}

var (
	rowHeadRe = regexp.MustCompile(`^(\d+)\s+variant=(\w+)`)
	rowPSRe   = regexp.MustCompile(`PS db\.ps\[(\d+)\] -> unique file (ps_\d+\.txt)`)
	rowVSRe   = regexp.MustCompile(`VS db\.vs\[(\d+)\] -> unique file (vs_\d+\.txt)`)
	rowTexRe  = regexp.MustCompile(`texture\[\d+\] index=0x\w+ reg\(low byte\)=(\d+) .*?path=(\S+)\s+ctab_sampler=(\S+)`)
	rowFlagRe = regexp.MustCompile(`flags40=([0-9a-f]+)`)
)

// SplitRows is re.split(r'^=== row ', text, flags=re.M)[1:].
func SplitRows(text string) []string {
	const marker = "=== row "
	var blocks []string
	var starts []int
	for i := 0; i+len(marker) <= len(text); {
		j := strings.Index(text[i:], marker)
		if j < 0 {
			break
		}
		pos := i + j
		if pos == 0 || text[pos-1] == '\n' {
			starts = append(starts, pos)
			i = pos + len(marker)
		} else {
			i = pos + 1
		}
	}
	for k, s := range starts {
		end := len(text)
		if k+1 < len(starts) {
			end = starts[k+1]
		}
		blocks = append(blocks, text[s+len(marker):end])
	}
	return blocks
}

// ParseMaterialText is drive.parse_material on the file's text.
func ParseMaterialText(text string) ([]MaterialRow, error) {
	var rows []MaterialRow
	for _, b := range SplitRows(text) {
		h := rowHeadRe.FindStringSubmatch(b)
		if h == nil {
			return nil, fmt.Errorf("AttributeError: row header not found")
		}
		row := MaterialRow{Variant: h[2], Tex: map[int]TexEntry{}}
		row.Row, _ = strconv.Atoi(h[1])
		if m := rowPSRe.FindStringSubmatch(b); m != nil {
			row.PS = m[2]
		}
		if m := rowVSRe.FindStringSubmatch(b); m != nil {
			row.VS = m[2]
		}
		for _, m := range rowTexRe.FindAllStringSubmatch(b, -1) {
			reg, _ := strconv.Atoi(m[1])
			if _, ok := row.Tex[reg]; !ok {
				row.TexOrder = append(row.TexOrder, reg)
			}
			row.Tex[reg] = TexEntry{Path: m[2], Ctab: m[3]}
		}
		if m := rowFlagRe.FindStringSubmatch(b); m != nil {
			row.Flags = m[1]
		}
		rows = append(rows, row)
	}
	return rows, nil
}

// ParseMaterial is drive.parse_material(path).
func (d *Dump) ParseMaterial(path string) ([]MaterialRow, error) {
	text, err := d.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return ParseMaterialText(text)
}

// ZPass is drive.z_pass: the row's flags40 start with byte 05.
func ZPass(row MaterialRow) bool { return strings.HasPrefix(row.Flags, "05") }

// HasPointlight is drive.has_pointlight.
func (d *Dump) HasPointlight(psfile string) (bool, error) {
	text, err := d.ReadShader(psfile)
	if err != nil {
		return false, err
	}
	head, _, _ := strings.Cut(text, "---- disassembly")
	return strings.Contains(head, "pointLight"), nil
}

// DepthOnlySHA1 is the bytecode hash of the depth-only pixel shader.
const DepthOnlySHA1 = "e03a04abc0adf729262407d55352b9df6ca185bb"

// DepthOnly is drive.depth_only.
func (d *Dump) DepthOnly(psfile string) (bool, error) {
	d.mu.Lock()
	if v, ok := d.depthOnly[psfile]; ok {
		d.mu.Unlock()
		return v, nil
	}
	d.mu.Unlock()
	text, err := d.ReadShader(psfile)
	if err != nil {
		return false, err
	}
	first, _, _ := strings.Cut(text, "\n")
	first = strings.TrimSuffix(first, "\r")
	v := strings.Contains(first, "sha1="+DepthOnlySHA1+" ")
	d.mu.Lock()
	d.depthOnly[psfile] = v
	d.mu.Unlock()
	return v, nil
}

func (d *Dump) mustDepthOnly(psfile string) bool {
	v, err := d.DepthOnly(psfile)
	if err != nil {
		raiseErr(err)
	}
	return v
}

// randomInputs fills the register dict the way drive.py's loops do: v registers of dcl, then every float4 constant.
func randomInputs(prog *Prog, rng *pyrand.Random, lo, hi float64) map[string][4]float64 {
	inputs := map[string][4]float64{}
	for _, e := range prog.Dcl {
		if strings.HasPrefix(e.Reg, "v") {
			var v [4]float64
			for i := range v {
				v[i] = rng.Uniform(lo, hi)
			}
			inputs[e.Reg] = v
		}
	}
	for _, e := range prog.Ctab {
		if e.Set == "float4" {
			for k := 0; k < e.Count; k++ {
				var v [4]float64
				for i := range v {
					v[i] = rng.Uniform(lo, hi)
				}
				inputs[fmt.Sprintf("c%d", e.Reg+k)] = v
			}
		}
	}
	return inputs
}

type texKey struct {
	sampler string
	c       [4]float64
}

func normZero(x float64) float64 {
	if x == 0 {
		return 0
	}
	return x
}

// colourStore is `colours.setdefault((sampler, tuple(coordinate)), [4 uniform(0.05, 0.95)])`: the default list is
// drawn on every call, also when the key exists.
func colourStore(rng *pyrand.Random) (map[texKey][4]float64, TexFunc) {
	colours := map[texKey][4]float64{}
	tex := func(sampler string, coordinate [4]float64, kind string) [4]float64 {
		var fresh [4]float64
		for i := range fresh {
			fresh[i] = rng.Uniform(0.05, 0.95)
		}
		nan := false
		var k texKey
		k.sampler = sampler
		for i, x := range coordinate {
			if x != x {
				nan = true
			}
			k.c[i] = normZero(x)
		}
		if nan {
			return fresh
		}
		if v, ok := colours[k]; ok {
			return v
		}
		colours[k] = fresh
		return fresh
	}
	return colours, tex
}

// ColourLess is drive.colour_less: true for a pixel shader whose oC0.rgb does not depend on any input. A shader the
// interpreter cannot run counts as colour.
func (d *Dump) ColourLess(psfile string) (bool, error) {
	d.mu.Lock()
	if v, ok := d.colourLess[psfile]; ok {
		d.mu.Unlock()
		return v, nil
	}
	d.mu.Unlock()
	text, err := d.ReadShader(psfile)
	if err != nil {
		return false, err
	}
	prog, err := NewProg(text)
	if err != nil {
		return false, err
	}
	rng := pyrand.New(1)
	var results [][3]float64
	failed := false
	for t := 0; t < 3; t++ {
		inputs := randomInputs(prog, rng, -2, 2)
		_, tex := colourStore(rng)
		regs, err := prog.Run(inputs, tex)
		if err != nil {
			failed = true
			break
		}
		o := regs.Get("oC0")
		results = append(results, [3]float64{o[0], o[1], o[2]})
	}
	v := false
	if !failed && len(results) > 0 {
		v = results[0] == results[1] && results[1] == results[2]
	}
	d.mu.Lock()
	d.colourLess[psfile] = v
	d.mu.Unlock()
	return v, nil
}

// AlphaWritten is drive.alpha_written: oC0.w moves with the shader's textures.
func (d *Dump) AlphaWritten(psfile string) (bool, error) {
	d.mu.Lock()
	if v, ok := d.alphaWriten[psfile]; ok {
		d.mu.Unlock()
		return v, nil
	}
	d.mu.Unlock()
	dep, err := d.DepthOnly(psfile)
	if err != nil {
		return false, err
	}
	if dep {
		d.mu.Lock()
		d.alphaWriten[psfile] = false
		d.mu.Unlock()
		return false, nil
	}
	text, err := d.ReadShader(psfile)
	if err != nil {
		return false, err
	}
	prog, err := NewProg(text)
	if err != nil {
		return false, err
	}
	rng := pyrand.New(1)
	inputs := randomInputs(prog, rng, -2, 2)
	// the set of round(alpha, 9) values; every nan is its own element in Python
	distinct := 0
	seen := map[float64]bool{}
	failed := false
	for t := 0; t < 4; t++ {
		_, tex := colourStore(rng)
		in := make(map[string][4]float64, len(inputs))
		for k, v := range inputs {
			in[k] = v
		}
		regs, err := prog.Run(in, tex)
		if err != nil {
			failed = true
			break
		}
		a := PyRound(regs.Get("oC0")[3], 9)
		if a != a {
			distinct++
		} else if !seen[normZero(a)] {
			seen[normZero(a)] = true
			distinct++
		}
	}
	v := !failed && distinct > 1
	d.mu.Lock()
	d.alphaWriten[psfile] = v
	d.mu.Unlock()
	return v, nil
}

// AlphaTested is drive.alpha_tested.
func (d *Dump) AlphaTested(rows []MaterialRow) (bool, error) {
	for _, row := range rows {
		if ZPass(row) && row.PS != "" {
			w, err := d.AlphaWritten(row.PS)
			if err != nil {
				return false, err
			}
			if w {
				return true, nil
			}
		}
	}
	return false, nil
}

// PickMain is drive.pick_main: the Standard row with a pixel shader that is not depth-only, preferring one without
// point light and without texldp. ok is false when there is none.
func (d *Dump) PickMain(rows []MaterialRow) (row MaterialRow, ok bool, err error) {
	type cand struct {
		row   MaterialRow
		score [2]bool
	}
	var cands []cand
	for _, r := range rows {
		if r.Variant != "Standard" || r.PS == "" {
			continue
		}
		dep, err := d.DepthOnly(r.PS)
		if err != nil {
			return MaterialRow{}, false, err
		}
		if dep {
			continue
		}
		cands = append(cands, cand{row: r})
	}
	for i := range cands {
		txt, err := d.ReadShader(cands[i].row.PS)
		if err != nil {
			return MaterialRow{}, false, err
		}
		head, _, _ := strings.Cut(txt, "---- disassembly")
		pl := strings.Contains(head, "pointLight")
		proj := strings.Contains(txt, "texldp")
		cands[i].score = [2]bool{pl, !proj}
	}
	less := func(a, b [2]bool) bool {
		if a[0] != b[0] {
			return !a[0]
		}
		if a[1] != b[1] {
			return !a[1]
		}
		return false
	}
	sort.SliceStable(cands, func(i, j int) bool { return less(cands[i].score, cands[j].score) })
	if len(cands) == 0 {
		return MaterialRow{}, false, nil
	}
	return cands[0].row, true, nil
}
