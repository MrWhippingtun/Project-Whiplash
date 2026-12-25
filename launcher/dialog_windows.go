package main

// The sign-in window and DPAPI. The password never touches the disk.

import (
	"runtime"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

func dpapi(in []byte, seal bool) ([]byte, error) {
	if len(in) == 0 {
		return nil, syscall.EINVAL
	}
	src := windows.DataBlob{Size: uint32(len(in)), Data: &in[0]}
	var out windows.DataBlob
	var err error
	if seal {
		err = windows.CryptProtectData(&src, nil, nil, 0, nil, 1, &out)
	} else {
		err = windows.CryptUnprotectData(&src, nil, nil, 0, nil, 1, &out)
	}
	if err != nil {
		return nil, err
	}
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(out.Data)))
	return append([]byte(nil), unsafe.Slice(out.Data, out.Size)...), nil
}

func protect(b []byte) ([]byte, error)   { return dpapi(b, true) }
func unprotect(b []byte) ([]byte, error) { return dpapi(b, false) }

type wndClass struct {
	size, style                        uint32
	proc                               uintptr
	clsExtra, wndExtra                 int32
	instance, icon, cursor, background uintptr
	menu, class                        *uint16
	iconSm                             uintptr
}

type winMsg struct {
	hwnd           uintptr
	message        uint32
	wparam, lparam uintptr
	time           uint32
	x, y           int32
	private        uint32
}

var (
	user32      = windows.NewLazySystemDLL("user32.dll")
	pRegister   = user32.NewProc("RegisterClassExW")
	pCreate     = user32.NewProc("CreateWindowExW")
	pDefProc    = user32.NewProc("DefWindowProcW")
	pGetMsg     = user32.NewProc("GetMessageW")
	pDialogMsg  = user32.NewProc("IsDialogMessageW")
	pTranslate  = user32.NewProc("TranslateMessage")
	pDispatch   = user32.NewProc("DispatchMessageW")
	pDestroy    = user32.NewProc("DestroyWindow")
	pQuit       = user32.NewProc("PostQuitMessage")
	pGetText    = user32.NewProc("GetWindowTextW")
	pSetText    = user32.NewProc("SetWindowTextW")
	pForeground = user32.NewProc("SetForegroundWindow")
	pSetFocus   = user32.NewProc("SetFocus")
	pSend       = user32.NewProc("SendMessageW")
	pCursor     = user32.NewProc("LoadCursorW")
	pFont       = windows.NewLazySystemDLL("gdi32.dll").NewProc("GetStockObject")

	dlgUser, dlgPass, dlgError uintptr
	dlgTry                     func(user, pass string) error
	dlgDone                    bool
)

var dlgProc = syscall.NewCallback(func(h, m, w, l uintptr) uintptr {
	switch m {
	case 0x0111: // WM_COMMAND
		switch w & 0xffff {
		case 1:
			err := dlgTry(windowText(dlgUser), windowText(dlgPass))
			if err != nil {
				pSetText.Call(dlgError, uintptr(unsafe.Pointer(utf(err.Error()))))
				return 0
			}
			dlgDone = true
			pDestroy.Call(h)
		case 2:
			pDestroy.Call(h)
		}
		return 0
	case 0x0002: // WM_DESTROY
		pSetText.Call(dlgPass, uintptr(unsafe.Pointer(utf(""))))
		pQuit.Call(0)
		return 0
	}
	r, _, _ := pDefProc.Call(h, m, w, l)
	return r
})

func utf(s string) *uint16 { p, _ := windows.UTF16PtrFromString(s); return p }

func windowText(h uintptr) string {
	b := make([]uint16, 256)
	pGetText.Call(h, uintptr(unsafe.Pointer(&b[0])), uintptr(len(b)))
	return windows.UTF16ToString(b)
}

// askLogin shows the window until try accepts what was typed or it is closed.
func askLogin(try func(user, pass string) error) bool {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	dlgTry, dlgDone = try, false
	name := utf("WhiplashSignIn")
	c := wndClass{proc: dlgProc, background: 16, class: name} // COLOR_BTNFACE+1
	c.size = uint32(unsafe.Sizeof(c))
	var inst windows.Handle
	windows.GetModuleHandleEx(0, nil, &inst)
	c.instance = uintptr(inst)
	c.cursor, _, _ = pCursor.Call(0, 32512)
	pRegister.Call(uintptr(unsafe.Pointer(&c))) // fails harmlessly the second time
	win, _, _ := pCreate.Call(0x00000008, uintptr(unsafe.Pointer(name)), uintptr(unsafe.Pointer(utf("WHIPLASH account"))), 0x10C80000, 200, 200, 400, 270, 0, 0, c.instance, 0)
	if win == 0 {
		return false
	}
	font, _, _ := pFont.Call(17)
	add := func(class, text string, style, x, y, w, h, id uintptr) uintptr {
		r, _, _ := pCreate.Call(0, uintptr(unsafe.Pointer(utf(class))), uintptr(unsafe.Pointer(utf(text))), 0x50000000|style, x, y, w, h, win, id, 0, 0)
		pSend.Call(r, 0x0030, font, 1)
		return r
	}
	add("STATIC", "Username (3-14 letters, numbers, _ or -)", 0, 20, 12, 350, 18, 0)
	dlgUser = add("EDIT", "", 0x00810080, 20, 32, 345, 24, 100)
	add("STATIC", "Password (8 or more). It can't be recovered.", 0, 20, 66, 350, 18, 0)
	dlgPass = add("EDIT", "", 0x008100A0, 20, 86, 345, 24, 101)
	dlgError = add("STATIC", "", 0, 20, 118, 345, 36, 0)
	add("BUTTON", "Sign in / Create account", 0x00010001, 20, 162, 220, 32, 1)
	add("BUTTON", "Cancel", 0x00010000, 255, 162, 110, 32, 2)
	pForeground.Call(win)
	pSetFocus.Call(dlgUser)
	var m winMsg
	for {
		r, _, _ := pGetMsg.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(r) <= 0 {
			break
		}
		if d, _, _ := pDialogMsg.Call(win, uintptr(unsafe.Pointer(&m))); d == 0 {
			pTranslate.Call(uintptr(unsafe.Pointer(&m)))
			pDispatch.Call(uintptr(unsafe.Pointer(&m)))
		}
	}
	return dlgDone
}
