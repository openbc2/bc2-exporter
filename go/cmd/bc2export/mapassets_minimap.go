package main

import (
	"fmt"
	"path"
)

var maIcons = maSrc{rel: "textures/Menu/minimap/icons0.dds"}

func maMinimapMapping(m string) maObj {
	if m == "arica" {
		return maObj{{"pxPerMetre", 1}, {"originPx", []any{1027, 1023}}, {"axes", maObj{{"x", -1}, {"z", -1}}},
			{"orientation", "certain (XOR 9.6% vs next 24.7%)"},
			{"uncertainty", maObj{{"scale", "1.00 +-0.03"}, {"originPxEach", 8}, {"note", "orientation certain; scale/offset from coast + lake + roads, independent estimators scatter about 6-7 px RMS"}}}}
	}
	return maObj{{"pxPerMetre", 1}, {"originPx", []any{1023, 1023}}, {"axes", maObj{{"x", -1}, {"z", -1}}},
		{"orientation", "fitted, not from original data: rot180 clearly peaked (score 0.931 vs next orientation 0.174; scale 1.000 beats 0.975 / 1.025 at 0.859 / 0.885)"},
		{"uncertainty", maObj{{"scale", "1.00 +-0.025"}, {"originPxEach", 9}, {"note", "fitted, not from original data; offset estimators (water, building footprints, combined) scatter 7 px"}}}}
}

func maRunMinimap(args []string) error {
	a, err := maParse("minimap", args)
	if err != nil {
		return err
	}
	var tex maSrc
	switch a.mapID {
	case "arica":
		tex = maSrc{rel: "textures/Levels/MP_006/UI/minimapTexture.dds"}
	case "oasis":
		tex = maSrc{rel: "textures/Levels/BC1_Oasis/UI/minimapTexture.dds"}
	default:
		return fmt.Errorf("minimap: unknown map %q (known: arica, oasis)", a.mapID)
	}
	root := a.data + "/fe/" + a.mapID
	var files []maFile
	var listed []any
	for _, p := range []maSrc{tex, maIcons} {
		buf, err := maReadSrc(root, p)
		if err != nil {
			return err
		}
		name := path.Base(p.rel)
		files = append(files, maFile{"/" + a.mapID + "/minimap/" + name, buf})
		listed = append(listed, maObj{{"name", name}, {"bytes", len(buf)}, {"sha256", maSha(buf)}, {"source", p.rel}})
	}
	manifest := maObj{{"version", 1}, {"image", "minimapTexture.dds"}, {"icons", "icons0.dds"}, {"imageSize", []any{2048, 2048}}, {"mapping", maMinimapMapping(a.mapID)}, {"files", listed}}
	files = append(files, maFile{"/" + a.mapID + "/minimap/manifest.json", []byte(maStringify(manifest) + "\n")})
	for i := range files {
		files[i].path = files[i].path[1:]
	}
	return maEmit("minimap", a, files)
}
