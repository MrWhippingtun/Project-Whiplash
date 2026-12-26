package main

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sort"
	"strings"
)

// Friend matches let you both use a custom character only when you both have
// the very same one. Nothing is downloaded here; that's Custom Characters.

// customUnits groups the files our roster doesn't already have by character or
// stage. The digest ignores where the folder sits, so a copy from the mod page
// matches one that was added by hand.
func (a *app) customUnits(m manifest) (files map[string][]planned, digest map[string]string) {
	files, digest = map[string][]planned{}, map[string]string{}
	for _, x := range merge(a.official, m) {
		if x.fromGuest {
			files[x.unit] = append(files[x.unit], x)
		}
	}
	for u, fs := range files {
		sort.Slice(fs, func(i, j int) bool { return strings.ToLower(fs[i].P) < strings.ToLower(fs[j].P) })
		h := sha256.New()
		for _, x := range fs {
			fmt.Fprintln(h, strings.TrimPrefix(strings.ToLower(x.P), u), x.H)
		}
		digest[u] = hex.EncodeToString(h.Sum(nil))
	}
	return
}
