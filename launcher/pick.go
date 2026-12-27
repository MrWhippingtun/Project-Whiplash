package main

import (
	"errors"
	"fmt"
	"maps"
	"math/rand/v2"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"
)

// Picking before the fight: both launchers know everything either player has
// (names and portraits only). Once both have chosen, just those two characters
// are sent to whoever is missing them, and the running game loads them.

type fighter struct {
	ID, Name string
	Icon     []byte
	Fav      bool   `json:",omitempty"` // its owner played it last
	who      string // starter, me, them or both
	files    []planned
	unit     string
}

type pick struct {
	ID    string
	Pal   int
	Stage string
	ID2   string // second fighter in 2v2 against players
	Pal2  int
}

// picks says which modes choose characters this way.
func picks(mode string) bool {
	return mode != "join" && mode != "look"
}

// Transfers bigger than this get a practice fight while you wait.
const worthPlaying = 6 << 20

const maxFighter = 400 << 20 // nobody waits longer than that for one character

// fighters lists the characters in a set of units. Reading names and portraits
// needs the files, so src may be nil for somebody else's.
func (a *app) fighters(files map[string][]planned, digest map[string]string, src func(string) string) []*fighter {
	var o []*fighter
	for u, fs := range files {
		var size int64
		for _, x := range fs {
			size += x.S
		}
		if !strings.HasPrefix(u, "chars/") || strings.HasSuffix(u, ".zip") || size > maxFighter {
			continue
		}
		f := &fighter{ID: digest[u][:24], unit: u, files: fs}
		if src != nil {
			def := defOf(u, fs, src)
			if def == "" {
				continue
			}
			f.Name, f.Icon = a.nameAndIcon(f.ID, u, def, fs, src)
		}
		o = append(o, f)
	}
	sort.Slice(o, func(i, j int) bool {
		if x, y := strings.ToLower(o[i].Name), strings.ToLower(o[j].Name); x != y {
			return x < y
		}
		return o[i].ID < o[j].ID
	})
	return o
}

// defOf finds the file that describes the character: the one named like its
// folder, else the first that looks right.
func defOf(unit string, fs []planned, src func(string) string) string {
	var first string
	for _, x := range fs {
		k := strings.ToLower(x.P)
		if path.Dir(k) != unit || path.Ext(k) != ".def" || x.S > 1<<20 {
			continue
		}
		b, err := os.ReadFile(src(x.H))
		if err != nil || !isCharDef(string(b)) {
			continue
		}
		if strings.TrimSuffix(path.Base(k), ".def") == path.Base(unit) {
			return x.P
		}
		if first == "" {
			first = x.P
		}
	}
	return first
}

func (a *app) nameAndIcon(id, unit, def string, fs []planned, src func(string) string) (string, []byte) {
	by := map[string]string{}
	for _, x := range fs {
		by[strings.ToLower(x.P)] = x.H
	}
	b, _ := os.ReadFile(src(by[strings.ToLower(def)]))
	sec := splitSections(string(b))
	get := func(s, k string) string {
		for _, l := range sec[s] {
			if n, v, ok := strings.Cut(l, "="); ok && strings.EqualFold(strings.TrimSpace(n), k) {
				return strings.Trim(strings.TrimSpace(v), `"`)
			}
		}
		return ""
	}
	name := fighterName(get("info", "displayname"))
	if name == "" {
		name = fighterName(get("info", "name"))
	}
	if name == "" {
		name = fighterName(path.Base(unit))
	}
	memo := filepath.Join(a.home, "icons", id+".sff")
	if icon, err := os.ReadFile(memo); err == nil {
		return name, icon
	}
	spr := strings.ToLower(path.Join(path.Dir(def), slashes(get("files", "sprite"))))
	h, ok := by[spr]
	if !ok {
		return name, nil
	}
	s, _ := os.ReadFile(src(h))
	icon := makeIcon(s)
	os.MkdirAll(filepath.Dir(memo), 0o755)
	os.WriteFile(memo, icon, 0o644)
	return name, icon
}

func fighterName(s string) string {
	s = strings.ReplaceAll(strings.TrimSpace(modText(s)), "|", " ")
	return s[:min(len(s), 22)]
}

// swapRosters tells the other player what we have and learns what they have.
func (r *room) swapRosters(p *peer, host bool) error {
	a := r.a
	mine, paths, err := a.scanMine()
	if err != nil {
		return err
	}
	for k := range mine {
		if !strings.HasPrefix(k, "chars/") {
			delete(mine, k)
		}
	}
	r.paths = paths
	files, digest := a.customUnits(mine)
	ours := a.fighters(files, digest, func(h string) string { return paths[h] })
	ours = ours[:min(len(ours), 120)]
	var fav, theirFav *fighter
	for _, f := range ours {
		if fav == nil || f.ID == a.me.Last {
			fav = f
		}
	}
	if fav != nil {
		fav.Fav = true
	}
	if err := p.ctl.send('M', pack(mine)); err != nil {
		return err
	}
	if err := p.ctl.send('R', pack(ours)); err != nil {
		return err
	}
	next := func(kind byte) (frame, error) { return expect(p.ctl, kind) }
	if p.files != nil { // somebody else reads the line already
		next = func(kind byte) (frame, error) {
			f, err := p.nextFile()
			if err == nil && f.kind != kind {
				err = errors.New("Couldn't read your friend's characters.")
			}
			return f, err
		}
	}
	f, err := next('M')
	if err != nil {
		return err
	}
	var theirs manifest
	if err := unpack(f.data, &theirs); err != nil {
		return err
	}
	if err := theirs.check(); err != nil {
		return err
	}
	if f, err = next('R'); err != nil {
		return err
	}
	var cards []*fighter
	if err := unpack(f.data, &cards); err != nil || len(cards) > 120 {
		return errors.New("Couldn't read your friend's characters.")
	}
	// who has what is worked out from the file lists, never taken on trust
	files, digest = a.customUnits(theirs)
	real := map[string]*fighter{}
	for _, x := range a.fighters(files, digest, nil) {
		real[x.ID] = x
	}
	all := map[string]*fighter{}
	var list []*fighter
	add := func(l []*fighter, who string) {
		for _, x := range l {
			if have := all[x.ID]; have != nil {
				if have.who != who {
					have.who = "both"
				}
				continue
			}
			x.who = who
			all[x.ID] = x
			list = append(list, x)
		}
	}
	var others []*fighter
	for _, c := range cards {
		if c == nil || real[c.ID] == nil {
			continue
		}
		x := real[c.ID]
		if x.Name = fighterName(c.Name); x.Name == "" {
			x.Name = "???"
		}
		if len(c.Icon) <= 2*maxIcon+2048 && len(c.Icon) > 512 {
			x.Icon = c.Icon
		}
		others = append(others, x)
		if c.Fav && theirFav == nil {
			theirFav = x
		}
	}
	if host { // the same order on both screens
		add(ours, "me")
		add(others, "them")
	} else {
		add(others, "them")
		add(ours, "me")
	}
	if len(list) == 0 {
		return errors.New("Neither of you has a character yet.")
	}
	r.roster = list
	if !host {
		fav, theirFav = theirFav, fav
	}
	r.favs = nil
	for _, f := range []*fighter{fav, theirFav} {
		if f != nil && !slices.Contains(r.favs, all[f.ID]) {
			r.favs = append(r.favs, all[f.ID])
		}
	}
	return nil
}

// played remembers a character, so next time it is sent ahead.
func (a *app) played(id string) {
	if id != "" && id != a.me.Last {
		a.me.Last = id
		a.saveProfile()
	}
}

// showRoster writes the list and portraits where the game can read them.
func (a *app) showRoster(l []*fighter) {
	dir := filepath.Join(a.dir, "save", "online")
	os.MkdirAll(filepath.Join(dir, "icons"), 0o755)
	var b strings.Builder
	for _, f := range l {
		icon := ""
		if len(f.Icon) > 512 {
			icon = "save/online/icons/" + f.ID + ".sff"
			if to := filepath.Join(a.dir, filepath.FromSlash(icon)); !exists(to) {
				os.WriteFile(to, f.Icon, 0o644)
			}
		}
		fmt.Fprintf(&b, "%s|%s|%s|%s\n", f.ID, f.who, icon, f.Name)
	}
	b.WriteString("end\n")
	os.WriteFile(filepath.Join(dir, "roster.txt"), []byte(b.String()), 0o644)
}

// choose shows the pick screen until both have locked in, then makes sure both
// computers have both characters. ok is false when somebody left.
func (r *room) choose(p *peer, them string, host bool, news string, all chan msg) (ok bool, err error) {
	r.a.showRoster(r.roster)
	by := map[string]*fighter{}
	for _, f := range r.roster {
		by[f.ID] = f
	}
	bots, boss, two := coop(r.mode), strings.HasPrefix(r.mode, "boss"), strings.HasPrefix(r.mode, "tag")
	good := func(m msg) *pick {
		if by[m.ID] == nil || m.Pal < 1 || m.Pal > 12 || len(m.Stage) > 200 {
			return nil
		}
		x := &pick{ID: m.ID, Pal: m.Pal, Stage: m.Stage}
		if two {
			if by[m.ID2] == nil || m.Pal2 < 1 || m.Pal2 > 12 {
				return nil
			}
			x.ID2, x.Pal2 = m.ID2, m.Pal2
		}
		return x
	}
	var mine, theirs *pick
	// While you two are choosing, what each played last is sent already. In King
	// of the Hill others share the line, so there it waits.
	type step struct{ pct, line string }
	var early chan error
	pre, prog := "", make(chan step, 1)
	if r.mode != "koth" && p.files != nil && len(r.favs) > 0 {
		early, p.calledOff, p.halt = make(chan error, 1), false, make(chan struct{}, 1)
		go func(done chan error) {
			done <- r.trade(p, func(pct, line string, _ bool) {
				select {
				case prog <- step{pct, line}:
				default:
				}
			}, r.favs...)
		}(early)
	}
	me := "2"
	if host {
		me = "1"
	}
	limit := "0"
	if r.mode == "quick" || strings.HasSuffix(r.mode, "q") || r.mode == "ranked" || r.mode == "koth" {
		limit = "45"
	}
	kv := func() map[string]string {
		m := map[string]string{"me": me, "vs": showVs(them), "myname": showVs(r.a.me.Name), "title": titles[r.mode], "news": news, "limit": limit, "mine": "", "theirs": "", "need": "1", "kind": r.mode, "pre": pre}
		if two {
			m["need"] = "2"
		}
		if mine != nil {
			m["mine"], m["mine2"] = mine.ID, mine.ID2
		}
		if theirs != nil {
			m["theirs"], m["theirs2"] = theirs.ID, theirs.ID2
		}
		return m
	}
	r.a.set("pick", kv())
	var duel [2]pick
	var cpu [2]string
	powers := ""
	for {
		var m msg
		select {
		case <-r.ctx.Done():
			return false, nil
		case s := <-prog:
			if s.line = "Downloading while you pick:  " + s.pct + "%"; s.pct != "100" && s.line != pre {
				pre = s.line
				r.a.set("pick", kv())
			}
			continue
		case err := <-early:
			if early = nil; err != nil && !errors.Is(err, errCancelled) {
				return false, err
			}
			if pre != "" {
				pre = ""
				r.a.set("pick", kv())
			}
			continue
		case m = <-r.in:
			switch m.T {
			case "pick":
				if x := good(m); x != nil {
					mine = x
					r.a.played(x.ID)
					sendMsg(p, m)
				}
			case "unpick":
				mine = nil
				sendMsg(p, m)
			case "chat":
				sendMsg(p, m)
				continue
			default:
				continue
			}
		case m = <-all:
			if m.private != nil && m.private.p != p { // somebody waiting in the same room
				r.later = append(r.later, m)
				continue
			}
			switch m.T {
			case "cancel":
				return false, errCancelled
			case "stop":
				all <- m // whoever runs the room deals with that
				return false, nil
			case "chat":
				r.a.chatIn(chatName(m, them), m.Text)
				continue
			case "pick":
				theirs = good(m)
			case "unpick":
				theirs = nil
			case "go":
				if host || by[m.Duel[0].ID] == nil || by[m.Duel[1].ID] == nil ||
					two && (by[m.Duel[0].ID2] == nil || by[m.Duel[1].ID2] == nil) || bots && (by[m.Bots[0]] == nil || by[m.Bots[1]] == nil) {
					continue
				}
				duel, cpu, powers = m.Duel, m.Bots, m.Powers
			default:
				continue
			}
		}
		if host && mine != nil && theirs != nil {
			duel = [2]pick{*mine, *theirs}
			if bots { // the computer uses what you two picked, so nothing more is sent
				may := []string{mine.ID, theirs.ID}
				cpu = [2]string{may[rand.IntN(len(may))], may[rand.IntN(len(may))]}
				if boss { // anybody either of you owns
					cpu[0] = r.roster[rand.IntN(len(r.roster))].ID
					for _, n := range rand.Perm(bossPowers)[:4] {
						powers += fmt.Sprint(n + 1)
					}
				}
			}
			sendMsg(p, msg{T: "go", Duel: duel, Bots: cpu, Powers: powers})
		}
		if duel[0].ID != "" {
			break
		}
		r.a.set("pick", kv())
	}
	names := []string{r.a.me.Name, them}
	if !host {
		names[0], names[1] = names[1], names[0]
	}
	r.duel = map[string]string{
		"id1": duel[0].ID, "id2": duel[1].ID, "pal1": fmt.Sprint(max(1, min(12, duel[0].Pal))), "pal2": fmt.Sprint(max(1, min(12, duel[1].Pal))),
		"kind": r.mode, "name1": showVs(names[0]), "name2": showVs(names[1]), "stage": cleanStage(duel[0].Stage), "me": me, "title": titles[r.mode],
	}
	// numbered like the engine: 1 and 3 fight on the left, 2 and 4 on the right
	l := []*fighter{by[duel[0].ID], by[duel[1].ID]}
	if two {
		l = append(l, by[duel[0].ID2], by[duel[1].ID2])
		r.duel["pal3"], r.duel["pal4"] = fmt.Sprint(max(1, min(12, duel[0].Pal2))), fmt.Sprint(max(1, min(12, duel[1].Pal2)))
	} else if bots {
		l = []*fighter{l[0], by[cpu[0]], l[1], by[cpu[1]]}
		r.duel["pal3"], r.duel["pal2"], r.duel["pal4"] = r.duel["pal2"], "2", "3"
		if boss {
			l = l[:3]
			if !powerList.MatchString(powers) {
				powers = "1234"
			}
			r.duel["powers"] = powers
		}
	}
	for i, f := range l {
		r.duel[fmt.Sprintf("id%d", i+1)] = f.ID
	}
	r.a.set("loading", r.with(map[string]string{"pct": "0"}), "Loading fighters...")
	if r.mode != "koth" && p.files != nil && len(r.favs) > 0 {
		useful := false
		for _, f := range l {
			useful = useful || slices.Contains(r.favs, f)
		}
		if useful { // let it finish
			for early != nil {
				select {
				case s := <-prog:
					r.a.set("loading", r.with(map[string]string{"pct": s.pct}), s.line)
				case err := <-early:
					if early = nil; err != nil {
						return false, err
					}
				case <-r.ctx.Done():
					return false, nil
				}
			}
		} else if err := r.callOff(p, early); err != nil {
			return false, err
		}
	}
	if err := r.fetch(p, l...); err != nil {
		return false, err
	}
	sendMsg(p, msg{T: "loaded"})
	r.a.set("loading", r.with(map[string]string{"pct": "100", "warm": yes(r.warm)}), "Waiting for "+showVs(them))
	wait := time.After(10 * time.Minute) // they may still be downloading; a dead link ends this sooner
	for {
		select {
		case <-r.ctx.Done():
			return false, nil
		case <-wait:
			return false, errors.New("The other game stopped answering.")
		case m := <-all:
			if m.private != nil && m.private.p != p {
				r.later = append(r.later, m)
				continue
			}
			if m.T == "cancel" {
				return false, errCancelled
			}
			if m.T == "stop" {
				all <- m
				return false, nil
			}
			if m.T == "loaded" {
				return true, nil
			}
		}
	}
}

// callOff ends the download ahead, which nobody needs any more. Both sides do
// it, and each reads away what the other had still sent.
func (r *room) callOff(p *peer, early chan error) error {
	if early != nil {
		p.halt <- struct{}{}
		<-early
		select { // it may have ended by itself
		case <-p.halt:
		default:
		}
	}
	if err := p.ctl.send('Z', []byte{1}); err != nil {
		return err
	}
	for !p.calledOff {
		select {
		case f := <-p.files:
			p.calledOff = f.kind == 'Z'
		case <-p.dead:
			return errors.New("The other player's game closed.")
		}
	}
	return nil
}

// How many powers a boss can have (balance.zss and pick.lua list them).
const bossPowers = 7

var powerList = regexp.MustCompile(`^[1-7]{4}$`)

func chatName(m msg, them string) string {
	if m.Name != "" {
		return showVs(m.Name)
	}
	return them
}

func yes(b bool) string {
	if b {
		return "1"
	}
	return "0"
}

// with adds the chosen fight to a set of values for the game.
func (r *room) with(kv map[string]string) map[string]string {
	for k, v := range r.duel {
		kv[k] = v
	}
	return kv
}

// cleanStage only lets a plain path inside stages through.
func cleanStage(s string) string {
	s = slashes(s)
	if safePath(strings.ToLower(s)) && strings.HasPrefix(strings.ToLower(s), "stages/") {
		return s
	}
	return ""
}

// src finds a file by its hash: ours, the game's, or downloaded before. For
// sounds the small version will do.
func (r *room) src(h string) string {
	f := r.fullSrc(h)
	if !exists(f) {
		if l := r.a.litePath(h); exists(l) {
			return l
		}
	}
	return f
}

func (r *room) fullSrc(h string) string {
	if f := r.paths[h]; f != "" {
		return f
	}
	if f := r.a.offPath[h]; f != "" {
		return f
	}
	return r.a.cached(h)
}

// trade sends and fetches whatever files of these characters are missing. Both
// sides call it with the same ones.
func (r *room) trade(p *peer, show func(pct, line string, big bool), l ...*fighter) error {
	plan := map[string]planned{}
	for _, f := range l {
		for _, x := range f.files {
			plan[f.ID+"/"+strings.ToLower(x.P)] = x
		}
	}
	if len(plan) == 0 {
		return nil
	}
	var from func() (frame, error)
	if p.files != nil {
		from = p.nextFile
	}
	step := func(got, total, sent, sendTotal int64) {
		if show == nil {
			return
		}
		line, pct := "Loading fighters...", int64(100)
		if total > 0 {
			line, pct = "Downloading "+size(total), got*100/total
		} else if sendTotal > 0 {
			line, pct = "Sending "+size(sendTotal), sent*100/sendTotal
		}
		show(fmt.Sprint(pct), line, total+sendTotal > worthPlaying)
	}
	own := maps.Clone(r.paths) // and what we downloaded for somebody else
	if own == nil {
		own = map[string]string{}
	}
	for _, x := range plan {
		if own[x.H] == "" {
			own[x.H] = r.src(x.H)
		}
	}
	// friends' characters that are saved for good need their full sounds. In a
	// 2v2 room not everybody has those.
	small, have := !r.a.me.Keep || r.mode == "team", r.src
	if !small {
		have = r.fullSrc
	}
	return r.a.transfer(p, plan, func(h string) bool { return exists(have(h)) }, small, own, from, step)
}

// fetch gets the two chosen characters into the running game.
func (r *room) fetch(p *peer, two ...*fighter) error {
	r.warm = false
	err := r.trade(p, func(pct, line string, big bool) {
		r.warm = big
		r.a.set("loading", r.with(map[string]string{"pct": pct, "warm": yes(big)}), line)
	}, two...)
	if err != nil {
		return err
	}
	for i, f := range two {
		def, err := r.a.install(f, r.src)
		if err != nil {
			return err
		}
		r.duel[fmt.Sprintf("char%d", i+1)] = def
		if f.who == "them" && r.a.me.Keep && r.a.keepFighter(f, r.fullSrc) == nil {
			f.who = "both"
		}
	}
	return nil
}

// install puts one character in the running game and returns its path in chars.
func (a *app) install(f *fighter, src func(string) string) (string, error) {
	def := defOf(f.unit, f.files, src)
	if def == "" {
		return "", errors.New(f.Name + " can't be loaded.")
	}
	root := "_pick/" + f.ID
	for _, x := range f.files {
		dst := filepath.Join(a.dir, "chars", filepath.FromSlash(root+x.P[len(f.unit):]))
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return "", err
		}
		if err := place(src(x.H), dst); err != nil {
			return "", err
		}
	}
	return root + def[len(f.unit):], nil
}

// keepFighter saves a friend's character into our own chars folder.
func (a *app) keepFighter(f *fighter, src func(string) string) error {
	name := path.Base(f.files[0].P[:len(f.unit)])
	to := filepath.Join(a.base, "chars", name)
	for i := 2; exists(to); i++ {
		to = filepath.Join(a.base, "chars", fmt.Sprintf("%s %d", name, i))
	}
	tmp := filepath.Join(a.home, "saving")
	os.RemoveAll(tmp)
	defer os.RemoveAll(tmp)
	for _, x := range f.files {
		dst := filepath.Join(tmp, filepath.FromSlash(x.P[len(f.unit):]))
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return err
		}
		if err := copyFile(src(x.H), dst); err != nil { // full files only
			return err
		}
	}
	return os.Rename(tmp, to)
}

func copyFile(from, to string) error {
	b, err := os.ReadFile(from)
	if err != nil {
		return err
	}
	return os.WriteFile(to, b, 0o644)
}
