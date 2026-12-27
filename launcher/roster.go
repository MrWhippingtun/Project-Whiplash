package main

import (
	_ "embed"
	"path"
	"regexp"
	"sort"
	"strings"
)

// Building the shared character list (select.def) and shared settings.

type fileView struct {
	has  func(p string) bool // path, any case
	read func(p string) string
	list []string // lower-case paths, sorted
}

func uncomment(l string) string {
	if i := strings.IndexByte(l, ';'); i >= 0 {
		l = l[:i]
	}
	return strings.TrimSpace(l)
}

func splitSections(txt string) map[string][]string {
	out := map[string][]string{}
	sec := ""
	for _, l := range strings.Split(strings.ReplaceAll(txt, "\r", "\n"), "\n") {
		c := uncomment(l)
		if c == "" {
			continue
		}
		if c[0] == '[' {
			if i := strings.IndexByte(c, ']'); i > 0 {
				sec = strings.ToLower(strings.TrimSpace(c[1:i]))
				continue
			}
		}
		out[sec] = append(out[sec], c)
	}
	return out
}

var luaParam = regexp.MustCompile(`(?i)^\s*(unlock|arcadepath|ratiopath)\s*=`)

func slashes(s string) string { return strings.ReplaceAll(strings.TrimSpace(s), "\\", "/") }

// charDef gives the .def (or .zip) file a roster entry points to.
func charDef(name string) string {
	n := strings.TrimPrefix(slashes(name), "/")
	l := strings.ToLower(n)
	if strings.HasSuffix(l, ".def") {
		if i := strings.Index(l, ".zip/"); i >= 0 {
			return "chars/" + l[:i+4]
		}
		return "chars/" + l
	}
	if strings.HasSuffix(l, ".zip") {
		return "chars/" + l
	}
	return "chars/" + l + "/" + path.Base(l) + ".def"
}

// cleanLine drops anything that runs code and any stage neither player ends up with.
func cleanLine(l string, v fileView) string {
	var keep []string
	for i, f := range strings.Split(l, ",") {
		if luaParam.MatchString(f) {
			if strings.HasPrefix(strings.ToLower(strings.TrimSpace(f)), "unlock") {
				break // always last; the rest of the line is code
			}
			continue
		}
		if i > 0 && !strings.Contains(f, "=") {
			s := strings.ToLower(slashes(f))
			if strings.HasSuffix(s, ".def") && !strings.Contains(s, ".zip/") && !v.has(s) {
				continue
			}
		}
		keep = append(keep, strings.TrimSpace(f))
	}
	return strings.Join(keep, ", ")
}

func firstField(l string) string { return strings.TrimSpace(strings.SplitN(l, ",", 2)[0]) }

var slotOpen = regexp.MustCompile(`(?i)^slot\s*=?\s*\{`)

func isStageDef(txt string) bool {
	s := splitSections(txt)
	_, a := s["bgdef"]
	_, b := s["stageinfo"]
	return a && b
}

// stageOK checks that the picture (and model) files a stage needs arrived too.
func stageOK(p string, v fileView) bool {
	p = strings.ToLower(slashes(p))
	if strings.Contains(p, ".zip") {
		i := strings.Index(p, ".zip")
		return v.has(p[:i+4])
	}
	if !v.has(p) {
		return false
	}
	txt := v.read(p)
	if !isStageDef(txt) {
		return false
	}
	for sec, ls := range splitSections(txt) {
		if sec != "bgdef" && sec != "model" {
			continue
		}
		for _, l := range ls {
			k, val, ok := strings.Cut(l, "=")
			k = strings.ToLower(strings.TrimSpace(k))
			if !ok || (sec == "bgdef" && k != "spr") {
				continue
			}
			val = strings.ToLower(strings.Trim(slashes(val), `"`))
			if e := path.Ext(val); e != ".sff" && e != ".glb" && e != ".gltf" {
				continue
			}
			if !v.has(path.Join(path.Dir(p), val)) && !v.has(path.Clean(val)) && !v.has("stages/"+val) && !v.has("data/"+val) {
				return false
			}
		}
	}
	return true
}

func buildSelect(hostSel, guestSel string, v fileView) (text string, chars, stages int) {
	h, g := splitSections(hostSel), splitSections(guestSel)
	have := map[string]bool{}
	special := func(n string) bool {
		n = strings.ToLower(n)
		return n == "randomselect" || n == "empty" || n == "blank" || n == "skipslot"
	}
	var out []string
	// host's own order and slots first
	var group []string
	inGroup := false
	for _, l := range h["characters"] {
		if slotOpen.MatchString(l) {
			inGroup, group = true, nil
			continue
		}
		if inGroup && strings.HasPrefix(l, "}") {
			if len(group) > 0 {
				out = append(append(append(out, "slot = {"), group...), "}")
			}
			inGroup = false
			continue
		}
		n := firstField(l)
		if special(n) {
			if !inGroup {
				out = append(out, n)
			}
			continue
		}
		d := charDef(n)
		if !v.has(d) {
			continue
		}
		if !have[d] {
			chars++
		}
		have[d] = true
		if inGroup {
			group = append(group, "\t"+cleanLine(l, v))
		} else {
			out = append(out, cleanLine(l, v))
		}
	}
	add := func(l string) {
		n := firstField(l)
		d := charDef(n)
		if n == "" || special(n) || have[d] || !v.has(d) {
			return
		}
		have[d] = true
		chars++
		out = append(out, cleanLine(l, v))
	}
	for _, l := range g["characters"] {
		if slotOpen.MatchString(l) || strings.HasPrefix(l, "}") {
			continue
		}
		add(l)
	}
	// folders that nobody listed in select.def
	dirs := map[string][]string{}
	for _, p := range v.list {
		if strings.HasPrefix(p, "chars/") && strings.HasSuffix(p, ".def") {
			dirs[path.Dir(p)] = append(dirs[path.Dir(p)], p)
		} else if strings.HasPrefix(p, "chars/") && strings.HasSuffix(p, ".zip") && strings.Count(p, "/") == 1 {
			add(strings.TrimPrefix(p, "chars/"))
		}
	}
	names := make([]string, 0, len(dirs))
	for d := range dirs {
		names = append(names, d)
	}
	sort.Strings(names)
	for _, d := range names {
		used := false
		for _, p := range dirs[d] {
			used = used || have[p]
		}
		if used || d == "chars" {
			continue
		}
		rel := strings.TrimPrefix(d, "chars/")
		main := d + "/" + path.Base(d) + ".def"
		if v.has(main) && isCharDef(v.read(main)) {
			if !strings.Contains(rel, "/") {
				add(rel)
			} else {
				add(rel + "/" + path.Base(d) + ".def")
			}
			continue
		}
		for _, p := range dirs[d] {
			if isCharDef(v.read(p)) {
				add(strings.TrimPrefix(p, "chars/"))
				break
			}
		}
	}

	var st []string
	haveS := map[string]bool{}
	addS := func(l string) {
		if slotOpen.MatchString(l) || strings.HasPrefix(l, "}") {
			return
		}
		p := strings.ToLower(slashes(firstField(l)))
		if haveS[p] || !stageOK(p, v) {
			return
		}
		haveS[p] = true
		stages++
		st = append(st, cleanLine(l, v))
	}
	for _, l := range h["extrastages"] {
		addS(l)
	}
	for _, l := range g["extrastages"] {
		addS(l)
	}
	for _, p := range v.list {
		if strings.HasPrefix(p, "stages/") && strings.HasSuffix(p, ".def") {
			addS(p)
		}
	}
	text = "; Made by Play Online. Changes here are overwritten.\r\n[Characters]\r\n" + strings.Join(out, "\r\n") +
		"\r\n\r\n[ExtraStages]\r\n" + strings.Join(st, "\r\n") +
		"\r\n\r\n[Options]\r\n" + strings.Join(h["options"], "\r\n") + "\r\n"
	return
}

func isCharDef(txt string) bool {
	hasCmd, hasSpr := false, false
	for _, l := range splitSections(txt)["files"] {
		k, val, ok := strings.Cut(l, "=")
		if !ok || strings.TrimSpace(val) == "" {
			continue
		}
		switch strings.ToLower(strings.TrimSpace(k)) {
		case "cmd":
			hasCmd = true
		case "sprite":
			hasSpr = true
		}
	}
	return hasCmd && hasSpr
}

// Screenpack files can carry Lua code; those lines are taken out on both computers.
var luaInDef = regexp.MustCompile(`(?im)^[ \t]*(module[ \t]*=[ \t]*[^ \t\r\n;][^\r\n]*|[\w.]*unlock[\w.]*[ \t]*=[^\r\n]*)`)

func needsScrub(p string, b []byte) bool {
	return strings.HasPrefix(p, "data/") && strings.HasSuffix(p, ".def") && luaInDef.Match(b)
}
func scrub(b []byte) []byte { return luaInDef.ReplaceAll(b, []byte("; (removed for online play)")) }

// --- settings -------------------------------------------------------------

type kv struct{ S, K, V string }

func parseINI(txt string) []kv {
	var out []kv
	sec := ""
	for _, l := range strings.Split(strings.ReplaceAll(txt, "\r", "\n"), "\n") {
		c := strings.TrimSpace(strings.TrimPrefix(l, "\ufeff"))
		if c == "" || c[0] == ';' || c[0] == '#' {
			continue
		}
		if c[0] == '[' {
			if i := strings.IndexByte(c, ']'); i > 0 {
				sec = strings.TrimSpace(c[1:i])
			}
			continue
		}
		if k, v, ok := strings.Cut(c, "="); ok {
			out = append(out, kv{sec, strings.TrimSpace(k), strings.TrimSpace(v)})
		}
	}
	return out
}

// Settings that must be the same on both computers or the match drifts apart.
func shared(s, k string) bool {
	switch strings.ToLower(s) {
	case "options", "arcade":
		return true
	case "common":
		k = strings.ToLower(strings.TrimRight(k, "0123456789"))
		return k == "air" || k == "cmd" || k == "const" || k == "states" || k == "fx"
	case "config":
		switch strings.ToLower(k) {
		case "windowtitle", "windowicon", "motif", "players", "language", "afterimagemax", "explodmax", "helpermax", "projectilemax", "palettemax", "textmax", "zoomactive", "legacytime":
			return true
		}
	case "video":
		switch strings.ToLower(k) {
		case "gamewidth", "gameheight", "fightaspectwidth", "fightaspectheight", "framerate":
			return true
		}
	case "netplay":
		k = strings.ToLower(k)
		return k == "rollbacknetcode" || k == "rollback.framedelay"
	}
	return false
}

func badValue(v string) bool {
	return len(v) > 2000 || strings.ContainsAny(v, "\r\n:[]`\"'()") || strings.Contains(v, "..") || strings.HasPrefix(v, "/") || strings.HasPrefix(v, "\\")
}

func hostSettings(cfg []kv) []kv {
	var out []kv
	for _, x := range cfg {
		if shared(x.S, x.K) && !badValue(x.V) {
			out = append(out, x)
		}
	}
	return out
}

func mergeSettings(own, host []kv) string {
	order := []string{}
	secs := map[string][]string{}
	put := func(x kv) {
		if _, ok := secs[x.S]; !ok {
			order = append(order, x.S)
		}
		secs[x.S] = append(secs[x.S], x.K+" = "+x.V)
	}
	// this game's look and rules, whatever the settings file says
	forced := []kv{
		{"Common", "Modules", ""}, {"Common", "Lua", "loop()"},
		{"Config", "System", "external/script/main.lua"}, {"Config", "FirstRun", "0"},
		{"Debug", "AllowDebugMode", "0"}, {"Debug", "AllowDebugKeys", "0"},
		{"Netplay", "ListenPort", "7500"}, {"Netplay", "RollbackNetcode", "1"},
		{"Video", "GameWidth", "1280"}, {"Video", "GameHeight", "720"},
	}
	isForced := func(x kv) bool {
		s, k := strings.ToLower(x.S), strings.ToLower(x.K)
		if s == "common" && (strings.HasPrefix(k, "modules") || strings.HasPrefix(k, "lua")) {
			return true
		}
		for _, f := range forced {
			if strings.EqualFold(f.S, x.S) && strings.EqualFold(f.K, x.K) {
				return true
			}
		}
		return false
	}
	for _, x := range own {
		if !shared(x.S, x.K) && !isForced(x) {
			put(x)
		}
	}
	for _, x := range host {
		if shared(x.S, x.K) && !badValue(x.V) && !isForced(x) {
			put(x)
		}
	}
	for _, x := range forced {
		put(x)
	}
	var b strings.Builder
	for _, s := range order {
		b.WriteString("[" + s + "]\r\n" + strings.Join(secs[s], "\r\n") + "\r\n\r\n")
	}
	return b.String()
}

func setting(cfg []kv, s, k, def string) string {
	for _, x := range cfg {
		if strings.EqualFold(x.S, s) && strings.EqualFold(x.K, k) && x.V != "" {
			return x.V
		}
	}
	return def
}

// selectPath finds which select.def the screenpack uses.
func selectPath(motif string, v fileView) string {
	motif = strings.ToLower(slashes(motif))
	name := "select.def"
	for _, l := range splitSections(v.read(motif))["files"] {
		if k, val, ok := strings.Cut(l, "="); ok && strings.EqualFold(strings.TrimSpace(k), "select") && strings.TrimSpace(val) != "" {
			name = strings.ToLower(strings.Trim(slashes(val), `"`))
		}
	}
	for _, p := range []string{path.Join(path.Dir(motif), name), path.Clean(name), "data/" + name} {
		if v.has(p) {
			return p
		}
	}
	return "data/select.def"
}

// menuEdit gives the stock screenpack a proper game menu. Other screenpacks get
// the online items added through external/mods/+system.def instead.
// The offline pause menu, in plain words.
const pauseLines = `menu.itemname.back = RESUME
menu.itemname.menuinput = CHANGE CONTROLS
menu.itemname.menuinput.keyboard = KEYBOARD
menu.itemname.menuinput.gamepad = CONTROLLER
menu.itemname.menuinput.back = BACK
menu.itemname.commandlist = MOVE LIST
menu.itemname.characterchange = CHANGE CHARACTER
menu.itemname.exit = LEAVE MATCH`

func menuEdit(p string, b []byte) []byte {
	if p == "data/fight.def" { // health bar lettering in the game's own font
		return []byte(strings.NewReplacer("ikemen1/fonts/Menu2Small.def", "game-bar.def", "ikemen1/fonts/Pixel.def", "game-tiny.def").Replace(string(b)))
	}
	if p != "data/ikemen1/system.def" {
		return b
	}
	var o []string
	sec, done := "", false
	for _, l := range strings.Split(string(b), "\n") {
		t := strings.TrimSpace(l)
		if strings.HasPrefix(t, "[") {
			sec = strings.ToLower(t)
			o = append(o, l)
			if strings.HasPrefix(sec, "[option info]") {
				o = append(o, strings.Split(strings.TrimSpace(optionMenu), "\n")...)
			}
			if strings.HasPrefix(sec, "[pause menu]") {
				o = append(o, strings.Split(pauseLines, "\n")...)
			}
			continue
		}
		title := strings.HasPrefix(sec, "[title info]")
		if (title || strings.HasPrefix(sec, "[option info]")) && strings.HasPrefix(t, "menu.itemname.") {
			if title && !done {
				done = true
				o = append(o, strings.Split(strings.TrimSpace(menuFor(mobile)), "\n")...)
			}
			if !title || !strings.HasPrefix(t, "menu.itemname.server.") {
				continue
			}
		}
		o = append(o, l)
	}
	return restyle(o)
}

// titleLook replaces the stock title screen settings with a simple left-hand list.
var titleLook = map[string]string{
	"menu.pos": "88, 356", "menu.item.font": "10,0,1, 196,190,214", "menu.item.active.font": "10,0,1, 255,255,255",
	"menu.item.spacing": "0, 50", "menu.window.margins.y": "46, 14", "menu.window.visibleitems": "7",
	"menu.boxcursor.visible": "1", "menu.boxcursor.coords": "-24,-37,-16,3", "menu.boxcursor.col": "255, 72, 104", "menu.boxcursor.pulse": "0, 255, 60",
	"footer.title.scale": "0,0", "footer.info.scale": "0,0", "footer.version.scale": "0,0", "footer.overlay.window": "0, 719, 1, 720", "footer.overlay.col": "0, 0, 0",
	"textinput.offset": "90, 392", "connecting.offset": "90, 392", "connecting.font": "7,0,1",
}

func restyle(in []string) []byte {
	var o []string
	sec, skip := "", false
	used := map[string]bool{}
	looks := map[string]map[string]string{"[title info]": uiTitle(titleLook), "[option info]": uiOption(), "[select info]": selectLook()}
	finish := func() {
		m := looks[sec]
		for _, k := range sortedKeys(m) {
			if !used[k] {
				o = append(o, k+" = "+m[k])
			}
		}
		used = map[string]bool{}
	}
	for _, l := range in {
		t := strings.TrimSpace(l)
		if strings.HasPrefix(t, "[") {
			finish()
			sec = strings.ToLower(t)
			if i := strings.IndexByte(sec, ']'); i > 0 {
				sec = sec[:i+1]
			}
			skip = false
			for _, b := range []string{"title", "option", "replay", "select"} {
				if strings.HasPrefix(sec, "["+b+"bg ") {
					skip = true
				}
				if sec == "["+b+"bgdef]" {
					o = append(o, l, "spr = title.sff", "bgclearcolor = 10,7,24")
					if b == "title" {
						o = append(o, strings.Split(uiTitleBG(), "\n")...)
					} else if b == "select" {
						o = append(o, strings.Split(selectBG, "\n")...)
					} else {
						o = append(o, "["+l[strings.IndexByte(l, '[')+1:strings.Index(strings.ToLower(l), "def")]+" Back]", "type = normal", "spriteno = 10,4", "layerno = 0", "start = -640,0")
					}
					skip = true
				}
			}
			if !skip {
				o = append(o, l)
			}
			continue
		}
		if skip {
			continue
		}
		if sec == "[demo mode]" && strings.HasPrefix(strings.ReplaceAll(t, " ", ""), "enabled=") {
			l = "enabled = 0" // no surprise fights while someone reads the menu
		}
		if m := looks[sec]; m != nil {
			k, _, _ := strings.Cut(t, "=")
			k = strings.TrimSpace(k)
			if sec == "[select info]" && dropSelect(k) {
				continue
			}
			if v, ok := m[k]; ok {
				used[k] = true
				l = k + " = " + v
			}
		}
		o = append(o, swapFont(l))
		if sec == "[files]" && strings.HasPrefix(t, "font9") && !strings.HasPrefix(t, "font9.") {
			o = append(o, "font10 = game-menu.def", "font11 = game-name.def", "font12 = game-small.def")
		}
	}
	finish()
	return []byte(strings.Join(o, "\n"))
}

func sortedKeys(m map[string]string) []string {
	var k []string
	for x := range m {
		k = append(k, x)
	}
	sort.Strings(k)
	return k
}

const titleBG = `[TitleBG Scene]
type = normal
spriteno = 10,0
layerno = 0
start = -640,0
[TitleBG Name]
type = normal
spriteno = 10,1
mask = 1
layerno = 0
start = -556,70`

//go:embed option_menu.txt
var optionMenu string

// mobile is set while exporting files for the Android app, which has no online menu yet.
var mobile bool

func menuFor(phone bool) string {
	if !phone {
		return menuLines
	}
	var o []string
	for _, l := range strings.Split(menuLines, "\n") {
		if !strings.Contains(l, "menuonline") && !strings.Contains(l, ".oname") && !strings.Contains(l, "ofriendlist") && !strings.Contains(l, "mods =") {
			o = append(o, l)
		}
	}
	return strings.Join(o, "\n")
}

const menuLines = `
menu.itemname.menuonline = PLAY ONLINE
menu.itemname.menuonline.oquick = RANDOM MATCH
menu.itemname.menuonline.oranked = RANKED
menu.itemname.menuonline.ofriends = PLAY WITH A FRIEND
menu.itemname.menuonline.okoth = KING OF THE HILL
menu.itemname.menuonline.menutwo = TAG TEAM
menu.itemname.menuonline.menutwo.otagq = VS A RANDOM PLAYER
menu.itemname.menuonline.menutwo.otag = VS A FRIEND (CODE)
menu.itemname.menuonline.menutwo.oduoq = TEAM UP VS BOTS
menu.itemname.menuonline.menutwo.oduo = TEAM UP WITH A FRIEND (CODE)
menu.itemname.menuonline.menutwo.back = BACK
menu.itemname.menuonline.menubots = 2V2
menu.itemname.menuonline.menubots.oteam = WITH FRIENDS, 2 TO 4 PLAYERS (CODE)
menu.itemname.menuonline.menubots.obotsq = VS BOTS: FIND A PARTNER
menu.itemname.menuonline.menubots.obots = VS BOTS: ROOM WITH A CODE
menu.itemname.menuonline.menubots.back = BACK
menu.itemname.menuonline.menuboss = BOSS BATTLE
menu.itemname.menuonline.menuboss.obossq = FIND A PARTNER
menu.itemname.menuonline.menuboss.oboss = ROOM WITH A CODE
menu.itemname.menuonline.menuboss.back = BACK
menu.itemname.menuonline.ojoin = JOIN WITH CODE
menu.itemname.menuonline.back = BACK
menu.itemname.menuoffline = PLAY OFFLINE
menu.itemname.menuoffline.arcade = ARCADE
menu.itemname.menuoffline.freebattle = VS COMPUTER
menu.itemname.menuoffline.tagteam = TAG TEAM
menu.itemname.menuoffline.bossbattle = BOSS BATTLE
menu.itemname.menuoffline.versus = 1P VS 2P
menu.itemname.menuoffline.teamversus = TEAM VERSUS
menu.itemname.menuoffline.training = TRAINING
menu.itemname.menuoffline.survival = SURVIVAL
menu.itemname.menuoffline.timeattack = TIME ATTACK
menu.itemname.menuoffline.watch = WATCH CPU MATCH
menu.itemname.menuoffline.replay = REPLAYS
menu.itemname.menuoffline.back = BACK
menu.itemname.ofriendlist = FRIENDS
menu.itemname.omods = MODS
menu.itemname.oname = ACCOUNT
menu.itemname.options = SETTINGS
menu.itemname.exit = QUIT
`
