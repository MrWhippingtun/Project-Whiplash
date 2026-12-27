package main

import (
	"context"
	"path/filepath"
	"syscall"
	"time"
	"unsafe"
)

var keyCodes = map[string]uintptr{"UP": 0x26, "DOWN": 0x28, "LEFT": 0x25, "RIGHT": 0x27, "RETURN": 0x0D, "ESCAPE": 0x1B, "SPACE": 0x20, "TAB": 0x09, "BACKSPACE": 0x08,
	"LSHIFT": 0xA0, "RSHIFT": 0xA1, "LCTRL": 0xA2, "RCTRL": 0xA3, "LALT": 0xA4, "RALT": 0xA5,
	"COMMA": 0xBC, "PERIOD": 0xBE, "SLASH": 0xBF, "SEMICOLON": 0xBA, "QUOTE": 0xDE, "MINUS": 0xBD, "EQUALS": 0xBB, "LBRACKET": 0xDB, "RBRACKET": 0xDD, "BACKSLASH": 0xDC, "BACKQUOTE": 0xC0,
	"KP_0": 0x60, "KP_1": 0x61, "KP_2": 0x62, "KP_3": 0x63, "KP_4": 0x64, "KP_5": 0x65, "KP_6": 0x66, "KP_7": 0x67, "KP_8": 0x68, "KP_9": 0x69,
	"KP_MULTIPLY": 0x6A, "KP_PLUS": 0x6B, "KP_MINUS": 0x6D, "KP_PERIOD": 0x6E, "KP_DIVIDE": 0x6F}

func keyCode(name string) uintptr {
	if len(name) == 1 {
		c := name[0]
		if c >= 'a' && c <= 'z' {
			c -= 32
		}
		if c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' {
			return uintptr(c)
		}
	}
	return keyCodes[name]
}

// relayPad reads the controllers itself and presses player 1's keys, while the
// game asks for it and is in front.
func (a *app) relayPad(ctx context.Context, dir string, pid int) {
	var read *syscall.LazyProc
	for _, n := range []string{"xinput1_4.dll", "xinput1_3.dll", "xinput9_1_0.dll"} {
		if p := syscall.NewLazyDLL(n).NewProc("XInputGetState"); p.Find() == nil {
			read = p
			break
		}
	}
	if read == nil {
		return
	}
	press, scan := mouse32.NewProc("keybd_event"), mouse32.NewProc("MapVirtualKeyW")
	send := func(k string, up bool) {
		v := keyCode(k)
		if v == 0 {
			return
		}
		s, _, _ := scan.Call(v, 0)
		flags := uintptr(0)
		if v >= 0x25 && v <= 0x28 || v == 0xA3 || v == 0xA5 || v == 0x6F {
			flags = 1 // extended key
		}
		if up {
			flags |= 2
		}
		press.Call(v, s, flags, 0)
	}
	var keys map[string]string
	held := map[string]bool{}
	var retry [4]time.Time // asking for a missing controller is slow
	for ctx.Err() == nil {
		want := map[string]bool{}
		_, front := inFront(pid)
		if !a.relay.Load() {
			keys = nil
		} else if front {
			if keys == nil { // read again each time: the player may have changed them
				keys = padKeys(readCfg(filepath.Join(dir, "save", "config.ini")))
			}
			for i := range retry {
				if time.Now().Before(retry[i]) {
					continue
				}
				var s struct {
					packet uint32
					padState
				}
				if r, _, _ := read.Call(uintptr(i), uintptr(unsafe.Pointer(&s))); r != 0 {
					retry[i] = time.Now().Add(time.Second)
					continue
				}
				for k := range s.keys(keys) {
					want[k] = true
				}
			}
		}
		for k := range held {
			if !want[k] {
				send(k, true)
			}
		}
		for k := range want {
			if !held[k] {
				send(k, false)
			}
		}
		held = want
		if keys == nil {
			time.Sleep(50 * time.Millisecond)
		} else {
			time.Sleep(4 * time.Millisecond)
		}
	}
	for k := range held {
		send(k, true)
	}
}
