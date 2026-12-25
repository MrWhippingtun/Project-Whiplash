package main

import (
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

func readMouse(pid int) (mouse, bool) {
	win, _, _ := foreground.Call()
	var owner uint32
	windowProcess.Call(win, uintptr(unsafe.Pointer(&owner)))
	if win == 0 || int(owner) != pid {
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
