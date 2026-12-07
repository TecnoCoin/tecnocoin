//go:build windows

package main

import (
	"os/exec"
	"syscall"
)

// hideWindow keeps the node and wallet consoles from flashing on screen for the user.
func hideWindow(cmd *exec.Cmd) {
	const createNoWindow = 0x08000000
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow}
}
