package main

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"strings"
	"time"
)

// 2v2 for two to four people. Everybody talks to the room's owner, who is
// player 1. Empty places are filled by bots. Places are numbered like the
// engine's players: 1 and 3 are team 1, 2 and 4 are team 2.

type seating [4]*member // nil is a bot

func (s *seating) find(m *member) int {
	for i, x := range s {
		if x == m {
			return i
		}
	}
	return -1
}

func (s *seating) add(m *member) {
	for _, i := range []int{1, 2, 3} { // the third person joins player 1
		if s[i] == nil {
			s[i] = m
			return
		}
	}
}

func (s *seating) remove(m *member) {
	if i := s.find(m); i >= 0 {
		s[i] = nil
	}
}

// next gives m another teammate: everybody else in turn, and a bot if there
// is a free place.
func (s *seating) next(m *member, line []*member) {
	var may []*member
	for _, x := range line {
		if x != m {
			may = append(may, x)
		}
	}
	if len(line) < 4 {
		may = append(may, nil)
	}
	at := s.find(m)
	if at < 0 || len(may) < 2 {
		return
	}
	mate := at ^ 2
	for i, x := range may {
		if x == s[mate] {
			want := may[(i+1)%len(may)]
			to := s.find(want) // for a bot: any free place
			s[mate], s[to] = s[to], s[mate]
			break
		}
	}
	// the owner is always player 1
	switch s.find(line[0]) {
	case 1:
		s[0], s[1], s[2], s[3] = s[1], s[0], s[3], s[2]
	case 2:
		s[0], s[2] = s[2], s[0]
	case 3:
		s[0], s[1], s[2], s[3] = s[3], s[2], s[1], s[0]
	}
}

func (s *seating) name(i int) string {
	if s[i] == nil {
		return "BOT"
	}
	return showVs(s[i].name)
}

func (r *room) manageTeam(code string, joined <-chan *member, left func()) error {
	me := &member{name: r.a.me.Name}
	line := []*member{me}
	seats := seating{me}
	all := make(chan msg, 64)
	news, n := "", int(time.Now().Unix()%100000)
	const lobby, picking, loading, fighting = 0, 1, 2, 3
	phase := lobby
	var playing seating
	lists := map[*member][]*fighter{}
	picked := map[*member]*pick{}
	results := map[*member]string{}
	loaded := make(chan error, 1)
	ready := map[*member]bool{} // everybody has all the characters
	var play msg
	var q *quad
	var deadline <-chan time.Time
	tries := 0
	stopLoad := context.CancelFunc(func() {})
	defer func() {
		stopLoad()
		if q != nil {
			q.stop()
		}
		for _, m := range line {
			if m.p != nil {
				sendMsg(m.p, msg{T: "stop"})
				m.p.ctl.drain(500 * time.Millisecond)
				m.p.kill()
			}
		}
	}()
	waiting := func() string {
		var l []string
		for _, m := range playing {
			if m != nil && picked[m] == nil {
				l = append(l, showVs(m.name))
			}
		}
		if len(l) == 0 {
			return ""
		}
		return "Still picking: " + strings.Join(l, ", ")
	}
	show := func() {
		if phase == picking {
			m := teamPick(r.a.me.Name, true)
			m["news"] = waiting()
			if x := picked[me]; x != nil {
				m["mine"] = x.ID
			}
			r.a.set("pick", m)
			return
		}
		for _, m := range line {
			if phase != lobby && playing.find(m) >= 0 {
				continue
			}
			l := []string{titles["team"], "", "ROOM CODE:  " + code, "COPY CODE  (C)", ""}
			if news != "" {
				l = append(l, news, "")
			}
			l = append(l, "TEAM 1:   "+seats.name(0)+"  +  "+seats.name(2), "TEAM 2:   "+seats.name(1)+"  +  "+seats.name(3), "")
			switch {
			case phase != lobby:
				l = append(l, "They are fighting. You're in the next one!")
			case len(line) < 2:
				l = append(l, "Waiting for friends to join...")
			default:
				l = append(l, "CHANGE MY TEAMMATE  (TAB)")
				if m == me {
					l = append(l, "Press ENTER or START to start the fight")
				} else {
					l = append(l, "Waiting for "+showVs(me.name)+" to start...")
				}
			}
			l = append(l, "ESC = leave")
			if m.p == nil {
				r.say(l...)
			} else {
				sendMsg(m.p, msg{T: "lobby", Lines: l})
			}
		}
	}
	inFight := func() (l []*member) {
		for _, m := range playing {
			if m != nil {
				l = append(l, m)
			}
		}
		return l
	}
	abort := func(why string) { // back to the lobby, before the fight began
		stopLoad()
		for _, m := range inFight() {
			if m.p != nil {
				m.busy = true
				m.mute.Store(true)
				sendMsg(m.p, msg{T: "cancel"})
			}
		}
		phase, news = lobby, why
	}
	begin := func() {
		if phase != lobby || len(line) < 2 {
			return
		}
		for _, m := range line {
			if m.busy {
				return
			}
		}
		phase, news, playing = picking, "", seats
		clear(picked)
		// player 1 may use what anybody here has
		var union []*fighter
		at := map[string]*fighter{}
		for _, m := range line {
			for _, f := range lists[m] {
				if at[f.ID] == nil {
					at[f.ID] = f
					union = append(union, f)
				} else if f.who != "them" && at[f.ID].who == "them" {
					at[f.ID].who = "both"
				}
			}
		}
		r.roster = union
		r.a.showRoster(union)
		for _, m := range inFight() {
			if m.p != nil {
				sendMsg(m.p, msg{T: "choose"})
			}
		}
	}
	load := func() {
		phase = loading
		clear(ready)
		by := map[string]*fighter{}
		for _, f := range r.roster {
			by[f.ID] = f
		}
		var four [4]*fighter
		var may []*fighter
		play = msg{T: "play", Mode: "team", Stage: cleanStage(picked[me].Stage), Pals: [4]int{1, 2, 3, 4}}
		for i, m := range playing {
			play.Names[i] = playing.name(i)
			if m != nil {
				four[i] = by[picked[m].ID]
				may = append(may, four[i])
				play.Pals[i] = picked[m].Pal
			}
		}
		for i := range four { // bots use what somebody picked, so nothing more is sent
			if four[i] == nil {
				four[i] = may[rand.IntN(len(may))]
				play.Bots4[i] = true
			}
		}
		r.teamDuel(play, four, 1)
		seen := map[*fighter]bool{}
		var each []*fighter
		for _, f := range four {
			if !seen[f] {
				seen[f] = true
				each = append(each, f)
			}
		}
		people := inFight()
		mine := map[*member]*fighter{}
		for i, m := range playing {
			if m != nil {
				mine[m] = four[i]
			}
		}
		ctx, cancel := context.WithCancel(r.ctx)
		stopLoad = cancel
		loaded = make(chan error, 1)
		out := loaded
		r.a.showRoster(each)
		go func() { out <- r.loadTeam(ctx, people, mine, four, each) }()
	}
	launch := func() {
		phase, deadline = fighting, nil
		n++
		play.N = n
		clear(results)
		guests := map[int]*peer{}
		for i, m := range playing {
			if m == nil || m.p == nil {
				continue
			}
			guests[i+1] = m.p
			x := play
			x.Seat = i + 1
			sendMsg(m.p, x)
		}
		q = ownQuad(r.ctx, guests, portTCP)
		r.playTeam(play, 1)
	}
	show()
	for {
		var m msg
		select {
		case <-r.ctx.Done():
			return nil
		case x := <-joined:
			if phase == lobby {
				r.say(titles["team"], "", x.name+" joined!", "Getting their characters...")
			}
			if err := r.swapRosters(x.p, true); err != nil {
				x.p.kill()
				left()
				break
			}
			lists[x] = r.roster
			x.p.files = make(chan frame, 64)
			line = append(line, x)
			seats.add(x)
			news = x.name + " joined."
			go pump(r.ctx, x, all)
		case m = <-r.in:
			m.private = me
			if m.T == "chat" {
				tellAll(line, me, m.Text)
				continue
			}
		case m = <-all:
			if m.T == "chat" {
				r.a.chatIn(m.private.name, m.Text)
				tellAll(line, m.private, m.Text)
				continue
			}
		case err := <-loaded:
			if phase != loading {
				continue
			}
			if err != nil {
				abort("The characters couldn't be sent. Try again.")
			} else {
				ready[me] = true
			}
		case <-deadline:
			for _, x := range inFight() {
				if results[x] == "" {
					results[x] = "none"
				}
			}
		}
		who := m.private
		quiet := false
		switch m.T {
		case "side":
			if phase == lobby {
				seats.next(who, line)
				news = ""
			}
		case "ready":
			if who == me {
				begin()
			}
			quiet = phase == fighting || phase == loading
		case "pick", "unpick":
			if phase != picking || playing.find(who) < 0 {
				quiet = true
				break
			}
			delete(picked, who)
			if m.T == "pick" && m.Pal >= 1 && m.Pal <= 12 && len(m.Stage) <= 200 {
				list := lists[who]
				if who == me {
					list = r.roster
				}
				for _, f := range list {
					if f.ID == m.ID {
						picked[who] = &pick{ID: m.ID, Pal: m.Pal, Stage: m.Stage}
					}
				}
			}
			if waiting() == "" {
				load()
				quiet = true
			}
		case "loaded":
			ready[who] = true
			quiet = true
		case "free":
			for len(who.p.files) > 0 {
				<-who.p.files
			}
			who.mute.Store(false)
			who.busy = false
		case "result":
			quiet = true
			if phase == fighting && m.N == n && results[who] == "" {
				results[who] = m.R
			}
		case "stop":
			var keep []*member
			for _, x := range line {
				if x != who {
					keep = append(keep, x)
				}
			}
			line = keep
			left()
			seats.remove(who)
			delete(lists, who)
			if phase != lobby && playing.find(who) >= 0 {
				if phase == fighting { // a bot takes over
					results[who] = "quit"
				} else {
					playing.remove(who)
					abort(who.name + " left.")
				}
			} else {
				news = who.name + " left."
			}
		}
		if phase == loading {
			quiet = true
			go4 := true
			for _, x := range inFight() {
				go4 = go4 && ready[x]
			}
			if go4 {
				tries = 0
				launch()
			}
		}
		if phase == fighting {
			got := 0
			for _, x := range inFight() {
				if results[x] != "" {
					got++
				}
			}
			mine := results[me]
			if mine != "" && deadline == nil {
				deadline = time.After(12 * time.Second)
			}
			if got == len(inFight()) && mine != "" {
				q.stop()
				q, deadline = nil, nil
				if mine == "again" && tries < 2 {
					tries++
					launch()
					continue
				}
				phase, quiet = lobby, false
				switch mine {
				case "win":
					news = play.Names[0] + " and " + play.Names[2] + " won!"
				case "loss":
					news = play.Names[1] + " and " + play.Names[3] + " won!"
				default:
					news = noCount(mine, mine)
				}
			}
		}
		if !quiet {
			show()
		}
	}
}

// loadTeam collects everybody's character, then gives all of them to everybody.
func (r *room) loadTeam(ctx context.Context, people []*member, mine map[*member]*fighter, four [4]*fighter, each []*fighter) error {
	wake := context.AfterFunc(ctx, func() { // stops a transfer that is under way
		for _, m := range people {
			if m.p != nil {
				select {
				case m.p.files <- frame{}:
				case <-time.After(time.Second):
				}
			}
		}
	})
	defer wake()
	tell := func(pct, line string, _ bool) {
		r.a.set("loading", r.with(map[string]string{"pct": pct, "warm": "0"}), line)
	}
	tell("0", "Loading fighters...", false)
	for _, m := range people {
		if m.p == nil {
			continue
		}
		sendMsg(m.p, msg{T: "send"})
		if err := r.trade(m.p, tell, mine[m]); err != nil {
			return err
		}
	}
	duel := maps4(four)
	errs := make(chan error, len(people))
	for _, m := range people {
		go func() {
			if m.p == nil {
				errs <- nil
				return
			}
			sendMsg(m.p, msg{T: "load", Four: duel, N: len(each)})
			for _, f := range each {
				list := manifest{}
				for _, x := range f.files {
					list[strings.ToLower(x.P)] = x.entry
				}
				m.p.ctl.send('M', pack(list))
				m.p.ctl.send('R', pack([]*fighter{{ID: f.ID, Name: f.Name, Icon: f.Icon}}))
			}
			errs <- r.trade(m.p, nil, each...)
		}()
	}
	var bad error
	for range people {
		if err := <-errs; err != nil {
			bad = err
		}
	}
	if bad != nil || ctx.Err() != nil {
		return errors.Join(bad, ctx.Err())
	}
	if err := r.installTeam(four); err != nil {
		return err
	}
	r.a.set("loading", r.with(map[string]string{"pct": "100", "warm": "0"}), "Waiting for the others")
	return nil
}

func maps4(l [4]*fighter) (o [4]string) {
	for i, f := range l {
		o[i] = f.ID
	}
	return o
}

func (r *room) installTeam(four [4]*fighter) error {
	for i, f := range four {
		def, err := r.a.install(f, r.src)
		if err != nil {
			return err
		}
		r.duel[fmt.Sprintf("char%d", i+1)] = def
		if f.who == "them" && r.a.me.Keep && r.a.keepFighter(f, r.fullSrc) == nil {
			f.who = "both"
		}
	}
	return nil
}

// teamDuel is what the game is told about the fight.
func (r *room) teamDuel(m msg, four [4]*fighter, seat int) {
	r.duel = map[string]string{"kind": "team", "title": titles["team"], "stage": cleanStage(m.Stage), "me": fmt.Sprint(2 - seat%2)}
	for i, f := range four {
		r.duel[fmt.Sprintf("id%d", i+1)] = f.ID
	}
	r.teamNames(m)
}

func (r *room) teamNames(m msg) {
	bots := ""
	for i := range m.Names {
		name := showVs(cleanText(m.Names[i]))
		if m.Bots4[i] {
			name = "BOT"
		}
		r.duel[fmt.Sprintf("p%d", i+1)] = name
		r.duel[fmt.Sprintf("pal%d", i+1)] = fmt.Sprint(max(1, min(12, m.Pals[i])))
		bots += yes(m.Bots4[i])
	}
	r.duel["bots"] = bots
	r.duel["name1"] = r.duel["p1"] + " & " + r.duel["p3"]
	r.duel["name2"] = r.duel["p2"] + " & " + r.duel["p4"]
}

func (r *room) playTeam(m msg, seat int) {
	r.teamNames(m)
	role := "guest"
	if seat == 1 {
		role = "host"
	}
	r.duel["me"] = fmt.Sprint(2 - seat%2)
	r.a.set("play", r.with(map[string]string{"role": role, "n": fmt.Sprint(m.N), "single": "1", "seat": fmt.Sprint(seat), "vs": "everybody"}))
}

func teamPick(name string, owner bool) map[string]string {
	me := "2"
	if owner {
		me = "1"
	}
	return map[string]string{"me": me, "vs": "The others", "myname": showVs(name), "title": titles["team"], "news": "", "limit": "60", "mine": "", "theirs": "", "need": "1", "kind": "team"}
}

// joinTeam is everybody else's side.
func (r *room) joinTeam(p *peer, owner string, all chan msg) error {
	defer context.AfterFunc(r.ctx, p.kill)()
	var q *quad
	defer func() {
		if q != nil {
			q.stop()
		}
	}()
	list := r.roster
	mine := ""
	cancelled := func() { // they stopped while we were loading
		sendMsg(p, msg{T: "free"})
	}
	for {
		var m msg
		select {
		case <-r.ctx.Done():
			return nil
		case m = <-r.in:
			switch m.T {
			case "result":
				if q != nil {
					q.stop()
					q = nil
				}
			case "pick", "unpick":
				mine = m.ID
				r.a.played(mine)
			}
			sendMsg(p, m)
			if m.T == "pick" || m.T == "unpick" {
				kv := teamPick(r.a.me.Name, false)
				kv["mine"] = mine
				if mine != "" {
					kv["news"] = "Waiting for the others..."
				}
				r.a.set("pick", kv)
			}
			continue
		case m = <-all:
		}
		switch m.T {
		case "stop":
			return errors.New("The room closed.")
		case "chat":
			r.a.chatIn(showVs(m.Name), m.Text)
		case "lobby":
			m.Lines = m.Lines[:min(20, len(m.Lines))]
			for i := range m.Lines {
				m.Lines[i] = strings.ReplaceAll(cleanText(m.Lines[i]), "\n", " ")
			}
			r.say(m.Lines...)
		case "choose":
			mine = ""
			r.roster = list
			r.a.showRoster(list)
			r.a.set("pick", teamPick(r.a.me.Name, false))
		case "cancel":
			cancelled()
		case "send": // our character goes to player 1
			var f *fighter
			for _, x := range list {
				if x.ID == mine {
					f = x
				}
			}
			if f == nil {
				return errors.New("Something went wrong. Join again.")
			}
			r.a.set("loading", map[string]string{"pct": "0", "warm": "0", "kind": "team", "id1": f.ID}, "Loading fighters...")
			if err := r.trade(p, nil, f); errors.Is(err, errCancelled) {
				r.skipTo(all, "cancel")
				cancelled()
			} else if err != nil {
				return err
			}
		case "load":
			err := r.takeTeam(p, m, list)
			if errors.Is(err, errCancelled) {
				r.skipTo(all, "cancel")
				cancelled()
			} else if err != nil {
				return err
			} else {
				r.a.set("loading", r.with(map[string]string{"pct": "100", "warm": "0"}), "Waiting for the others")
				sendMsg(p, msg{T: "loaded"})
			}
		case "play":
			if m.Seat < 2 || m.Seat > 4 || r.duel == nil {
				continue
			}
			if q != nil {
				q.stop()
			}
			var err error
			if q, err = joinQuad(r.ctx, p, portTCP); err != nil {
				return errors.New("Close other copies of the game first.")
			}
			r.duel["stage"] = cleanStage(m.Stage)
			r.playTeam(m, m.Seat)
		}
	}
}

// takeTeam learns which four characters fight and gets the missing ones.
func (r *room) takeTeam(p *peer, m msg, list []*fighter) error {
	by := map[string]*fighter{}
	for _, f := range list {
		by[f.ID] = f
	}
	if m.N < 1 || m.N > 4 {
		return errors.New("Couldn't read your friend's characters.")
	}
	var each []*fighter
	for i := 0; i < m.N; i++ {
		f, err := r.readCard(p)
		if err != nil {
			return err
		}
		if have := by[f.ID]; have != nil {
			f = have
		}
		by[f.ID] = f
		each = append(each, f)
	}
	var four [4]*fighter
	for i, id := range m.Four {
		if four[i] = by[id]; four[i] == nil {
			return errors.New("Couldn't read your friend's characters.")
		}
	}
	r.a.showRoster(each)
	r.teamDuel(msg{Names: [4]string{"", "", "", ""}}, four, 2)
	delete(r.duel, "name1")
	delete(r.duel, "name2")
	err := r.trade(p, func(pct, line string, _ bool) {
		r.a.set("loading", r.with(map[string]string{"pct": pct, "warm": "0"}), line)
	}, each...)
	if err != nil {
		return err
	}
	return r.installTeam(four)
}

// readCard reads one character that somebody else picked. Its number is worked
// out from its files, never taken on trust.
func (r *room) readCard(p *peer) (*fighter, error) {
	bad := errors.New("Couldn't read your friend's characters.")
	f, err := p.nextFile()
	if err != nil {
		return nil, err
	}
	var files manifest
	if f.kind != 'M' || unpack(f.data, &files) != nil {
		return nil, bad
	}
	if err := files.check(); err != nil {
		return nil, err
	}
	if f, err = p.nextFile(); err != nil {
		return nil, err
	}
	var cards []*fighter
	if f.kind != 'R' || unpack(f.data, &cards) != nil || len(cards) != 1 || cards[0] == nil {
		return nil, bad
	}
	units, digest := r.a.customUnits(files)
	for _, x := range r.a.fighters(units, digest, nil) {
		if x.ID != cards[0].ID {
			continue
		}
		if x.Name = fighterName(cards[0].Name); x.Name == "" {
			x.Name = "???"
		}
		if n := len(cards[0].Icon); n <= 2*maxIcon+2048 && n > 512 {
			x.Icon = cards[0].Icon
		}
		x.who = "them"
		return x, nil
	}
	return nil, bad
}
