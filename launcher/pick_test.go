package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"math"
	"math/rand"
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
		addFighters(t, a, [][]string{{"Shadow", "Extra1", "Zeta1"}, {"Ghost", "Extra2", "Zeta2"}}[i]...)
		// the first one is fetched ahead, isn't picked, and is called off
		big := make([]byte, 40<<20)
		rand.New(rand.NewSource(int64(i))).Read(big)
		os.WriteFile(filepath.Join(a.base, "chars", []string{"Extra1", "Extra2"}[i], "big.dat"), big, 0o644)
		os.WriteFile(filepath.Join(a.base, "chars", []string{"Shadow", "Ghost"}[i], "a.snd"), testSnd(i), 0o644)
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
	extra, _ := hashFile(filepath.Join(x.base, "chars", "Zeta1", "kfm720.cmd"))
	if exists(y.cached(extra)) {
		t.Fatal("downloaded a character nobody picked")
	}
	// the one who saves characters has the whole sound, the other a small one
	if b, _ := os.ReadFile(filepath.Join(y.base, "chars", "Shadow", "a.snd")); !bytes.Equal(b, testSnd(0)) {
		t.Error("saved without its real sound")
	}
	if b, _ := os.ReadFile(filepath.Join(x.dir, "chars", "_pick", ghost, "a.snd")); len(b) < 1000 || len(b) > len(testSnd(1))*2/3 {
		t.Error("small sound", len(b), len(testSnd(1)))
	} else if l, err := readSnd(b); err != nil || len(l) != 3 || l[1].group != 5 || l[1].num != 1 {
		t.Error(l, err)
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

// testSnd is a .snd with a stereo tone, a mono 8 bit one and something that isn't sound.
func testSnd(seed int) []byte {
	le := binary.LittleEndian
	wav := func(ch, bits, rate, n int) []byte {
		var d []byte
		for i := 0; i < n; i++ {
			v := math.Sin(float64(i)*2*math.Pi*float64(440+seed)/float64(rate)) * 0.6
			for c := 0; c < ch; c++ {
				if bits == 8 {
					d = append(d, byte(128+v*127))
				} else {
					d = le.AppendUint16(d, uint16(int16(v*32767)))
				}
			}
		}
		o := le.AppendUint32([]byte("RIFF"), uint32(36+len(d)))
		o = le.AppendUint32(append(o, "WAVEfmt "...), 16)
		o = le.AppendUint16(le.AppendUint16(o, 1), uint16(ch))
		o = le.AppendUint32(le.AppendUint32(o, uint32(rate)), uint32(rate*ch*bits/8))
		o = le.AppendUint16(le.AppendUint16(o, uint16(ch*bits/8)), uint16(bits))
		return append(le.AppendUint32(append(o, "data"...), uint32(len(d))), d...)
	}
	o := make([]byte, 512)
	copy(o, sndMagic)
	le.PutUint32(o[16:], 3)
	le.PutUint32(o[20:], 512)
	for i, w := range [][]byte{wav(2, 16, 44100, 44100), wav(1, 8, 11025, 5001), bytes.Repeat([]byte("noise"), 60)} {
		o = le.AppendUint32(o, uint32(len(o)+16+len(w)))
		o = le.AppendUint32(o, uint32(len(w)))
		o = le.AppendUint32(le.AppendUint32(o, 5), uint32(i))
		o = append(o, w...)
	}
	return o
}

func TestSmallSound(t *testing.T) {
	in := testSnd(0)
	small, err := shrinkSnd(in)
	if err != nil {
		t.Fatal(err)
	}
	if len(small) > len(in)/8 {
		t.Error("not small", len(in), len(small))
	}
	out, err := growSnd(small)
	if err != nil {
		t.Fatal(err)
	}
	l, err := readSnd(out)
	if err != nil || len(l) != 3 || !bytes.Equal(l[2].data, bytes.Repeat([]byte("noise"), 60)) {
		t.Fatal(err, len(l))
	}
	for i, want := range []struct{ rate, n int }{{22050, 22050}, {11025, 5001}} {
		rate, pcm, ok := wavMono(l[i].data)
		if !ok || rate != want.rate || len(pcm) != want.n {
			t.Fatal(i, ok, rate, len(pcm))
		}
		var bad, good float64
		for k, v := range pcm[200:] {
			x := math.Sin((float64(k+200)+[]float64{0.25, 0}[i])*2*math.Pi*440/float64(rate)) * 0.6 * 32767
			bad += (x - float64(v)) * (x - float64(v))
			good += x * x
		}
		if db := 10 * math.Log10(good/bad); db < 20 {
			t.Error("sounds bad", i, db)
		}
	}
	for n := 0; n < len(small); n += 97 { // broken ones are refused, not a crash
		growSnd(small[:n])
	}
	junk := bytes.Clone(small)
	for i := 8; i < len(junk); i += 13 {
		junk[i] ^= 0xA5
	}
	growSnd(junk)
}
