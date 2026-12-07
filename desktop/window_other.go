//go:build !windows

package main

// runNativeUI exists on every platform so main() compiles everywhere. Only the
// Windows build has a real window; main() never calls this on other systems.
func runNativeUI(app *App, backend Backend) {}
