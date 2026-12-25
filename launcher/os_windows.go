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
