package main

// The hud-icons pack (port of scripts/build-hud-icons.js): data/common/hud/{weapon-icons.dds, manifest.json, PROVENANCE.md}.
// The original weapon / gadget silhouette atlas of the HUD weapon panel: the atlas texture byte copy, the label -> atlas image id
// map read from the weaponicon SWF (Apt) frame labels, the pixel rects from atlas_meta, and the weapon-id -> label map from the
// SoldierWeaponData.Name of each weapon dbx. Every source is read from the game archives; no size / sha256 is compared (the manifest
// lists the measured ones). hiSources below is the path list of scripts/weapon-source-pins.json section hudIcons (order = manifest `files` order).
// The weapon table (hiWeapons) is derived from scripts/weapon-manifest.json (dbxDir / dbxMain ?? dbxDir) plus hand_grenade.
// The SWF (BIGF) container of Menu/weaponicon is split in memory like the misc step does.

import (
	"encoding/binary"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
)

func init() {
	registerAudioPack(audioPack{name: "hud-icons", dir: "common/hud", build: buildHudIcons})
}

// hiSources: the inputs in the order of the manifest's `files` rows (paths of the old export tree; sizes and hashes are measured).
var hiSources = []string{
	"textures/Menu/weaponicon_textures_Win32/atlas0.dds",
	"dbx/Menu/weaponicon_textures_Win32/atlas_meta.dbx.json",
	"dbx/Objects/Weapons/Handheld/RU_hg_MP443Grach/RU_hg_MP443Grach.dbx.json",
	"dbx/Objects/Weapons/Handheld/RU_lmg_PKM/RU_lmg_PKM.dbx.json",
	"dbx/Objects/Weapons/Handheld/BU_lmg_M60/BU_lmg_M60.dbx.json",
	"dbx/Objects/Weapons/Handheld/UL_rif_HK416/UL_rif_HK416.dbx.json",
	"dbx/Objects/Weapons/Handheld/RU_rif_AKS74u/RU_rif_AKS74u.dbx.json",
	"dbx/Objects/Weapons/Handheld/BU_smg_UMP/BU_smg_UMP.dbx.json",
	"dbx/Objects/Weapons/Handheld/UL_rif_FNSCARL/UL_rif_FNSCARL.dbx.json",
	"dbx/Objects/Weapons/Handheld/MEC_rif_9A91/MEC_rif_9A91.dbx.json",
	"dbx/Objects/Weapons/Handheld/UL_shg_SPAS12/UL_shg_SPAS-12.dbx.json",
	"dbx/Objects/Weapons/Handheld/US_sni_M24/US_sni_M24.dbx.json",
	"dbx/Objects/Weapons/Handheld/US_hg_M9Beretta/US_hg_M9Beretta.dbx.json",
	"dbx/Objects/Weapons/Handheld/BU_lmg_MG36/BU_lmg_MG36.dbx.json",
	"dbx/Objects/Weapons/Handheld/RU_sni_SV98/RU_sni_SV98.dbx.json",
	"dbx/Objects/Weapons/Handheld/HandGrenade/HandGrenade.dbx.json",
	"dbx/Objects/Weapons/Handheld/RU_at_RPG7/RU_at_RPG7.dbx.json",
	"misc/swf/Menu/weaponicon/weaponicon.apt",
	"misc/swf/Menu/weaponicon/weaponicon.const",
	"misc/swf/Menu/weaponicon/weaponicon.geo",
	"dbx/Objects/Weapons/Handheld/BU_lmg_MG3/BU_lmg_MG3.dbx.json",
	"dbx/Objects/Weapons/Handheld/BU_smg_PP2000/BU_smg_PP2000.dbx.json",
	"dbx/Objects/Weapons/Handheld/MEC_hg_MP412rex/MEC_hg_MP412rex.dbx.json",
	"dbx/Objects/Weapons/Handheld/RU_rgl_AEK971/RU_rgl_AEK971.dbx.json",
	"dbx/Objects/Weapons/Handheld/US_rif_XM8c/US_rif_XM8c.dbx.json",
	"dbx/Objects/Weapons/Handheld/US_rif_XM8lmg/US_rif_XM8lmg.dbx.json",
	"dbx/Objects/Weapons/Handheld/BU_rif_F2000/BU_rif_F2000.dbx.json",
	"dbx/Objects/Weapons/Handheld/BU_rif_Mk14EBR/BU_rif_Mk14EBR.dbx.json",
	"dbx/Objects/Weapons/Handheld/BU_smg_IMIUZI/BU_smg_IMIUZI.dbx.json",
	"dbx/Objects/Weapons/Handheld/MEC_rgl_SteyrAUG/MEC_rgl_SteyrAUG.dbx.json",
	"dbx/Objects/Weapons/Handheld/UL_lmg_FNMinimi/UL_lmg_FNMinimi.dbx.json",
	"dbx/Objects/Weapons/Handheld/BU_sni_VSSVintores/BU_sni_VSSVintores.dbx.json",
	"dbx/Objects/Weapons/Handheld/BU_sni_QBY88/BU_sni_QBY88.dbx.json",
	"dbx/Objects/Weapons/Handheld/MEC_sni_GOL/MEC_sni_GOL.dbx.json",
	"dbx/Objects/Weapons/Handheld/UL_sni_SVU/UL_sni_SVU.dbx.json",
	"dbx/Objects/Weapons/Handheld/MEC_lmg_QJY88/MEC_lmg_QJY88.dbx.json",
	"dbx/Objects/Weapons/Handheld/BU_rif_AN94Abakan/BU_rif_AN94Abakan.dbx.json",
	"dbx/Objects/Weapons/Handheld/BU_rif_M16A2/BU_rif_M16A2.dbx.json",
	"dbx/Objects/Weapons/Handheld/RU_shg_Saiga12/RU_shg_Saiga12.dbx.json",
	"dbx/Objects/Weapons/Handheld/BU_shg_USAS-12/BU_shg_USAS-12.dbx.json",
	"dbx/Objects/Weapons/Handheld/bu_rif_mk14ebr/bu_rif_mk14ebr.dbx.json",
	"dbx/Objects/Weapons/Handheld/BU_sni_M95/BU_sni_M95.dbx.json",
	"dbx/Objects/Weapons/Handheld/US_shg_Remington870MCS/US_shg_Remington870MCS.dbx.json",
	"dbx/Objects/Weapons/Handheld/BU_shg_Neostead/BU_shg_Neostead.dbx.json",
	"dbx/Objects/Weapons/Handheld/MEC_at_CarlGustaf/MEC_at_CarlGustaf.dbx.json",
	"dbx/Objects/Weapons/Handheld/US_at_M136/US_at_M136.dbx.json",
}

var hiWeapons = [][2]string{
	{"ru_lmg_pkm", "RU_lmg_PKM/RU_lmg_PKM"},
	{"bu_lmg_m60", "BU_lmg_M60/BU_lmg_M60"},
	{"ul_rif_hk416", "UL_rif_HK416/UL_rif_HK416"},
	{"ru_rif_aks74u", "RU_rif_AKS74u/RU_rif_AKS74u"},
	{"ru_hg_mp443grach", "RU_hg_MP443Grach/RU_hg_MP443Grach"},
	{"bu_smg_ump", "BU_smg_UMP/BU_smg_UMP"},
	{"ul_rif_fnscarl", "UL_rif_FNSCARL/UL_rif_FNSCARL"},
	{"mec_rif_9a91", "MEC_rif_9A91/MEC_rif_9A91"},
	{"ul_shg_spas12", "UL_shg_SPAS12/UL_shg_SPAS-12"},
	{"us_sni_m24", "US_sni_M24/US_sni_M24"},
	{"us_hg_m9beretta", "US_hg_M9Beretta/US_hg_M9Beretta"},
	{"bu_lmg_mg36", "BU_lmg_MG36/BU_lmg_MG36"},
	{"ru_sni_sv98", "RU_sni_SV98/RU_sni_SV98"},
	{"ru_at_rpg7", "RU_at_RPG7/RU_at_RPG7"},
	{"bu_lmg_mg3", "BU_lmg_MG3/BU_lmg_MG3"},
	{"bu_smg_pp2000", "BU_smg_PP2000/BU_smg_PP2000"},
	{"mec_hg_mp412rex", "MEC_hg_MP412rex/MEC_hg_MP412rex"},
	{"ru_rgl_aek971", "RU_rgl_AEK971/RU_rgl_AEK971"},
	{"us_rif_xm8c", "US_rif_XM8c/US_rif_XM8c"},
	{"us_rif_xm8lmg", "US_rif_XM8lmg/US_rif_XM8lmg"},
	{"us_rgl_xm8", "US_rgl_XM8/US_rgl_XM8"},
	{"bu_rif_g3", "BU_rif_G3/BU_rif_G3"},
	{"m1911a1", "Beach/M1911A1/M1911A1"},
	{"us_hg_m9-3", "US_hg_M9Beretta/US_hg_M9-3"},
	{"thompson", "Beach/Thompson/Thompson"},
	{"m1garand", "Beach/M1Garand/M1Garand"},
	{"bu_rif_f2000", "BU_rif_F2000/BU_rif_F2000"},
	{"bu_rif_mk14ebr", "BU_rif_Mk14EBR/BU_rif_Mk14EBR"},
	{"bu_smg_imiuzi", "BU_smg_IMIUZI/BU_smg_IMIUZI"},
	{"mec_rgl_steyraug", "MEC_rgl_SteyrAUG/MEC_rgl_SteyrAUG"},
	{"ul_lmg_fnminimi", "UL_lmg_FNMinimi/UL_lmg_FNMinimi"},
	{"bu_sni_qby88", "BU_sni_QBY88/BU_sni_QBY88"},
	{"mec_sni_gol", "MEC_sni_GOL/MEC_sni_GOL"},
	{"ul_sni_svu", "UL_sni_SVU/UL_sni_SVU"},
	{"bu_rif_an94abakan", "BU_rif_AN94Abakan/BU_rif_AN94Abakan"},
	{"bu_rif_m16a2", "BU_rif_M16A2/BU_rif_M16A2"},
	{"ru_shg_saiga12", "RU_shg_Saiga12/RU_shg_Saiga12"},
	{"bu_sni_vssvintores", "BU_sni_VSSVintores/BU_sni_VSSVintores"},
	{"mec_lmg_qjy88", "MEC_lmg_QJY88/MEC_lmg_QJY88"},
	{"bu_sni_m95", "BU_sni_M95/BU_sni_M95"},
	{"bu_shg_usas-12", "BU_shg_USAS-12/BU_shg_USAS-12"},
	{"us_shg_remington870mcs", "US_shg_Remington870MCS/US_shg_Remington870MCS"},
	{"bu_shg_neostead", "BU_shg_Neostead/BU_shg_Neostead"},
	{"mec_at_carlgustaf", "MEC_at_CarlGustaf/MEC_at_CarlGustaf"},
	{"us_at_m136", "US_at_M136/US_at_M136"},
	{"hand_grenade", "HandGrenade/HandGrenade"},
}

const hiIconsText = `
MP443 340 174 806 37 28
PKM 344 304 357 86 30
M60 326 353 387 84 29
M416 332 183 523 78 31
AKS74u 308 164 494 85 29
UMP 366 373 236 82 32
SCAR 354 211 350 93 30
9A91 302 165 96 87 22
SPAS12 356 275 603 79 26
M24 324 293 37 98 31
M9 318 154 777 44 29
MG36 336 256 227 91 32
SV98 360 0 618 102 23
HG-2 166 487 197 23 30
40mmgl 160 91 580 85 28
40mmsg 162 0 667 79 27
40mmsmk 164 87 660 79 27
AMMOBOX-1 146 0 793 46 30
MDK-112 172 198 777 43 29
DEFIB 154 0 586 75 32
MTN-55 176 253 715 52 30
DTN-4 156 227 683 59 31
RPG7 180 256 134 110 28
ATM-00 150 244 775 36 32
MRTR-5 174 0 823 43 27
PWR-700 178 197 838 35 29
KNV-1 168 88 715 79 24
TRCR-357 184 167 735 64 25
M136 148 156 760 88 17
M2CG 152 336 460 90 26
MG3 334 351 68 90 32
PP2000 346 350 567 73 28
MP412 338 50 792 44 29
AEK971 306 190 608 85 26
XM8C 378 444 541 65 29
XM8 LMG 374 0 694 88 24
G3 386 0 182 128 32
M95 328 128 246 120 32
VSS 372 102 608 88 26
QBU88 348 0 435 89 32
GOL 316 312 295 90 30
SVU 362 0 374 99 30
XM8 376 426 443 78 28
QJU88 350 189 380 91 30
F2000 314 180 440 89 29
Mk14EBR 388 0 214 128 32
UZI 370 423 511 66 30
M249 330 261 520 73 32
AN94 310 402 268 90 28
M16 322 176 582 87 26
S20K 352 0 641 87 26
USAS12 368 82 495 82 31
870MCS 304 167 715 86 20
NS2000 342 88 687 70 28
AUG 312 0 527 79 32
`

var hiDeckLabels = []string{"sp_nospec3", "sp_sprint", "sp_ammsupp", "sp_grsupp", "sp_expsupp", "sp_medheal", "sp_bodarm", "sp_buldmplus", "sp_expdmplus", "sp_medradius",
	"sp_lmg_r", "sp_lmg_s", "sp_assault_a", "sp_smg_a", "sp_lmg_aim", "sp_spscope", "sp_vehmosens", "sp_harveharm", "sp_vdamage", "sp_vreload", "sp_tnsmk", "sp_tnzm", "sp_coaxmg", "sp_shotgun_s", "sp_shotgun_c", "sp_sczmplus", "M16K", "UMPK", "MG3K", "M95K", "Garand", "M1A1 Thompson", "M1911", "M9-3"}

var hiKinds = [][2]string{{"gl40", "40mmgl"}, {"smoke", "40mmsmk"}, {"shg", "40mmsg"}}

// bigfFiles splits a BIGF container (the SWF resources) into name -> bytes.
func bigfFiles(d []byte) (map[string][]byte, error) {
	if len(d) < 16 || string(d[:4]) != "BIGF" {
		return nil, fmt.Errorf("no BIGF magic")
	}
	count := int(binary.BigEndian.Uint32(d[8:]))
	out := map[string][]byte{}
	p := 16
	for i := 0; i < count; i++ {
		off, n := int(binary.BigEndian.Uint32(d[p:])), int(binary.BigEndian.Uint32(d[p+4:]))
		e := p + 8
		for e < len(d) && d[e] != 0 {
			e++
		}
		if off+n > len(d) {
			return nil, fmt.Errorf("BIGF entry past end")
		}
		out[string(d[p+8:e])] = d[off : off+n]
		p = e + 1
	}
	return out, nil
}

// hiLabels is readWeaponIconLabels(apt, const, geo): label -> atlas image id of every textured labelled frame of the WeaponIcon sprite (483).
func hiLabels(apt, cnst, geo []byte) (labels map[string]int, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("apt: %v", r)
		}
	}()
	u := func(b []byte, o int) int { return int(binary.LittleEndian.Uint32(b[o:])) }
	cstr := func(o int) string {
		e := o
		for apt[e] != 0 {
			e++
		}
		return string(apt[o:e])
	}
	shapeImage := map[int]int{}
	for i, cnt := 0, u(geo, 0x18); i < cnt; i++ {
		shapeID := u(geo, 0x20+i*12)
		o := u(geo, u(geo, 0x20+i*12+8))
		for o+16 <= len(geo) && u(geo, o) == 1 && u(geo, o+4) == 2 {
			o += 16
		}
		if o+88 <= len(geo) && u(geo, o) == 5 && u(geo, o+4) == 2 {
			shapeImage[shapeID] = u(geo, o+80)
		}
	}
	const spriteID = 483
	movie := u(cnst, 20)
	if u(apt, movie) != 9 || u(apt, movie+4) != 0x9876543 {
		return nil, fmt.Errorf("apt: bad Movie header")
	}
	charCount, chars := u(apt, movie+20), u(apt, movie+24)
	if spriteID >= charCount {
		return nil, fmt.Errorf("apt: no character %d", spriteID)
	}
	sp := u(apt, chars+spriteID*4)
	if u(apt, sp) != 5 {
		return nil, fmt.Errorf("apt: character %d is not a sprite", spriteID)
	}
	frames, framesPtr := u(apt, sp+8), u(apt, sp+12)
	out := map[string]int{}
	for f := 0; f < frames; f++ {
		n, items := u(apt, framesPtr+f*8), u(apt, framesPtr+f*8+4)
		label, hasLabel := "", false
		shape, hasShape := 0, false
		for k := 0; k < n; k++ {
			o := u(apt, items+k*4)
			switch u(apt, o) {
			case 2:
				label, hasLabel = cstr(u(apt, o+4)), true
			case 3:
				shape, hasShape = u(apt, o+12), true
			}
		}
		if !hasLabel || !hasShape {
			continue
		}
		if img, ok := shapeImage[shape]; ok {
			out[label] = img
		}
	}
	return out, nil
}

func buildHudIcons(a *audioCtx) (files []audioFile, err error) {
	defer func() {
		if r := recover(); r != nil {
			if e, ok := r.(error); ok {
				err = e
				return
			}
			panic(r)
		}
	}()
	// what was read, for the manifest's `files` rows
	type hiRead struct {
		bytes int
		sha   string
	}
	read := map[string]hiRead{} // by lower-case path: hiSources lists one dbx under two spellings (two rows of the manifest)
	var extra []string // read but not in hiSources (another game build): listed after the table rows
	checkPin := func(path string, data []byte) {
		if _, ok := read[strings.ToLower(path)]; !ok {
			listed := false
			for _, p := range hiSources {
				listed = listed || strings.EqualFold(p, path)
			}
			if !listed {
				extra = append(extra, path)
			}
		}
		read[strings.ToLower(path)] = hiRead{len(data), sha256Hex(data)}
	}
	const atlasPath, metaPath = "textures/Menu/weaponicon_textures_Win32/atlas0.dds", "dbx/Menu/weaponicon_textures_Win32/atlas_meta.dbx.json"
	atlas, e := a.texDDS("Menu/weaponicon_textures_Win32/atlas0")
	if e != nil {
		return nil, e
	}
	checkPin(atlasPath, atlas)
	mjs, mdoc, e := a.dbxFile("Menu/weaponicon_textures_Win32/atlas_meta.dbx")
	if e != nil {
		return nil, e
	}
	checkPin(metaPath, mjs)
	swfRec := a.sc.store.index["menu/weaponicon.res"]
	if swfRec == nil {
		return nil, fmt.Errorf("source misc/swf/Menu/weaponicon: missing")
	}
	swfData, e := swfRec.read()
	if e != nil {
		return nil, e
	}
	parts, e := bigfFiles(swfData)
	if e != nil {
		return nil, e
	}
	const aptBase = "misc/swf/Menu/weaponicon/weaponicon"
	var aptB [3][]byte
	for i, ext := range []string{"apt", "const", "geo"} {
		aptB[i] = parts["weaponicon."+ext]
		if aptB[i] == nil {
			return nil, fmt.Errorf("source %s.%s: missing in the SWF", aptBase, ext)
		}
		checkPin(aptBase+"."+ext, aptB[i])
	}
	// DDS: uncompressed BGRA8, 512 x 1024
	if len(atlas) < 128 || string(atlas[:4]) != "DDS " {
		return nil, fmt.Errorf("atlas: not a DDS")
	}
	h, w := int(binary.LittleEndian.Uint32(atlas[12:])), int(binary.LittleEndian.Uint32(atlas[16:]))
	if binary.LittleEndian.Uint32(atlas[0x58:]) != 32 || binary.LittleEndian.Uint32(atlas[0x5c:]) != 0xff0000 || binary.LittleEndian.Uint32(atlas[0x60:]) != 0xff00 ||
		binary.LittleEndian.Uint32(atlas[0x64:]) != 0xff || binary.LittleEndian.Uint32(atlas[0x68:]) != 0xff000000 || len(atlas) != 128+w*h*4 {
		return nil, fmt.Errorf("atlas: not uncompressed BGRA8")
	}
	if w != 512 || h != 1024 {
		return nil, fmt.Errorf("atlas is %dx%d", w, h)
	}
	// atlas_meta rects
	rects := map[int][4]int{}
	for _, inst := range mdoc.Tree[0].Children {
		if inst.Tag != "instance" || inst.Attrs["type"] != "UI.UITextureAtlasInfo" {
			continue
		}
		f := sdFields(inst)
		id, perr := strconv.Atoi(sdText(f["TextureFile"]))
		var v [4]float64
		for i, k := range []string{"MinU", "MaxU", "MinV", "MaxV"} {
			x, ok := sdNum(f[k])
			if !ok {
				perr = fmt.Errorf("x")
			}
			v[i] = x
		}
		if perr != nil {
			return nil, fmt.Errorf("atlas_meta: bad UITextureAtlasInfo")
		}
		raw := [4]float64{v[0] * 512, v[1] * 512, v[2] * 1024, v[3] * 1024}
		var r [4]int
		for i := range raw {
			r[i] = int(math.Floor(raw[i] + 0.5))
			if math.Abs(raw[i]-float64(r[i])) >= 1e-3 {
				return nil, fmt.Errorf("atlas_meta: image %d has a fractional edge", id)
			}
		}
		rects[id] = [4]int{r[0], r[2], r[1] - r[0], r[3] - r[2]}
	}
	labelImage, e := hiLabels(aptB[0], aptB[1], aptB[2])
	if e != nil {
		return nil, e
	}
	icons := om()
	rectOf := func(r [4]int) []any { return []any{r[0], r[1], r[2], r[3]} }
	for _, line := range strings.Split(strings.TrimSpace(hiIconsText), "\n") {
		t := strings.Split(line, " ")
		tail := t[len(t)-5:]
		label := strings.Join(t[:len(t)-5], " ")
		var n [5]int
		for i := range n {
			n[i], _ = strconv.Atoi(tail[i])
		}
		img, ok := labelImage[label]
		if !ok || img != n[0] {
			return nil, fmt.Errorf("icon %s: apt reader says image %d, ICONS table says %d", label, img, n[0])
		}
		r, ok := rects[n[0]]
		if !ok {
			return nil, fmt.Errorf("icon %s: image %d not in atlas_meta", label, n[0])
		}
		if r != [4]int{n[1], n[2], n[3], n[4]} {
			return nil, fmt.Errorf("icon %s: atlas_meta rect %v differs from the report rect %v", label, r, n[1:])
		}
		icons.set(label, rectOf(r))
	}
	order := append([][2]string(nil), hiWeapons...)
	idx := func(rel string) int {
		for i, p := range hiSources {
			if p == "dbx/Objects/Weapons/Handheld/"+rel+".dbx.json" {
				return i
			}
		}
		return math.MaxInt32
	}
	sort.SliceStable(order, func(i, j int) bool { return idx(order[i][1]) < idx(order[j][1]) })
	byWeaponID := om()
	for _, wp := range order {
		part := "Objects/Weapons/Handheld/" + wp[1]
		js, doc, e := a.dbxFile(part + ".dbx")
		if e != nil {
			return nil, e
		}
		checkPin("dbx/"+part+".dbx.json", js)
		name := ""
		for _, c := range doc.Tree[0].Children {
			if c.Tag == "instance" && c.Attrs["type"] == "GameSharedResources.SoldierWeaponData" {
				for _, f := range c.Children {
					if f.Attrs["name"] == "Name" && f.Text != nil {
						name = *f.Text
						break
					}
				}
				break
			}
		}
		if name == "" {
			return nil, fmt.Errorf("weapon %s: %s.dbx.json has no SoldierWeaponData.Name", wp[0], wp[1])
		}
		if !icons.has(name) {
			img, ok := labelImage[name]
			r, ok2 := rects[img]
			if !ok || !ok2 {
				return nil, fmt.Errorf("weapon %s: HUD icon '%s' (SoldierWeaponData.Name) is not a textured frame label of weaponicon.apt", wp[0], name)
			}
			icons.set(name, rectOf(r))
		}
		byWeaponID.set(wp[0], name)
	}
	kinds := om()
	for _, k := range hiKinds {
		if !icons.has(k[1]) {
			return nil, fmt.Errorf("kind icon %s missing", k[1])
		}
		kinds.set(k[0], k[1])
	}
	for _, label := range hiDeckLabels {
		img, ok := labelImage[label]
		r, ok2 := rects[img]
		if !ok || !ok2 {
			return nil, fmt.Errorf("deploy icon %s: not a textured frame label of weaponicon.apt", label)
		}
		if !icons.has(label) {
			icons.set(label, rectOf(r))
		}
	}
	// alpha convention over the rects of every label
	pre, straight := 0, 0
	for _, v := range icons.vals {
		r := v.([]any)
		x, y, rw, rh := r[0].(int), r[1].(int), r[2].(int), r[3].(int)
		for j := y; j < y+rh; j++ {
			for i := x; i < x+rw; i++ {
				o := 128 + (j*512+i)*4
				al := int(atlas[o+3])
				if al == 0 || al == 255 {
					continue
				}
				if max(int(atlas[o]), int(atlas[o+1]), int(atlas[o+2])) <= al+2 {
					pre++
				} else {
					straight++
				}
			}
		}
	}
	kind := "mixed"
	switch {
	case pre+straight == 0:
		kind = "unknown"
	case pre >= 9*straight:
		kind = "premultiplied"
	case straight >= 9*pre:
		kind = "straight"
	}
	var fileRows []any
	var rows []string
	for _, path := range append(append([]string{}, hiSources...), extra...) {
		p, ok := read[strings.ToLower(path)]
		if !ok {
			continue // a weapon of the table this game build does not have
		}
		name := path[strings.LastIndex(path, "/")+1:]
		fileRows = append(fileRows, om("name", name, "bytes", p.bytes, "sha256", p.sha, "source", "EXP/"+path))
		rows = append(rows, fmt.Sprintf("| %s | %d | %s | EXP/%s |", name, p.bytes, p.sha, path))
	}
	manifest := []byte(jsStringify(om("version", 1, "image", "weapon-icons.dds", "width", w, "height", h, "format", "BGRA8", "alpha", kind,
		"icons", icons, "byWeaponId", byWeaponID, "kinds", kinds, "files", fileRows), 1) + "\n")
	prov := bt(fmt.Sprintf(`# data/common/hud provenance

Generated by §bc2export audio --only hud-icons§ (bc2-exporter; deterministic, no timestamps). Derived data for the HUD weapon panel (client/weapon-panel.js). Served at §/map/hud/<name>§.
Sources: the game archives (EXP/<path> below = the path of the same file in the export tree). The inputs are the path list hiSources of the Go code; nothing is compared with a pin, the sizes and hashes listed are measured in this run.

- §weapon-icons.dds§: byte copy of the weapon icon atlas (512x1024, uncompressed BGRA8, white silhouettes). Partial-alpha pixels inside the used icons: %d premultiplied-looking, %d straight-looking => manifest §alpha: %s§.
- §manifest.json§: §icons§ = label -> [x, y, w, h] atlas pixels (%d labels); §byWeaponId§ = OUR weapon id -> label; §kinds§ = underbarrel mode -> label.
- Method : the label -> atlas image id comes from the weaponicon.apt frame labels (ICONS table of the report = cross-check); the pixel rect of an image id is the exact-integer UV box of its
  UITextureAtlasInfo in atlas_meta.dbx.json (TextureFile = image id), cross-checked against the rect listed in the report for the ICONS rows (a mismatch fails the build).
- Name key : the label equals §GameSharedResources.SoldierWeaponData.Name§ of the weapon dbx for every weapon of our loadout (checked at build). The three 40 mm kinds (40mmgl / 40mmsg / 40mmsmk) have their own frames; the kind is chosen by the underbarrel variant (inferred).
- (inferred): the atlas RGB is premultiplied-looking (see the alpha count above); the runtime call that picks a frame by Name is not read yet. (unverified): the HUD font is not in the export (the panel uses a system font).

| file | bytes | sha256 | source |
|---|---|---|---|
%s
`, pre, straight, kind, len(icons.keys), strings.Join(rows, "\n")))
	dir := audioDir("hud-icons")
	return []audioFile{{dir + "/weapon-icons.dds", atlas}, {dir + "/manifest.json", manifest}, {dir + "/PROVENANCE.md", []byte(prov)}}, nil
}
