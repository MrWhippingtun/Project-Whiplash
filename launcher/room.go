package main

import (
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
)

// A room is run by whoever made it. Everybody else only talks to the owner;
// king of the hill matches between two guests are relayed through the owner.

type msg struct {
	T       string // hello, deny, lobby, play, result, ready, stop
	V       string `json:",omitempty"`
	Name    string `json:",omitempty"`
	Fp      string `json:",omitempty"`
	Engine  string `json:",omitempty"`
	Mode    string `json:",omitempty"`
	Rating  int    `json:",omitempty"`
	Why     string `json:",omitempty"`
	N       int    `json:",omitempty"`
	Role    string `json:",omitempty"`
	Vs      string `json:",omitempty"`
	VsR     int    `json:",omitempty"`
	R       string `json:",omitempty"`
	Delay   int    `json:",omitempty"` // rollback input delay for this match
	Lines   []string
	Text    string `json:",omitempty"` // chat
	User    string `json:",omitempty"` // username; Name is the display name
	Pub     string `json:",omitempty"` // account key
	X       string `json:",omitempty"` // key for the friend topic
	Nonce   string `json:",omitempty"`
	Sig     string `json:",omitempty"`
	ID      string `json:",omitempty"` // chosen character
	Pal     int    `json:",omitempty"`
	Stage   string `json:",omitempty"`
	ID2     string `json:",omitempty"` // second fighter in 2v2
	Pal2    int    `json:",omitempty"`
	Custom  bool   `json:",omitempty"` // wants custom characters
	Duel    [2]pick
	Bots    [2]string // the computer's team
	private *member
}

type member struct {
	p      *peer // nil = the owner
	name   string
	rating int
	ready  bool
	streak int
	custom bool
}

type room struct {
	a      *app
	mode   string
	owner  bool
	ctx    context.Context
	cancel context.CancelFunc
	in     chan msg
	once   sync.Once
	roster []*fighter        // everything either player can pick
	paths  map[string]string // our own added files by hash
	warm   bool              // a big download: a practice fight is on
	custom bool              // both want custom characters
	duel   map[string]string // the fight being loaded or played
	onCode func(string)      // told the room code once it is open
}

func (a *app) endRoom() {
	a.mu.Lock()
	r := a.room
	a.room = nil
	a.mu.Unlock()
	if r != nil {
		r.cancel()
	}
}

// serve handles menu commands from the running game.
func (a *app) serve(cmds <-chan string) {
	for c := range cmds {
		w := strings.Fields(c)
		if len(w) == 0 {
			continue
		}
		a.mu.Lock()
		r := a.room
		a.mu.Unlock()
		if a.modCommand(w) || a.social(c) {
			continue
		}
		switch w[0] {
		case "ranked", "quick", "koth", "friend", "custom", "tag", "tagq", "bots", "botsq", "join":
			if a.solo && w[0] == "koth" { // leave the offline mod copy first, then carry on
				a.pending = c
				a.swap("official")
				continue
			}
			code := ""
			if w[0] == "join" {
				code = strings.TrimSpace(strings.TrimPrefix(c, "join"))
			}
			a.startRoom(w[0], code, nil)
		case "leave":
			a.endRoom()
			if a.dir == a.dirOf("custom") && !a.solo {
				a.swap("official")
			} else {
				a.set("idle", nil)
			}
		case "chat":
			if t := cleanChat(strings.TrimPrefix(c, "chat ")); r != nil && t != "" {
				a.chatIn("You", t)
				select {
				case r.in <- msg{T: "chat", Text: t}:
				default:
				}
			}
		case "ready", "result", "pick", "unpick":
			if r != nil {
				m := msg{T: w[0]}
				if w[0] == "pick" && len(w) >= 5 { // fighter, colour, second fighter or -, colour, stage
					m.ID, m.Pal, m.ID2, m.Pal2, m.Stage = w[1], atoi(w[2]), strings.Trim(w[3], "-"), atoi(w[4]), strings.Join(w[5:], " ")
				} else if len(w) == 3 {
					m.N, m.R = atoi(w[1]), w[2]
				}
				select {
				case r.in <- m:
				default:
				}
			}
		}
	}
}

// startRoom leaves any room and opens or joins another.
func (a *app) startRoom(mode, code string, onCode func(string)) {
	a.locked = ""
	a.endRoom()
	ctx, cancel := context.WithCancel(context.Background())
	r := &room{a: a, mode: mode, ctx: ctx, cancel: cancel, in: make(chan msg, 64), onCode: onCode}
	a.mu.Lock()
	a.room = r
	a.mu.Unlock()
	go r.start(code)
}

func (r *room) start(code string) {
	var err error
	switch r.mode {
	case "join":
		err = r.join(code)
	case "look":
		err = r.visit(code)
	case "ranked", "quick", "tagq", "botsq":
		err = r.ranked()
	default:
		err = r.host()
	}
	stopped := r.ctx.Err() != nil
	r.cancel()
	if stopped {
		return // the player left; the menu is already back
	}
	why := []string{"The match is over."}
	if errors.Is(err, errNoRoute) {
		why = []string{"Your routers wouldn't let you connect directly.", "", "Free fix: both install Radmin VPN or Tailscale,", "join the same network there, then try again."}
	} else if err != nil {
		why = strings.Split(err.Error(), "\n")
	}
	if r.a.dir == r.a.dirOf("custom") && !r.a.solo {
		r.a.swap("official", why...)
	} else {
		r.a.set("over", nil, why...)
	}
}

func (r *room) say(l ...string) { r.a.set("lobby", nil, l...) }

func sendMsg(p *peer, m msg) error {
	b, err := json.Marshal(m)
	if err != nil {
		return err
	}
	return p.ctl.send('K', b)
}

func readMsg(p *peer) (m msg, err error) {
	f, err := expect(p.ctl, 'K')
	if err == nil {
		err = json.Unmarshal(f.data, &m)
	}
	return m, err
}

func (a *app) hello(mode string) msg {
	return msg{T: "hello", V: version, Name: a.me.Name, Fp: a.fp, Engine: a.engine + a.scripts, Mode: mode, Rating: a.me.Rating, Custom: !a.me.Plain}
}

// greet swaps hellos and checks both have the same game.
func (r *room) greet(p *peer, mode string) (msg, error) {
	var m msg
	me := r.a.account()
	if me == nil {
		return m, errors.New("Sign in first to play online.")
	}
	hi := r.a.hello(mode)
	hi.User, hi.Pub, hi.X, hi.Nonce = me.Name, me.pub(), hex.EncodeToString(me.xkey().PublicKey().Bytes()), nonce()
	if err := sendMsg(p, hi); err != nil {
		return m, err
	}
	t := time.AfterFunc(15*time.Second, p.kill)
	defer t.Stop()
	f, err := expect(p.ctl, 'K')
	if err != nil {
		return m, err
	}
	if err := json.Unmarshal(f.data, &m); err != nil {
		return m, err
	}
	m.Rating = max(100, min(3000, m.Rating))
	switch {
	case m.T == "deny":
		return m, errors.New(cleanText(m.Why))
	case m.V != version || m.Engine != r.a.engine+r.a.scripts:
		return m, errors.New("You two have different versions of the game.\nBoth need the same one.")
	case m.Fp != r.a.fp:
		return m, errors.New("One of you changed the starter game files.\nBoth need the same ones: download the game again,\nthen drop your extra characters into chars.")
	}
	name, err := r.authenticate(p, me, hi, m)
	m.Name = name
	return m, err
}

func cleanText(s string) string {
	s = strings.Map(func(c rune) rune {
		if c == '\n' || c >= 32 && c < 127 && c != '\\' {
			return c
		}
		return -1
	}, s)
	return s[:min(len(s), 200)]
}

var titles = map[string]string{"friend": "FRIEND MATCH", "koth": "KING OF THE HILL", "custom": "CUSTOM CHARACTERS", "ranked": "RANKED", "quick": "RANDOM MATCH", "tag": "2V2 VS PLAYERS", "tagq": "2V2 VS PLAYERS", "bots": "2V2 VS BOTS", "botsq": "2V2 VS BOTS"}

// team modes pick two fighters a side on the game's own character select.
func team(mode string) bool { return strings.HasPrefix(mode, "tag") || strings.HasPrefix(mode, "bots") }

// botNews is the result when both players fought the computer.
func botNews(a, b string) string {
	if a == "win" && b == "win" {
		return "You two beat the bots!"
	}
	if a == "loss" && b == "loss" {
		return "The bots won. Try again!"
	}
	return noCount(a, b)
}

// pump forwards a peer's lobby messages into ch, and "stop" when it's gone.
func pump(ctx context.Context, m *member, ch chan msg) {
	for {
		f, err := m.p.ctl.recv()
		var x msg
		if err == nil && strings.IndexByte("GHDEF", f.kind) >= 0 && m.p.files != nil {
			select {
			case m.p.files <- f:
			case <-ctx.Done():
				return
			case <-m.p.dead:
			}
			continue
		}
		if err != nil || f.kind != 'K' || json.Unmarshal(f.data, &x) != nil {
			x = msg{T: "stop"}
			m.p.kill()
		}
		x.private = m
		select {
		case ch <- x:
		case <-ctx.Done():
			return
		}
		if x.T == "stop" {
			return
		}
	}
}

func (r *room) host() error {
	r.owner = true
	code := newCode()
	b, err := newBoard(r.a.board, code)
	if err != nil {
		return err
	}
	r.say(titles[r.mode], "", "Opening a room...")
	up := make(chan struct{})
	notes := b.listen(r.ctx, func() { close(up) })
	select {
	case <-up:
	case <-r.ctx.Done():
		return nil
	case <-time.After(20 * time.Second):
		return errors.New("Can't get online right now.\nCheck your internet and try again.")
	}
	copyText(code)
	if r.onCode != nil {
		go r.onCode(code)
	}
	limit := 2
	if r.mode == "koth" {
		limit = 8
	}
	joined := make(chan *member, 8)
	var cnt sync.Mutex
	inside := 1
	go func() {
		for r.ctx.Err() == nil {
			p, err := hostAccept(r.ctx, b, r.a.stuns, notes, func(string) {})
			if err != nil || p == nil {
				return
			}
			go func() {
				cnt.Lock()
				full := inside >= limit
				if !full {
					inside++
				}
				cnt.Unlock()
				if full {
					sendMsg(p, msg{T: "deny", Why: "That room is full."})
					p.ctl.drain(time.Second)
					p.kill()
					return
				}
				h, err := r.greet(p, r.mode)
				if err != nil {
					p.ctl.drain(time.Second)
					p.kill()
					cnt.Lock()
					inside--
					cnt.Unlock()
					return
				}
				joined <- &member{p: p, name: h.Name, rating: h.Rating, custom: h.Custom}
			}()
		}
	}()
	left := func() { cnt.Lock(); inside--; cnt.Unlock() }
	return r.manage(code, joined, left)
}

// manage is the room owner's brain: who plays whom, and who won.
func (r *room) manage(code string, joined <-chan *member, left func()) error {
	me := &member{name: r.a.me.Name, rating: r.a.me.Rating}
	line := []*member{me} // front two fight; the front one is the king
	all := make(chan msg, 64)
	n := int(time.Now().Unix() % 100000)
	var a, b *member
	var ra, rb string
	var stop func()
	var deadline <-chan time.Time
	news := ""
	var failed error
	defer func() {
		if stop != nil {
			stop()
		}
		for _, m := range line {
			if m.p != nil {
				sendMsg(m.p, msg{T: "stop"})
				m.p.ctl.drain(500 * time.Millisecond)
				m.p.kill()
			}
		}
	}()
	show := func() {
		l := []string{titles[r.mode], ""}
		if code != "" {
			l = append(l, "ROOM CODE:  "+code, "(copied, send it to your friends)", "")
		}
		if news != "" {
			l = append(l, news, "")
		}
		switch {
		case a != nil:
			l = append(l, "Fighting now:  "+a.name+"  VS  "+b.name)
		case len(line) < 2:
			l = append(l, "Waiting for someone to join...")
		default:
			l = append(l, "Press ENTER or START when you're ready.")
		}
		if r.a.locked != "" {
			l = append(l, "", "Locked (you don't both have it):  "+strings.ReplaceAll(r.a.locked, "|", ", "))
		}
		if r.mode == "koth" {
			for i, m := range line {
				t := fmt.Sprintf("%d. %s", i+1, m.name)
				if i == 0 && len(line) > 1 {
					t = "KING: " + m.name
					if m.streak > 0 {
						t += fmt.Sprintf("  (%d in a row)", m.streak)
					}
				}
				if m.ready {
					t += "  - ready"
				}
				l = append(l, t)
			}
		}
		l = append(l, "", "ESC = leave")
		for _, m := range line {
			if m == a || m == b {
				continue
			}
			if m.p == nil {
				r.say(l...)
			} else {
				sendMsg(m.p, msg{T: "lobby", Lines: l})
			}
		}
	}
	begin := func() {
		if a != nil || len(line) < 2 {
			return
		}
		x, y := line[0], line[1]
		if !x.ready || !y.ready {
			return
		}
		if picks(r.mode) {
			if sendMsg(y.p, msg{T: "choose", Why: news}) != nil {
				return
			}
			ok, err := r.choose(y.p, y.name, true, news, all)
			if err != nil {
				failed = err
			}
			if !ok {
				return
			}
		}
		n++
		a, b, ra, rb, deadline = x, y, "", "", nil
		var t *tunnel
		var err error
		switch {
		case a.p == nil:
			t, err = startTunnel(b.p, true)
		case b.p == nil:
			t, err = startTunnel(a.p, false)
		default:
			stop = relay(a.p, b.p)
		}
		if err != nil {
			news = "Close other copies of the game first."
			a, b = nil, nil
			x.ready, y.ready = false, false
			return
		}
		if t != nil {
			stop = t.stop
		}
		var links []*peer
		for _, m := range []*member{a, b} {
			if m.p != nil {
				links = append(links, m.p)
			}
		}
		delay := frameDelay(links...)
		for i, m := range []*member{a, b} {
			o := []*member{b, a}[i]
			pm := msg{T: "play", N: n, Mode: r.mode, Role: []string{"host", "guest"}[i], Vs: o.name, VsR: o.rating, Delay: delay}
			if m.p == nil {
				r.localPlay(pm)
			} else {
				sendMsg(m.p, pm)
			}
		}
	}
	finish := func() {
		if stop != nil {
			stop()
			stop = nil
		}
		w := winner(ra, rb)
		x, y := a, b
		a, b, deadline = nil, nil, nil
		news = noCount(ra, rb)
		if r.mode == "bots" {
			news = botNews(ra, rb)
		}
		if w != 0 {
			win, lose := x, y
			if w == 2 {
				win, lose = y, x
			}
			news = win.name + " beat " + lose.name + "!"
			if r.mode == "koth" {
				win.streak++
				lose.streak = 0
				rest := []*member{win}
				for _, m := range line {
					if m != win && m != lose {
						rest = append(rest, m)
					}
				}
				line = append(rest, lose)
			}
		}
		if r.mode != "koth" && !picks(r.mode) {
			for _, m := range line {
				m.ready = false
			}
		}
	}
	show()
	for {
		select {
		case <-r.ctx.Done():
			return nil
		case m := <-joined:
			if picks(r.mode) {
				r.say(titles[r.mode], "", m.name+" joined!", "Getting both rosters...")
				r.custom = !r.a.me.Plain && m.custom
				if err := r.swapRosters(m.p, true); err != nil {
					m.p.kill()
					return err
				}
				m.p.files = make(chan frame, 64)
			}
			line = append(line, m)
			news = m.name + " joined."
			go pump(r.ctx, m, all)
			// nobody has to press ready for the first fight
			m.ready, me.ready = true, true
		case m := <-r.in:
			m.private = me
			if m.T == "chat" {
				tellAll(line, me, m.Text)
				continue
			}
			r.take(m, &a, &b, &ra, &rb, n)
		case m := <-all:
			if m.T == "chat" {
				r.a.chatIn(m.private.name, m.Text)
				tellAll(line, m.private, m.Text)
				continue
			}
			if m.T == "stop" {
				q := m.private
				var keep []*member
				for _, x := range line {
					if x != q {
						keep = append(keep, x)
					}
				}
				line = keep
				left()
				news = q.name + " left."
				if q == a && ra == "" {
					ra = "quit"
				}
				if q == b && rb == "" {
					rb = "quit"
				}
			} else {
				r.take(m, &a, &b, &ra, &rb, n)
			}
		case <-deadline:
			if ra == "" {
				ra = "none"
			}
			if rb == "" {
				rb = "none"
			}
		}
		if a != nil && ra != "" && rb != "" {
			finish()
		} else if a != nil && (ra != "" || rb != "") && deadline == nil {
			deadline = time.After(15 * time.Second)
		}
		begin()
		if failed != nil {
			return failed
		}
		show()
	}
}

// tellAll passes a chat line to everyone else in the room.
func tellAll(line []*member, from *member, text string) {
	for _, m := range line {
		if m != from && m.p != nil {
			sendMsg(m.p, msg{T: "chat", Name: from.name, Text: cleanChat(text)})
		}
	}
}

func (r *room) take(m msg, a, b **member, ra, rb *string, n int) {
	switch m.T {
	case "ready":
		m.private.ready = true
	case "result":
		if m.N != n || *a == nil {
			return
		}
		if m.private == *a && *ra == "" {
			*ra = m.R
		} else if m.private == *b && *rb == "" {
			*rb = m.R
		}
	}
}

// winner compares what both games said. 1 or 2, or 0 when it doesn't count.
func winner(a, b string) int {
	won := func(s string) bool { return s == "win" || s == "left" }
	lost := func(s string) bool { return s == "loss" || s == "quit" }
	switch {
	case won(a) && lost(b):
		return 1
	case lost(a) && won(b):
		return 2
	}
	return 0
}

// noCount says in plain words why a match has no winner.
func noCount(a, b string) string {
	has := func(s string) bool { return a == s || b == s }
	switch {
	case has("nolink"):
		return "The fight couldn't connect. Press ENTER to try again."
	case has("nosync"):
		return "The two games lost each other. Press ENTER to try again."
	case has("draw"):
		return "It's a draw!"
	case a == "left" && b == "left":
		return "The connection dropped. Press ENTER to try again."
	case has("quit"):
		return "Someone left before the fight ended."
	}
	return "No answer from one of the games. Press ENTER to try again."
}

func (r *room) localPlay(m msg) {
	single := "0"
	if m.Mode == "koth" || m.Mode == "ranked" || m.Mode == "quick" || strings.HasPrefix(m.Mode, "bots") || m.Mode == "tagq" {
		single = "1"
	}
	role := "guest"
	if m.Role == "host" {
		role = "host"
	}
	if picks(m.Mode) {
		single = "1"
	}
	p1, p2 := showVs(r.a.me.Name), showVs(m.Vs)
	if role == "guest" {
		p1, p2 = p2, p1
	}
	r.a.set("play", r.with(map[string]string{"name1": p1, "name2": p2, "role": role, "n": fmt.Sprint(m.N), "vs": showVs(m.Vs), "single": single, "kind": m.Mode, "locked": r.a.locked, "delay": fmt.Sprint(max(0, min(6, m.Delay)))}))
}

func (r *room) join(code string) error {
	c, err := cleanCode(code)
	if err != nil {
		return errors.New("That code doesn't look right.\nIt's 8 letters and numbers, like ABCD-2345.")
	}
	r.say("JOINING", "", "Looking for the room...")
	b, err := newBoard(r.a.board, c)
	if err != nil {
		return err
	}
	p, err := guestConnect(r.ctx, b, r.a.stuns, func(s string) { r.say("JOINING", "", s, "", "ESC = cancel") })
	if err != nil {
		return err
	}
	defer p.kill()
	h, err := r.greet(p, "")
	if err != nil {
		p.ctl.drain(time.Second)
		return err
	}
	r.mode = h.Mode
	if titles[r.mode] == "" || r.mode == "ranked" || r.mode == "quick" || strings.HasSuffix(r.mode, "q") {
		return errors.New("That room isn't one you can join.")
	}
	r.say(titles[r.mode], "", "Joined "+h.Name+"'s room!", "", "Getting ready...")
	if r.a.solo && !picks(r.mode) {
		r.a.swap("official")
		r.a.waitSwap(r.ctx, "official")
	}
	if picks(r.mode) {
		r.custom = !r.a.me.Plain && h.Custom
		if err := r.swapRosters(p, false); err != nil {
			return err
		}
		p.files = make(chan frame, 64)
	}

	owner := &member{p: p, name: h.Name, rating: h.Rating}
	all := make(chan msg, 64)
	go pump(r.ctx, owner, all)
	var t *tunnel
	defer func() {
		if t != nil {
			t.stop()
		}
	}()
	for {
		select {
		case <-r.ctx.Done():
			return nil
		case m := <-r.in:
			if m.T == "result" && t != nil {
				t.stop()
				t = nil
			}
			sendMsg(p, m)
		case m := <-all:
			switch m.T {
			case "stop":
				return errors.New("The room closed.")
			case "chat":
				r.a.chatIn(showVs(m.Name), m.Text)
			case "lobby":
				if len(m.Lines) > 20 {
					m.Lines = m.Lines[:20]
				}
				for i := range m.Lines {
					m.Lines[i] = strings.ReplaceAll(cleanText(m.Lines[i]), "\n", " ")
				}
				r.say(m.Lines...)
			case "choose":
				if t != nil {
					t.stop()
					t = nil
				}
				if picks(r.mode) {
					if _, err := r.choose(p, h.Name, false, strings.ReplaceAll(cleanText(m.Why), "\n", " "), all); err != nil {
						return err
					}
				}
			case "play":
				if t != nil {
					t.stop()
				}
				if t, err = startTunnel(p, m.Role == "host"); err != nil {
					return errors.New("Close other copies of the game first.")
				}
				m.Mode = r.mode
				r.localPlay(m)
			}
		}
	}
}

// ranked (and random match, which has no rating) pairs strangers who have the exact same game. The public queue only
// ever shows a random id and a one-time key, never an address.
func (r *room) ranked() error {
	key, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return err
	}
	pub := hex.EncodeToString(key.PublicKey().Bytes())
	b, err := newBoard(r.a.board, r.mode+"-queue-"+r.a.fp)
	if err != nil {
		return err
	}
	t0 := time.Now()
	show := func() {
		if r.mode != "ranked" {
			r.say(titles[r.mode], "", fmt.Sprintf("Looking for another player...  %d:%02d", int(time.Since(t0).Minutes()), int(time.Since(t0).Seconds())%60), "", "ESC = stop looking")
			return
		}
		r.say("RANKED", "", fmt.Sprintf("%s   Rating %d   Wins %d   Losses %d", r.a.me.Name, r.a.me.Rating, r.a.me.Wins, r.a.me.Losses), "", fmt.Sprintf("Looking for an opponent...  %d:%02d", int(time.Since(t0).Minutes()), int(time.Since(t0).Seconds())%60), "", "ESC = stop looking")
	}
	show()
	ctx, cancel := context.WithCancel(r.ctx)
	defer cancel()
	up := make(chan struct{})
	in := b.listen(ctx, func() { close(up) })
	select {
	case <-up:
	case <-r.ctx.Done():
		return nil
	case <-time.After(20 * time.Second):
		return errors.New("Can't get online right now.\nCheck your internet and try again.")
	}
	seek := func() error { return b.post(ctx, note{Kind: "seek", SDP: pub}) }
	if err := seek(); err != nil {
		return err
	}
	last := time.Now()
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	asked, askedAt := "", time.Time{}
	var other, otherKey string
	host := false
	for other == "" {
		select {
		case <-r.ctx.Done():
			return nil
		case <-tick.C:
			show()
			if time.Since(last) > 30*time.Second {
				last = time.Now()
				if err := seek(); err != nil {
					return err
				}
			}
			if asked != "" && time.Since(askedAt) > 10*time.Second {
				asked = ""
			}
		case n, ok := <-in:
			if !ok {
				return nil
			}
			switch {
			case n.Kind == "seek" && asked == "":
				if b.me < n.From { // the lower id asks, so two people never ask each other
					asked, askedAt = n.From, time.Now()
					b.post(ctx, note{To: n.From, Kind: "pair", SDP: pub})
				} else if time.Since(last) > 5*time.Second {
					last = time.Now()
					seek()
				}
			case n.Kind == "pair" && n.To == b.me:
				b.post(ctx, note{To: n.From, Kind: "ok", SDP: pub})
				other, otherKey = n.From, n.SDP
			case n.Kind == "ok" && n.To == b.me && n.From == asked:
				other, otherKey, host = n.From, n.SDP, true
			}
		}
	}
	cancel()
	kb, err := hex.DecodeString(otherKey)
	if err != nil {
		return err
	}
	pk, err := ecdh.X25519().NewPublicKey(kb)
	if err != nil {
		return err
	}
	sec, err := key.ECDH(pk)
	if err != nil {
		return err
	}
	sum := sha256.Sum256(append(sec, "ranked"...))
	pb, err := newBoard(r.a.board, hex.EncodeToString(sum[:]))
	if err != nil {
		return err
	}
	r.say(titles[r.mode], "", "Found someone! Connecting...")
	var p *peer
	if host {
		c, stop := context.WithTimeout(r.ctx, 70*time.Second)
		defer stop()
		p, err = hostAccept(c, pb, r.a.stuns, pb.listen(c, nil), func(string) {})
		if p == nil && err == nil || errors.Is(err, context.DeadlineExceeded) {
			err = errNoRoute
		}
	} else {
		time.Sleep(time.Second)
		p, err = guestConnect(r.ctx, pb, r.a.stuns, func(string) {})
	}
	if err != nil {
		return err
	}
	defer p.kill()
	h, err := r.greet(p, r.mode)
	if err != nil {
		return err
	}
	if h.Mode != r.mode {
		return errors.New("Couldn't start that match. Try again.")
	}
	opp := &member{p: p, name: h.Name, rating: h.Rating}
	all := make(chan msg, 64)
	r.custom = !r.a.me.Plain && h.Custom
	if err := r.swapRosters(p, host); err != nil {
		return err
	}
	p.files = make(chan frame, 64)
	go pump(r.ctx, opp, all)
	defer func() {
		sendMsg(p, msg{T: "stop"})
		p.ctl.drain(300 * time.Millisecond)
	}()
	if ok, err := r.choose(p, h.Name, host, "", all); !ok {
		if err != nil || r.ctx.Err() != nil {
			return err
		}
		return errors.New(h.Name + " left before the fight.")
	}
	t, err := startTunnel(p, host)
	if err != nil {
		return errors.New("Close other copies of the game first.")
	}
	defer t.stop()
	rated := r.mode == "ranked"
	if rated {
		r.a.me.Pending, r.a.me.PendingVs = true, h.Rating
		r.a.saveProfile()
	}
	role := "guest"
	if host {
		role = "host"
	}
	vs := h.Name
	if rated {
		vs = fmt.Sprintf("%s %d", h.Name, h.Rating)
	}
	r.localPlay(msg{T: "play", N: 1, Mode: r.mode, Delay: frameDelay(p), Role: role, Vs: vs})
	mine, theirs := "", ""
	var limit <-chan time.Time
	for mine == "" || theirs == "" {
		select {
		case <-r.ctx.Done(): // left on purpose
			if rated {
				r.a.rate(false, h.Rating)
			}
			return nil
		case m := <-r.in:
			if m.T == "chat" {
				sendMsg(p, m)
			}
			if m.T == "result" {
				mine = m.R
				sendMsg(p, m)
				limit = time.After(15 * time.Second)
			}
		case m := <-all:
			if m.T == "chat" {
				r.a.chatIn(h.Name, m.Text)
			} else if m.T == "result" && theirs == "" {
				theirs = m.R
			} else if m.T == "stop" && theirs == "" {
				theirs = "quit"
			}
		case <-limit:
			theirs = "none"
		}
	}
	p.ctl.drain(time.Second)
	w := winner(mine, theirs)
	if r.mode == "botsq" {
		return errors.New(botNews(mine, theirs))
	}
	if !rated {
		return errors.New(map[int]string{1: "YOU WIN!", 2: h.Name + " won.", 0: noCount(mine, theirs)}[w])
	}
	switch w {
	case 1:
		d := r.a.rate(true, h.Rating)
		return fmt.Errorf("YOU WIN!\n\nRating %d  (%+d)", r.a.me.Rating, d)
	case 2:
		d := r.a.rate(false, h.Rating)
		return fmt.Errorf("You lost to %s.\n\nRating %d  (%+d)", h.Name, r.a.me.Rating, d)
	}
	r.a.me.Pending = false
	r.a.saveProfile()
	return errors.New("That match didn't count.\nYour rating stays the same.")
}

// waitSwap waits until the game reopened with the custom characters.
func (a *app) waitSwap(ctx context.Context, which string) {
	for i := 0; i < 600 && ctx.Err() == nil; i++ {
		a.mu.Lock()
		ok := a.dir == a.dirOf(which) && a.next == ""
		a.mu.Unlock()
		if ok {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
}
