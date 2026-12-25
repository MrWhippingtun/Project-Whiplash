package main

import (
	_ "embed"
	"os"
	"path/filepath"
	"strings"
)

// uiPrefs is the Menu Style the player picked in Settings (written by ui.lua).
var uiPrefs = map[string]string{}

var accents = map[string]string{"red": "255, 72, 104", "orange": "255, 140, 40", "gold": "255, 205, 60", "green": "70, 220, 120", "blue": "80, 160, 255", "purple": "170, 110, 255", "pink": "255, 110, 200", "white": "255, 255, 255"}

//go:embed ui.lua
var uiMod string

func loadUI(game string) {
	uiPrefs = map[string]string{}
	b, _ := os.ReadFile(filepath.Join(game, "save", "ui.txt"))
	for _, l := range strings.Split(string(b), "\n") {
		if k, v, ok := strings.Cut(strings.TrimSpace(l), "="); ok {
			uiPrefs[k] = v
		}
	}
}

func uiTitle(base map[string]string) map[string]string {
	m := map[string]string{}
	for k, v := range base {
		m[k] = v
	}
	if c := accents[uiPrefs["accent"]]; c != "" {
		m["menu.boxcursor.col"] = c
	}
	if uiPrefs["side"] == "right" {
		m["menu.pos"] = "900, 356"
	}
	size := map[string][3]string{"small": {"0.8, 0.8", "0, 42", "-24,-30,-16,2"}, "large": {"1.18, 1.18", "0, 56", "-24,-43,-16,4"}}[uiPrefs["size"]]
	if size[0] != "" {
		m["menu.item.scale"], m["menu.item.active.scale"] = size[0], size[0]
		m["menu.item.spacing"], m["menu.boxcursor.coords"] = size[1], size[2]
	}
	return m
}

func uiOption() map[string]string {
	if c := accents[uiPrefs["accent"]]; c != "" {
		return map[string]string{"menu.boxcursor.col": c}
	}
	return nil
}

func uiTitleBG() string {
	if i := strings.Index(titleBG, "[TitleBG Name]"); uiPrefs["logo"] == "hide" && i > 0 {
		return strings.TrimSpace(titleBG[:i])
	}
	return titleBG
}
