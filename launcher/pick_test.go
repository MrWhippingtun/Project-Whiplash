package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func seen(t *testing.T, a *app, want ...string) string {
	t.Helper()
	var b []byte
	for i := 0; i < 200; i++ {
		b, _ = os.ReadFile(a.dir + "/save/online/state.txt")
		ok := true
		for _, w := range want {
			ok = ok && strings.Contains(string(b), w)
		}
		if ok {
			return string(b)
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("no %q in\n%s", want, b)
	return ""
}

func idOf(t *testing.T, a *app, name, who string) string {
	t.Helper()
	b, _ := os.ReadFile(a.dir + "/save/online/roster.txt")
	for _, l := range strings.Split(string(b), "\n") {
		if p := strings.Split(l, "|"); len(p) == 4 && p[3] == name && (who == "" || p[1] == who) {
			return p[0]
		}
	}
	t.Fatalf("%s (%s) not in\n%s", name, who, b)
	return ""
}

func addFighters(t *testing.T, a *app, names ...string) {
	for _, who := range names {
		putFighter(t, a.base, who)
		d := filepath.Join(a.base, "chars", who)
		for _, f := range []string{"kfm720.sff", "kfm720.cmd", "kfm720.air"} {
			b, _ := os.ReadFile(filepath.Join(d, f))
			os.WriteFile(filepath.Join(d, f), append(b, who...), 0o644)
		}
		os.Remove(filepath.Join(d, "kfm720.def"))
		os.WriteFile(filepath.Join(d, who+".def"), []byte("[Info]\nname=\""+who+"\"\n[Files]\ncmd=kfm720.cmd\nsprite=kfm720.sff\nanim=kfm720.air\n"), 0o644)
	}
}

// King of the Hill with three people: the two guests can fight each other with
// their own characters, and one leaving while they set up doesn't break the room.
func TestKothSharing(t *testing.T) {
	s := fakeBoard()
	defer s.Close()
	var apps [3]*app
	for i, n := range []string{"Alpha", "Bravo", "Delta"} {
		c, _ := signIn(n, "correct horse")
		a := &app{base: tempDir(t), home: tempDir(t), dir: tempDir(t), board: s.URL, official: manifest{}, offPath: map[string]string{}}
		a.cache = filepath.Join(a.home, "downloads")
		os.MkdirAll(a.dir+"/save/online", 0o755)
		a.useAccount(c)
		addFighters(t, a, n+"Man")
		apps[i] = a
	}
	x, y, z := apps[0], apps[1], apps[2]
	defer func() {
		for _, a := range apps {
			a.endRoom()
		}
	}()
	code := make(chan string, 1)
	x.startRoom("koth", "", func(c string) { code <- c })
	room := <-code
	fight := func(a, b *app, an, bn string) {
		t.Helper()
		seen(t, a, "mode=pick", "vs="+bn)
		seen(t, b, "mode=pick", "vs="+an)
		// everybody plays the other one's character
		a.room.in <- msg{T: "pick", ID: idOf(t, a, bn+"Man", "them"), Pal: 1}
		b.room.in <- msg{T: "pick", ID: idOf(t, b, an+"Man", "them"), Pal: 1}
		seen(t, a, "mode=play", "vs="+bn, bn+"Man.def")
		seen(t, b, "mode=play", "vs="+an, an+"Man.def")
	}
	result := func(a *app, r string) {
		n := atoi(strings.Split(strings.Split("\n"+seen(t, a, "mode=play"), "\nn=")[1], "\n")[0])
		a.room.in <- msg{T: "result", N: n, R: r}
	}
	y.startRoom("join", room, nil)
	fight(x, y, "Alpha", "Bravo")
	z.startRoom("join", room, nil)
	seen(t, z, "Fighting now")
	result(x, "loss")
	result(y, "win")
	fight(y, z, "Bravo", "Delta") // through the owner
	seen(t, x, "Fighting now:  Bravo  VS  Delta")
	result(y, "win")
	result(z, "loss")
	fight(x, y, "Alpha", "Bravo")
	result(x, "loss")
	result(y, "win")
	seen(t, y, "mode=pick", "vs=Delta")
	seen(t, z, "mode=pick", "vs=Bravo")
	z.endRoom() // leaves while picking
	fight(x, y, "Alpha", "Bravo")
}

// Two friends who each added a different character: both see both, pick each
// other's, and only what was picked is downloaded, saved and playable.
func TestPickAndLoad(t *testing.T) {
	s := fakeBoard()
	defer s.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var apps [2]*app
	for i, n := range []string{"Echo", "Foxtrot"} {
		c, _ := signIn(n, "correct horse")
		a := &app{base: tempDir(t), home: tempDir(t), dir: tempDir(t), board: s.URL, official: manifest{}, offPath: map[string]string{}}
		a.cache = filepath.Join(a.home, "downloads")
		os.MkdirAll(a.dir+"/save/online", 0o755)
		a.useAccount(c)
		addFighters(t, a, [][]string{{"Shadow", "Extra1"}, {"Ghost", "Extra2"}}[i]...)
		apps[i] = a
	}
	x, y := apps[0], apps[1]
	y.me.Keep = true
	code := make(chan string, 1)
	x.startRoom("friend", "", func(c string) { code <- c })
	y.startRoom("join", <-code, nil)
	seen(t, x, "mode=pick", "me=1", "vs=Foxtrot")
	seen(t, y, "mode=pick", "me=2", "vs=Echo")
	ghost, shadow := idOf(t, x, "Ghost", "them"), idOf(t, y, "Shadow", "them")
	idOf(t, x, "Shadow", "me")
	x.room.in <- msg{T: "pick", ID: "nonsense", Pal: 1}
	x.room.in <- msg{T: "pick", ID: ghost, Pal: 2, Stage: "stages/stage0.def"}
	seen(t, y, "theirs="+ghost)
	y.room.in <- msg{T: "pick", ID: shadow, Pal: 3}
	for _, a := range apps {
		st := seen(t, a, "mode=play", "char1=_pick/"+ghost+"/Ghost.def", "char2=_pick/"+shadow+"/Shadow.def", "pal1=2", "pal2=3", "stage=stages/stage0.def", "name1=Echo", "name2=Foxtrot")
		_ = st
		for _, f := range []string{ghost + "/kfm720.sff", shadow + "/kfm720.cmd"} {
			if !exists(filepath.Join(a.dir, "chars", "_pick", f)) {
				t.Fatal("not installed", f)
			}
		}
	}
	if !exists(filepath.Join(y.base, "chars", "Shadow", "Shadow.def")) || exists(filepath.Join(x.base, "chars", "Ghost")) {
		t.Fatal("saving friends' characters ignored the setting")
	}
	extra, _ := hashFile(filepath.Join(x.base, "chars", "Extra1", "kfm720.cmd"))
	if exists(y.cached(extra)) {
		t.Fatal("downloaded a character nobody picked")
	}
	// the result brings both back to picking
	n := atoi(strings.Split(strings.Split("\n"+seen(t, x, "mode=play"), "\nn=")[1], "\n")[0])
	x.room.in <- msg{T: "result", N: n, R: "win"}
	y.room.in <- msg{T: "result", N: n, R: "loss"}
	seen(t, x, "mode=pick", "news=Echo beat Foxtrot!")
	seen(t, y, "mode=pick", "news=Echo beat Foxtrot!")
	x.endRoom()
	seen(t, y, "mode=over", "The room closed.")

	// now look at a friend's characters and save one
	for _, a := range apps {
		a.friends(a.acct, func(l map[string]*friend) {
			for _, f := range l {
				f.Out, f.In = true, true
			}
		})
		go a.stayOnline(ctx)
	}
	time.Sleep(500 * time.Millisecond)
	x.startRoom("look", y.acct.pub(), nil)
	seen(t, x, "mode=view", "vs=Foxtrot")
	x.room.in <- msg{T: "pick", ID: idOf(t, x, "Extra2", "them")}
	seen(t, x, "mode=view", "Extra2 is saved")
	if !exists(filepath.Join(x.base, "chars", "Extra2", "Extra2.def")) {
		t.Fatal("not saved")
	}
	x.endRoom()
}
