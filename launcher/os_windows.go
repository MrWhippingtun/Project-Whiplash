package main

import (
	"os"
	"os/exec"
	"strings"
	"syscall"
	"unsafe"
)

func copyText(s string) {
	c := exec.Command("clip")
	c.Stdin = strings.NewReader(s)
	c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	c.Run()
}

func message(title, s string) {
	t, _ := syscall.UTF16PtrFromString(title)
	m, _ := syscall.UTF16PtrFromString(s)
	syscall.NewLazyDLL("user32.dll").NewProc("MessageBoxW").Call(0, uintptr(unsafe.Pointer(m)), uintptr(unsafe.Pointer(t)), 0)
}

func exists(f string) bool { _, err := os.Stat(f); return err == nil }

func openFolder(d string) { exec.Command("explorer", d).Start() }

// hideFiles tucks away everything players shouldn't click, so the folder shows
// one program. Only the "hidden" flag is set; nothing is moved or deleted.
func hideFiles(dir, engine string) {
	for _, n := range []string{engine, "Play Online.exe", "Untitled Fighter.exe", "lib", "online_play", "external"} {
		p, err := syscall.UTF16PtrFromString(dir + `\\` + n)
		if err != nil {
			continue
		}
		if at, err := syscall.GetFileAttributes(p); err == nil {
			syscall.SetFileAttributes(p, at|syscall.FILE_ATTRIBUTE_HIDDEN)
		}
	}
}
