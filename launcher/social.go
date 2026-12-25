package main

// The account and friends commands from the in-game menus (social.lua).

import (
	"context"
	_ "embed"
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
		b.WriteString("account=" + c.display() + "\npub=" + c.pub() + "\n")
		if a.isOwner() {
			b.WriteString("owner=1\n")
		}
		var l []string
		a.friends(c, func(m map[string]*friend) { l = friendLines(m, time.Now().Unix()) })
		for _, x := range l {
			b.WriteString("friend=" + x + "\n")
		}
	}
	if note != "" {
		b.WriteString("note=" + note + "\n")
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
	case "ranked", "koth", "custom", "join":
		online = true
	case "friend":
		online = len(w) == 1
	case "acct", "friends", "publish":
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
	switch w[0] + " " + arg(1) {
	case "acct show":
		a.showSocial("")
	case "acct login":
		if !signingIn.CompareAndSwap(false, true) {
			break // the window is already open
		}
		go func() {
			defer signingIn.Store(false)
			ok := askLogin(func(u, p string) error {
				c, err := signIn(strings.TrimSpace(u), p)
				if err != nil {
					return err
				}
				return a.useAccount(c)
			})
			if ok {
				a.showSocial("Signed in.")
			} else {
				a.showSocial("Not signed in.")
			}
		}()
	case "acct logout":
		a.endRoom()
		a.useAccount(nil)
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
	var x, code, note string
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
		x = f.X
		switch what {
		case "add":
			f.Out, f.Blocked, f.Asked, f.Changed = true, false, now, now-1
			note = "Friend request sent. They have to add you too."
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
			a.tell(ctx, me, x, "fadd", "")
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
