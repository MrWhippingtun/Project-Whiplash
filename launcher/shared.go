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

// sharedPlan is our roster plus the host's copy of everything both sides have,
// and the names of the characters only one side has.
func (a *app) sharedPlan(host, guest manifest) (plan manifest, both int, locked []string) {
	hf, hd := a.customUnits(host)
	_, gd := a.customUnits(guest)
	has := func(m map[string]string, d string) bool {
		for _, x := range m {
			if x == d {
				return true
			}
		}
		return false
	}
	plan = manifest{}
	for k, e := range a.official {
		plan[k] = e
	}
	name := map[string]bool{}
	lock := func(u string) {
		if strings.HasPrefix(u, "chars/") {
			name[modText(strings.TrimSuffix(strings.Split(u, "/")[1], ".zip"))] = true
		}
	}
	for u, d := range hd {
		if !has(gd, d) {
			lock(u)
			continue
		}
		both++
		for _, x := range hf[u] {
			plan[strings.ToLower(x.P)] = x.entry
		}
	}
	for u, d := range gd {
		if !has(hd, d) {
			lock(u)
		}
	}
	for n := range name {
		locked = append(locked, n)
	}
	sort.Strings(locked)
	return plan, both, locked[:min(len(locked), 24)]
}

// prepareShared compares collections with the friend. It returns true when a
// copy of the game with the shared characters was built and should be opened.
func (a *app) prepareShared(p *peer, host bool) (bool, error) {
	mine, paths, err := a.scanMine()
	if err != nil {
		return false, err
	}
	if err := p.ctl.send('M', pack(mine)); err != nil {
		return false, err
	}
	f, err := expect(p.ctl, 'M')
	if err != nil {
		return false, err
	}
	var theirs manifest
	if err := unpack(f.data, &theirs); err != nil {
		return false, err
	}
	if err := theirs.check(); err != nil {
		return false, err
	}
	hm, gm := mine, theirs
	if !host {
		hm, gm = gm, hm
	}
	m, both, locked := a.sharedPlan(hm, gm)
	a.locked = strings.Join(locked, "|")
	if both > 0 {
		src := func(h string) string {
			if f := paths[h]; f != "" {
				return f
			}
			return a.offPath[h]
		}
		v := a.view(m, src)
		sel, chars, _ := buildSelect(v.read(a.selPath), "", v)
		gridCells = chars + 1 + len(locked)
		a.solo = false
		if err := a.build(a.dirOf("custom"), m, src, a.extras([]byte(sel), true)); err != nil {
			return false, err
		}
	}
	if err := p.ctl.send('B', []byte{1}); err != nil {
		return false, err
	}
	_, err = expect(p.ctl, 'B')
	return both > 0, err
}
