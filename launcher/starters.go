package main

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// WHIPLASH comes with stages but no fighters: every player adds their own.

// hasFighter says whether the player added at least one character that can be
// used online (a folder; a .zip only works offline).
func (a *app) hasFighter() bool {
	for _, d := range []string{"chars", "my_characters"} {
		es, _ := os.ReadDir(filepath.Join(a.base, d))
		for _, e := range es {
			if e.IsDir() && (d != "chars" || isAdded("chars/"+e.Name())) {
				if hasDef(filepath.Join(a.base, d, e.Name()), 1) {
					return true
				}
			}
		}
	}
	return false
}

func hasDef(dir string, deeper int) bool {
	es, _ := os.ReadDir(dir)
	for _, e := range es {
		if !e.IsDir() && strings.EqualFold(filepath.Ext(e.Name()), ".def") || e.IsDir() && deeper > 0 && hasDef(filepath.Join(dir, e.Name()), deeper-1) {
			return true
		}
	}
	return false
}

// starterStages tells the pick screen which stages everybody has.
func starterStages() string {
	var b strings.Builder
	b.WriteString("online.starterStage = {")
	for _, k := range sortedKeysOf(starters) {
		if n, ok := strings.CutPrefix(k, "stages/"); ok && strings.HasSuffix(n, ".def") {
			b.WriteString("['" + n + "'] = true, ")
		}
	}
	b.WriteString("}\n")
	return b.String()
}

func sortedKeysOf(m map[string]bool) []string {
	var o []string
	for k := range m {
		o = append(o, k)
	}
	sort.Strings(o)
	return o
}
