package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeBoard behaves enough like ntfy for two local players.
func fakeBoard() *httptest.Server {
	var mu sync.Mutex
	type ev struct {
		ID      string `json:"id"`
		Event   string `json:"event"`
		Topic   string `json:"topic"`
		Message string `json:"message"`
		Time    int64  `json:"time"`
	}
	var all []ev
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := strings.Trim(r.URL.Path, "/")
		if r.Method == "POST" {
			b, _ := io.ReadAll(r.Body)
			mu.Lock()
			all = append(all, ev{fmt.Sprint(len(all) + 1), "message", path, string(b), time.Now().Unix()})
			mu.Unlock()
			return
		}
		topics := "," + strings.TrimSuffix(path, "/json") + ","
		for at := 0; r.Context().Err() == nil; {
			mu.Lock()
			for ; at < len(all); at++ {
				if strings.Contains(topics, ","+all[at].Topic+",") {
					json.NewEncoder(w).Encode(all[at])
				}
			}
			mu.Unlock()
			w.(http.Flusher).Flush()
			if r.URL.Query().Get("poll") == "1" {
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
	}))
}

func TestHandshakeAndFriends(t *testing.T) {
	s := fakeBoard()
	defer s.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	var apps [2]*app
	for i, n := range []string{"alpha", "bravo"} {
		c, err := signIn(n, "correct horse")
		if err != nil {
			t.Fatal(err)
		}
		apps[i] = &app{home: t.TempDir(), board: s.URL}
		apps[i].useAccount(c)
	}
	hb, _ := newBoard(s.URL, "ABCD-2345")
	gb, _ := newBoard(s.URL, "ABCD-2345")
	notes := hb.listen(ctx, nil)
	got := make(chan string, 1)
	go func() {
		p, err := hostAccept(ctx, hb, nil, notes, func(string) {})
		if err != nil || p == nil {
			got <- fmt.Sprint("accept: ", err)
			return
		}
		h, err := (&room{a: apps[0]}).greet(p, "friend")
		got <- fmt.Sprint(h.Name, err)
	}()
	p, err := guestConnect(ctx, gb, nil, func(string) {})
	if err != nil {
		t.Fatal(err)
	}
	defer p.kill()
	h, err := (&room{a: apps[1]}).greet(p, "")
	if err != nil || h.Name != apps[0].acct.display() {
		t.Fatal(h.Name, err)
	}
	if v := <-got; v != apps[1].acct.display()+"<nil>" {
		t.Fatal(v)
	}
	// both add each other from "played recently"
	for _, a := range apps {
		a.dir = t.TempDir()
		os.MkdirAll(a.dir+"/save/online", 0o755)
		go a.stayOnline(ctx)
		a.friendCommand(a.acct, "add", "")
	}
	wait(t, apps[0], "|online|bravo|bravo")
}

func wait(t *testing.T, a *app, want string) {
	t.Helper()
	var b []byte
	for i := 0; i < 100; i++ {
		b, _ = os.ReadFile(a.dir + "/save/online/social.txt")
		if strings.Contains(string(b), want) {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("no %q in\n%s", want, b)
}

// Two people who never played each other: find by username, accept, invite.
func TestAddByUsername(t *testing.T) {
	s := fakeBoard()
	defer s.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var apps [2]*app
	for i, n := range []string{"Charlie", "Delta_1"} {
		c, _ := signIn(n, "correct horse")
		a := &app{home: t.TempDir(), dir: t.TempDir(), board: s.URL}
		os.MkdirAll(a.dir+"/save/online", 0o755)
		a.useAccount(c)
		apps[i] = a
	}
	x, y := apps[0], apps[1]
	if n := x.addByName(ctx, x.acct, "delta_1"); !strings.Contains(n, "Can't find") {
		t.Fatal(n)
	}
	y.social("acct name Big_D")
	go x.stayOnline(ctx)
	go y.stayOnline(ctx)
	for i := 0; i < 50; i++ {
		if l, _ := x.lookup(ctx, "DELTA_1"); len(l) == 1 {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	x.friendCommand(x.acct, "name", "@delta_1")
	wait(t, x, "|asked|Big_D|Delta_1")
	wait(t, y, "|wants|Charlie|Charlie")
	y.friendCommand(y.acct, "add", x.acct.pub())
	wait(t, x, "|online|Big_D|Delta_1")
	wait(t, y, "|online|Charlie|Charlie")
	xk := x.acct.xkey().PublicKey().Bytes()
	y.tell(ctx, y.acct, hexs(xk), "inv", "ABCD-2345") // to ourselves is ignored
	yk := y.acct.xkey().PublicKey().Bytes()
	x.tell(ctx, x.acct, hexs(yk), "inv", "ABCD-2345")
	wait(t, y, "|invite|Charlie|Charlie")
	// a card somebody else signed for this name is refused
	forged := strings.Replace(x.card(x.acct), `"User":"Charlie"`, `"User":"Delta_1"`, 1)
	if _, ok := readCard(forged); ok {
		t.Fatal("forged card accepted")
	}
}
