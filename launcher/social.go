package main

// The account and friends commands from the in-game menus (social.lua).

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"
)

//go:embed social.lua
var socialMod string

var signingIn atomic.Bool

// showSocial writes save/online/social.txt for the game.
func (a *app) showSocial(note string) {
	var b strings.Builder
	c := a.account()
	if c != nil {
		b.WriteString("account=" + a.dispName(c) + "\nuser=" + c.Name + "\nid=" + c.display() + "\npub=" + c.pub() + "\n")
		if a.isOwner() {
			b.WriteString("owner=1\n")
		}
		var l []string
		a.friends(c, func(m map[string]*friend) { l = friendLines(m, time.Now().Unix()) })
		for _, x := range l {
			b.WriteString("friend=" + noTags(x) + "\n")
		}
	}
	fmt.Fprintf(&b, "boss=%d\n", a.me.Boss)
	if a.me.Keep {
		b.WriteString("keep=1\n")
	}
	if note != "" {
		b.WriteString("note=" + noTags(note) + "\n")
	}
	b.WriteString("end\n")
	a.mu.Lock()
	defer a.mu.Unlock()
	f := filepath.Join(a.dir, "save", "online", "social.txt")
	if os.WriteFile(f+".tmp", []byte(b.String()), 0o644) != nil {
		return
	}
	for i := 0; i < 40 && os.Rename(f+".tmp", f) != nil; i++ {
		time.Sleep(5 * time.Millisecond)
	}
}

// social handles a command if it is one of ours, or if it asks to go online
// without being allowed to. It reports whether the command is dealt with.
func (a *app) social(cmd string) bool {
	w := strings.Fields(cmd)
	online := false
	switch w[0] {
	case "ranked", "quick", "koth", "custom", "tag", "tagq", "bots", "botsq", "duo", "duoq", "boss", "bossq", "team", "join":
		online = true
	case "friend":
		online = len(w) == 1
	case "acct", "friends", "publish", "keep", "full", "fight", "key", "copy", "bosswin", "pad":
	default:
		return false
	}
	if online {
		c := a.account()
		why := []string{}
		if c == nil {
			why = []string{"Sign in first to play online.", "", "Choose ACCOUNT on the main menu."}
		} else if !a.isOwner() && !a.filesGood() {
			why = []string{tamperText}
		} else if !a.hasFighter() {
			why = []string{"You need a character first.", "", "Put a character's folder into the chars folder,", "or get one from MODS on the main menu.", "Then try again."}
		}
		if len(why) > 0 {
			a.set("over", nil, why...)
			return true
		}
		go a.announce(context.Background(), c)
		return false
	}
	arg := func(i int) string {
		if i < len(w) {
			return w[i]
		}
		return ""
	}
	if w[0] == "bosswin" {
		a.me.Boss++
		a.saveProfile()
		a.showSocial("")
		return true
	}
	if w[0] == "copy" { // the button under a room code
		if c, err := cleanCode(arg(1)); err == nil {
			go copyText(c)
		}
		return true
	}
	switch w[0] + " " + arg(1) {
	case "acct show":
		a.showSocial("")
	case "acct login":
		if !signingIn.CompareAndSwap(false, true) {
			break // the window is already open
		}
		go func() {
			defer signingIn.Store(false)
			warned := ""
			ok := askLogin(func(u, p string) error {
				c, err := signIn(strings.TrimSpace(u), p)
				if err != nil {
					return err
				}
				// Only cards from the last 12 hours are known, so this can warn, not forbid.
				if warned != c.pub() {
					l, _ := a.lookup(context.Background(), c.Name)
					taken := len(l) > 0
					for _, k := range l {
						taken = taken && k.Pub != c.pub()
					}
					if taken {
						warned = c.pub()
						return errors.New("That username is taken, or the password is wrong. Change it, or press the button again to use it anyway.")
					}
				}
				if old := a.account(); old == nil || old.pub() != c.pub() {
					a.me.Disp = ""
				}
				err = a.useAccount(c)
				a.saveProfile()
				a.relisten()
				return err
			})
			if ok {
				a.showSocial("Signed in.")
			} else {
				a.showSocial("Not signed in.")
			}
		}()
	case "acct name":
		c := a.account()
		if c == nil {
			a.showSocial("Sign in first.")
		} else if s := checkName(arg(2)); s != "" {
			a.showSocial(s)
		} else {
			a.me.Disp = arg(2)
			a.me.Name = a.shown(c)
			a.saveProfile()
			a.showSocial("Other players now see you as " + a.me.Disp + ".")
		}
	case "key up", "key down", "key left", "key right", "key a", "key b", "key c", "key x", "key y", "key z", "key start", "key w", "key d":
		if len(arg(2)) < 1 || len(arg(2)) > 20 {
			break
		}
		if a.me.Keys == nil {
			a.me.Keys = map[string]string{}
		}
		a.me.Keys[arg(1)] = arg(2)
		a.saveProfile()
	case "pad at":
		a.pad.Store(int32(atoi(arg(2))))
	case "pad relay":
		a.relay.Store(arg(2) == "on")
	case "fight on", "fight off":
		a.inFight.Store(arg(1) == "on")
	case "full on", "full off": // F5
		a.me.Full = arg(1)
		a.saveProfile()
	case "keep on", "keep off": // the setting that saves friends' characters
		a.me.Keep = arg(1) == "on"
		a.saveProfile()
		a.showSocial("")
	case "acct logout":
		a.endRoom()
		a.useAccount(nil)
		a.relisten()
		a.showSocial("Signed out.")
	case "publish ":
		if err := a.publish(); err != nil {
			a.showSocial(err.Error())
		} else {
			a.showSocial("Update published: whiplash.sig written.")
		}
	default:
		if c := a.account(); c != nil {
			go a.friendCommand(c, arg(1), arg(2))
		} else {
			a.showSocial("Sign in first.")
		}
	}
	return true
}

// friendCommand: "friends open|poll", "friend add|remove|block|invite|join KEY".
// "friend add" alone adds whoever was played last.
func (a *app) friendCommand(me *account, what, key string) {
	ctx := context.Background()
	now := time.Now().Unix()
	if what == "name" {
		a.showSocial("Looking for " + cleanName(key) + "...")
		a.showSocial(a.addByName(ctx, me, key))
		return
	}
	var x, user, code, note string
	a.friends(me, func(l map[string]*friend) {
		if key == "" && what == "add" {
			for k, f := range l {
				if key == "" || f.Met > l[key].Met {
					key = k
				}
			}
		}
		f := l[key]
		if f == nil {
			return
		}
		x, user = f.X, f.User
		switch what {
		case "add":
			f.Out, f.Blocked, f.Asked, f.Changed = true, false, now, now-1
			note = "Friend request sent."
			if f.In {
				note = "You are now friends!"
			}
		case "remove":
			f.Out, f.In, f.Blocked, f.Invite, f.Changed = false, false, false, "", now
			note = "Removed."
		case "block":
			f.Out, f.In, f.Blocked, f.Invite, f.Changed = false, false, true, "", now
			note = "Blocked."
		case "join":
			if f.mutual() {
				code, f.Invite = f.Invite, ""
			}
		case "invite":
			if !f.mutual() {
				x = ""
			}
		}
	})
	switch what {
	case "open":
		a.showSocial("Checking...")
		fallthrough
	case "poll":
		if err := a.poll(ctx, me); err != nil {
			note = "Can't reach the meeting service."
		} else if what == "open" {
			a.announce(ctx, me)
		}
	case "add":
		if x != "" {
			if user != "" {
				a.request(ctx, me, card{Pub: key, X: x, User: user})
			} else {
				a.tell(ctx, me, x, "fadd", "")
			}
			a.relisten()
		}
	case "remove":
		if x != "" {
			a.tell(ctx, me, x, "fdel", "")
		}
	case "join":
		if code != "" {
			a.startRoom("join", code, nil)
		} else {
			a.set("over", nil, "That invite is no longer there.")
		}
	case "look":
		if x == "" || (!a.isOwner() && !a.filesGood()) {
			a.set("over", nil, "You can only do that with a friend.")
			break
		}
		a.startRoom("look", key, nil)
	case "invite":
		if x == "" {
			a.set("over", nil, "You're not friends yet.")
			break
		}
		if !a.isOwner() && !a.filesGood() {
			a.set("over", nil, tamperText)
			break
		}
		a.startRoom("friend", "", func(c string) { a.tell(ctx, me, x, "inv", c) })
	}
	a.showSocial(note)
}
