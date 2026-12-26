package main

// Friends without a server. Every pair of players has its own topic on the
// meeting board, keyed by X25519, that only those two can read or write.

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

type friend struct {
	Name, X, User         string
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
func (a *app) met(me *account, pub, x, name, user string) {
	a.friends(me, func(l map[string]*friend) {
		f := l[pub]
		if f == nil {
			f = &friend{}
			l[pub] = f
		}
		f.Name, f.X, f.User, f.Met = name, x, user, time.Now().Unix()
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
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	var all []heard
	err := gather(ctx, a.board, boards, "12h", false, func(h heard) { all = append(all, h) })
	a.friends(me, func(l map[string]*friend) {
		for _, h := range all {
			if f := l[keys[h.topic]]; f != nil {
				f.hear(h.n, h.t)
			}
		}
	})
	return err
}

// announce says we're online, and repeats unanswered requests. Messages are
// limited per day, so each friend gets at most one per 10 minutes.
func (a *app) announce(ctx context.Context, me *account) {
	type out struct{ x, kind string }
	var send []out
	now := time.Now().Unix()
	a.friends(me, func(l map[string]*friend) {
		for _, f := range l {
			if f.mutual() && f.User == "" && now-f.Told > 600 { // everyone else sees our card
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

// friendLines is the friends screen as the game reads it: key|state|name|username,
// the people you can play right now first.
func friendLines(l map[string]*friend, now int64) []string {
	order := map[string]int{"invite": 0, "online": 1, "wants": 2, "offline": 3, "asked": 4, "met": 5, "blocked": 6}
	var o []string
	rank := map[string]string{}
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
		x := k + "|" + s + "|" + f.Name + "|" + f.User
		rank[x] = string(rune('0'+order[s])) + strings.ToLower(f.Name) + k
		o = append(o, x)
	}
	sort.Slice(o, func(i, j int) bool { return rank[o[i]] < rank[o[j]] })
	return o
}
