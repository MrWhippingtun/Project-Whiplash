package main

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSafePath(t *testing.T) {
	for _, p := range []string{"chars/a/a.def", "chars/a/a.cmd", "stages/x.sff", "sound/été.mp3", "chars/A B/c d.st", "chars/コ/x.air"} {
		if !safePath(p) {
			t.Error("should allow", p)
		}
	}
	for _, p := range []string{"", "chars", "../x/y", "chars/../../x.def", "/chars/x.def", "chars\\x.def", "C:/chars/x", "chars/a.exe", "chars/a.EXE", "chars/a.exe.", "chars/a.exe ", "chars/a/x.lua", "external/mods/x.def", "external/script/main.lua", "save/config.ini", "lib/SDL2.dll", "Ikemen_GO.exe", "chars/x.def:evil.exe", "chars/con", "chars/NUL.def", "chars/com1.sff", "chars//x", "chars/a\x00b", "chars/./x", "chars/a.bat", "chars/a.lnk", "Chars/a/a.def", "chars/ /x", "chars/a./x"} {
		if safePath(p) {
			t.Error("should refuse", p)
		}
	}
}

const h1 = "1111111111111111111111111111111111111111111111111111111111111111"
const h2 = "2222222222222222222222222222222222222222222222222222222222222222"

func mk(h string, ps ...string) manifest {
	m := manifest{}
	for _, p := range ps {
		m[strings.ToLower(p)] = entry{p, 5, h}
	}
	return m
}

func TestMerge(t *testing.T) {
	host := mk(h1, "chars/Ryu/ryu.def", "chars/Ryu/ryu.sff", "data/system.def", "stages/a.def", "chars/Pack/One/one.def")
	guest := mk(h2, "chars/ryu/ryu.def", "chars/ryu/extra.sff", "chars/Ken/ken.def", "chars/Pack/Two/two.def", "data/system.def", "data/other.def", "stages/a.def", "stages/b.def", "font/x.def")
	p := merge(host, guest)
	for k, h := range map[string]string{"chars/ryu/ryu.def": h1, "chars/ken/ken.def": h2, "chars/pack/two/two.def": h2, "chars/pack/one/one.def": h1, "data/system.def": h1, "stages/a.def": h1, "stages/b.def": h2} {
		if p[k].H != h {
			t.Error(k, p[k])
		}
	}
	for _, k := range []string{"chars/ryu/extra.sff", "data/other.def", "font/x.def"} {
		if _, ok := p[k]; ok {
			t.Error("should not include", k)
		}
	}
	bad := mk(h1, "chars/a/a.def")
	bad["chars/a/a.def"] = entry{"../../evil", 1, h1}
	if bad.check() == nil {
		t.Error("bad list accepted")
	}
}

func testView(m map[string]string) fileView {
	v := fileView{has: func(p string) bool { _, ok := m[strings.ToLower(p)]; return ok }, read: func(p string) string { return m[strings.ToLower(p)] }}
	for k := range m {
		v.list = append(v.list, k)
	}
	return v
}

func TestSelect(t *testing.T) {
	c := "[Files]\ncmd=a.cmd\nsprite=a.sff\n"
	s := "[StageInfo]\nx=1\n[BGdef]\nspr = %.sff\n"
	v := testView(map[string]string{"chars/ryu/ryu.def": c, "chars/ken/ken.def": c, "chars/odd/main.def": c, "chars/junk/intro.def": "[x]", "stages/a.def": strings.Replace(s, "%", "a", 1), "stages/a.sff": "", "stages/broken.def": strings.Replace(s, "%", "zz", 1), "chars/z.zip": ""})
	txt, nc, ns := buildSelect("[Characters]\nryu, stages/gone.def, order=2, arcadepath=evil.lua, unlock=os.execute('x'), 1\nmissing\nslot = {\nmissing\n}\nrandomselect\n[ExtraStages]\nstages/a.def, unlock=os.exit()\n[StoryMode]\npath=evil.lua\n[Options]\narcade.maxmatches=1", "[Characters]\nKEN, random\nryu\nrandomselect", v)
	if nc != 4 || ns != 1 {
		t.Error(nc, ns)
	}
	for _, x := range []string{"unlock", "os.", "lua", "missing", "gone", "broken", "slot", "Story"} {
		if strings.Contains(txt, x) {
			t.Errorf("%q left in:\n%s", x, txt)
		}
	}
	for _, x := range []string{"ryu, order=2\r\n", "KEN, random\r\n", "odd/main.def", "z.zip", "arcade.maxmatches=1"} {
		if !strings.Contains(txt, x) {
			t.Errorf("%q not in:\n%s", x, txt)
		}
	}
}

func TestSettings(t *testing.T) {
	own := parseINI("[Config]\nMotif = data/mine/system.def\nWindowTitle = Mine\nSystem = evil.lua\n[Keys_P1]\na = k\n[Common]\nLua = bad()\nModules = x.lua\n[Options]\nLife = 50")
	host := []kv{{"Options", "Life", "150"}, {"Config", "Motif", "data/his/system.def"}, {"Config", "System", "evil.lua"}, {"Common", "Lua", "os.execute"}, {"Common", "States", "../../x"}, {"Keys_P1", "a", "q"}, {"Options", "Time", "9\n[Common]\nLua = z"}}
	o := mergeSettings(own, host)
	for _, x := range []string{"Life = 150", "data/his/system.def", "a = k", "Lua = loop()", "System = external/script/main.lua"} {
		if !strings.Contains(o, x) {
			t.Error("missing", x, "\n", o)
		}
	}
	for _, x := range []string{"evil", "bad()", "x.lua", "os.execute", "..", "a = q", "Life = 50", "Lua = z"} {
		if strings.Contains(o, x) {
			t.Error("kept", x, "\n", o)
		}
	}
	d := []byte("a=1\r\nmenu.unlock.arcade = os.execute()\r\nmodule = evil.lua\r\nmodule =    ;External\r\nb=2")
	if g := string(scrub(d)); strings.Contains(g, "os.") || strings.Contains(g, "evil") || !strings.Contains(g, "b=2") || !strings.Contains(g, ";External") {
		t.Error(g)
	}
}

func TestCodeAndNotes(t *testing.T) {
	for _, s := range []string{"abcd-2345", " ABCD 2345\n", "abcd2345"} {
		if c, err := cleanCode(s); c != "ABCD-2345" {
			t.Error(s, c, err)
		}
	}
	if _, err := cleanCode("abc"); err == nil {
		t.Error("short code accepted")
	}
	a, _ := newBoard("x", "ABCD-2345")
	b, _ := newBoard("x", "ABCD-2345")
	c, _ := newBoard("x", "ABCD-2346")
	s, _ := a.seal(note{Kind: "hello"})
	if n, err := b.open(s); err != nil || n.Kind != "hello" {
		t.Error(n, err)
	}
	if _, err := c.open(s); err == nil || a.topic == c.topic || strings.Contains(a.topic, "ABCD") {
		t.Error("wrong code can read notes")
	}
}

// Originals must never change, even when a copy is rebuilt.
func TestOriginalsSafe(t *testing.T) {
	d := tempDir(t)
	w := func(p, s string) {
		os.MkdirAll(filepath.Dir(filepath.Join(d, p)), 0o755)
		os.WriteFile(filepath.Join(d, p), []byte(s), 0o644)
	}
	w("data/select.def", "[Characters]\na")
	w("data/ikemen1/system.def", "[Files]\nmodule = x.lua\n[Title Info]\nmenu.itemname.menuarcade = A\nmenu.itemname.exit = E\nfoo = 1\n[Option Info]\nbar = 2")
	w("save/config.ini", "[Keys_P1]\na = k\n[Options]\nLife = 50")
	w("chars/kfm/kfm.def", "[Files]\ncmd=a\nsprite=b")
	w("game", "exe")
	for i := 0; i < 2; i++ {
		a := &app{base: d, home: d + "/online_play", exe: "game"}
		os.MkdirAll(a.home, 0o755)
		if err := a.loadOfficial(); err != nil {
			t.Fatal(err)
		}
	}
	for p, s := range map[string]string{"data/select.def": "[Characters]\na", "save/config.ini": "[Keys_P1]\na = k\n[Options]\nLife = 50", "chars/kfm/kfm.def": "[Files]\ncmd=a\nsprite=b"} {
		if b, _ := os.ReadFile(filepath.Join(d, p)); string(b) != s {
			t.Error(p, string(b))
		}
	}
	b, _ := os.ReadFile(d + "/online_play/official/data/ikemen1/system.def")
	for _, x := range []string{"x.lua", "itemname.menuarcade"} {
		if strings.Contains(string(b), x) {
			t.Error("left", x)
		}
	}
	for _, x := range []string{"oranked", "foo = 1", "bar = 2", "menuvideo.camera"} {
		if !strings.Contains(string(b), x) {
			t.Error("missing", x)
		}
	}
	c, _ := os.ReadFile(d + "/online_play/official/save/config.ini")
	for _, x := range []string{"a = k", "Life = 50", "balance.zss"} {
		if strings.Count(string(c), x) != 1 {
			t.Error("config", x, string(c))
		}
	}
}

func TestResults(t *testing.T) {
	for _, x := range []struct {
		a, b string
		w    int
	}{{"win", "loss", 1}, {"loss", "win", 2}, {"win", "win", 0}, {"left", "quit", 1}, {"quit", "left", 2}, {"left", "left", 0}, {"draw", "draw", 0}, {"win", "none", 0}} {
		if winner(x.a, x.b) != x.w {
			t.Error(x)
		}
	}
	a := &app{home: tempDir(t), me: profile{Rating: 1000}}
	if d := a.rate(true, 1000); d != 16 {
		t.Error(d)
	}
	if d := a.rate(false, 99999); d < -1 {
		t.Error("absurd rating used", d)
	}
}

func TestKeys(t *testing.T) {
	stock := []kv{{"Keys_P1", "Joystick", "-1"}, {"Keys_P1", "up", "UP"}, {"Keys_P1", "left", "LEFT"}, {"Keys_P1", "a", "z"}, {"Keys_P1", "b", "x"}, {"Keys_P1", "x", "a"}}
	for _, c := range [][]kv{nil, stock} {
		o := defaultKeys(c)
		if setting(o, "Keys_P1", "up", "") != "w" || setting(o, "Keys_P1", "a", "") != "j" {
			t.Error(o)
		}
	}
	mine := []kv{{"Keys_P1", "up", "t"}, {"Keys_P1", "a", "z"}}
	if len(defaultKeys(mine)) != 2 {
		t.Error("changed the player's own keys")
	}
}

func zipOf(files map[string]string) *bytes.Reader {
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for n, c := range files {
		w, _ := z.Create(n)
		w.Write([]byte(c))
	}
	z.Close()
	return bytes.NewReader(b.Bytes())
}

func TestMods(t *testing.T) {
	good := `{"id":"a","name":"A|b","kind":"character","size":5,"url":"https://github.com/MrWhippingtun/Project-Whiplash/releases/download/mods/a.zip","sha256":"` + h1 + `"}`
	bad := []string{`"https://evil.com/a.zip"`, `"https://github.com/Other/x/releases/download/a.zip"`, `"http://github.com/MrWhippingtun/Project-Whiplash/releases/download/a"`, `"https://github.com/MrWhippingtun/Project-Whiplash/releases/download/../../../x"`}
	for _, u := range bad {
		b := strings.Replace(good, `"https://github.com/MrWhippingtun/Project-Whiplash/releases/download/mods/a.zip"`, u, 1)
		if m, err := parseMods([]byte("[" + b + "]")); err != nil || len(m) != 0 {
			t.Error("accepted", u)
		}
	}
	m, err := parseMods([]byte("[" + good + "," + good + "]"))
	if err != nil || len(m) != 1 || strings.Contains(m[0].Name, "|") {
		t.Error(m, err)
	}
	d := filepath.Join(tempDir(t), "x")
	z := zipOf(map[string]string{"ryu/ryu.def": "hi"})
	if err := unpackMod(z, z.Size(), d, "character"); err != nil {
		t.Error(err)
	}
	if b, _ := os.ReadFile(d + "/ryu/ryu.def"); string(b) != "hi" {
		t.Error("not unpacked")
	}
	for _, n := range []string{"../../evil.def", "a/x.exe", "a/x.lua", "/abs.def", "..\\..\\x.def"} {
		z := zipOf(map[string]string{n: "x", "ok.def": "y"})
		if unpackMod(z, z.Size(), d, "character") == nil {
			t.Error("unpacked", n)
		}
	}
	if b, _ := os.ReadFile(d + "/ryu/ryu.def"); string(b) != "hi" {
		t.Error("a refused mod damaged the installed one")
	}
}

// Game packets must cross a relayed match once each, small (media) or big (data channel).
func TestMediaRelay(t *testing.T) {
	pair := func() (*peer, *peer) {
		a, ua, err := newPeer(nil)
		if err != nil {
			t.Fatal(err)
		}
		b, ub, err := newPeer(nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { a.kill(); b.kill() })
		o, _ := a.pc.CreateOffer(nil)
		s, _ := a.localSDP(o)
		if err := b.remote(s); err != nil {
			t.Fatal(err)
		}
		w, _ := b.pc.CreateAnswer(nil)
		s, _ = b.localSDP(w)
		if err := a.remote(s); err != nil {
			t.Fatal(err)
		}
		for _, x := range []error{waitUp(t.Context(), a, ua), waitUp(t.Context(), b, ub)} {
			if x != nil {
				t.Skip("no local network:", x)
			}
		}
		return a, b
	}
	g1, h1 := pair()
	g2, h2 := pair()
	stop := relay(h1, h2)
	defer stop()
	got := make(chan int, 64)
	f := func(d []byte) { got <- len(d) }
	g2.onUDP.Store(&f)
	for i := 0; !(g1.media.heard.Load() && g2.media.heard.Load() && h1.media.heard.Load() && h2.media.heard.Load()); i++ {
		if i > 300 {
			t.Fatal("media path never came up")
		}
		time.Sleep(10 * time.Millisecond)
	}
	for _, n := range []int{60, 3000} {
		g1.send(make([]byte, n+1))
		select {
		case l := <-got:
			if l != n {
				t.Fatalf("got %d bytes, want %d", l, n)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("packet lost", n)
		}
		select {
		case <-got:
			t.Fatal("delivered twice", n)
		case <-time.After(100 * time.Millisecond):
		}
	}
}

func TestChat(t *testing.T) {
	bad := rot13("shpx")
	for in, want := range map[string]string{"good game!": "good game!", "nice pass, hit me": "nice pass, hit me", "you " + bad + "!": "you *****", strings.Join(strings.Split(bad, ""), " ") + " ok": "* * * * ok", "a\nb|c\x07": "abc"} {
		if g := cleanChat(in); g != want {
			t.Errorf("%d: got %q", len(in), g)
		}
	}
	if len(cleanChat(strings.Repeat("a b", 90))) > chatMax {
		t.Error("too long")
	}
	a := &app{dir: tempDir(t)}
	os.MkdirAll(filepath.Join(a.dir, "save", "online"), 0o755)
	a.chatIn("A#1", "hi")
	a.chatIn("A#1", "flood")
	if b, _ := os.ReadFile(filepath.Join(a.dir, "save", "online", "chat.txt")); string(b) != "id=1\nA#1: hi\nend\n" {
		t.Errorf("%q", b)
	}
}

func TestUpdate(t *testing.T) {
	v, _ := os.ReadFile("../VERSION")
	if strings.TrimSpace(string(v)) != version {
		t.Fatal("VERSION and main.go disagree, so players would not get the update")
	}
	srv, dir := tempDir(t), tempDir(t)
	h := httptest.NewServer(http.FileServer(http.Dir(srv)))
	defer h.Close()
	trust := func(s string) bool { return strings.HasPrefix(s, h.URL+"/") }
	self := filepath.Join(dir, "W.exe")
	os.WriteFile(self, []byte("old program"), 0o755)
	os.WriteFile(srv+"/W.exe", []byte("new program"), 0o755)
	good, _ := hashFile(srv + "/W.exe")
	a := &app{base: dir, home: dir}
	try := func(v, url, hash string) (bool, error, string) {
		b, _ := json.Marshal(update{v, remote{url, 11, hash}})
		os.WriteFile(srv+"/update.json", b, 0o644)
		again, err := a.runUpdate(h.URL+"/update.json", self, trust, func() {})
		now, _ := os.ReadFile(self)
		return again, err, string(now)
	}
	if again, err, now := try("99.0", h.URL+"/W.exe", h1); err == nil || again || now != "old program" {
		t.Fatal("wrong hash accepted")
	}
	if again, err, now := try("99.0", "https://evil.example/W.exe", good); err == nil || again || now != "old program" {
		t.Fatal("other site accepted")
	}
	if again, err, now := try("0.0.1", h.URL+"/W.exe", good); err != nil || again || now != "old program" {
		t.Fatal("went back to an older version", err)
	}
	if again, err, now := try("99.0", h.URL+"/W.exe", good); err != nil || !again || now != "new program" {
		t.Fatal("update", again, err)
	}
	if again, err, _ := try("99.0", h.URL+"/W.exe", good); err != nil || again {
		t.Fatal("updated twice", err)
	}
}

func TestAdded(t *testing.T) {
	for p, want := range map[string]bool{"chars/kfm/kfm.def": false, "chars/KFM720/x": false, "stages/stage0.def": false, "chars/goku/goku.def": true, "chars/new.zip": true, "stages/my.def": true, "data/x": false} {
		if isAdded(p) != want {
			t.Error(p)
		}
	}
	dir := tempDir(t)
	a := &app{base: dir, home: dir}
	put := func(p string) {
		os.MkdirAll(filepath.Dir(filepath.Join(dir, p)), 0o755)
		os.WriteFile(filepath.Join(dir, p), []byte(p), 0o644)
	}
	put("chars/kfm/kfm.def")
	if a.addedNow() != "" {
		t.Fatal("starters counted as added")
	}
	put("chars/goku/goku.def")
	put("my_characters/mod_ryu/ryu.def")
	m, paths, err := a.scanMine()
	if err != nil || len(m) != 2 || paths[m["chars/goku/goku.def"].H] == "" || m["chars/mod_ryu/ryu.def"].H == "" || a.addedNow() == "" {
		t.Fatal(m, err)
	}
	a.broken = map[string]bool{}
	put("chars/Bad One/b.def")
	os.MkdirAll(dir+"/save/logs", 0o755)
	os.WriteFile(dir+"/save/logs/x.log", []byte("chars/kfm/kfm.def ok\nfailed to preload chars/Bad One/b.def: chars/Bad One/b.sff"), 0o644)
	if n := a.blame(dir, time.Now().Add(-time.Minute)); n != "Bad One" {
		t.Fatal("blamed", n)
	}
	if m, _, _ := a.scanMine(); len(m) != 2 {
		t.Fatal("broken one still in", m)
	}
}

// putFighter unpacks the test fighter as chars/<name>.
func putFighter(t *testing.T, base, name string) {
	t.Helper()
	z, err := zip.OpenReader("testdata/fighter.zip")
	if err != nil {
		t.Fatal(err)
	}
	defer z.Close()
	for _, f := range z.File {
		if strings.HasSuffix(f.Name, "/") {
			continue
		}
		r, _ := f.Open()
		b, _ := io.ReadAll(r)
		r.Close()
		to := filepath.Join(base, "chars", name, strings.TrimPrefix(f.Name, "chars/kfm720/"))
		os.MkdirAll(filepath.Dir(to), 0o755)
		os.WriteFile(to, b, 0o644)
	}
}

func TestHasFighter(t *testing.T) {
	a := &app{base: tempDir(t)}
	os.MkdirAll(a.base+"/chars/empty", 0o755)
	putFighter(t, a.base, "kfm720")
	if a.hasFighter() {
		t.Fatal("the old built-in fighter counts")
	}
	os.MkdirAll(a.base+"/chars/Naruto/Naruto", 0o755)
	os.WriteFile(a.base+"/chars/Naruto/Naruto/n.def", nil, 0o644)
	if !a.hasFighter() {
		t.Fatal("not seen")
	}
}

func TestIcons(t *testing.T) {
	a := &app{base: tempDir(t), home: tempDir(t), official: manifest{}, offPath: map[string]string{}}
	putFighter(t, a.base, "Someone")
	m, paths, err := a.scanMine()
	if err != nil {
		t.Fatal(err)
	}
	files, digest := a.customUnits(m)
	l := a.fighters(files, digest, func(h string) string { return paths[h] })
	if len(l) != 1 {
		t.Fatal(len(l))
	}
	for _, f := range l {
		if f.Name == "" || len(f.Icon) < 600 || !strings.HasPrefix(string(f.Icon), "ElecbyteSpr") || len(f.ID) != 24 {
			t.Error(f.Name, len(f.Icon), f.ID)
		}
	}
	if makeIcon(bytes.Repeat([]byte("ElecbyteSpr\x00\x00\x00\x00\x02\xff\xff"), 99)) != nil || makeIcon([]byte("x")) != nil {
		t.Error("damaged file gave an icon")
	}
	if cleanStage("stages/../data/x.def") != "" || cleanStage("save/x.def") != "" || cleanStage("stages\\a.def") != "stages/a.def" {
		t.Error("stage path")
	}
}

func TestAgain(t *testing.T) {
	for _, x := range []struct {
		a, b string
		want bool
	}{{"again", "again", true}, {"again", "left", true}, {"again", "quit", false}, {"win", "loss", false}, {"quit", "left", false}, {"draw", "draw", false}} {
		if again(x.a, x.b) != x.want {
			t.Error(x)
		}
	}
}

func TestSetKeys(t *testing.T) {
	got := setKeys("[Keys_P1]\r\na = j\r\nb = k\r\n[Keys_P2]\r\na = j\r\n", map[string]string{"a": "f"})
	if got != "[Keys_P1]\r\na = f\r\nb = k\r\n[Keys_P2]\r\na = j\r\n" {
		t.Errorf("%q", got)
	}
}

// tempDir is t.TempDir without failing when a room that is just closing still
// writes a last file while it is being removed.
func tempDir(t *testing.T) string {
	d, err := os.MkdirTemp("", "whiplash")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(d) })
	return d
}

func TestTidyAdded(t *testing.T) {
	d := tempDir(t)
	os.MkdirAll(d+"/I", 0o755)
	os.WriteFile(d+"/I/common1.dll", []byte("; states"), 0o644)
	os.WriteFile(d+"/I/real.dll", []byte("MZ\x00"), 0o644)
	os.WriteFile(d+"/I/I.def", []byte("[Files]\r\nstcommon = common1.dll\r\nst2 = real.dll\r\nst = a.cns\r\n"), 0o644)
	tidyAdded(d)
	b, _ := os.ReadFile(d + "/I/I.def")
	if string(b) != "[Files]\r\nstcommon = common1.cns\r\nst2 = real.dll\r\nst = a.cns\r\n" || !exists(d+"/I/common1.cns") || exists(d+"/I/real.cns") {
		t.Fatalf("%q", b)
	}
}

func TestNewDefaults(t *testing.T) {
	o := newDefaults([]kv{{"Options", "Time", "99"}, {"Keys_P1", "d", "p"}})
	if o[0].V != "180" || o[1].V != "e" {
		t.Error(o)
	}
	o = newDefaults([]kv{{"Options", "Time", "60"}, {"Keys_P1", "d", "p"}, {"Keys_P1", "a", "e"}})
	if o[0].V != "60" || o[1].V != "p" {
		t.Error("changed the player's own choice", o)
	}
	a := &app{base: tempDir(t)}
	os.MkdirAll(filepath.Join(a.base, "data"), 0o755)
	os.WriteFile(filepath.Join(a.base, "data", "common.cmd"), []byte("name = \"TagShiftBack\"\r\ncommand = d\r\nname = \"TagShiftFwd\"\r\ncommand = w\r\n"), 0o644)
	if s := string(a.commonCommands()); strings.Contains(s, "= d") || !strings.Contains(s, "= w") {
		t.Errorf("%q", s)
	}
}

func TestPad(t *testing.T) {
	ini := "[Keys_P1]\r\nJoystick = -1\r\nup = w\r\na = j\r\nd = e\r\n[Joystick_P1]\r\nJoystick = 0\r\nup = DP_U\r\na = A\r\nd = LB\r\n[Joystick_P2]\r\nJoystick = 1\r\n[Joystick_P3]\r\nJoystick = 2\r\n"
	want := strings.NewReplacer("Joystick = 0", "Joystick = 2", "Joystick = 2", "Joystick = 0").Replace(ini)
	if s := setPad(ini, 3); s != want {
		t.Errorf("%q", s)
	}
	if s := setPad(want, 1); s != ini {
		t.Errorf("%q", s)
	}
	m := padKeys(parseINI(ini))
	on := padState{Buttons: 0x1000 | 0x100, LY: 30000}.keys(m)
	if len(on) != 3 || !on["j"] || !on["e"] || !on["w"] {
		t.Error(m, on)
	}
	if on := (padState{LY: 4000, LT: 20}).keys(m); len(on) != 0 {
		t.Error("a resting controller pressed", on)
	}
}
