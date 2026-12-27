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
	"sync/atomic"
	"time"
)

// A room is run by whoever made it. Everybody else only talks to the owner;
// king of the hill matches between two guests are relayed through the owner.

type msg struct {
	T      string // hello, deny, lobby, play, result, ready, stop
	V      string `json:",omitempty"`
	Name   string `json:",omitempty"`
	Fp     string `json:",omitempty"`
	Engine string `json:",omitempty"`
	Mode   string `json:",omitempty"`
	Rating int    `json:",omitempty"`
	Why    string `json:",omitempty"`
	N      int    `json:",omitempty"`
	Role   string `json:",omitempty"`
	Vs     string `json:",omitempty"`
	VsR    int    `json:",omitempty"`
	R      string `json:",omitempty"`
	Delay  int    `json:",omitempty"` // rollback input delay for this match
	Lines  []string
	Text   string `json:",omitempty"` // chat
	User   string `json:",omitempty"` // username; Name is the display name
	Pub    string `json:",omitempty"` // account key
	X      string `json:",omitempty"` // key for the friend topic
	Nonce  string `json:",omitempty"`
	Sig    string `json:",omitempty"`
	ID     string `json:",omitempty"` // chosen character
	Pal    int    `json:",omitempty"`
	Stage  string `json:",omitempty"`
	ID2    string `json:",omitempty"` // second fighter in 2v2
	Pal2   int    `json:",omitempty"`
	Duel   [2]pick
	Bots   [2]string // the computer's team
	Powers string    `json:",omitempty"` // the boss's powers, one digit each
	// 2v2 for up to four people (team.go)
	Names   [4]string
	Four    [4]string
	Pals    [4]int
	Bots4   [4]bool
	Seat    int `json:",omitempty"`
	private *member
}

type member struct {
	p      *peer // nil = the owner
	name   string
	rating int
	ready  bool
	streak int
	// King of the Hill, on the room owner's side:
	bridge atomic.Pointer[peer] // what this member sends goes straight to the one they fight
	mute   atomic.Bool          // not setting up a fight, so drop file traffic
	busy   bool                 // told to stop setting up; not ready for the next one yet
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
	favs   []*fighter        // what each of us played last: fetched ahead
	warm   bool              // a big download: a practice fight is on
	later  []msg             // from others in the room while we were picking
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
		case "ranked", "quick", "koth", "friend", "custom", "tag", "tagq", "bots", "botsq", "duo", "duoq", "boss", "bossq", "team", "join":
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
		case "ready", "result", "pick", "unpick", "side":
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
	case "ranked", "quick", "tagq", "botsq", "duoq", "bossq":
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
	return msg{T: "hello", V: version, Name: a.me.Name, Fp: a.fp, Engine: a.engine + a.scripts, Mode: mode, Rating: a.me.Rating}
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

var titles = map[string]string{"friend": "FRIEND MATCH", "koth": "KING OF THE HILL", "custom": "CUSTOM CHARACTERS", "ranked": "RANKED", "quick": "RANDOM MATCH", "tag": "TAG TEAM", "tagq": "TAG TEAM", "duo": "TAG TEAM VS BOTS", "duoq": "TAG TEAM VS BOTS", "bots": "2V2 VS BOTS", "botsq": "2V2 VS BOTS", "team": "2V2", "boss": "BOSS BATTLE", "bossq": "BOSS BATTLE"}

// coop modes put both players on one side against the computer.
func coop(mode string) bool {
	return strings.HasPrefix(mode, "bots") || strings.HasPrefix(mode, "duo") || strings.HasPrefix(mode, "boss")
}

// botNews is the result when both players fought the computer.
func botNews(mode, a, b string) string {
	boss := strings.HasPrefix(mode, "boss")
	if a == "win" && b == "win" {
		if boss {
			return "You two beat the boss!"
		}
		return "You two beat the bots!"
	}
	if a == "loss" && b == "loss" {
		if boss {
			return "The boss won. Try again!"
		}
		return "The bots won. Try again!"
	}
	return noCount(a, b)
}

// pump forwards a peer's lobby messages into ch, and "stop" when it's gone.
// bridged messages are passed on between two guests who are setting up a fight.
var bridged = map[string]bool{"pick": true, "unpick": true, "go": true, "loaded": true}

// skipTo throws away messages up to the given one.
func (r *room) skipTo(all <-chan msg, what string) {
	for {
		select {
		case m := <-all:
			if m.T == what {
				return
			}
		case <-r.ctx.Done():
			return
		}
	}
}

func pump(ctx context.Context, m *member, ch chan msg) {
	for {
		f, err := m.p.ctl.recv()
		var x msg
		if err == nil && strings.IndexByte("MRGHDEFZ", f.kind) >= 0 && m.p.files != nil {
			if q := m.bridge.Load(); q != nil {
				q.ctl.send(f.kind, f.data)
				continue
			} else if m.mute.Load() {
				continue
			}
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
		if q := m.bridge.Load(); q != nil && bridged[x.T] {
			x.Name = ""
			sendMsg(q, x)
		}
		if x.T == "choose" { // a new fight: whatever is left of the last one is old
			for len(m.p.files) > 0 {
				<-m.p.files
			}
		}
		if x.T == "cancel" && m.p.files != nil { // wakes a transfer
			select {
			case m.p.files <- frame{}:
			case <-m.p.dead:
			}
		}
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
	if r.mode == "team" {
		limit = 4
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
				joined <- &member{p: p, name: h.Name, rating: h.Rating}
			}()
		}
	}()
	left := func() { cnt.Lock(); inside--; cnt.Unlock() }
	if r.mode == "team" {
		return r.manageTeam(code, joined, left)
	}
	return r.manage(code, joined, left)
}

// manage is the room owner's brain: who plays whom, and who won.
func (r *room) manage(code string, joined <-chan *member, left func()) error {
	me := &member{name: r.a.me.Name, rating: r.a.me.Rating}
	line := []*member{me} // front two fight; the front one is the king
	all := make(chan msg, 64)
	n := int(time.Now().Unix() % 100000)
	var a, b *member
	var pair [2]*member // two guests setting up their fight
	loaded := map[*member]bool{}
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
			l = append(l, "ROOM CODE:  "+code, "COPY CODE  (C)", "")
		}
		if news != "" {
			l = append(l, news, "")
		}
		switch {
		case a != nil:
			l = append(l, "Fighting now:  "+a.name+"  VS  "+b.name)
		case pair[0] != nil:
			l = append(l, "Picking now:  "+pair[0].name+"  VS  "+pair[1].name)
		case len(line) < 2:
			l = append(l, "Waiting for someone to join...")
		default:
			l = append(l, "Press ENTER or START when you're ready.")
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
			if m == a || m == b || m == pair[0] || m == pair[1] {
				continue
			}
			if m.p == nil {
				r.say(l...)
			} else {
				sendMsg(m.p, msg{T: "lobby", Lines: l})
			}
		}
	}
	launch := func(x, y *member) {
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
	begin := func() {
		if a != nil || pair[0] != nil || len(line) < 2 {
			return
		}
		x, y := line[0], line[1]
		if !x.ready || !y.ready || x.busy || y.busy {
			return
		}
		if y.p == nil { // the owner always hosts their own fights
			x, y = y, x
		}
		if x.p != nil { // two guests: they pick and share through us
			pair, loaded = [2]*member{x, y}, map[*member]bool{}
			x.bridge.Store(y.p)
			y.bridge.Store(x.p)
			sendMsg(x.p, msg{T: "choose", Why: news, Role: "host", Vs: y.name})
			sendMsg(y.p, msg{T: "choose", Why: news, Role: "guest", Vs: x.name})
			return
		}
		koth := r.mode == "koth"
		if koth {
			pair = [2]*member{x, y}
			show() // the others see who is picking
			pair = [2]*member{}
			r.say(titles[r.mode], "", "You're up against "+y.name+"!", "Getting both rosters...")
			y.mute.Store(false)
			defer y.mute.Store(true)
		}
		if sendMsg(y.p, msg{T: "choose", Why: news, Role: "guest", Vs: x.name}) != nil {
			return
		}
		var err error
		ok := true
		if koth {
			err = r.swapRosters(y.p, true)
		}
		if err == nil {
			ok, err = r.choose(y.p, y.name, true, news, all)
		}
		if l := r.later; len(l) > 0 { // what the others said meanwhile
			r.later = nil
			go func() {
				for _, m := range l {
					select {
					case all <- m:
					case <-r.ctx.Done():
						return
					}
				}
			}()
		}
		if err != nil {
			if koth { // only this one leaves
				y.p.kill()
			} else {
				failed = err
			}
			return
		}
		if ok {
			launch(x, y)
		}
	}
	tries := 0
	finish := func() {
		if stop != nil {
			stop()
			stop = nil
		}
		w := winner(ra, rb)
		x, y := a, b
		a, b, deadline = nil, nil, nil
		if again(ra, rb) && tries < 2 {
			tries++
			launch(x, y)
			return
		}
		tries = 0
		news = noCount(ra, rb)
		if coop(r.mode) {
			news = botNews(r.mode, ra, rb)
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
	}
	show()
	for {
		select {
		case <-r.ctx.Done():
			return nil
		case m := <-joined:
			if r.mode != "koth" {
				r.say(titles[r.mode], "", m.name+" joined!", "Getting both rosters...")
				if err := r.swapRosters(m.p, true); err != nil {
					m.p.kill()
					return err
				}
			}
			m.mute.Store(r.mode == "koth")
			m.p.files = make(chan frame, 64)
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
				if q == pair[0] || q == pair[1] { // the other one stops setting up
					o := pair[0]
					if o == q {
						o = pair[1]
					}
					pair[0].bridge.Store(nil)
					pair[1].bridge.Store(nil)
					pair = [2]*member{}
					o.busy = true
					sendMsg(o.p, msg{T: "cancel"})
				}
				if q == a && ra == "" {
					ra = "quit"
				}
				if q == b && rb == "" {
					rb = "quit"
				}
			} else if m.T == "free" {
				m.private.busy = false
			} else if m.T == "loaded" {
				if m.private == pair[0] || m.private == pair[1] {
					loaded[m.private] = true
				}
				if len(loaded) == 2 {
					x, y := pair[0], pair[1]
					x.bridge.Store(nil)
					y.bridge.Store(nil)
					pair, loaded = [2]*member{}, map[*member]bool{}
					launch(x, y)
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

// again: the fight stopped by itself in its first seconds, so it is simply
// started once more with the same picks.
func again(a, b string) bool {
	return (a == "again" || b == "again") && a != "quit" && b != "quit" && winner(a, b) == 0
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
	if m.Mode == "koth" || m.Mode == "ranked" || m.Mode == "quick" || coop(m.Mode) || m.Mode == "tagq" {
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
	r.a.set("play", r.with(map[string]string{"name1": p1, "name2": p2, "role": role, "n": fmt.Sprint(m.N), "vs": showVs(m.Vs), "single": single, "kind": m.Mode, "delay": fmt.Sprint(max(0, min(6, m.Delay)))}))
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
	if r.mode != "koth" { // there it happens before every fight
		if err := r.swapRosters(p, false); err != nil {
			return err
		}
	}
	p.files = make(chan frame, 64)

	owner := &member{p: p, name: h.Name, rating: h.Rating}
	all := make(chan msg, 64)
	go pump(r.ctx, owner, all)
	if r.mode == "team" {
		return r.joinTeam(p, h.Name, all)
	}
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
				why := strings.ReplaceAll(cleanText(m.Why), "\n", " ")
				if r.mode != "koth" {
					if _, err := r.choose(p, h.Name, false, why, all); err != nil {
						return err
					}
					continue
				}
				host := m.Role == "host"
				r.say(titles[r.mode], "", "You're up against "+showVs(m.Vs)+"!", "Getting both rosters...")
				err := r.swapRosters(p, host)
				if err == nil {
					_, err = r.choose(p, showVs(m.Vs), host, why, all)
				} else if errors.Is(err, errCancelled) {
					r.skipTo(all, "cancel")
				}
				if errors.Is(err, errCancelled) {
					r.say(titles[r.mode], "", "They left. Waiting for the next fight...")
					sendMsg(p, msg{T: "free"})
				} else if err != nil {
					return err
				}
			case "cancel": // they left right after we were done loading
				sendMsg(p, msg{T: "free"})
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
	mine, theirs := "", ""
	for n := 1; n <= 3; n++ {
		t, err := startTunnel(p, host)
		if err != nil {
			return errors.New("Close other copies of the game first.")
		}
		defer t.stop()
		r.localPlay(msg{T: "play", N: n, Mode: r.mode, Delay: frameDelay(p), Role: role, Vs: vs})
		mine, theirs = "", ""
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
		t.stop()
		if !again(mine, theirs) {
			break
		}
	}
	p.ctl.drain(time.Second)
	w := winner(mine, theirs)
	if coop(r.mode) {
		return errors.New(botNews(r.mode, mine, theirs))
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
