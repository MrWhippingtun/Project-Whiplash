//go:build !windows

package main

import (
	"context"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// Only for testing on Linux, with xdotool and xinput.
const mouseEvery = 40 * time.Millisecond

func catchEsc(context.Context, int, func() bool) {}

func readMouse(pid int) (mouse, bool) {
	vars := func(args ...string) map[string]int {
		b, _ := exec.Command("xdotool", args...).Output()
		m := map[string]int{}
		for _, l := range strings.Fields(string(b)) {
			k, v, _ := strings.Cut(l, "=")
			m[k] = atoi(v)
		}
		return m
	}
	p := vars("getmouselocation", "--shell")
	g := vars("getwindowgeometry", "--shell", strconv.Itoa(p["WINDOW"]))
	if g["WIDTH"] == 0 {
		return mouse{}, false
	}
	b, _ := exec.Command("xinput", "--query-state", "Virtual core pointer").Output()
	s := string(b)
	return mouse{p["X"] - g["X"], p["Y"] - g["Y"], g["WIDTH"], g["HEIGHT"], strings.Contains(s, "button[1]=down"), strings.Contains(s, "button[3]=down")}, true
}
