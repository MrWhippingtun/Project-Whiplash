package main

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Controllers. The engine gives player 1 the controller it saw first, and can't
// change that while it runs. ui.lua watches which one is really being used:
//   - "pad at 2" makes that one player 1's the next time the game starts, which
//     it does before every online fight
//   - "pad relay on" asks us to read Xbox type controllers and press player 1's
//     keys instead, for when the engine can't see the controller, or an online
//     fight already runs with another one

// padState is what Windows reports for one controller.
type padState struct {
	Buttons        uint16
	LT, RT         uint8
	LX, LY, RX, RY int16
}

var padBits = map[string]uint16{"DP_U": 1, "DP_D": 2, "DP_L": 4, "DP_R": 8, "START": 0x10, "BACK": 0x20, "LS": 0x40, "RS": 0x80, "LB": 0x100, "RB": 0x200, "A": 0x1000, "B": 0x2000, "X": 0x4000, "Y": 0x8000}

func (p padState) down(token string) bool {
	const far = 13000 // of 32767
	switch token {
	case "LT":
		return p.LT > 60
	case "RT":
		return p.RT > 60
	case "LS_X-":
		return p.LX < -far
	case "LS_X+":
		return p.LX > far
	case "LS_Y-": // up; Windows counts upwards
		return p.LY > far
	case "LS_Y+":
		return p.LY < -far
	case "RS_X-":
		return p.RX < -far
	case "RS_X+":
		return p.RX > far
	case "RS_Y-":
		return p.RY > far
	case "RS_Y+":
		return p.RY < -far
	}
	return p.Buttons&padBits[token] != 0
}

// padKeys says which key each controller button stands for, from the player's
// own settings. D-pad and left stick both move.
func padKeys(cfg []kv) map[string]string {
	m := map[string]string{"BACK": "ESCAPE"}
	for _, f := range []string{"up", "down", "left", "right", "a", "b", "c", "x", "y", "z", "start", "d", "w"} {
		b, k := setting(cfg, "Joystick_P1", f, ""), setting(cfg, "Keys_P1", f, "")
		if b == "" || k == "" || strings.EqualFold(b, "Not used") || strings.EqualFold(k, "Not used") {
			continue
		}
		m[b] = k
	}
	for i, d := range []string{"DP_U", "DP_D", "DP_L", "DP_R"} {
		s := []string{"LS_Y-", "LS_Y+", "LS_X-", "LS_X+"}[i]
		if m[d] == "" && m[s] != "" {
			m[d] = m[s]
		} else if m[s] == "" && m[d] != "" {
			m[s] = m[d]
		}
	}
	return m
}

func (p padState) keys(m map[string]string) map[string]bool {
	on := map[string]bool{}
	for b, k := range m {
		if p.down(b) {
			on[k] = true
		}
	}
	return on
}

// writePad gives player 1 the controller in use and that one's old player number 1.
// The game isn't running now.
func (a *app) writePad() {
	n := int(a.pad.Load())
	if n < 1 || n > 4 {
		n = 1
	}
	for _, which := range []string{"official", "custom"} {
		f := filepath.Join(a.dirOf(which), "save", "config.ini")
		b, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		s := setPad(string(b), n)
		if s != string(b) && os.WriteFile(f+".tmp", []byte(s), 0o644) == nil {
			os.Rename(f+".tmp", f)
		}
	}
}

func setPad(ini string, n int) string {
	l := strings.Split(ini, "\n")
	player := 0
	for i, s := range l {
		t := strings.TrimSpace(s)
		if strings.HasPrefix(t, "[") {
			player = 0
			if p, ok := strings.CutPrefix(strings.ToLower(t), "[joystick_p"); ok {
				player, _ = strconv.Atoi(strings.TrimSuffix(p, "]"))
			}
			continue
		}
		k, _, ok := strings.Cut(t, "=")
		if player < 1 || player > 4 || !ok || !strings.EqualFold(strings.TrimSpace(k), "Joystick") {
			continue
		}
		joy := player
		if player == 1 {
			joy = n
		} else if player == n {
			joy = 1
		}
		l[i] = "Joystick = " + strconv.Itoa(joy-1)
		if strings.HasSuffix(s, "\r") {
			l[i] += "\r"
		}
	}
	return strings.Join(l, "\n")
}
