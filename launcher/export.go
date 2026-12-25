package main

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// exportMobile writes WHIPLASH's look and rules over a stock copy of the game,
// plus a list of the added files for the Android app's manifest.
func exportMobile(base, out string) error {
	mobile = true
	b, err := os.ReadFile(filepath.Join(base, "data", "ikemen1", "system.def"))
	if err != nil {
		return err
	}
	files := map[string][]byte{
		"data/ikemen1/system.def":    menuEdit("data/ikemen1/system.def", b),
		"data/title.sff":             titleArt,
		"data/balance.zss":           balance,
		"font/game-menu.def":         []byte(menuFont),
		"font/game-menu.ttf":         menuTTF,
		"font/game-menu-LICENSE.txt": fontLicense,
		"external/mods/online.lua":   []byte(luaMod),
		"external/icons/game.png":    icon,
	}
	var names []string
	for n, c := range files {
		p := filepath.Join(out, filepath.FromSlash(n))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(p, c, 0o644); err != nil {
			return err
		}
		if n != "data/ikemen1/system.def" {
			names = append(names, n)
		}
	}
	sort.Strings(names)
	return os.WriteFile(filepath.Join(out, "whiplash-manifest.txt"), []byte("\n"+strings.Join(names, "\n")+"\n"), 0o644)
}
