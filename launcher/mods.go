package main

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// The in-game mod page. The list lives in this project's own repository
// (mods/index.json), so only its owner decides what players can download.

const modIndexURL = "https://raw.githubusercontent.com/MrWhippingtun/Project-Whiplash/main/mods/index.json"

const maxModSize = 300 << 20

type mod struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Author string `json:"author"`
	Kind   string `json:"kind"` // character or stage
	Size   int64  `json:"size"`
	URL    string `json:"url"`
	SHA256 string `json:"sha256"`
}

var modID = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,39}$`)

// modURL only allows downloads from the project's own GitHub pages.
func modURL(s string) bool {
	u, err := url.Parse(s)
	if err != nil || u.Scheme != "https" || u.User != nil || strings.Contains(u.Path, "..") {
		return false
	}
	p := strings.ToLower(u.Path)
	return u.Host == "github.com" && strings.HasPrefix(p, "/mrwhippingtun/project-whiplash/releases/download/") ||
		u.Host == "raw.githubusercontent.com" && strings.HasPrefix(p, "/mrwhippingtun/project-whiplash/")
}

func parseMods(b []byte) ([]mod, error) {
	var in, out []mod
	if err := json.Unmarshal(b, &in); err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	for _, m := range in {
		m.SHA256 = strings.ToLower(m.SHA256)
		if !modID.MatchString(m.ID) || seen[m.ID] || (m.Kind != "character" && m.Kind != "stage") || !hexHash.MatchString(m.SHA256) || !modURL(m.URL) || m.Size <= 0 || m.Size > maxModSize {
			continue
		}
		seen[m.ID] = true
		m.Name, m.Author = modText(m.Name), modText(m.Author)
		out = append(out, m)
	}
	return out, nil
}

func modText(s string) string {
	s = strings.ReplaceAll(strings.ReplaceAll(cleanText(s), "\n", " "), "|", " ")
	return s[:min(len(s), 32)]
}

func (a *app) modDir(m mod) string {
	return filepath.Join(a.base, map[string]string{"character": "my_characters", "stage": "my_stages"}[m.Kind], "mod_"+m.ID)
}

func fetch(ctx context.Context, from string, limit int64) (io.ReadCloser, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", from, nil)
	if err != nil {
		return nil, err
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	if res.StatusCode != 200 {
		res.Body.Close()
		return nil, fmt.Errorf("the download page answered %s", res.Status)
	}
	return struct {
		io.Reader
		io.Closer
	}{io.LimitReader(res.Body, limit), res.Body}, nil
}

// installMod downloads, checks and unpacks one mod. Nothing is put in place
// until every file in it has passed the checks.
func (a *app) installMod(ctx context.Context, m mod, step func(int64)) error {
	r, err := fetch(ctx, m.URL, m.Size+1)
	if err != nil {
		return err
	}
	defer r.Close()
	os.MkdirAll(a.cache, 0o755)
	tmp, err := os.CreateTemp(a.cache, "mod-*.zip")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	h := sha256.New()
	var n int64
	buf := make([]byte, 128<<10)
	for {
		k, err := r.Read(buf)
		if k > 0 {
			h.Write(buf[:k])
			if _, e := tmp.Write(buf[:k]); e != nil {
				return e
			}
			n += int64(k)
			step(n)
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
	}
	if n != m.Size || hex.EncodeToString(h.Sum(nil)) != m.SHA256 {
		return errors.New("that download didn't match, so it was thrown away")
	}
	return unpackMod(tmp, n, a.modDir(m), m.Kind)
}

func unpackMod(f io.ReaderAt, n int64, dst, kind string) error {
	z, err := zip.NewReader(f, n)
	if err != nil {
		return errors.New("that mod's zip is broken")
	}
	top := map[string]string{"character": "chars/", "stage": "stages/"}[kind]
	var total uint64
	for _, e := range z.File {
		if e.FileInfo().IsDir() {
			continue
		}
		total += e.UncompressedSize64
		if !e.Mode().IsRegular() || !safePath(top+"x/"+path.Clean(strings.ReplaceAll(e.Name, "\\", "/"))) {
			return errors.New("that mod has a file that isn't allowed, so it was refused")
		}
	}
	if total > 4*maxModSize || len(z.File) > 5000 {
		return errors.New("that mod is too big")
	}
	stage := dst + ".new"
	os.RemoveAll(stage)
	defer os.RemoveAll(stage)
	for _, e := range z.File {
		if e.FileInfo().IsDir() {
			continue
		}
		p := filepath.Join(stage, filepath.FromSlash(path.Clean(strings.ReplaceAll(e.Name, "\\", "/"))))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return err
		}
		r, err := e.Open()
		if err != nil {
			return err
		}
		o, err := os.Create(p)
		if err == nil {
			_, err = io.Copy(o, io.LimitReader(r, int64(e.UncompressedSize64)))
			if e := o.Close(); err == nil {
				err = e
			}
		}
		r.Close()
		if err != nil {
			return err
		}
	}
	if err := os.RemoveAll(dst); err != nil {
		return err
	}
	return os.Rename(stage, dst)
}

func (a *app) showMods(note string) {
	var l []string
	for _, m := range a.mods {
		s := "get"
		if exists(a.modDir(m)) {
			s = "have"
		}
		l = append(l, strings.Join([]string{m.ID, m.Name, m.Author, m.Kind, size(m.Size), s}, "|"))
	}
	a.set("mods", map[string]string{"note": note}, l...)
}

// modCommand handles the mod page and playing offline with your own characters.
// It returns true when the command was one of its own.
func (a *app) modCommand(w []string) bool {
	switch {
	case w[0] == "mods" && len(w) == 1:
		a.set("lobby", nil, "MODS", "", "Loading the list...")
		go func() {
			ctx, stop := context.WithTimeout(context.Background(), 15*time.Second)
			defer stop()
			note := ""
			r, err := fetch(ctx, a.modIndex, 1<<20)
			if err == nil {
				var b []byte
				if b, err = io.ReadAll(r); err == nil {
					a.mods, err = parseMods(b)
				}
				r.Close()
			}
			if err != nil {
				note = "Can't load the mod list right now."
			} else if len(a.mods) == 0 {
				note = "No mods have been added yet."
			}
			a.showMods(note)
		}()
	case w[0] == "mods" && len(w) == 3 && w[1] == "pick":
		for _, m := range a.mods {
			if m.ID != w[2] {
				continue
			}
			if exists(a.modDir(m)) {
				note := m.Name + " removed."
				if err := os.RemoveAll(a.modDir(m)); err != nil {
					note = "Couldn't remove " + m.Name + "."
				}
				a.showMods(note)
				return true
			}
			go func() {
				last := time.Time{}
				err := a.installMod(context.Background(), m, func(n int64) {
					if time.Since(last) > 200*time.Millisecond {
						last = time.Now()
						a.set("lobby", nil, "MODS", "", fmt.Sprintf("Getting %s:  %d%% of %s", m.Name, n*100/m.Size, size(m.Size)))
					}
				})
				if err != nil {
					a.showMods(m.Name + ": " + modText(err.Error()))
				} else {
					a.showMods(m.Name + " added! It is in PLAY OFFLINE now.")
				}
			}()
		}
	case w[0] == "mods" && w[1] == "folder":
		openFolder(filepath.Join(a.base, "chars"))
	case w[0] == "offline": // sent when PLAY OFFLINE is chosen
		a.mu.Lock()
		same := a.addedNow() == a.soloHas && a.solo == (a.soloHas != "") || a.next != ""
		a.mu.Unlock()
		if same {
			a.set("idle", nil)
			break
		}
		a.reload = true
		a.swap("official", "PLAY OFFLINE", "", "Loading your characters...")
	default:
		return false
	}
	return true
}

// buildSolo makes the custom copy from your own files only, for offline play.
func (a *app) buildSolo() error {
	mine, paths, err := a.scanMine()
	if err != nil {
		return err
	}
	roster := a.offlineRoster()
	for k := range mine {
		if strings.HasPrefix(k, "chars/") { // your own fighters take the starter's place
			for o := range roster {
				if strings.HasPrefix(o, "chars/") {
					delete(roster, o)
				}
			}
			break
		}
	}
	m := asManifest(merge(roster, mine))
	src := func(h string) string {
		if f := paths[h]; f != "" {
			return f
		}
		return a.offPath[h]
	}
	v := a.view(m, src)
	sel, chars, _ := buildSelect(v.read(a.selPath), "", v)
	if chars == 0 { // nobody left to pick, so bring the starters back
		m = asManifest(merge(a.official, mine))
		v = a.view(m, src)
		sel, chars, _ = buildSelect(v.read(a.selPath), "", v)
	}
	gridCells = chars + 1
	return a.build(a.dirOf("custom"), m, src, a.extras([]byte(sel), true))
}
