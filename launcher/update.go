package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Auto-update. Every push to the project's repository builds a release with an
// update.json naming the newest program. Only the program is replaced: it holds
// the menus, online code, look and balance. Characters, stages and saves are
// never touched. Trust comes from HTTPS and the owner's GitHub account, and the
// download must match its hash before it is used.

const updateURL = "https://github.com/MrWhippingtun/Project-Whiplash/releases/latest/download/update.json"

type update struct {
	Version string `json:"version"`
	Exe     remote `json:"exe"`
}

type remote struct {
	P string `json:"p"`
	S int64  `json:"s"`
	H string `json:"h"`
}

func (u *update) check(trust func(string) bool) error {
	if !trust(u.Exe.P) || !hexHash.MatchString(u.Exe.H) || u.Exe.S <= 0 || u.Exe.S > 200<<20 {
		return errors.New("bad update list")
	}
	return nil
}

func getChecked(ctx context.Context, from, to string, f remote) error {
	r, err := fetch(ctx, from, f.S+1)
	if err != nil {
		return err
	}
	defer r.Close()
	if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
		return err
	}
	o, err := os.Create(to)
	if err != nil {
		return err
	}
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(o, h), r)
	if e := o.Close(); err == nil {
		err = e
	}
	if err == nil && (n != f.S || hex.EncodeToString(h.Sum(nil)) != f.H) {
		err = fmt.Errorf("%s didn't download properly", f.P)
	}
	if err != nil {
		os.Remove(to)
	}
	return err
}

// runUpdate returns true when the program was replaced and should be started
// again. Any problem leaves the game as it was.
func (a *app) runUpdate(from, self string, trust func(string) bool, busy func()) (bool, error) {
	ctx, stop := context.WithTimeout(context.Background(), 5*time.Second)
	defer stop()
	r, err := fetch(ctx, from, 1<<20)
	if err != nil {
		return false, err
	}
	b, err := io.ReadAll(r)
	r.Close()
	if err != nil {
		return false, err
	}
	var u update
	if err := json.Unmarshal(b, &u); err != nil {
		return false, err
	}
	if err := u.check(trust); err != nil {
		return false, err
	}
	if !newerThan(u.Version, version) {
		return false, nil
	}
	if h, _ := hashFile(self); h == u.Exe.H {
		return false, nil
	}
	busy()
	ctx, stop2 := context.WithTimeout(context.Background(), 10*time.Minute)
	defer stop2()
	fresh, old := self+".new", self+".old"
	defer os.Remove(fresh)
	if err := getChecked(ctx, u.Exe.P, fresh, u.Exe); err != nil {
		return false, err
	}
	os.Remove(old)
	if err := os.Rename(self, old); err != nil {
		return false, err
	}
	if err := os.Rename(fresh, self); err != nil {
		os.Rename(old, self)
		return false, err
	}
	os.Chmod(self, 0o755)
	return true, nil
}

func newerThan(a, b string) bool {
	x, y := strings.Split(a, "."), strings.Split(b, ".")
	for i := 0; i < 3; i++ {
		p, q := 0, 0
		if i < len(x) {
			p = atoi(x[i])
		}
		if i < len(y) {
			q = atoi(y[i])
		}
		if p != q {
			return p > q
		}
	}
	return false
}
