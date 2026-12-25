package main

// Friends without a server. Every pair of players has its own topic on the
// meeting board, keyed by X25519, that only those two can read or write.

import (
	"bufio"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

type friend struct {
	Name, X               string
	Out, In, Blocked      bool  // we asked, they asked
	Met, Changed, Seen    int64 // unix seconds
	Asked, Told, InviteAt int64
	Invite                string
}

func (f *friend) mutual() bool { return f.Out && f.In && !f.Blocked }

// friendBook is everybody each local account knows: own key -> their key.
type friendBook map[string]map[string]*friend

func (a *app) friendsFile() string { return filepath.Join(a.home, "friends.json") }

// friends runs fn on the signed-in account's list and saves it.
func (a *app) friends(me *account, fn func(map[string]*friend)) {
	a.smu.Lock()
	defer a.smu.Unlock()
	b := friendBook{}
	if d, err := os.ReadFile(a.friendsFile()); err == nil {
		json.Unmarshal(d, &b)
	}
	l := b[me.pub()]
	if l == nil {
		l = map[string]*friend{}
		b[me.pub()] = l
	}
	fn(l)
	d, _ := json.Marshal(b)
	if os.WriteFile(a.friendsFile()+".tmp", d, 0o600) == nil {
		os.Rename(a.friendsFile()+".tmp", a.friendsFile())
	}
}

// met remembers an authenticated opponent so they can be added later.
func (a *app) met(me *account, pub, x, name string) {
	a.friends(me, func(l map[string]*friend) {
		f := l[pub]
		if f == nil {
			f = &friend{}
			l[pub] = f
		}
		f.Name, f.X, f.Met = name, x, time.Now().Unix()
		// only the latest few strangers are kept
		var old []string
		for k, v := range l {
			if !v.Out && !v.In && !v.Blocked {
				old = append(old, k)
			}
		}
		sort.Slice(old, func(i, j int) bool { return l[old[i]].Met > l[old[j]].Met })
		for i := 8; i < len(old); i++ {
			delete(l, old[i])
		}
	})
}

func pairBoard(base string, me *account, x string) (*board, error) {
	raw, err := hex.DecodeString(x)
	if err != nil {
		return nil, err
	}
	pk, err := ecdh.X25519().NewPublicKey(raw)
	if err != nil {
		return nil, err
	}
	sec, err := me.xkey().ECDH(pk)
	if err != nil {
		return nil, err
	}
	key := sha256.Sum256(append([]byte("whiplash-friend-key|"), sec...))
	topic := sha256.Sum256(append([]byte("whiplash-friend-topic|"), sec...))
	bl, err := aes.NewCipher(key[:])
	if err != nil {
		return nil, err
	}
	g, err := cipher.NewGCM(bl)
	if err != nil {
		return nil, err
	}
	return &board{base: base, topic: "wf-" + hex.EncodeToString(topic[:16]), aead: g, me: me.pub()[:16]}, nil
}

func (a *app) tell(ctx context.Context, me *account, x, kind, text string) error {
	b, err := pairBoard(a.board, me, x)
	if err != nil {
		return err
	}
	return b.post(ctx, note{Kind: kind, SDP: text})
}

// hear applies one note from a friend's topic, sent at unix time t.
func (f *friend) hear(n note, t int64) {
	if f.Blocked {
		return
	}
	switch n.Kind {
	case "fadd":
		if t > f.Changed {
			f.In = true
		}
	case "fdel":
		if t > f.Changed {
			f.In, f.Out = false, false
		}
	case "here":
		f.Seen = max(f.Seen, t)
	case "inv":
		if f.mutual() && t > f.InviteAt {
			if c, err := cleanCode(n.SDP); err == nil {
				f.Invite, f.InviteAt, f.Seen = c, t, max(f.Seen, t)
			}
		}
	}
}

// poll reads every known player's topic with a single request.
func (a *app) poll(ctx context.Context, me *account) error {
	boards, keys := map[string]*board{}, map[string]string{}
	a.friends(me, func(l map[string]*friend) {
		for k, f := range l {
			if f.Blocked {
				continue
			}
			if b, err := pairBoard(a.board, me, f.X); err == nil {
				boards[b.topic], keys[b.topic] = b, k
			}
		}
	})
	if len(boards) == 0 {
		return nil
	}
	var topics []string
	for t := range boards {
		topics = append(topics, t)
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", a.board+"/"+strings.Join(topics, ",")+"/json?poll=1&since=12h", nil)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	sc := bufio.NewScanner(res.Body)
	sc.Buffer(nil, 64<<10)
	type heard struct {
		key string
		n   note
		t   int64
	}
	var all []heard
	for sc.Scan() && len(all) < 2000 {
		var ev struct {
			Event, Topic, Message string
			Time                  int64
		}
		if json.Unmarshal(sc.Bytes(), &ev) != nil || ev.Event != "message" || boards[ev.Topic] == nil {
			continue
		}
		b := boards[ev.Topic]
		if n, err := b.open(ev.Message); err == nil && n.From != b.me {
			all = append(all, heard{keys[ev.Topic], n, ev.Time})
		}
	}
	a.friends(me, func(l map[string]*friend) {
		for _, h := range all {
			if f := l[h.key]; f != nil {
				f.hear(h.n, h.t)
			}
		}
	})
	return sc.Err()
}

// announce says we're online, and repeats unanswered requests. Messages are
// limited per day, so each friend gets at most one per 10 minutes.
func (a *app) announce(ctx context.Context, me *account) {
	type out struct{ x, kind string }
	var send []out
	now := time.Now().Unix()
	a.friends(me, func(l map[string]*friend) {
		for _, f := range l {
			if f.mutual() && now-f.Told > 600 {
				f.Told = now
				send = append(send, out{f.X, "here"})
			}
			if f.Out && !f.In && !f.Blocked && now-f.Asked > 6*3600 {
				f.Asked = now
				send = append(send, out{f.X, "fadd"})
			}
		}
	})
	for _, o := range send {
		if a.tell(ctx, me, o.x, o.kind, "") != nil {
			return
		}
	}
}

// lines is the friends screen as the game reads it: key|state|name.
func friendLines(l map[string]*friend, now int64) []string {
	var o []string
	for k, f := range l {
		s := "met"
		switch {
		case f.Blocked:
			s = "blocked"
		case f.mutual() && f.Invite != "" && now-f.InviteAt < 300:
			s = "invite"
		case f.mutual() && now-f.Seen < 900:
			s = "online"
		case f.mutual():
			s = "offline"
		case f.Out:
			s = "asked"
		case f.In:
			s = "wants"
		}
		o = append(o, k+"|"+s+"|"+f.Name)
	}
	sort.Strings(o)
	return o
}
