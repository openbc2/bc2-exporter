package main

// weapon-3p and handitems-3p (build-weapon-3p-pack.js, build-handitems-3p-pack.js): the per-weapon action packs data/common/wa3p/<id>/{wa.json,wa.bin}.
// Static tables the JS takes from shared/game-config.js and shared/weapon-manifest.js: the loadout order and each weapon's dbxDir come from <repo>/scripts/weapon-manifest.json
// (rows sorted by slot = GAME_CONFIG.loadout); the three small sets below are MIRRORED from those modules (they are not plain files).

import (
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strings"
)

// Mirrors of shared/game-config.js (GAME_CONFIG.weapons[id].bolt.ticks > 0, .reload.type === 'shell', GAME_CONFIG.underbarrel keys; WEAPON_MANIFEST[id].kind === 'pump' = shell reload).
var (
	a3BoltWeapons  = map[string]bool{"us_sni_m24": true, "ru_sni_sv98": true, "mec_sni_gol": true, "bu_sni_m95": true}
	a3ShellWeapons = map[string]bool{"ul_shg_spas12": true, "us_shg_remington870mcs": true, "bu_shg_neostead": true}
	a3Underbarrel  = map[string]bool{"ul_rif_hk416": true, "ru_rgl_aek971": true, "mec_rgl_steyraug": true, "bu_rif_f2000": true, "bu_rif_an94abakan": true, "bu_rif_m16a2": true, "us_rgl_xm8": true}
)

var a3AnimDirOverride = map[string]string{"us_rif_xm8c": "US_rif_XM8_C", "us_rif_xm8lmg": "US_rif_XM8_LMG", "bu_shg_usas-12": "BU_shg_USAS12", "m1911a1": "M1911A1", "m1garand": "M1garand"}

type a3LauncherPack struct{ id, parent, dir string }

var a3LauncherPacks = []a3LauncherPack{
	{"ul_rgl_hk416", "ul_rif_hk416", "UL_rgl_HK416"}, {"ru_rgl_gp30", "ru_rgl_aek971", "RU_rgl_GP30"}, {"mec_rgl_m203", "mec_rgl_steyraug", "MEC_rgl_M203"},
	{"bu_rgl_f2000", "bu_rif_f2000", "BU_rgl_F2000"}, {"bu_rgl_an94abakan", "bu_rif_an94abakan", "BU_rgl_AN94Abakan"}, {"bu_rgl_m16a2", "bu_rif_m16a2", "BU_rgl_M16A2"}, {"us_rgl_xm320", "us_rgl_xm8", "US_rgl_XM320"},
}

var a3GadgetPacks = [][2]string{{"gad_defib", "Defibrillator"}, {"gad_c4", "C4_Explosives"}, {"gad_c4det", "C4_Detonator"}, {"gad_ms", "MotionSensor"}, {"gad_medkit", "MedKit"}, {"gad_at_mine", "AT_Mine"}}
var a3HoldAimPacks = map[string]bool{"gad_defib": true, "gad_c4": true, "gad_c4det": true, "gad_ms": true, "gad_at_mine": true}
var a3PartPacks = map[string]bool{"gad_defib": true, "gad_c4": true, "gad_c4det": true, "gad_at_mine": true}

const (
	a3HoldBlendS  = 0.25
	a3DbxHandheld = "Objects/Weapons/Handheld"
)

var a3Stances = [][2]string{{"stand", "Stand"}, {"crouch", "Crouch"}}
var a3PartBone = regexp.MustCompile(`^jntWpn_[0-9]+$`)

// ---- directory indexes (the JS listed the export folders)

type a3Index struct {
	animDirs  map[string]string            // lower dir under Animations/Weapons/Handheld -> real name (dirs holding an exported animation)
	animStems map[string]map[string]string // lower "<dir>/3p" -> lower stem -> real stem
	dbxDirs   map[string]string            // lower dir under Objects/Weapons/Handheld -> real name
	dbxFiles  map[string][]string          // lower dir -> file names ("<name>.dbx.json") of the direct children, unsorted
}

func (c *a3Ctx) index() *a3Index {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.idx != nil {
		return c.idx
	}
	ix := &a3Index{animDirs: map[string]string{}, animStems: map[string]map[string]string{}, dbxDirs: map[string]string{}, dbxFiles: map[string][]string{}}
	animPre, dbxPre := strings.ToLower(a3Handheld)+"/", strings.ToLower(a3DbxHandheld)+"/"
	for _, e := range c.st.all {
		low := strings.ToLower(e.Name)
		if strings.HasPrefix(low, animPre) && animContains(animGr2Types, e.Type) {
			parts := strings.Split(e.Name[len(animPre):], "/")
			if len(parts) < 2 {
				continue
			}
			dl := strings.ToLower(parts[0])
			if _, ok := ix.animDirs[dl]; !ok {
				ix.animDirs[dl] = parts[0]
			}
			if len(parts) == 3 && strings.EqualFold(parts[1], "3p") {
				m := ix.animStems[dl+"/3p"]
				if m == nil {
					m = map[string]string{}
					ix.animStems[dl+"/3p"] = m
				}
				stem := strings.TrimSuffix(parts[2], ".res")
				if _, ok := m[strings.ToLower(stem)]; !ok {
					m[strings.ToLower(stem)] = stem
				}
			}
		}
		if strings.HasPrefix(low, dbxPre) && strings.HasSuffix(low, ".dbx") {
			parts := strings.Split(e.Name[len(dbxPre):], "/")
			dl := strings.ToLower(parts[0])
			if _, ok := ix.dbxDirs[dl]; !ok {
				ix.dbxDirs[dl] = parts[0]
			}
			if len(parts) == 2 {
				ix.dbxFiles[dl] = append(ix.dbxFiles[dl], parts[1]+".json")
			}
		}
	}
	c.idx = ix
	return ix
}

// ---- manifest

type a3Manifest1 struct {
	ID     string `json:"id"`
	DbxDir string `json:"dbxDir"`
	Slot   int    `json:"slot"`
}

type a3Weapons struct {
	byID    map[string]a3Manifest1
	loadout []string
}

func a3LoadWeapons(repo string) (*a3Weapons, error) {
	b, err := weaponsFile(repo, "weapon-manifest.json")
	if err != nil {
		return nil, fmt.Errorf("weapon manifest: %w", err)
	}
	var m struct {
		Weapons []a3Manifest1 `json:"weapons"`
	}
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, err
	}
	rows := m.Weapons
	sort.SliceStable(rows, func(i, j int) bool { return rows[i].Slot < rows[j].Slot })
	w := &a3Weapons{byID: map[string]a3Manifest1{}}
	for _, r := range rows {
		w.byID[r.ID] = r
		w.loadout = append(w.loadout, r.ID)
	}
	return w, nil
}

func (w *a3Weapons) animDirOf(id string) string {
	if d, ok := a3AnimDirOverride[id]; ok {
		return d
	}
	return w.byID[id].DbxDir
}

// ---- clip plan (weaponClipPlan, launcherClipPlan, gadgetClipPlan)

type a3Src struct {
	dir, stem string // real-cased
}

type a3ClipEnt struct {
	name string
	src  a3Src
}

type a3Plan struct {
	dir     string
	clips   []a3ClipEnt
	missing []string
	noFire  []string
}

func (p *a3Plan) clip(name string) (a3Src, bool) {
	for _, c := range p.clips {
		if c.name == name {
			return c.src, true
		}
	}
	return a3Src{}, false
}

func a3FireStems() [][2]string {
	var out [][2]string
	for _, k := range [][2]string{{"fire", "Fire"}, {"fire_start", "FireStart"}, {"fire_release", "FireRelease"}} {
		for _, st := range a3Stances {
			out = append(out, [2]string{k[0] + "_" + st[0], "Delta" + st[1] + k[1]})
		}
	}
	return out
}

func (c *a3Ctx) clipPath(dir, stem string) string { return a3Handheld + "/" + dir + "/3P/" + stem }

// dbxDirOf is the real-cased dbx folder of the weapon: the first of [manifest dbxDir, animDirOf(id)] that exists.
func (c *a3Ctx) dbxDirOf(w *a3Weapons, id string) string {
	ix := c.index()
	for _, d := range []string{w.byID[id].DbxDir, w.animDirOf(id)} {
		if d == "" {
			continue
		}
		if real, ok := ix.dbxDirs[strings.ToLower(d)]; ok {
			return real
		}
	}
	return ""
}

var a3AnimTreeRe = regexp.MustCompile(`(?i)animtree_?3p\.dbx\.json$`)
var a3GuidPart = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-`)

func a3CollectRefs(n *jnode, out []string) []string {
	if n == nil {
		return out
	}
	if n.Tag == "array" && n.Attrs["name"] == "AnimationList" {
		for _, it := range n.Children {
			if r := it.Attrs["ref"]; r != "" {
				out = append(out, r)
			}
		}
	}
	for _, ch := range n.Children {
		out = a3CollectRefs(ch, out)
	}
	return out
}

// treeRefs is animTreeRefs: lowercase `<dir>/3p/<stem>` refs of the weapon's AnimTree3P.
func (c *a3Ctx) treeRefs(w *a3Weapons, id string) []string {
	dir := c.dbxDirOf(w, id)
	if dir == "" {
		return nil
	}
	files := append([]string(nil), c.index().dbxFiles[strings.ToLower(dir)]...)
	sort.Strings(files)
	for _, f := range files {
		if !a3AnimTreeRe.MatchString(f) {
			continue
		}
		text := c.dbxJSON(a3DbxHandheld + "/" + dir + "/" + strings.TrimSuffix(f, ".dbx.json"))
		doc := &jdoc{}
		if json.Unmarshal([]byte(text), doc) != nil {
			return nil
		}
		var refs []string
		for _, n := range doc.Tree {
			refs = a3CollectRefs(n, refs)
		}
		for i, r := range refs {
			var keep []string
			for _, part := range strings.Split(r, "/") {
				if !a3GuidPart.MatchString(part) {
					keep = append(keep, part)
				}
			}
			refs[i] = strings.Join(keep, "/")
		}
		return refs
	}
	return nil
}

var a3FireTypeRe = regexp.MustCompile(`"AnimatedFireType"\}\s*,\s*"text"\s*:\s*"AnimatedFire(\w+)"`)

func (c *a3Ctx) animatedFireType(w *a3Weapons, id string) string {
	dir := c.dbxDirOf(w, id)
	if dir == "" {
		return ""
	}
	want := strings.ToLower(dir) + ".dbx.json"
	for _, f := range c.index().dbxFiles[strings.ToLower(dir)] {
		if strings.ToLower(f) == want {
			m := a3FireTypeRe.FindStringSubmatch(c.dbxJSON(a3DbxHandheld + "/" + dir + "/" + strings.TrimSuffix(f, ".dbx.json")))
			if m != nil {
				return m[1]
			}
			return ""
		}
	}
	return ""
}

// resolve is resolveClip: the own dir's file, else (borrow) the tree's ref with last segment == stem.
func (c *a3Ctx) resolve(dir, stem string, refs []string, borrow bool) (a3Src, bool) {
	if dir != "" && c.hasClip(c.clipPath(dir, stem)) {
		return a3Src{dir, stem}, true
	}
	if !borrow {
		return a3Src{}, false
	}
	ix := c.index()
	for _, r := range refs {
		p := strings.Split(r, "/")
		n := len(p)
		if n < 3 || p[n-1] != strings.ToLower(stem) || p[n-2] != "3p" {
			continue
		}
		realDir, ok := ix.animDirs[p[n-3]]
		if !ok {
			continue
		}
		if real, ok := ix.animStems[p[n-3]+"/3p"][strings.ToLower(stem)]; ok {
			return a3Src{realDir, real}, true
		}
	}
	return a3Src{}, false
}

var a3StartRelease = regexp.MustCompile(`^fire_(start|release)_`)

func (c *a3Ctx) weaponPlan(w *a3Weapons, id string) *a3Plan {
	dir := w.animDirOf(id)
	plan := &a3Plan{dir: dir}
	refs := c.treeRefs(w, id)
	type want struct{ name, stem string }
	var wanted []want
	for _, k := range [][2]string{{"reload", "Reload"}, {"bolt", "BoltAction"}, {"deploy", "Deploy"}} {
		if k[0] == "bolt" && !(a3BoltWeapons[id] || a3ShellWeapons[id]) {
			continue
		}
		for _, st := range a3Stances {
			wanted = append(wanted, want{k[0] + "_" + st[0], st[1] + k[1]})
		}
	}
	if a3ShellWeapons[id] {
		for _, k := range [][2]string{{"reload_in", "Reload_in"}, {"reload_out", "Reload_out"}} {
			for _, st := range a3Stances {
				wanted = append(wanted, want{k[0] + "_" + st[0], st[1] + k[1]})
			}
		}
	}
	if a3Underbarrel[id] {
		for _, st := range a3Stances {
			wanted = append(wanted, want{"altdeploy_" + st[0], st[1] + "AltDeploy"})
		}
	}
	for _, wn := range wanted {
		if src, ok := c.resolve(dir, wn.stem, refs, true); ok {
			plan.clips = append(plan.clips, a3ClipEnt{wn.name, src})
		} else {
			plan.missing = append(plan.missing, wn.name)
		}
	}
	ownFire := false
	for _, stem := range []string{"DeltaStandFire", "DeltaCrouchFire"} {
		if dir != "" && c.hasClip(c.clipPath(dir, stem)) {
			ownFire = true
		}
	}
	automatic := c.animatedFireType(w, id) == "Automatic"
	for _, fs := range a3FireStems() {
		if src, ok := c.resolve(dir, fs[1], refs, !ownFire || (automatic && a3StartRelease.MatchString(fs[0]))); ok {
			plan.clips = append(plan.clips, a3ClipEnt{fs[0], src})
		} else {
			plan.noFire = append(plan.noFire, fs[0])
		}
	}
	// undeploy_<stance> (StandUnDeploy / CrouchUnDeploy): optional, appended last so every earlier clip keeps its place; absent = listed as "(undeploy_x absent)".
	for _, st := range a3Stances {
		if src, ok := c.resolve(dir, st[1]+"UnDeploy", refs, true); ok {
			plan.clips = append(plan.clips, a3ClipEnt{"undeploy_" + st[0], src})
		} else {
			plan.noFire = append(plan.noFire, "undeploy_"+st[0])
		}
	}
	return plan
}

func (c *a3Ctx) launcherPlan(l a3LauncherPack) *a3Plan {
	plan := &a3Plan{dir: l.dir}
	for _, k := range [][2]string{{"reload", "Reload"}, {"altdeploy", "AltDeploy"}} {
		for _, st := range a3Stances {
			name, stem := k[0]+"_"+st[0], st[1]+k[1]
			if c.hasClip(c.clipPath(l.dir, stem)) {
				plan.clips = append(plan.clips, a3ClipEnt{name, a3Src{l.dir, stem}})
			} else {
				plan.missing = append(plan.missing, name)
			}
		}
	}
	for _, fs := range a3FireStems() {
		if c.hasClip(c.clipPath(l.dir, fs[1])) {
			plan.clips = append(plan.clips, a3ClipEnt{fs[0], a3Src{l.dir, fs[1]}})
		} else {
			plan.noFire = append(plan.noFire, fs[0])
		}
	}
	return plan
}

func (c *a3Ctx) gadgetPlan(dir string) *a3Plan {
	plan := &a3Plan{dir: dir}
	for _, k := range []struct {
		name, stem string
		required   bool
	}{{"deploy", "Deploy", true}, {"undeploy", "UnDeploy", true}, {"use", "Fire", true}, {"use_start", "FireStart", false}, {"use_release", "FireRelease", false}} {
		for _, st := range a3Stances {
			name, stem := k.name+"_"+st[0], st[1]+k.stem
			if c.hasClip(c.clipPath(dir, stem)) {
				plan.clips = append(plan.clips, a3ClipEnt{name, a3Src{dir, stem}})
			} else if k.required {
				plan.missing = append(plan.missing, name)
			} else {
				plan.noFire = append(plan.noFire, name)
			}
		}
	}
	return plan
}

// ---- hold blend (blendToPose)

type a3PoseEnt struct{ q, p []float64 }

func a3Hypot(v []float64) float64 { // V8 Math.hypot: scaled by the maximum, Kahan-compensated sum of squares
	mx := 0.0
	for _, x := range v {
		mx = math.Max(mx, math.Abs(x))
	}
	if mx == 0 {
		return 0
	}
	sum, comp := 0.0, 0.0
	for _, x := range v {
		n := math.Abs(x) / mx
		summand := float64(n*n) - comp
		prelim := sum + summand
		comp = (prelim - sum) - summand
		sum = prelim
	}
	return math.Sqrt(sum) * mx
}

func a3Slerp(a, b []float64, t float64) []float64 {
	d := float64(a[0] * b[0])
	d += float64(a[1] * b[1])
	d += float64(a[2] * b[2])
	d += float64(a[3] * b[3])
	cc := b
	if d < 0 {
		cc = make([]float64, 4)
		for i, v := range b {
			cc[i] = -v
		}
	}
	d = math.Abs(d)
	out := make([]float64, 4)
	if d > 0.9995 {
		r := make([]float64, 4)
		for i, v := range a {
			r[i] = v + float64((cc[i]-v)*t)
		}
		n := a3Hypot(r)
		for i, v := range r {
			out[i] = v / n
		}
		return out
	}
	th := a3Acos(d)
	s := a3Sin(th)
	wa, wb := a3Sin(float64(th*(1-t)))/s, a3Sin(float64(th*t))/s
	for i, v := range a {
		out[i] = float64(v*wa) + float64(cc[i]*wb)
	}
	return out
}

func a3Smooth(x float64) float64 { return float64(float64(x*x) * (3 - 2*x)) }

func a3BlendToPose(b *a3Baked, pose map[int]a3PoseEnt, atEnd bool) *a3Baked {
	n := int(math.Max(1, a3Round(a3HoldBlendS*a3BakeFPS)))
	tracks := newA3Tracks()
	for _, bone := range b.tracks.order {
		v := b.tracks.m[bone]
		edge := 0
		if atEnd {
			edge = b.frames - 1
		}
		p0 := v[edge*a3Stride : edge*a3Stride+3]
		q0 := v[edge*a3Stride+3 : edge*a3Stride+7]
		target, has := pose[bone]
		var extra []float64
		for i := 1; i <= n; i++ {
			var s float64
			if atEnd {
				s = a3Smooth(float64(i) / float64(n))
			} else {
				s = a3Smooth(1 - float64(i-1)/float64(n))
			}
			q := q0
			if has {
				q = a3Slerp(q0, target.q, s)
			}
			p := p0
			if has && target.p != nil {
				p = make([]float64, 3)
				for k, x := range p0 {
					p[k] = x + float64((target.p[k]-x)*s)
				}
			}
			extra = append(extra, p...)
			extra = append(extra, q...)
		}
		var nv []float64
		if atEnd {
			nv = append(append(nv, v...), extra...)
		} else {
			nv = append(append(nv, extra...), v...)
		}
		tracks.set(bone, nv)
	}
	return &a3Baked{duration: b.duration + float64(n)/a3BakeFPS, frames: b.frames + n, tracks: tracks, loopT: b.loopT}
}

// aimNeutralPose is aimNeutralPose(): the neutral pose of <dir>/3P/Poses_<Stance>Aim_generatedAimAnimation.res, nil when the file is absent.
func (c *a3Ctx) aimNeutralPose(dir, stance string) (map[int]a3PoseEnt, error) {
	buf, ok := c.raw(a3Handheld + "/" + dir + "/3P/Poses_" + stance + "Aim_generatedAimAnimation.res")
	if !ok {
		return nil, nil
	}
	aim, err := a3DecodeAim(buf, c.world.bones)
	if err != nil {
		return nil, err
	}
	out := map[int]a3PoseEnt{}
	for i := range aim.tracks {
		t := &aim.tracks[i]
		k := -1
		if t.bone != "" {
			k = c.world.boneIndex(t.bone)
		}
		if k < 0 || t.code == 0 {
			continue
		}
		e := a3PoseEnt{q: t.poseQuat(a3AimNeutralPose)}
		if t.code == 2 {
			e.p = t.posePos(a3AimNeutralPose)
		}
		out[k] = e
	}
	return out, nil
}

var a3AimClips = [][2]string{{"aim_stand", "StandAim"}, {"aim_crouch", "CrouchAim"}, {"aim_run", "RunAim"}, {"aim_sneak", "SneakAim"}}

// aimGridClip: weapon dir first; aim_run / aim_sneak fall back to the character's file; nil when absent or not a 25-pose grid.
func (c *a3Ctx) aimGridClip(dir, name string) (map[int][]float64, error) {
	var stem string
	for _, a := range a3AimClips {
		if a[0] == name {
			stem = "Poses_" + a[1] + "_generatedAimAnimation.res"
		}
	}
	var buf []byte
	if dir != "" {
		if b, ok := c.raw(a3Handheld + "/" + dir + "/3P/" + stem); ok {
			buf = b
		}
	}
	if buf == nil && (name == "aim_run" || name == "aim_sneak") {
		if b, ok := c.raw("Characters/Animations/3P/" + stem); ok {
			buf = b
		}
	}
	if buf == nil {
		return nil, nil
	}
	return c.aimGrid(buf)
}

// ---- pack build (buildPackFromPlan)

type a3WaPack struct {
	id    string
	plan  *a3Plan
	files []a3File
	bin   []byte
}

var a3HoldRe = regexp.MustCompile(`^(deploy|undeploy)_(stand|crouch)$`)

func (c *a3Ctx) keepRun() []int {
	w := c.world
	var keepRun []int
	for _, b := range w.runBones {
		n := w.bones[b].Name
		if !a3LowerBody.MatchString(n) && !a3Pelvis.MatchString(n) {
			keepRun = append(keepRun, b)
		}
	}
	return keepRun
}

func (c *a3Ctx) buildPlanPack(id string, plan *a3Plan, packRoot string) (*a3WaPack, error) {
	w := c.world
	keepRun := c.keepRun()
	keep := keepRun
	if a3PartPacks[id] {
		extra, err := c.gadgetPartBones(plan, keepRun)
		if err != nil {
			return nil, err
		}
		keep = append(append([]int(nil), keepRun...), extra...)
		sort.Ints(keep)
	}
	p := newA3Pack()
	for _, ce := range plan.clips {
		cl, err := c.clip(c.clipPath(ce.src.dir, ce.src.stem))
		if err != nil {
			return nil, err
		}
		fire := strings.HasPrefix(ce.name, "fire_")
		var baked *a3Baked
		if fire {
			baked, err = a3BakeDelta(cl, w.bones)
		} else {
			baked, err = a3Bake(cl, w.bones, a3BakeOpts{})
		}
		if err != nil {
			return nil, err
		}
		if a3HoldAimPacks[id] {
			if m := a3HoldRe.FindStringSubmatch(ce.name); m != nil {
				stance := "Stand"
				if m[2] == "crouch" {
					stance = "Crouch"
				}
				pose, err := c.aimNeutralPose(plan.dir, stance)
				if err != nil {
					return nil, err
				}
				if pose == nil {
					return nil, fmt.Errorf("%s: no aim pose file for %s", id, m[2])
				}
				if us, ok := plan.clip("use_" + m[2]); ok {
					ucl, err := c.clip(c.clipPath(plan.dir, us.stem))
					if err != nil {
						return nil, err
					}
					fire0, err := a3Bake(ucl, w.bones, a3BakeOpts{})
					if err != nil {
						return nil, err
					}
					for _, bone := range fire0.tracks.order {
						if _, ok := pose[bone]; !ok {
							pose[bone] = a3PoseEnt{q: append([]float64(nil), fire0.tracks.m[bone][3:7]...)}
						}
					}
				}
				baked = a3BlendToPose(baked, pose, m[1] == "deploy")
			}
		}
		var use []int
		for _, b := range keep {
			if !baked.tracks.has(b) {
				if fire {
					continue
				}
				return nil, fmt.Errorf("%s %s: no track for bone %d %s", id, ce.src.stem, b, w.bones[b].Name)
			}
			use = append(use, b)
		}
		p.put(ce.name, baked, use, baked.loopT, nil)
	}
	if plan.dir != "" && !a3IsGadgetPack(id) {
		grids := map[string]map[int][]float64{}
		for _, a := range a3AimClips {
			g, err := c.aimGridClip(plan.dir, a[0])
			if err != nil {
				return nil, err
			}
			grids[a[0]] = g
		}
		if grids["aim_stand"] != nil && grids["aim_crouch"] != nil {
			for _, a := range a3AimClips {
				if g := grids[a[0]]; g != nil {
					p.putGrid(a[0], a3AimPoses, a3SortedKeys(g), g)
				}
			}
		}
	}
	j, b := p.jsonText(id, false), p.bin()
	if len(b) > a3MaxBytes || len(j) > a3MaxBytes {
		return nil, fmt.Errorf("%s: output over 1 MiB", id)
	}
	dir := packRoot + "/" + id
	return &a3WaPack{id: id, plan: plan, bin: b, files: []a3File{{dir + "/wa.json", j}, {dir + "/wa.bin", b}}}, nil
}

func a3IsGadgetPack(id string) bool {
	for _, g := range a3GadgetPacks {
		if g[0] == id {
			return true
		}
	}
	return false
}

// a3PartBones: jntWpn_N bones outside `have` whose track is in every baked clip and leaves the bone's rest pose in at least one.
func (c *a3Ctx) a3PartBones(baked []*a3Baked, have map[int]bool) []int {
	var out []int
	for n, bone := range c.world.bones {
		if !a3PartBone.MatchString(bone.Name) || have[n] {
			continue
		}
		every := true
		for _, b := range baked {
			if !b.tracks.has(n) {
				every = false
			}
		}
		if !every {
			continue
		}
		rest := append(append([]float64(nil), bone.Position...), bone.Orientation...)
		moved := false
		for _, b := range baked {
			v := b.tracks.m[n]
			for i := range v {
				if math.Abs(v[i]-rest[i%a3Stride]) > 1e-4 {
					moved = true
					break
				}
			}
			if moved {
				break
			}
		}
		if moved {
			out = append(out, n)
		}
	}
	return out
}

func (c *a3Ctx) gadgetPartBones(plan *a3Plan, have []int) ([]int, error) {
	var baked []*a3Baked
	for _, ce := range plan.clips {
		cl, err := c.clip(c.clipPath(ce.src.dir, ce.src.stem))
		if err != nil {
			return nil, err
		}
		b, err := a3Bake(cl, c.world.bones, a3BakeOpts{})
		if err != nil {
			return nil, err
		}
		baked = append(baked, b)
	}
	h := map[int]bool{}
	for _, b := range have {
		h[b] = true
	}
	return c.a3PartBones(baked, h), nil
}

func a3WeaponPart(c *a3Ctx) ([]a3File, error) {
	ws, err := a3LoadWeapons(c.repo)
	if err != nil {
		return nil, err
	}
	var packs []*a3WaPack
	add := func(id string, plan *a3Plan) error {
		p, err := c.buildPlanPack(id, plan, "wa3p")
		if err != nil {
			return fmt.Errorf("%s: %w", id, err)
		}
		packs = append(packs, p)
		return nil
	}
	for _, id := range ws.loadout {
		if err := add(id, c.weaponPlan(ws, id)); err != nil {
			return nil, err
		}
	}
	for _, g := range a3GadgetPacks {
		plan := c.gadgetPlan(g[1])
		if len(plan.missing) > 0 {
			return nil, fmt.Errorf("%s: missing required clips %s", g[0], strings.Join(plan.missing, ","))
		}
		if err := add(g[0], plan); err != nil {
			return nil, err
		}
	}
	for _, l := range a3LauncherPacks {
		plan := c.launcherPlan(l)
		if len(plan.missing) > 0 {
			return nil, fmt.Errorf("%s: missing required clips %s", l.id, strings.Join(plan.missing, ","))
		}
		if err := add(l.id, plan); err != nil {
			return nil, err
		}
	}
	var files []a3File
	var rows []string
	for _, p := range packs {
		files = append(files, p.files...)
		var absent []string
		absent = append(absent, p.plan.missing...)
		for _, n := range p.plan.noFire {
			absent = append(absent, "("+n+" absent)")
		}
		ad := strings.Join(absent, ", ")
		if ad == "" {
			ad = "-"
		}
		rows = append(rows, fmt.Sprintf("| %s | %s | %d | %s | %d | `%s` |", p.id, p.plan.dir, len(p.plan.clips), ad, len(p.bin), a3Sha(p.bin)[:16]))
	}
	prov := "# Provenance: remote weapon action packs (wa3p)\n\nDerived. Built by `bc2export anim3p --only weapon-3p` (deterministic, no timestamps): one pack per loadout weapon, gadget and launcher at `data/common/wa3p/<id>/`.\n" +
		"Original 3P clips baked at 30 fps (upper body, no pelvis; aim pose grids of the loadout weapons); skeleton from soldiers.json.\n\n| Weapon | Anim dir | Clips | Missing | wa.bin bytes | wa.bin sha256 (16) |\n|---|---|---|---|---|---|\n" + strings.Join(rows, "\n") + "\n"
	return append(files, a3File{"PROVENANCE-wa3p.md", []byte(prov)}), nil
}

// ---- handitems-3p

type a3Item struct{ name, dir, pack string }

var a3HandItems = []a3Item{
	{"knife", "Knife", ""}, {"handgrenade", "HandGrenade", ""}, {"medkit", "MedKit", ""}, {"ammobox", "MedKit", "medkit"}, {"motionsensor", "MotionSensor", ""},
	{"c4", "C4_Explosives", ""}, {"c4_detonator", "C4_Detonator", ""}, {"defibrillator", "Defibrillator", ""}, {"at_mine", "AT_Mine", ""},
	{"mortar", "LaserDesignator", ""}, {"powertool", "PowerTool", ""}, {"tracerdart", "TracerDartGun", ""},
}

var a3NotClip = regexp.MustCompile(`(?i)^(HandsIk|Poses_)`)

func a3HandItemsPart(c *a3Ctx) ([]a3File, error) {
	w := c.world
	keepRun := c.keepRun()
	have := map[int]bool{}
	for _, b := range keepRun {
		have[b] = true
	}
	ix := c.index()
	var files []a3File
	var rows []string
	for _, it := range a3HandItems {
		if it.pack != "" {
			continue
		}
		id := "hi_" + it.name
		realDir := ix.animDirs[strings.ToLower(it.dir)]
		var names []string
		for _, real := range ix.animStems[strings.ToLower(it.dir)+"/3p"] {
			if !a3NotClip.MatchString(real) {
				names = append(names, real+".json")
			}
		}
		sort.Strings(names)
		type item struct {
			stem  string
			cl    *a3Clip
			delta bool
			baked *a3Baked
		}
		var list []*item
		for _, n := range names {
			stem := strings.TrimSuffix(n, ".json")
			cl, err := c.clip(c.clipPath(realDir, stem))
			if err != nil {
				return nil, err
			}
			list = append(list, &item{stem: stem, cl: cl, delta: cl.Type == "DeltaAnimation"})
		}
		var absBaked []*a3Baked
		for _, e := range list {
			if !e.delta {
				b, err := a3Bake(e.cl, w.bones, a3BakeOpts{})
				if err != nil {
					return nil, err
				}
				e.baked = b
				absBaked = append(absBaked, b)
			}
		}
		extra := c.a3PartBones(absBaked, have)
		keep := append(append([]int(nil), keepRun...), extra...)
		sort.Ints(keep)
		p := newA3Pack()
		var kinds []string
		for _, e := range list {
			name := e.stem
			baked := e.baked
			if e.delta {
				name = "delta_" + e.stem
				b, err := a3BakeDelta(e.cl, w.bones)
				if err != nil {
					return nil, err
				}
				baked = b
				kinds = append(kinds, name+" (delta)")
			} else {
				kinds = append(kinds, name)
			}
			var use []int
			for _, b := range keep {
				if !baked.tracks.has(b) {
					if e.delta {
						continue
					}
					return nil, fmt.Errorf("%s/%s: no track for bone %d %s", it.dir, e.stem, b, w.bones[b].Name)
				}
				use = append(use, b)
			}
			p.put(name, baked, use, baked.loopT, nil)
		}
		j, b := p.jsonText(id, false), p.bin()
		if len(b) > a3MaxBytes || len(j) > a3MaxBytes {
			return nil, fmt.Errorf("%s: output over 1 MiB", it.name)
		}
		dir := "wa3p/" + id
		files = append(files, a3File{dir + "/wa.json", j}, a3File{dir + "/wa.bin", b})
		rows = append(rows, fmt.Sprintf("| %s | %s | %s | %d | `%s` |", id, it.dir, strings.Join(kinds, ", "), len(b), a3Sha(b)[:16]))
	}
	prov := "# Provenance: studio-only hand item clip packs (hi_*)\n\nDerived. Built by `bc2export anim3p --only handitems-3p`: every 3P clip of each hand item's animation dir (except HandsIkPose and Poses_* aim grids), same bake as the other packs; an original DeltaAnimation is a raw additive delta named delta_<stem>. The game does not load these packs.\n\n" +
		"| Pack | Original dir | Clips | Bin bytes | sha256 (bin, 16) |\n|---|---|---|---|---|\n" + strings.Join(rows, "\n") + "\n"
	return append(files, a3File{"PROVENANCE-handitems-3p.md", []byte(prov)}), nil
}
