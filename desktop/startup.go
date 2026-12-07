package main

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// startupLog writes one line per startup stage to <data>\logs\startup.log and
// to stderr, so a build that dies before its window can never be silent: the
// last line names the stage it reached.

type startupLog struct {
	mu   sync.Mutex
	f    *os.File
	path string
}

var slog = &startupLog{}

// SetDir points the breadcrumbs at <dataDir>\logs\startup.log.
func (s *startupLog) SetDir(dataDir string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.f != nil {
		s.f.Close()
		s.f = nil
	}
	dir := filepath.Join(dataDir, "logs")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return
	}
	p := filepath.Join(dir, "startup.log")
	f, err := os.OpenFile(p, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	s.f = f
	s.path = p
}

// Stage records one startup stage.
func (s *startupLog) Stage(format string, args ...any) {
	line := time.Now().Format("2006-01-02 15:04:05") + "  " + fmt.Sprintf(format, args...)
	s.mu.Lock()
	if s.f != nil {
		fmt.Fprintln(s.f, line)
		_ = s.f.Sync()
	}
	s.mu.Unlock()
	fmt.Fprintln(os.Stderr, line)
}

// Crash records a panic value and its stack. If the log file was never opened,
// it opens the default location beside the program first.
func (s *startupLog) Crash(r any, stack []byte) {
	s.mu.Lock()
	haveFile := s.f != nil
	s.mu.Unlock()
	if !haveFile {
		s.SetDir(defaultDataDirGuess())
	}
	s.Stage("PANIC: %v", r)
	s.mu.Lock()
	if s.f != nil {
		fmt.Fprintf(s.f, "%s\n", stack)
		_ = s.f.Sync()
	}
	s.mu.Unlock()
	fmt.Fprint(os.Stderr, string(stack))
}

// Path is where the breadcrumbs are being written, for reports.
func (s *startupLog) Path() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.path
}

func defaultDataDirGuess() string {
	exe, err := os.Executable()
	if err != nil {
		return "."
	}
	return filepath.Join(filepath.Dir(exe), "data")
}
