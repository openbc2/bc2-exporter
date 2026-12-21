//go:build windows

package main

import "golang.org/x/sys/windows/registry"

func regString(root registry.Key, path, name string, access uint32) string {
	k, err := registry.OpenKey(root, path, registry.QUERY_VALUE|access)
	if err != nil {
		return ""
	}
	defer k.Close()
	s, _, err := k.GetStringValue(name)
	if err != nil {
		return ""
	}
	return s
}

// gameCandidates: registry (EA install key, 64- and 32-bit view), Steam libraries, then the default folders.
func gameCandidates() []gameCand {
	var c []gameCand
	const ea = `SOFTWARE\WOW6432Node\EA Games\Battlefield Bad Company 2`
	if d := regString(registry.LOCAL_MACHINE, ea, "Install Dir", 0); d != "" {
		c = append(c, gameCand{`registry HKLM\` + ea, d})
	}
	const ea2 = `SOFTWARE\EA Games\Battlefield Bad Company 2`
	if d := regString(registry.LOCAL_MACHINE, ea2, "Install Dir", registry.WOW64_32KEY); d != "" {
		c = append(c, gameCand{`registry HKLM\` + ea2, d})
	}
	if d := regString(registry.LOCAL_MACHINE, ea2, "Install Dir", 0); d != "" {
		c = append(c, gameCand{`registry HKLM\` + ea2, d})
	}
	if s := regString(registry.CURRENT_USER, `Software\Valve\Steam`, "SteamPath", 0); s != "" {
		c = append(c, steamCandidates(s)...)
	}
	if s := regString(registry.LOCAL_MACHINE, `SOFTWARE\WOW6432Node\Valve\Steam`, "InstallPath", 0); s != "" {
		c = append(c, steamCandidates(s)...)
	}
	c = append(c,
		gameCand{"default folder", defaultGame},
		gameCand{"default folder (x86)", `C:\Program Files (x86)\EA Games\Battlefield Bad Company 2`},
	)
	return c
}
