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
	sff, err := os.ReadFile(filepath.Join(base, "data", "ikemen1", "system.sff"))
	if err != nil {
		return err
	}
	if sff, err = addBoxes(sff); err != nil {
		return err
	}
	fight, err := os.ReadFile(filepath.Join(base, "data", "fight.def"))
	if err != nil {
		return err
	}
	files := map[string][]byte{
		"data/ikemen1/system.def":    menuEdit("data/ikemen1/system.def", b),
		"data/ikemen1/system.sff":    sff,
		"data/fight.def":             menuEdit("data/fight.def", fight),
		"data/title.sff":             titleArt,
		"data/balance.zss":           balance,
		"font/game-menu.def":         []byte(fontDef("Oswald SemiBold", "game-menu.ttf", 40)),
		"font/game-name.def":         []byte(fontDef("Oswald SemiBold", "game-menu.ttf", 36)),
		"font/game-small.def":        []byte(fontDef("Oswald Medium", "game-small.ttf", 26)),
		"font/game-small.ttf":        smallTTF,
		"font/game-bar.def":          []byte(fontDef("Oswald Medium", "game-small.ttf", 24)),
		"font/game-tiny.def":         []byte(fontDef("Oswald Medium", "game-small.ttf", 18)),
		"font/game-menu.ttf":         menuTTF,
		"font/game-menu-LICENSE.txt": fontLicense,
		"external/mods/online.lua":   []byte(luaMod),
		"external/mods/ui.lua":       []byte(uiMod),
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
		if !strings.HasPrefix(n, "data/ikemen1/") && n != "data/fight.def" {
			names = append(names, n)
		}
	}
	sort.Strings(names)
	return os.WriteFile(filepath.Join(out, "whiplash-manifest.txt"), []byte("\n"+strings.Join(names, "\n")+"\n"), 0o644)
}
