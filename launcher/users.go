package main

// Finding people by username without a server. Every signed-in player keeps a
// signed card on a notice board topic made from their username. It says which
// key belongs to the name and, by its date, that they are online. The board
// forgets cards after 12 hours.

import (
	"bufio"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"
)

type card struct {
	Pub, X, User, Disp string
	T                  int64
	Sig                string
}

func (k card) text() []byte {
	return []byte(strings.Join([]string{"whiplash-card-v1", k.Pub, k.X, k.User, k.Disp, fmt.Sprint(k.T)}, "\n"))
}

func (a *app) card(c *account) string {
	k := card{Pub: c.pub(), X: hex.EncodeToString(c.xkey().PublicKey().Bytes()), User: c.Name, Disp: a.dispName(c), T: time.Now().Unix()}
	k.Sig = hex.EncodeToString(ed25519.Sign(c.key, k.text()))
	b, _ := json.Marshal(k)
	return string(b)
}

// readCard returns a card only if its owner really signed it recently.
func readCard(s string) (card, bool) {
	var k card
	now := time.Now().Unix()
	if len(s) > 2000 || json.Unmarshal([]byte(s), &k) != nil || k.T < now-13*3600 || k.T > now+600 || len(k.X) != 64 || !nameShape.MatchString(k.User) {
		return k, false
	}
	_, err := checkProof(k.Pub, k.Sig, k.text())
	return k, err == nil
}

// name is how the card's owner is shown.
func (k card) name() string {
	raw, _ := hex.DecodeString(k.Pub)
	return showName(k.Disp, tagOf(raw))
}

// dispName is the name other people see: the display name, or the username.
func (a *app) dispName(c *account) string {
	if d := a.me.Disp; d != "" && checkName(d) == "" {
		return d
	}
	return c.Name
}

func userBoard(base, user, me string) *board {
	user = strings.ToLower(user)
	key := sha256.Sum256([]byte("whiplash-user-key|" + user))
	topic := sha256.Sum256([]byte("whiplash-user-topic|" + user))
	bl, _ := aes.NewCipher(key[:])
	g, _ := cipher.NewGCM(bl)
	return &board{base: base, topic: "wu-" + hex.EncodeToString(topic[:16]), aead: g, me: me}
}

type heard struct {
	topic string
	n     note
	t     int64
}

// gather reads several topics with one request. With live set it keeps the
// line open and calls fn as notes arrive; otherwise it stops after the old ones.
func gather(ctx context.Context, base string, boards map[string]*board, since string, live bool, fn func(heard)) error {
	if len(boards) == 0 {
		return nil
	}
	url := base + "/" + strings.Join(sortedBoards(boards), ",") + "/json?since=" + since
	if !live {
		url += "&poll=1"
	}
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return err
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return fmt.Errorf("meeting service answered %s", res.Status)
	}
	sc := bufio.NewScanner(res.Body)
	sc.Buffer(nil, 64<<10)
	for n := 0; sc.Scan() && (live || n < 2000); {
		var ev struct {
			Event, Topic, Message string
			Time                  int64
		}
		if json.Unmarshal(sc.Bytes(), &ev) != nil || ev.Event != "message" || boards[ev.Topic] == nil {
			continue
		}
		n++
		b := boards[ev.Topic]
		if x, err := b.open(ev.Message); err == nil && x.From != b.me && (x.To == "" || x.To == b.me) {
			fn(heard{ev.Topic, x, ev.Time})
		}
	}
	return sc.Err()
}

func sortedBoards(m map[string]*board) []string {
	var o []string
	for k := range m {
		o = append(o, k)
	}
	sort.Strings(o)
	return o
}

// lookup finds who has used a username in the last 12 hours, newest card each.
func (a *app) lookup(ctx context.Context, user string) ([]card, error) {
	ctx, stop := context.WithTimeout(ctx, 8*time.Second)
	defer stop()
	b := userBoard(a.board, user, "")
	found := map[string]card{}
	err := gather(ctx, a.board, map[string]*board{b.topic: b}, "12h", false, func(h heard) {
		if k, ok := readCard(h.n.SDP); ok && h.n.Kind == "card" && strings.EqualFold(k.User, user) && k.T >= found[k.Pub].T {
			found[k.Pub] = k
		}
	})
	var o []card
	for _, k := range found {
		o = append(o, k)
	}
	sort.Slice(o, func(i, j int) bool { return o[i].Pub < o[j].Pub })
	return o, err
}

// addByName sends a friend request to whoever has that username.
func (a *app) addByName(ctx context.Context, me *account, user string) string {
	user, _, _ = strings.Cut(strings.TrimPrefix(strings.TrimSpace(user), "@"), "#") // Name#TAG works too
	if !nameShape.MatchString(user) {
		return "Usernames are 3 to 14 letters, numbers, _ or -."
	}
	if strings.EqualFold(user, me.Name) {
		return "That's you!"
	}
	// somebody already in the list, maybe from before usernames existed
	known, mutual, shown := "", false, ""
	a.friends(me, func(l map[string]*friend) {
		for k, f := range l {
			n, _, _ := strings.Cut(f.Name, "#")
			if (strings.EqualFold(n, user) || strings.EqualFold(f.User, user)) && !f.Blocked && f.X != "" && !mutual {
				known, mutual, shown = k, f.mutual(), f.Name
			}
		}
	})
	if mutual {
		return "You and " + shown + " are already friends. Pick them in the list below."
	}
	l, err := a.lookup(ctx, user)
	if err != nil {
		return "Can't reach the meeting service. Try again in a bit."
	}
	if len(l) == 0 && known != "" {
		a.friendCommand(me, "add", known)
		return "Request sent to " + shown + "."
	}
	if len(l) == 0 {
		return "Can't find " + user + ". They need to open the game first (today)."
	}
	for _, k := range l {
		a.know(me, k, len(l) == 1)
	}
	a.relisten()
	if len(l) > 1 {
		return "More than one player uses that name. Pick yours below."
	}
	a.request(ctx, me, l[0])
	return "Request sent to " + user + "."
}

// request tells somebody we want to be friends, even if they never met us.
func (a *app) request(ctx context.Context, me *account, k card) {
	b := userBoard(a.board, k.User, me.pub()[:16])
	b.post(ctx, note{To: k.Pub[:16], Kind: "req", SDP: a.card(me)})
	a.tell(ctx, me, k.X, "fadd", "")
}

// know writes a card's owner into the friend list; ask also marks them asked.
func (a *app) know(me *account, k card, ask bool) {
	now := time.Now().Unix()
	a.friends(me, func(l map[string]*friend) {
		f := l[k.Pub]
		if f == nil {
			f = &friend{Met: now}
			l[k.Pub] = f
		}
		f.Name, f.User, f.X, f.Seen = k.name(), k.User, k.X, max(f.Seen, k.T)
		if ask {
			f.Out, f.Blocked, f.Asked, f.Changed = true, false, now, now-1
		}
	})
}

// relisten restarts the live line after the friend list or account changed.
func (a *app) relisten() {
	a.smu.Lock()
	if a.unhear != nil {
		a.unhear()
	}
	a.smu.Unlock()
}

// stayOnline keeps one open line to the notice board while the game runs, so
// requests, invites and "online" show up right away. It also renews our card.
func (a *app) stayOnline(ctx context.Context) {
	go func() {
		var last time.Time
		who := ""
		for ctx.Err() == nil {
			if c := a.account(); c != nil && (time.Since(last) > 10*time.Minute || who != c.pub()+a.dispName(c)) {
				if userBoard(a.board, c.Name, c.pub()[:16]).post(ctx, note{Kind: "card", SDP: a.card(c)}) == nil {
					last, who = time.Now(), c.pub()+a.dispName(c)
				}
			}
			select {
			case <-ctx.Done():
			case <-time.After(5 * time.Second):
			}
		}
	}()
	for ctx.Err() == nil {
		c := a.account()
		if c == nil {
			select {
			case <-ctx.Done():
			case <-time.After(time.Second):
			}
			continue
		}
		boards, keys := map[string]*board{}, map[string]string{}
		mine := userBoard(a.board, c.Name, c.pub()[:16])
		boards[mine.topic] = mine
		a.friends(c, func(l map[string]*friend) {
			for k, f := range l {
				if f.Blocked || len(boards) > 80 {
					continue
				}
				if b, err := pairBoard(a.board, c, f.X); err == nil {
					boards[b.topic], keys[b.topic] = b, k
				}
				if f.User != "" && f.mutual() {
					b := userBoard(a.board, f.User, c.pub()[:16])
					if boards[b.topic] == nil {
						boards[b.topic] = b
					}
				}
			}
		})
		line, stop := context.WithCancel(ctx)
		a.smu.Lock()
		a.unhear = stop
		a.smu.Unlock()
		t0 := time.Now()
		gather(line, a.board, boards, "12h", true, func(h heard) { a.heard(c, mine.topic, keys[h.topic], h) })
		stop()
		if time.Since(t0) < 3*time.Second {
			select {
			case <-ctx.Done():
			case <-time.After(2 * time.Second):
			}
		}
	}
}

// heard applies one note from the live line.
func (a *app) heard(me *account, mine, key string, h heard) {
	if a.account() == nil || a.account().pub() != me.pub() {
		return
	}
	news, again := "", false
	k, good := card{}, false
	if h.n.Kind == "card" || h.n.Kind == "req" {
		if k, good = readCard(h.n.SDP); !good || k.Pub == me.pub() {
			return
		}
	}
	a.friends(me, func(l map[string]*friend) {
		if good {
			f := l[k.Pub]
			switch {
			case h.n.Kind == "card" && f != nil:
				f.Seen, f.Name, f.User = max(f.Seen, k.T), k.name(), k.User
			case h.n.Kind == "req" && h.topic == mine:
				if f == nil {
					waiting := 0
					for _, x := range l {
						if x.In && !x.Out {
							waiting++
						}
					}
					if waiting >= 30 { // somebody is flooding us
						return
					}
					f = &friend{Met: h.t}
					l[k.Pub] = f
					again = true
				}
				if f.Blocked || h.t <= f.Changed {
					return
				}
				if !f.In {
					news = k.name() + " wants to be friends."
				}
				f.Name, f.User, f.X, f.In, f.Seen = k.name(), k.User, k.X, true, max(f.Seen, k.T)
			}
			return
		}
		if f := l[key]; f != nil {
			if a.wantsLook(h.n, f, h.t) {
				go a.visited(h.n.SDP)
				return
			}
			was, inv := f.mutual(), f.InviteAt
			f.hear(h.n, h.t)
			if f.mutual() && !was {
				news, again = f.Name+" is now your friend.", true
			}
			if f.InviteAt != inv && time.Now().Unix()-f.InviteAt < 120 {
				news = f.Name + " invites you!"
			}
		}
	})
	a.showSocial(news)
	if again {
		go a.relisten()
	}
}
