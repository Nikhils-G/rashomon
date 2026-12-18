//go:build unix

package main

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// A FIFO, and a symlink to one, must be refused without blocking on open.
func TestFIFO(t *testing.T) {
	dir := t.TempDir()
	fifo := filepath.Join(dir, "pipe.env")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Skip("no mkfifo:", err)
	}
	link := filepath.Join(dir, "link.env")
	if err := os.Symlink(fifo, link); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{fifo, link} {
		done := make(chan int, 1)
		go func() { _, _, code := runCLI("check", p); done <- code }()
		select {
		case code := <-done:
			if code != exitInput {
				t.Errorf("%s: exit %d, want %d", filepath.Base(p), code, exitInput)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("%s: check blocked on a FIFO", filepath.Base(p))
		}
	}
}
