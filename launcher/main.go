package main

import (
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const version = "0.12.0"

//go:embed online.lua
var luaMod string

//go:embed pick.lua
var pickLua string

//go:embed chat.lua
var chatLua string

//go:embed mods.lua
var modsLua string

//go:embed balance.zss
var balance []byte

//go:embed title.sff
var titleArt []byte

//go:embed menu.ttf
var menuTTF []byte

//go:embed font_license.txt
var fontLicense []byte

//go:embed icon.png
var icon []byte

//go:embed name.txt
var gameName string

type app struct {
	base, home, cache, exe string
	board                  string
	stuns                  []string

	mu       sync.Mutex
	dir      string // copy of the game that is running
	st       map[string]string
	lines    []string
	id       int
	next     string // copy to run after this one closes
	official manifest
	offPath  map[string]string
	selPath  string
	motif    string
	engine   string
	scripts  string
	fp       string
	me       profile
	room     *room
	chat     []string
	chatN    int
	chatAt   time.Time
	mods     []mod
	modIndex string
	solo     bool            // the custom copy holds only our own characters, offline
	reload   bool            // look at the added characters again before reopening
	broken   map[string]bool // added things that crashed the game
	soloHas  string          // what had been added when the game was last opened
	pending  string          // online command to run once the official copy is back
	acct     *account
	smu      sync.Mutex // friends.json
	visiting atomic.Bool
	inFight  atomic.Bool  // an online fight is on screen
	pad      atomic.Int32 // the controller player 1 uses, from 1
	relay    atomic.Bool  // press keys for the controller (pad.go)
	unhear   func()       // restarts the live line to the notice board
}

type profile struct {
	Boss                 int               // offline boss battles won
	Last                 string            // the character played last
	Keep                 bool              // save friends' characters into chars
	Keys                 map[string]string // changed in an online fight, not in config.ini yet
	Full                 string            // "on" or "off": fill the screen (F5)
	Name, Disp           string            // Disp is what others see instead of the username
	Rating, Wins, Losses int
	Pending              bool // a ranked match started and never finished
	PendingVs            int
}

func (a *app) loadProfile() {
	a.me = profile{Name: "Player", Rating: 1000}
	b, err := os.ReadFile(filepath.Join(a.home, "profile.json"))
	if err == nil {
		json.Unmarshal(b, &a.me)
	}
	a.me.Name = cleanName(a.me.Name)
	if a.me.Pending { // closed the game mid-match
		a.rate(false, a.me.PendingVs)
	}
}

func (a *app) saveProfile() {
	b, _ := json.Marshal(a.me)
	f := filepath.Join(a.home, "profile.json")
	if os.WriteFile(f+".tmp", b, 0o644) == nil {
		os.Rename(f+".tmp", f)
	}
}

// rate applies a normal Elo change and returns it.
func (a *app) rate(won bool, theirs int) int {
	theirs = max(100, min(3000, theirs))
	exp := 1 / (1 + math.Pow(10, float64(theirs-a.me.Rating)/400))
	d := int(math.Round(32 * (map[bool]float64{true: 1}[won] - exp)))
	a.me.Rating = max(100, a.me.Rating+d)
	if won {
		a.me.Wins++
	} else {
		a.me.Losses++
	}
	a.me.Pending = false
	a.saveProfile()
	return d
}

var badName = regexp.MustCompile(`[^A-Za-z0-9 _-]`)

func cleanName(s string) string {
	s = strings.TrimSpace(badName.ReplaceAllString(s, ""))
	if len(s) > 14 {
		s = strings.TrimSpace(s[:14])
	}
	if s == "" {
		return "Player"
	}
	return s
}

// --- talking to the game ----------------------------------------------------

func (a *app) set(mode string, kv map[string]string, lines ...string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.id++
	a.st = map[string]string{"mode": mode, "id": fmt.Sprint(a.id)}
	for k, v := range kv {
		a.st[k] = v
	}
	if mode != "idle" {
		a.st["resume"] = "1" // a game that is still opening goes straight into the room
	}
	a.lines = lines
	a.flush()
}

// noTags hides the #TAG after names; it only matters for telling accounts apart.
var tagShape = regexp.MustCompile(`([A-Za-z0-9_-])#[A-Z2-7]{5}\b`)

func noTags(s string) string { return tagShape.ReplaceAllString(s, "$1") }

func (a *app) flush() {
	var b strings.Builder
	for k, v := range a.st {
		b.WriteString(k + "=" + noTags(v) + "\n")
	}
	for _, l := range a.lines {
		b.WriteString("line=" + noTags(strings.ReplaceAll(l, "\n", " ")) + "\n")
	}
	b.WriteString("end\n")
	f := filepath.Join(a.dir, "save", "online", "state.txt")
	if os.WriteFile(f+".tmp", []byte(b.String()), 0o644) != nil {
		return
	}
	for i := 0; i < 40; i++ { // Windows refuses while the game is reading it
		if os.Rename(f+".tmp", f) == nil {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func (a *app) progress(name string, got, total, sent, sendTotal int64) {
	l := []string{"CUSTOM CHARACTERS", ""}
	if total > 0 {
		l = append(l, fmt.Sprintf("Downloading %s: %d%% of %s", strings.TrimPrefix(name, "chars/"), got*100/total, size(total)))
	}
	if sendTotal > 0 {
		l = append(l, fmt.Sprintf("Sending yours: %d%% of %s", sent*100/sendTotal, size(sendTotal)))
	}
	a.set("lobby", nil, l...)
}

func size(n int64) string {
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%.1f GB", float64(n)/(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%.0f MB", float64(n)/(1<<20))
	default:
		return fmt.Sprintf("%d KB", (n+1023)/1024)
	}
}

// commands reads what the game's menus asked for, in order.
// fighting is true while an online match runs.
func (a *app) fighting() bool {
	return a.inFight.Load()
}

func (a *app) commands(ctx context.Context, dir string) <-chan string {
	out := make(chan string, 16)
	go func() {
		defer close(out)
		for ctx.Err() == nil {
			fs, _ := filepath.Glob(filepath.Join(dir, "save", "online", "cmd*.txt"))
			sort.Strings(fs)
			for _, f := range fs {
				b, err := os.ReadFile(f)
				if err != nil {
					continue
				}
				os.Remove(f)
				select {
				case out <- strings.TrimSpace(string(b)):
				case <-ctx.Done():
					return
				}
			}
			if a.fighting() { // leave the disk alone
				time.Sleep(90 * time.Millisecond)
			}
			time.Sleep(30 * time.Millisecond)
		}
	}()
	return out
}

// --- building the two copies ------------------------------------------------

func readCfg(f string) []kv {
	b, err := os.ReadFile(f)
	if err != nil {
		return nil
	}
	return parseINI(string(b))
}

// writeKeys puts keys changed in the online pause menu into both copies'
// settings. The game isn't running now, so it can't overwrite them.
func (a *app) writeKeys() {
	if len(a.me.Keys) == 0 {
		return
	}
	for _, which := range []string{"official", "custom"} {
		f := filepath.Join(a.dirOf(which), "save", "config.ini")
		b, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		if os.WriteFile(f+".tmp", []byte(setKeys(string(b), a.me.Keys)), 0o644) == nil {
			os.Rename(f+".tmp", f)
		}
	}
	a.me.Keys = nil
	a.saveProfile()
}

func setKeys(ini string, keys map[string]string) string {
	l := strings.Split(ini, "\n")
	in := false
	for i, s := range l {
		t := strings.TrimSpace(s)
		if strings.HasPrefix(t, "[") {
			in = strings.EqualFold(t, "[Keys_P1]")
			continue
		}
		k, _, ok := strings.Cut(t, "=")
		if v := keys[strings.ToLower(strings.TrimSpace(k))]; in && ok && v != "" {
			l[i] = strings.TrimSpace(k) + " = " + v
			if strings.HasSuffix(s, "\r") {
				l[i] += "\r"
			}
		}
	}
	return strings.Join(l, "\n")
}

// keepSettings brings settings changed in the copy with the player's characters
// back to the main copy, which every other one is made from.
func (a *app) keepSettings(since time.Time) {
	from := filepath.Join(a.dirOf("custom"), "save", "config.ini")
	to := filepath.Join(a.dirOf("official"), "save", "config.ini")
	i, err := os.Stat(from)
	if err != nil || i.ModTime().Before(since) || len(readCfg(from)) < 20 {
		return
	}
	if b, err := os.ReadFile(from); err == nil && os.WriteFile(to+".tmp", b, 0o644) == nil {
		os.Rename(to+".tmp", to)
	}
}

func (a *app) dirOf(which string) string { return filepath.Join(a.home, which) }

func (a *app) settings() string {
	own := readCfg(filepath.Join(a.dirOf("official"), "save", "config.ini"))
	if own == nil {
		own = readCfg(filepath.Join(a.base, "save", "config.ini"))
	}
	own = newDefaults(defaultKeys(own))
	states := setting(own, "Common", "States", "data/functions.zss, data/action.zss, data/demo.zss, data/dizzy.zss, data/guardbreak.zss, data/score.zss, data/system.zss, data/tag.zss, data/training.zss")
	if !strings.Contains(states, "data/balance.zss") {
		states += ", data/balance.zss"
	}
	// first one wins, so ours go in front
	shared := []kv{{"Common", "States", states}, {"Config", "WindowTitle", strings.TrimSpace(gameName)}, {"Config", "WindowIcon", "external/icons/game.png"}}
	ours := map[string]bool{"states": true, "windowtitle": true, "windowicon": true}
	for _, x := range hostSettings(own) {
		if !ours[strings.ToLower(x.K)] {
			shared = append(shared, x)
		}
	}
	return mergeSettings(own, shared)
}

func (a *app) extras(sel []byte, resume bool) map[string]out {
	x := map[string]out{
		a.selPath:                       {data: sel},
		"data/balance.zss":              {data: balance},
		"data/common.cmd":               {data: a.commonCommands()},
		"data/title.sff":                {data: titleArt},
		"font/game-menu.def":            {data: []byte(fontDef("Oswald SemiBold", "game-menu.ttf", 40))},
		"font/game-name.def":            {data: []byte(fontDef("Oswald SemiBold", "game-menu.ttf", 36))},
		"font/game-small.def":           {data: []byte(fontDef("Oswald Medium", "game-small.ttf", 26))},
		"font/game-small.ttf":           {data: smallTTF},
		"font/game-bar.def":             {data: []byte(fontDef("Oswald Medium", "game-small.ttf", 24))},
		"font/game-tiny.def":            {data: []byte(fontDef("Oswald Medium", "game-small.ttf", 18))},
		"font/game-menu.ttf":            {data: menuTTF},
		"font/game-menu-LICENSE.txt":    {data: fontLicense},
		"external/icons/game.png":       {data: icon},
		"external/mods/online_mods.lua": {data: []byte(modsLua)},
		"external/mods/online_chat.lua": {data: []byte(chatLua)},
		"external/mods/online_pick.lua": {data: []byte(starterStages() + pickLua)},
		"external/mods/social.lua":      {data: []byte(socialMod)},
		"external/mods/ui.lua":          {data: []byte(uiMod)},
		"external/mods/online.lua":      {data: []byte(luaMod)},
		"save/config.ini":               {data: []byte(a.settings())},
	}
	if a.motif != "data/ikemen1/system.def" {
		x["external/mods/+system.def"] = out{data: []byte("[Title Info]\r\n" + strings.ReplaceAll(menuLines[:strings.Index(menuLines, "menu.itemname.menuoffline")], "\n", "\r\n"))}
	}
	return x
}

func (a *app) loadOfficial() error {
	dirs := map[string]string{}
	for _, d := range sharedDirs {
		dirs[d] = filepath.Join(a.base, d)
	}
	m, p, err := scan(dirs, filepath.Join(a.home, "files.json"))
	if err != nil {
		return err
	}
	for k := range m {
		if isAdded(k) {
			delete(m, k)
		}
	}
	a.official, a.offPath = m, p
	for k := range a.official { // everybody brings their own fighters
		if strings.HasPrefix(k, "chars/") {
			delete(a.official, k)
		}
	}
	if a.engine, err = hashFile(filepath.Join(a.base, a.exe)); err != nil {
		return err
	}
	if a.scripts, err = a.scriptsHash(); err != nil {
		return err
	}
	a.motif = strings.ToLower(slashes(setting(readCfg(filepath.Join(a.base, "save", "config.ini")), "Config", "Motif", "data/ikemen1/system.def")))
	v := a.view(m, func(h string) string { return p[h] })
	a.selPath = selectPath(a.motif, v)
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	h := sha256.New()
	fmt.Fprintln(h, version, a.engine, a.scripts, a.motif)
	h.Write(balance)
	io.WriteString(h, luaMod+socialMod+uiMod+modsLua+chatLua+pickLua)
	for _, k := range keys {
		fmt.Fprintln(h, k, m[k].H)
	}
	a.fp = hex.EncodeToString(h.Sum(nil))
	sel, chars, _ := buildSelect(v.read(a.selPath), "", v)
	gridCells = chars + 1
	loadUI(a.dirOf("official"))
	return a.build(a.dirOf("official"), m, func(h string) string { return p[h] }, a.extras([]byte(sel), false))
}

// --- running it -------------------------------------------------------------

func (a *app) run() error {
	which := a.offlineCopy()
	a.solo = which == "custom"
	open := false // go straight back to the offline menu
	for {
		if a.reload {
			a.reload, a.lines = false, nil
			open = true
			which = a.offlineCopy()
			a.solo = which == "custom"
		}
		dir := a.dirOf(which)
		od := filepath.Join(dir, "save", "online")
		os.MkdirAll(od, 0o755)
		a.writeKeys()
		a.writePad()
		a.relay.Store(false)
		os.Remove(filepath.Join(od, "chat.txt"))
		os.Remove(filepath.Join(od, "full.txt"))
		if a.me.Full != "" {
			os.WriteFile(filepath.Join(od, "full.txt"), []byte(a.me.Full), 0o644)
		}
		a.chat = nil
		if old, _ := filepath.Glob(filepath.Join(od, "cmd*")); old != nil {
			for _, f := range old {
				os.Remove(f)
			}
		}
		a.mu.Lock()
		a.dir, a.next = dir, ""
		if which == "official" {
			why := a.lines
			a.st, a.lines = map[string]string{"mode": "idle", "id": "0"}, nil
			if len(why) > 0 { // came back from custom characters: say why
				a.st, a.lines = map[string]string{"mode": "over", "id": "0", "resume": "1"}, why
			}
			if a.pending != "" {
				a.st, a.lines = map[string]string{"mode": "lobby", "id": "0", "resume": "1"}, []string{"One moment..."}
			}
			a.solo = false
		} else if a.solo {
			why := a.lines
			a.st, a.lines = map[string]string{"mode": "idle", "id": "0"}, nil
			if len(why) > 0 {
				a.st, a.lines = map[string]string{"mode": "over", "id": "0", "resume": "1"}, why
			}
		} else {
			a.st["resume"] = "1"
			if a.st["mode"] == "restart" {
				a.st["mode"] = "lobby"
			}
		}
		if open && a.st["mode"] == "idle" {
			a.st["open"] = "1"
		}
		open = false
		a.flush()
		a.mu.Unlock()
		a.showSocial("")
		c := exec.Command(filepath.Join(dir, filepath.FromSlash(a.exe)))
		c.Dir = dir
		// notices controllers plugged in later even when Windows sends no message
		c.Env = append(os.Environ(), "SDL_JOYSTICK_THREAD=1")
		started := time.Now().Add(-2 * time.Second)
		if err := c.Start(); err != nil {
			return fmt.Errorf("the game didn't start: %w", err)
		}
		boost(c.Process.Pid)
		solo := which == "custom" && a.solo
		ctx, cancel := context.WithCancel(context.Background())
		go a.serve(a.commands(ctx, dir))
		if p := a.pending; p != "" {
			a.pending = ""
			one := make(chan string, 1)
			one <- p
			close(one)
			go a.serve(one)
		}
		a.inFight.Store(false)
		go watchMouse(ctx, dir, c.Process.Pid, a.fighting)
		go catchEsc(ctx, c.Process.Pid, a.fighting)
		go a.relayPad(ctx, dir, c.Process.Pid)
		err := c.Wait()
		cancel()
		if solo {
			a.keepSettings(started)
		}
		a.mu.Lock()
		n := a.next
		a.mu.Unlock()
		if n == "" && err != nil && which == "custom" && a.solo {
			// a broken download must not stop the whole game from opening
			which = "official"
			if bad := a.blame(dir, started); bad != "" {
				a.lines = []string{bad + " is broken, so it was left out.", "", "Take it out of the chars folder or download it again."}
				if a.buildSolo() == nil {
					which = "custom"
				}
			} else {
				a.lines = []string{"One of the characters you added crashed the game.", "", "Take the newest one out of the chars folder,", "then choose PLAY OFFLINE again."}
			}
			continue
		}
		if n == "" {
			a.endRoom()
			time.Sleep(300 * time.Millisecond)
			if err != nil {
				return fmt.Errorf("the game closed with an error. Details are in %s", filepath.Join(dir, "save", "logs"))
			}
			return nil
		}
		which = n
	}
}

func (a *app) swap(which string, why ...string) {
	a.mu.Lock()
	a.next = which
	a.mu.Unlock()
	a.set("restart", nil, why...)
}

func main() {
	boost(0)
	self, _ := os.Executable()
	base := flag.String("dir", filepath.Dir(self), "folder with Ikemen_GO.exe")
	exe := flag.String("exe", "Ikemen_GO.exe", "engine program")
	board := flag.String("board", "https://ntfy.sh", "meeting service")
	stunList := flag.String("stun", "stun:stun.l.google.com:19302,stun:stun.cloudflare.com:3478", "address servers")
	export := flag.String("export", "", "write the game's own files here for the Android build, then stop")
	modIndex := flag.String("mods", modIndexURL, "mod list")
	updates := flag.String("update", updateURL, "update list, or none")
	flag.Parse()
	dir, _ := filepath.Abs(*base)
	if *export != "" {
		if err := exportMobile(dir, *export); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	title := strings.TrimSpace(gameName)
	if _, err := os.Stat(filepath.Join(dir, *exe)); err != nil {
		message(title, "I can't find "+*exe+" next to this program.\n\nPut this file inside the game folder (extract the zip first), then open it again.")
		os.Exit(1)
	}
	home := filepath.Join(dir, "online_play")
	a := &app{base: dir, home: home, cache: filepath.Join(home, "downloads"), exe: *exe, board: strings.TrimRight(*board, "/"), modIndex: *modIndex}
	if *stunList != "none" {
		a.stuns = strings.Split(*stunList, ",")
	}
	for _, d := range []string{a.cache, filepath.Join(dir, "chars"), filepath.Join(dir, "stages")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			message(title, "I can't write in this folder:\n"+err.Error())
			os.Exit(1)
		}
	}
	os.Remove(self + ".old")
	if *updates != "none" && os.Getenv("WHIPLASH_UPDATED") == "" {
		trust := modURL
		if *updates != updateURL { // tests use a local server
			trust = func(s string) bool { return strings.HasPrefix(s, (*updates)[:strings.LastIndex(*updates, "/")+1]) }
		}
		again, err := a.runUpdate(*updates, self, trust, func() {
			go message(title, "A new version is downloading.\n\n"+title+" opens by itself when it's ready.")
		})
		if err != nil {
			os.WriteFile(filepath.Join(home, "update_error.txt"), []byte(err.Error()+"\n"), 0o644)
		} else if again {
			c := exec.Command(self, os.Args[1:]...)
			c.Dir, c.Env = dir, append(os.Environ(), "WHIPLASH_UPDATED=1")
			if c.Start() == nil {
				return
			}
		}
	}
	hideFiles(dir, *exe)
	a.loadProfile()
	a.loadAccount()
	go a.stayOnline(context.Background())
	err := a.loadOfficial()
	if err == nil {
		err = a.run()
	}
	if err != nil {
		message(title, err.Error())
		os.Exit(1)
	}
}

func itoa(n int) string { return strconv.Itoa(n) }
func atoi(s string) int { n, _ := strconv.Atoi(s); return n }

// Player 1: WASD to move, U I O / J K L to attack, Q calls a teammate and E
// is overdrive. Player 2 on the same keyboard: arrows and the number pad.
var keys = map[string]string{
	"Keys_P1": "up=w down=s left=a right=d x=u y=i z=o a=j b=k c=l d=e w=q start=RETURN",
	"Keys_P2": "up=UP down=DOWN left=LEFT right=RIGHT x=KP_4 y=KP_5 z=KP_6 a=KP_1 b=KP_2 c=KP_3 d=KP_7 w=KP_9 start=KP_ENTER",
}

// newDefaults moves settings still at an older version's default to today's:
// three minute rounds, and E instead of P for overdrive.
func newDefaults(cfg []kv) []kv {
	free := true
	for _, x := range cfg {
		free = free && !(x.S == "Keys_P1" && strings.EqualFold(x.V, "e"))
	}
	o := append([]kv(nil), cfg...)
	for i, x := range o {
		if strings.EqualFold(x.S, "Options") && strings.EqualFold(x.K, "Time") && x.V == "99" {
			o[i].V = "180"
		}
		if x.S == "Keys_P1" && x.K == "d" && x.V == "p" && free {
			o[i].V = "e"
		}
	}
	return o
}

// commonCommands is the engine's own list, except that button d no longer
// calls a teammate as well (w does): it is the overdrive button.
func (a *app) commonCommands() []byte {
	b, _ := os.ReadFile(filepath.Join(a.base, "data", "common.cmd"))
	return tagBack.ReplaceAll(b, []byte("${1}"))
}

var tagBack = regexp.MustCompile(`(name = "TagShiftBack"\r?\ncommand = )d`)

// defaultKeys swaps in our controls unless the player picked their own.
func defaultKeys(cfg []kv) []kv {
	k := func(b string) string { return setting(cfg, "Keys_P1", b, "") }
	stock := k("up") == "UP" && k("left") == "LEFT" && k("a") == "z" && k("b") == "x" && k("x") == "a"
	if k("up")+k("down")+k("left")+k("right")+k("a")+k("b")+k("c")+k("x")+k("y")+k("z") != "" && !stock {
		return cfg
	}
	var o []kv
	for _, x := range cfg {
		if keys[x.S] == "" || !strings.Contains(" "+keys[x.S], " "+x.K+"=") {
			o = append(o, x)
		}
	}
	for _, s := range []string{"Keys_P1", "Keys_P2"} {
		for _, p := range strings.Fields(keys[s]) {
			b, v, _ := strings.Cut(p, "=")
			o = append(o, kv{s, b, v})
		}
	}
	return o
}
