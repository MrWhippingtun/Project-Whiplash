package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"
)

type entry struct {
	P string `json:"p"` // path with forward slashes
	S int64  `json:"s"`
	H string `json:"h"` // sha256
}

type manifest map[string]entry // key: lower-case path

var sharedDirs = []string{"chars", "stages", "data", "font", "sound", "video"}

// Programs and scripts are never sent, accepted or used from a friend.
// (.cmd is a MUGEN move list, so it has to be allowed; nothing here runs it.)
var badExt = func() map[string]bool {
	m := map[string]bool{}
	for _, e := range strings.Fields("exe dll com bat vbs vbe js jse mjs wsf wsh ps1 psm1 psd1 msi msp msix appx scr pif cpl lnk url reg hta jar lua luac sys ocx drv inf chm application gadget sct sh py pyw so dylib iso img vhd vhdx appref-ms settingcontent-ms library-ms search-ms scf") {
		m["."+e] = true
	}
	return m
}()

var reserved = regexp.MustCompile(`(?i)^(con|prn|aux|nul|com[0-9¹²³]|lpt[0-9¹²³]|conin\$|conout\$)( *\..*)?$`)

// safePath says whether a path from the other computer may be written here.
func safePath(p string) bool {
	if len(p) > 400 || !utf8.ValidString(p) || p != path.Clean(p) || strings.ContainsAny(p, "\\:*?\"<>|") {
		return false
	}
	parts := strings.Split(p, "/")
	if len(parts) < 2 {
		return false
	}
	ok := false
	for _, d := range sharedDirs {
		ok = ok || parts[0] == d
	}
	if !ok {
		return false
	}
	for _, s := range parts {
		if s == "" || s == "." || s == ".." || strings.HasSuffix(s, ".") || strings.HasSuffix(s, " ") || reserved.MatchString(s) {
			return false
		}
		for _, r := range s {
			if r < 32 || r == 127 {
				return false
			}
		}
	}
	return !badExt[strings.ToLower(path.Ext(p))]
}

func ignorable(name string) bool {
	switch strings.ToLower(name) {
	case "thumbs.db", "desktop.ini", ".ds_store", ".keep":
		return true
	}
	return false
}

var hexHash = regexp.MustCompile(`^[0-9a-f]{64}$`)

func (m manifest) check() error {
	var sum int64
	for k, e := range m {
		if !safePath(e.P) || k != strings.ToLower(e.P) || e.S < 0 || !hexHash.MatchString(e.H) {
			return fmt.Errorf("your friend's list has a file that isn't allowed: %q", e.P)
		}
		sum += e.S
		if sum < 0 {
			return errors.New("bad file list")
		}
	}
	return nil
}

func hashFile(p string) (string, error) {
	f, err := os.Open(p)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

type hashMemo struct {
	S, T int64
	H    string
}

// scan lists everything shareable in the game folder. Hashes are remembered
// between runs so big collections are only read once.
func scan(dirs map[string]string, memoFile string) (manifest, map[string]string, error) {
	paths := map[string]string{} // hash -> file on this computer
	memo := map[string]hashMemo{}
	if b, err := os.ReadFile(memoFile); err == nil {
		json.Unmarshal(b, &memo)
	}
	fresh := map[string]hashMemo{}
	m := manifest{}
	for d, root := range dirs { // shared name -> real folder
		err := filepath.WalkDir(root, func(p string, de fs.DirEntry, err error) error {
			if err != nil {
				if errors.Is(err, fs.ErrNotExist) {
					return nil
				}
				return err
			}
			if de.IsDir() {
				if de.Name() == ".git" {
					return filepath.SkipDir
				}
				return nil
			}
			if !de.Type().IsRegular() || ignorable(de.Name()) {
				return nil
			}
			rel, _ := filepath.Rel(root, p)
			rel = d + "/" + filepath.ToSlash(rel)
			if !safePath(rel) {
				return nil
			}
			st, err := de.Info()
			if err != nil {
				return err
			}
			x := memo[rel]
			if x.H == "" || x.S != st.Size() || x.T != st.ModTime().UnixNano() {
				h, err := hashFile(p)
				if err != nil {
					return fmt.Errorf("can't read %s: %w", rel, err)
				}
				x = hashMemo{st.Size(), st.ModTime().UnixNano(), h}
			}
			fresh[rel] = x
			m[strings.ToLower(rel)] = entry{rel, x.S, x.H}
			paths[x.H] = p
			return nil
		})
		if err != nil {
			return nil, nil, err
		}
	}
	if b, err := json.Marshal(fresh); err == nil {
		os.WriteFile(memoFile, b, 0o644)
	}
	return m, paths, nil
}

// unitOf names the thing a file belongs to: a character folder, a stage, or "" for core files.
type units struct{ defDirs map[string]bool }

func (m manifest) units() units {
	u := units{map[string]bool{}}
	for k := range m {
		if strings.HasPrefix(k, "chars/") && strings.HasSuffix(k, ".def") {
			u.defDirs[path.Dir(k)] = true
		}
	}
	return u
}

func (u units) of(key string) string {
	parts := strings.Split(key, "/")
	switch parts[0] {
	case "chars":
		if len(parts) == 2 {
			return key
		}
		for i := 2; i < len(parts); i++ { // shallowest folder holding a .def
			if d := strings.Join(parts[:i], "/"); u.defDirs[d] {
				return d
			}
		}
		return strings.Join(parts[:2], "/")
	case "stages":
		if len(parts) > 2 {
			return parts[0] + "/" + parts[1]
		}
		return strings.TrimSuffix(key, path.Ext(key))
	case "sound":
		return key
	}
	return ""
}

type planned struct {
	entry
	unit      string
	fromGuest bool
}

// merge decides what the shared game contains. Both computers run it on the same
// two lists and get the same answer: the host's version wins any clash.
func merge(host, guest manifest) map[string]planned {
	out := map[string]planned{}
	hu, gu := host.units(), guest.units()
	taken := map[string]bool{}
	for k, e := range host {
		u := hu.of(k)
		out[k] = planned{e, u, false}
		if strings.HasPrefix(k, "chars/") {
			for d := k; d != "chars" && d != "."; d = path.Dir(d) {
				taken[d] = true
			}
		}
	}
	for k, e := range guest {
		top := strings.SplitN(k, "/", 2)[0]
		if top != "chars" && top != "stages" && top != "sound" {
			continue // screenpack, fonts and rules come from the host
		}
		if _, dup := out[k]; dup {
			continue
		}
		u := gu.of(k)
		if top == "chars" && taken[u] {
			continue
		}
		out[k] = planned{e, u, true}
	}
	// a file may not share its path with a folder
	for k := range out {
		for d := path.Dir(k); d != "."; d = path.Dir(d) {
			if _, bad := out[d]; bad {
				delete(out, k)
				break
			}
		}
	}
	return out
}

type want struct {
	unit  string
	name  string
	bytes int64
	files []planned
}

// missing groups what this computer still has to download.
func missing(plan map[string]planned, have func(h string) bool) (core want, extra []want) {
	core.name = "game files"
	by := map[string]*want{}
	seen := map[string]bool{}
	keys := make([]string, 0, len(plan))
	for k := range plan {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		p := plan[k]
		if have(p.H) || seen[p.H] {
			continue
		}
		seen[p.H] = true
		if p.unit == "" {
			core.files = append(core.files, p)
			core.bytes += p.S
			continue
		}
		w := by[p.unit]
		if w == nil {
			n := strings.Split(p.P, "/")
			w = &want{unit: p.unit, name: strings.Join(n[:min(len(n), strings.Count(p.unit, "/")+1)], "/")}
			by[p.unit] = w
		}
		w.files = append(w.files, p)
		w.bytes += p.S
	}
	for _, w := range by {
		extra = append(extra, *w)
	}
	sort.Slice(extra, func(i, j int) bool { return extra[i].unit < extra[j].unit })
	return
}

func asManifest(plan map[string]planned) manifest {
	m := manifest{}
	for k, x := range plan {
		m[k] = x.entry
	}
	return m
}
