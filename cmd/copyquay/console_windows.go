package main

import (
	"syscall"
	"unsafe"
)

func detachScheduledConsole(args []string) {
	if len(args) == 0 || (args[0] != "agent" && args[0] != "serve") {
		return
	}
	kernel32 := syscall.NewLazyDLL("kernel32.dll")
	var pid uint32
	count, _, _ := kernel32.NewProc("GetConsoleProcessList").Call(uintptr(unsafe.Pointer(&pid)), 1)
	if count == 1 {
		kernel32.NewProc("FreeConsole").Call()
	}
}
