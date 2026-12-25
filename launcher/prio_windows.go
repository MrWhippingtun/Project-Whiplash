package main

import "syscall"

// boost asks Windows to run a process (0 = this one) a bit ahead of background
// work, and for 1 ms timers so packets aren't held back.
func boost(pid int) {
	const aboveNormal, setInformation = 0x8000, 0x0200
	k := syscall.NewLazyDLL("kernel32.dll")
	set := k.NewProc("SetPriorityClass")
	if pid == 0 {
		syscall.NewLazyDLL("winmm.dll").NewProc("timeBeginPeriod").Call(1)
		h, err := syscall.GetCurrentProcess()
		if err == nil {
			set.Call(uintptr(h), aboveNormal)
		}
		return
	}
	h, err := syscall.OpenProcess(setInformation, false, uint32(pid))
	if err != nil {
		return
	}
	defer syscall.CloseHandle(h)
	set.Call(uintptr(h), aboveNormal)
}
