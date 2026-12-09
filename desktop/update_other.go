//go:build !windows

package main

import "fmt"

// updateNotify is the non-Windows stand-in: there is no message box here.
func updateNotify(msg string) {
	fmt.Println(msg)
}
