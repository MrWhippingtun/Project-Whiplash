package main

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// The starter fighters travel inside the program. Online everyone always has
// them, even after deleting or changing their folders in chars.

//go:embed starters.zip
var startersZip []byte

// addStarters puts the built-in fighters into the official game and remembers
// which ones the player took out of chars, so offline respects that.
func (a *app) addStarters() error {
	a.removed = map[string]bool{}
	for k := range starters {
		if strings.HasPrefix(k, "chars/") && !exists(filepath.Join(a.base, filepath.FromSlash(k))) {
			a.removed[k] = true
		}
	}
	for k := range a.official {
		if strings.HasPrefix(k, "chars/") {
			delete(a.official, k)
		}
	}
	z, err := zip.NewReader(bytes.NewReader(startersZip), int64(len(startersZip)))
	if err != nil {
		return err
	}
	for _, f := range z.File {
		if strings.HasSuffix(f.Name, "/") {
			continue
		}
		r, err := f.Open()
		if err != nil {
			return err
		}
		b, err := io.ReadAll(r)
		r.Close()
		if err != nil {
			return err
		}
		sum := sha256.Sum256(b)
		h := hex.EncodeToString(sum[:])
		dst := filepath.Join(a.home, "starters", filepath.FromSlash(f.Name))
		if have, _ := hashFile(dst); have != h {
			if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
				return err
			}
			os.Remove(dst)
			if err := os.WriteFile(dst, b, 0o644); err != nil {
				return err
			}
		}
		a.official[strings.ToLower(f.Name)] = entry{P: f.Name, S: int64(len(b)), H: h}
		a.offPath[h] = dst
	}
	return nil
}

// offlineRoster is the official game without the starters the player removed.
func (a *app) offlineRoster() manifest {
	m := manifest{}
	for k, e := range a.official {
		if p := strings.SplitN(k, "/", 3); len(p) == 3 && a.removed[p[0]+"/"+p[1]] {
			continue
		}
		m[k] = e
	}
	return m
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
