package main

import (
	"context"
	"runtime"
	"syscall"
	"time"
	"unsafe"
)

const mouseEvery = 16 * time.Millisecond

var (
	mouse32       = syscall.NewLazyDLL("user32.dll")
	foreground    = mouse32.NewProc("GetForegroundWindow")
	windowProcess = mouse32.NewProc("GetWindowThreadProcessId")
	clientRect    = mouse32.NewProc("GetClientRect")
	cursorPos     = mouse32.NewProc("GetCursorPos")
	toClient      = mouse32.NewProc("ScreenToClient")
	keyState      = mouse32.NewProc("GetAsyncKeyState")
	metrics       = mouse32.NewProc("GetSystemMetrics")
)

func init() { mouse32.NewProc("SetProcessDPIAware").Call() }

func inFront(pid int) (uintptr, bool) {
	win, _, _ := foreground.Call()
	var owner uint32
	windowProcess.Call(win, uintptr(unsafe.Pointer(&owner)))
	return win, win != 0 && int(owner) == pid
}

// catchEsc: the engine leaves an online match the moment it sees ESC. While one
// runs and the game is in front, ESC arrives as F9, which opens the pause menu.
func catchEsc(ctx context.Context, pid int, fighting func() bool) {
	runtime.LockOSThread() // hot keys belong to a thread
	defer runtime.UnlockOSThread()
	register, unregister := mouse32.NewProc("RegisterHotKey"), mouse32.NewProc("UnregisterHotKey")
	peek, press := mouse32.NewProc("PeekMessageW"), mouse32.NewProc("keybd_event")
	const esc, f9, f9scan, noRepeat, hotKey = 0x1B, 0x78, 0x43, 0x4000, 0x0312
	// a hidden message-only window owns the keys: wine crashes on hot keys without one
	class, _ := syscall.UTF16PtrFromString("STATIC")
	win, _, _ := mouse32.NewProc("CreateWindowExW").Call(0, uintptr(unsafe.Pointer(class)), 0, 0, 0, 0, 0, 0, ^uintptr(2), 0, 0, 0)
	defer mouse32.NewProc("DestroyWindow").Call(win)
	drop := func() {
		for mods := uintptr(0); mods < 8; mods++ {
			unregister.Call(win, 1+mods)
		}
	}
	defer drop()
	on, held := false, false
	for ctx.Err() == nil {
		want := fighting()
		if want {
			_, want = inFront(pid)
		}
		if want && !on {
			r, _, _ := register.Call(win, 1, noRepeat, esc)
			on = r != 0
			if on {
				register.Call(win, 5, noRepeat|4, esc) // also with Shift held
			}
		} else if !want && on {
			drop()
			on = false
		}
		hit := false
		var m winMsg
		for {
			if r, _, _ := peek.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0, 1); r == 0 {
				break
			}
			hit = hit || m.message == hotKey
		}
		if hit && on && !held {
			press.Call(f9, f9scan, 0, 0)
			time.Sleep(50 * time.Millisecond)
			press.Call(f9, f9scan, 2, 0)
		}
		v, _, _ := keyState.Call(esc) // one F9 per press, however long ESC is held
		held = v&0x8000 != 0
		time.Sleep(20 * time.Millisecond)
	}
}

func readMouse(pid int) (mouse, bool) {
	win, front := inFront(pid)
	if !front {
		return mouse{}, false
	}
	var r struct{ l, t, r, b int32 }
	var p struct{ x, y int32 }
	clientRect.Call(win, uintptr(unsafe.Pointer(&r)))
	cursorPos.Call(uintptr(unsafe.Pointer(&p)))
	toClient.Call(win, uintptr(unsafe.Pointer(&p)))
	down := func(k uintptr) bool { v, _, _ := keyState.Call(k); return v&0x8000 != 0 }
	l, rt := down(1), down(2)
	if s, _, _ := metrics.Call(23); s != 0 { // buttons swapped for left-handers
		l, rt = rt, l
	}
	return mouse{int(p.x), int(p.y), int(r.r), int(r.b), l, rt}, true
}
