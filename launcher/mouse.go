package main

import (
	"context"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"time"
)

// The engine has no mouse support, so the launcher watches the mouse and tells
// the game's Lua (ui.lua) about it through save/online/mouse.txt:
// "x y leftClicks rightClicks end", x and y on a 1280x720 screen.
func watchMouse(ctx context.Context, dir string, pid int, busy func() bool) {
	f := filepath.Join(dir, "save", "online", "mouse.txt")
	os.Remove(f)
	var wasL, wasR bool
	var nl, nr int
	last := ""
	tick := time.NewTicker(mouseEvery)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		m, ok := readMouse(pid)
		if !ok {
			wasL, wasR = true, true // a click that brings the window forward doesn't count
			continue
		}
		x, y, inside := toGame(m.x, m.y, m.w, m.h)
		if m.left && !wasL && inside {
			nl++
		}
		if m.right && !wasR && inside {
			nr++
		}
		wasL, wasR = m.left, m.right
		if !inside || busy() {
			continue
		}
		if s := fmt.Sprintf("%d %d %d %d end", x, y, nl, nr); s != last && os.WriteFile(f, []byte(s), 0o644) == nil {
			last = s
		}
	}
}

type mouse struct {
	x, y, w, h  int // position and size inside the game window
	left, right bool
}

// toGame turns window pixels into game coordinates, allowing for black bars.
func toGame(x, y, w, h int) (int, int, bool) {
	if w <= 0 || h <= 0 {
		return 0, 0, false
	}
	k := math.Min(float64(w)/1280, float64(h)/720)
	gx := int((float64(x) - (float64(w)-1280*k)/2) / k)
	gy := int((float64(y) - (float64(h)-720*k)/2) / k)
	return gx, gy, gx >= 0 && gx < 1280 && gy >= 0 && gy < 720
}
