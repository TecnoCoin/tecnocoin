//go:build windows

package main

import (
	"syscall"
	"unsafe"
)

var (
	kernel32             = syscall.NewLazyDLL("kernel32.dll")
	globalMemoryStatusEx = kernel32.NewProc("GlobalMemoryStatusEx")
)

type memoryStatusEx struct {
	length               uint32
	memoryLoad           uint32
	totalPhys            uint64
	availPhys            uint64
	totalPageFile        uint64
	availPageFile        uint64
	totalVirtual         uint64
	availVirtual         uint64
	availExtendedVirtual uint64
}

// freeMemoryMB is the free physical memory in MB, or 0 if Windows will not say.
func freeMemoryMB() int {
	var s memoryStatusEx
	s.length = uint32(unsafe.Sizeof(s))
	r, _, _ := globalMemoryStatusEx.Call(uintptr(unsafe.Pointer(&s)))
	if r == 0 {
		return 0
	}
	return int(s.availPhys / (1024 * 1024))
}
