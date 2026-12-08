//go:build !windows

package main

// freeMemoryMB is only used by the Windows build; elsewhere it reports unknown.
func freeMemoryMB() int { return 0 }
