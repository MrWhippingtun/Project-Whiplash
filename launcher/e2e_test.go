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
	// both add each other from "played recently", then see each other
	for _, a := range apps {
		a.dir = t.TempDir()
		os.MkdirAll(a.dir+"/save/online", 0o755)
		a.friendCommand(a.acct, "add", "")
	}
	for _, a := range apps {
		a.friendCommand(a.acct, "open", "")
	}
	apps[0].friendCommand(apps[0].acct, "open", "")
	b, _ := os.ReadFile(apps[0].dir + "/save/online/social.txt")
	if !strings.Contains(string(b), "|online|"+apps[1].acct.display()) {
		t.Fatal(string(b))
	}
}
