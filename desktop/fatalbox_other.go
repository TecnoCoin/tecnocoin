//go:build !windows

package main

import (
	"fmt"
	"os"
)

// fatalBox prints instead of showing a box; there is no native window here.
func fatalBox(msg string) {
	fmt.Fprintln(os.Stderr, msg)
}
