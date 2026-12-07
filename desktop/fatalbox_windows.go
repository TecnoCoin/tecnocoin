//go:build windows

package main

import (
	"syscall"
	"unsafe"
)

var (
	user32          = syscall.NewLazyDLL("user32.dll")
	procMessageBoxW = user32.NewProc("MessageBoxW")
)

// fatalBox shows a native error box with no owner window, for failures that
// happen before or instead of the main window. A windowsgui program has no
// console, so this is the only way the user sees anything.
func fatalBox(msg string) {
	title, _ := syscall.UTF16PtrFromString("TecnoCoin")
	body, _ := syscall.UTF16PtrFromString(msg)
	const mbIconError = 0x00000010
	const mbSetForeground = 0x00010000
	procMessageBoxW.Call(0,
		uintptr(unsafe.Pointer(body)),
		uintptr(unsafe.Pointer(title)),
		uintptr(mbIconError|mbSetForeground))
}
