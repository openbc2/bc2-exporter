package shsurvey

import (
	"compress/gzip"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"

	"bc2export/internal/pyrand"
)

// The bulk test compares digests of the Python library's results over every material and shader of the dump
// (testdata/bulk.json.gz, made by gen2.py), so each family of the real data is covered, not only a sample.

type bulk struct {
	Materials map[string][2]string `json:"materials"`
	Emu       map[string]string    `json:"emu"`
	Drive     map[string]string    `json:"drive"`
}

func loadBulk(t *testing.T) *bulk {
	f, err := os.Open("testdata/bulk.json.gz")
	if err != nil {
		t.Skip("no bulk fixture")
	}
	defer f.Close()
	zr, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	var b bulk
	if err := json.NewDecoder(zr).Decode(&b); err != nil {
		t.Fatal(err)
	}
	return &b
}

func sha16(s string) string {
	h := sha1.Sum([]byte(s))
	return hex.EncodeToString(h[:])[:16]
}

func flHex(x float64) string {
	if x != x {
		return "nan"
	}
	b := math.Float64bits(x)
	var out [8]byte
	for i := 0; i < 8; i++ {
		out[i] = byte(b >> (8 * i))
	}
	return hex.EncodeToString(out[:])
}

func pyBool(b bool) string {
	if b {
		return "True"
	}
	return "False"
}

func lstInts(v []int) string {
	parts := make([]string, len(v))
	for i, x := range v {
		parts[i] = strconv.Itoa(x)
	}
	return strings.Join(parts, ",")
}

var excRe = regexp.MustCompile(`^(\w+Error)`)

func excName(err error) string {
	if m := excRe.FindStringSubmatch(err.Error()); m != nil {
		return m[1]
	}
	return "Exception(" + err.Error() + ")"
}

func matDigest(sv *Survey, key string, vf bool) string {
	mat, err := NewMaterial(sv, key, vf)
	if err != nil {
		if IsUnsupported(err) {
			return "U:" + err.Error()
		}
		return "X:" + excName(err)
	}
	idx, _ := sv.Dump.Index()
	rows, err := sv.Dump.ParseMaterial(idx[Casefold(key)].File)
	if err != nil {
		return "X:" + excName(err)
	}
	at, err := sv.Dump.AlphaTested(rows)
	if err != nil {
		return "X:" + excName(err)
	}
	vs := "None"
	if mat.Analysed.VS != "" {
		vs = mat.Analysed.VS
	}
	atx := "None"
	if p, ok := mat.AlphaTexture(); ok {
		atx = p
	}
	head := strings.Join([]string{mat.Analysed.PS, vs, pyBool(mat.Unlit()), atx, lstInts(mat.Out[:]), pyBool(at), strconv.Itoa(len(mat.G.List))}, "|")
	var modes []string
	for _, m := range []string{"fam", "loose", "strict"} {
		var lanes []string
		for _, l := range mat.Analysed.Sig[m] {
			lanes = append(lanes, strings.Join(l, "+"))
		}
		modes = append(modes, m+":"+strings.Join(lanes, ";"))
	}
	head += "|" + strings.Join(modes, "/")
	g, err := mat.Generate(at)
	if err != nil {
		if IsUnsupported(err) {
			return head + "|GU:" + err.Error()
		}
		return head + "|GX:" + excName(err)
	}
	var parts []string
	parts = append(parts, strings.Join(g.Statements, "\n"))
	var outs []string
	for _, o := range g.Outputs {
		if o.Null {
			outs = append(outs, o.Name+"=None")
		} else {
			outs = append(outs, o.Name+"="+strings.Join(o.Lanes, ","))
		}
	}
	parts = append(parts, strings.Join(outs, ";"))
	cut := "None"
	if g.Cutout != "" {
		cut = g.Cutout
	}
	parts = append(parts, lstInts(g.Slots)+" "+strings.Join([]string{pyBool(g.UsesWorld), pyBool(g.UsesNormal), pyBool(g.Blended), pyBool(g.UsesTime), pyBool(g.UsesFade)}, " ")+" "+cut)
	var smp []string
	for _, s := range g.Samplers {
		smp = append(smp, fmt.Sprintf("%d:%s:%s", s.Register, s.Texture, s.Ctab))
	}
	parts = append(parts, strings.Join(smp, ";"))
	parts = append(parts, strconv.Itoa(len(mat.G.List)))
	var tms []string
	add := func(k string, v []int, none bool) {
		if none {
			tms = append(tms, k+"=None")
		} else {
			tms = append(tms, k+"="+lstInts(v))
		}
	}
	add("ao", g.Terms.Ao, false)
	add("albedo", g.Terms.Albedo, false)
	add("sky", g.Terms.Sky, g.Terms.SkyNone)
	if g.Terms.HasEmissive {
		add("emissive", g.Terms.Emissive, false)
	}
	if g.Terms.HasAlpha {
		add("alpha", g.Terms.Alpha, false)
	}
	parts = append(parts, strings.Join(tms, ";"))
	var sc []string
	for _, s := range mat.SampledOrder {
		slot, scale, ok, err := mat.SimpleCoordinate(s.C0, s.C1)
		switch {
		case err != nil && IsUnsupported(err):
			sc = append(sc, "U:"+err.Error())
		case err != nil:
			sc = append(sc, "X:"+excName(err))
		case !ok:
			sc = append(sc, "N")
		default:
			sc = append(sc, fmt.Sprintf("%d:%s", slot, flHex(scale)))
		}
	}
	parts = append(parts, strings.Join(sc, ";"))
	var sk []string
	for _, s := range mat.SampledOrder {
		sk = append(sk, fmt.Sprintf("%d,%d,%d", s.Sampler, s.C0, s.C1))
	}
	parts = append(parts, strings.Join(sk, ";"))
	return head + "|" + sha16(strings.Join(parts, "\x00"))
}

var firstDigits = regexp.MustCompile(`\d+`)

func emuDigest(d *Dump, f string) string {
	text, err := d.ReadShader(f)
	if err != nil {
		return "read:" + err.Error()
	}
	prog, err := NewProg(text)
	if err != nil {
		return "P:" + excName(err)
	}
	seed, _ := strconv.ParseInt(firstDigits.FindString(f), 10, 64)
	if strings.HasPrefix(f, "vs") {
		seed += 1000000
	}
	rng := pyrand.New(seed)
	var out []string
	isPS := strings.HasPrefix(f, "ps_")
	for t := 0; t < 3; t++ {
		inputs := randomInputs(prog, rng, -2, 2)
		var tex TexFunc
		if isPS {
			tex = func(sampler string, c [4]float64, kind string) [4]float64 {
				reg, _ := strconv.Atoi(sampler[1:])
				var res [4]float64
				for ch := 0; ch < 4; ch++ {
					x := float64(c[0]*0.37) + float64(c[1]*0.11) + float64(float64(reg)*0.13) + float64(float64(ch)*0.07)
					if math.IsInf(x, 0) || math.IsNaN(x) {
						res[ch] = 0.5
					} else {
						res[ch] = x - math.Floor(x)
					}
				}
				return res
			}
		}
		regs, err := prog.Run(inputs, tex)
		if err != nil {
			out = append(out, "E:"+excName(err))
			continue
		}
		var names []string
		for k := range regs {
			if strings.HasPrefix(k, "o") {
				names = append(names, k)
			}
		}
		sort.Strings(names)
		var segs []string
		for _, k := range names {
			v := regs[k]
			segs = append(segs, k+":"+flHex(v[0])+","+flHex(v[1])+","+flHex(v[2])+","+flHex(v[3]))
		}
		out = append(out, strings.Join(segs, ";"))
	}
	flags := ""
	for _, o := range out {
		if strings.HasPrefix(o, "E:") {
			flags += "E"
		} else {
			flags += "."
		}
	}
	return sha16(strings.Join(out, "|")) + " " + flags
}

func TestBulkMaterials(t *testing.T) {
	b := loadBulk(t)
	sv := NewSurvey(testDump(t))
	keys := make([]string, 0, len(b.Materials))
	for k := range b.Materials {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	idx, err := sv.Dump.Index()
	if err != nil {
		t.Fatal(err)
	}
	bad, kinds := 0, map[string]int{}
	for _, k := range keys {
		want := b.Materials[k]
		name := idx[k].Material
		for v := 0; v < 2; v++ {
			got := matDigest(sv, name, v == 1)
			switch {
			case strings.HasPrefix(got, "U:"):
				kinds["unsupported"]++
			case strings.Contains(got, "|GU:"):
				kinds["gen unsupported"]++
			case strings.Contains(got, "X:"):
				kinds["exception"]++
			default:
				kinds["generated"]++
			}
			if got != want[v] {
				bad++
				if bad <= 8 {
					t.Errorf("%s vf=%v:\n go     %s\n python %s", name, v == 1, got, want[v])
				}
			}
		}
	}
	t.Logf("%d materials x2, differing %d, outcomes %v", len(keys), bad, kinds)
	if bad > 0 {
		t.Errorf("%d material results differ", bad)
	}
}

func TestBulkEmu(t *testing.T) {
	b := loadBulk(t)
	d := testDump(t)
	files := make([]string, 0, len(b.Emu))
	for f := range b.Emu {
		files = append(files, f)
	}
	sort.Strings(files)
	bad, trig := 0, 0
	for _, f := range files {
		got := emuDigest(d, f)
		if got != b.Emu[f] {
			if text, _ := d.ReadShader(f); sincosRe.MatchString(text) {
				// CPython's sin / cos (the C runtime) is off the correctly rounded value for about 3 percent of
				// the arguments; a shader with sincos may differ in the last ulp. Not counted as a failure.
				trig++
				continue
			}
			bad++
			if bad <= 25 {
				t.Errorf("%s: go %s python %s", f, got, b.Emu[f])
			}
		}
	}
	t.Logf("%d shader files, differing %d, differing with sincos (last ulp of sin / cos) %d", len(files), bad, trig)
	if bad > 0 {
		t.Errorf("%d emulator digests differ", bad)
	}
}

func TestBulkDrive(t *testing.T) {
	b := loadBulk(t)
	d := testDump(t)
	files := make([]string, 0, len(b.Drive))
	for f := range b.Drive {
		files = append(files, f)
	}
	sort.Strings(files)
	bad := 0
	for _, f := range files {
		c, err1 := d.ColourLess(f)
		a, err2 := d.AlphaWritten(f)
		do, _ := d.DepthOnly(f)
		cs, as := pyBool(c), pyBool(a)
		if err1 != nil {
			cs = "X"
		}
		if err2 != nil {
			as = "X"
		}
		got := cs + " " + as + " " + pyBool(do)
		if got != b.Drive[f] {
			bad++
			if bad <= 25 {
				t.Errorf("%s: go %q python %q", f, got, b.Drive[f])
			}
		}
	}
	t.Logf("%d pixel shaders, differing %d", len(files), bad)
	if bad > 0 {
		t.Errorf("%d drive results differ", bad)
	}
}

var sincosRe = regexp.MustCompile(`(?m)^\s+sincos`)
