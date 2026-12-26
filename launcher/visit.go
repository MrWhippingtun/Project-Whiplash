package main

import (
	"context"
	"errors"
	"strings"
	"time"
)

// Looking at a friend's characters. The visit note carries a one-time room
// code; the friend's game, if it is open, connects by itself and shows what is
// in its chars folder. Only friends who added each other can do this.

func (r *room) visit(key string) error {
	me := r.a.account()
	var f friend
	if me != nil {
		r.a.friends(me, func(l map[string]*friend) {
			if x := l[key]; x != nil {
				f = *x
			}
		})
	}
	if !f.mutual() {
		return errors.New("You can only do that with a friend.")
	}
	name := noTags(f.Name)
	r.say(name, "", "Opening "+name+"'s characters...", "", "ESC = back")
	code := newCode()
	b, err := newBoard(r.a.board, code)
	if err != nil {
		return err
	}
	ctx, stop := context.WithTimeout(r.ctx, 40*time.Second)
	defer stop()
	up := make(chan struct{})
	notes := b.listen(ctx, func() { close(up) })
	select {
	case <-up:
	case <-ctx.Done():
		return errors.New("Can't get online right now.\nCheck your internet and try again.")
	}
	if err := r.a.tell(ctx, me, f.X, "look", code); err != nil {
		return err
	}
	p, err := hostAccept(ctx, b, r.a.stuns, notes, func(string) {})
	if r.ctx.Err() != nil {
		return nil
	}
	if p == nil || errors.Is(err, context.DeadlineExceeded) {
		return errors.New(name + " isn't answering.\nTheir game has to be open for this.")
	}
	if err != nil {
		return err
	}
	defer p.kill()
	if _, err := r.greet(p, "look"); err != nil {
		return err
	}
	r.custom = true
	if err := r.swapRosters(p, true); err != nil {
		return err
	}
	var theirs []*fighter
	for _, x := range r.roster {
		if x.who == "them" || x.who == "both" {
			theirs = append(theirs, x)
		}
	}
	if len(theirs) == 0 {
		return errors.New(name + " hasn't added any characters yet.")
	}
	r.a.showRoster(theirs)
	show := func(note string) {
		r.a.set("view", map[string]string{"vs": name, "news": note, "pct": ""})
	}
	show("Pick one to save it in your game.")
	for {
		select {
		case <-r.ctx.Done():
			sendMsg(p, msg{T: "stop"})
			p.ctl.drain(300 * time.Millisecond)
			return nil
		case <-p.dead:
			return errors.New(name + " closed the game.")
		case m := <-r.in:
			for _, x := range theirs {
				if m.T != "pick" || x.ID != m.ID {
					continue
				}
				if x.who == "both" {
					show("You already have " + x.Name + ".")
					continue
				}
				if err := sendMsg(p, msg{T: "get", ID: x.ID}); err != nil {
					return err
				}
				if err := r.trade(p, func(pct, line string, _ bool) {
					r.a.set("view", map[string]string{"vs": name, "news": line, "pct": pct})
				}, x); err != nil {
					return err
				}
				if err := r.a.keepFighter(x, r.src); err != nil {
					show("Couldn't save " + x.Name + ".")
					continue
				}
				x.who = "both"
				r.a.showRoster(theirs)
				show(x.Name + " is saved. Find it in PLAY OFFLINE.")
			}
		}
	}
}

// visited answers a friend who wants to look at our characters.
func (a *app) visited(code string) {
	if !a.visiting.CompareAndSwap(false, true) {
		return
	}
	defer a.visiting.Store(false)
	c, err := cleanCode(code)
	if err != nil {
		return
	}
	b, err := newBoard(a.board, c)
	if err != nil {
		return
	}
	ctx, stop := context.WithTimeout(context.Background(), 10*time.Minute)
	defer stop()
	p, err := guestConnect(ctx, b, a.stuns, func(string) {})
	if err != nil {
		return
	}
	defer p.kill()
	r := &room{a: a, mode: "look", custom: true, ctx: ctx, cancel: stop, in: make(chan msg, 1)}
	if h, err := r.greet(p, ""); err != nil || h.Mode != "look" || r.swapRosters(p, false) != nil {
		return
	}
	go func() {
		<-ctx.Done()
		p.kill()
	}()
	for {
		m, err := readMsg(p)
		if err != nil || m.T != "get" {
			return
		}
		for _, x := range r.roster {
			if x.ID == m.ID && (x.who == "me" || x.who == "both") {
				if r.trade(p, nil, x) != nil {
					return
				}
			}
		}
	}
}

func (a *app) wantsLook(n note, f *friend, t int64) bool {
	return n.Kind == "look" && f.mutual() && time.Now().Unix()-t < 45 && strings.TrimSpace(n.SDP) != ""
}
