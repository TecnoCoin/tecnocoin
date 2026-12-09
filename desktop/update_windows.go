//go:build windows

package main

// updateNotify tells the user something went wrong while installing an update.
// The updater runs without a console, so a message box is the only way to be seen.
func updateNotify(msg string) {
	fatalBox(msg)
}
