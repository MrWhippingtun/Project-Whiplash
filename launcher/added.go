package main

import (
	"bytes"
	_ "embed"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// Adding a character is just dropping its folder into chars (or a stage into
// stages). Anything there that isn't on the starter list counts as added: it is
// in every offline mode, and online it follows the custom character rules, so it
// never stops two people from playing each other.

//go:embed starters.txt
var starterFile string

var starters = func() map[string]bool {
	m := map[string]bool{}
	for _, l := range strings.Fields(starterFile) {
		m[strings.ToLower(l)] = true
	}
	return m
}()

// isAdded says whether a shared path belongs to something the player added.
func isAdded(key string) bool {
	p := strings.SplitN(strings.ToLower(key), "/", 3)
	return len(p) > 1 && (p[0] == "chars" || p[0] == "stages") && !starters[p[0]+"/"+p[1]] && p[1] != "readme.txt"
}

// addedNow describes what is in the folders right now; empty means nothing was
// added. It only looks at names and dates, so it is quick enough to ask often.
func (a *app) addedNow() string {
	var b strings.Builder
	for _, d := range []string{"chars", "stages", "my_characters", "my_stages"} {
		es, _ := os.ReadDir(filepath.Join(a.base, d))
		for _, e := range es {
			if ignorable(e.Name()) || (d == "chars" || d == "stages") && !isAdded(d+"/"+e.Name()) {
				continue
			}
			if st, err := e.Info(); err == nil {
				fmt.Fprintln(&b, d, e.Name(), st.Size(), st.ModTime().UnixNano())
			}
		}
	}
	return b.String()
}

// scanMine lists everything the player added, wherever they put it.
func (a *app) scanMine() (manifest, map[string]string, error) {
	m, paths, err := scan(map[string]string{"chars": filepath.Join(a.base, "chars"), "stages": filepath.Join(a.base, "stages")}, filepath.Join(a.home, "added_files.json"))
	if err != nil {
		return nil, nil, err
	}
	for k := range m {
		if !isAdded(k) {
			delete(m, k)
		}
	}
	more, morePaths, err := scan(map[string]string{"chars": filepath.Join(a.base, "my_characters"), "stages": filepath.Join(a.base, "my_stages")}, filepath.Join(a.home, "my_files.json"))
	if err != nil {
		return nil, nil, err
	}
	for k, x := range merge(m, more) {
		m[k] = x.entry
	}
	for k := range m {
		if p := strings.SplitN(k, "/", 3); a.broken[p[0]+"/"+p[1]] {
			delete(m, k)
		}
	}
	for h, p := range morePaths {
		paths[h] = p
	}
	return m, paths, nil
}

var disguised = regexp.MustCompile(`(?im)^([ \t]*(?:st\w*|cns|cmd|anim)[ \t]*=[ \t]*)([^;\r\n"/\\:]+)\.(dll|exe|bat|com|scr|sys)\b`)

// tidyAdded helps characters whose maker gave a text file a program's ending
// (common1.dll). Such files are never shared or used, so the character would
// break. If it really is text, it gets a .cns copy and the .def points to that.
func tidyAdded(chars string) {
	defs, _ := filepath.Glob(filepath.Join(chars, "*", "*.def"))
	more, _ := filepath.Glob(filepath.Join(chars, "*", "*", "*.def"))
	for _, def := range append(defs, more...) {
		b, err := os.ReadFile(def)
		if err != nil || len(b) > 1<<20 {
			continue
		}
		fixed := disguised.ReplaceAllFunc(b, func(l []byte) []byte {
			m := disguised.FindSubmatch(l)
			dir, name := filepath.Dir(def), strings.TrimSpace(string(m[2]))
			text, err := os.ReadFile(filepath.Join(dir, name+"."+string(m[3])))
			to := filepath.Join(dir, name+".cns")
			if err != nil || len(text) > 8<<20 || bytes.IndexByte(text, 0) >= 0 || bytes.HasPrefix(text, []byte("MZ")) {
				return l
			}
			if have, err := os.ReadFile(to); err == nil && !bytes.Equal(have, text) {
				return l
			} else if err != nil && os.WriteFile(to, text, 0o644) != nil {
				return l
			}
			return []byte(string(m[1]) + name + ".cns")
		})
		if !bytes.Equal(fixed, b) && os.WriteFile(def+".tmp", fixed, 0o644) == nil {
			os.Rename(def+".tmp", def)
		}
	}
}

// offlineCopy picks what to open for playing alone: the copy with the added
// characters if there are any, else the starter game.
func (a *app) offlineCopy() string {
	tidyAdded(filepath.Join(a.base, "chars"))
	now := a.addedNow()
	a.mu.Lock()
	if now != a.soloHas {
		a.broken = map[string]bool{} // something changed, so give everything another try
	}
	a.soloHas = now
	a.mu.Unlock()
	if now == "" {
		return "official"
	}
	if err := a.buildSolo(); err != nil {
		a.lines = []string{"Couldn't load your added characters.", modText(err.Error())}
		return "official"
	}
	return "custom"
}

var crashName = regexp.MustCompile(`(?i)\b((?:chars|stages)/[^/:\r\n]+)`)

// blame finds the added character or stage the engine's newest log complains
// about and leaves it out from now on. It returns its name, or "".
func (a *app) blame(dir string, since time.Time) string {
	fs, _ := filepath.Glob(filepath.Join(dir, "save", "logs", "*"))
	var newest string
	last := since
	for _, f := range fs {
		if st, err := os.Stat(f); err == nil && !st.ModTime().Before(last) {
			newest, last = f, st.ModTime()
		}
	}
	b, err := os.ReadFile(newest)
	if err != nil {
		return ""
	}
	for _, m := range crashName.FindAllSubmatch(bytes.ReplaceAll(b, []byte("\\"), []byte("/")), -1) {
		k := strings.ToLower(string(m[1]))
		if isAdded(k) && !a.broken[k] {
			a.broken[k] = true
			return modText(string(m[1][strings.IndexByte(string(m[1]), '/')+1:]))
		}
	}
	return ""
}
