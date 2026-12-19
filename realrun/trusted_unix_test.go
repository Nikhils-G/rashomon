//go:build unix

package realrun

import (
	"os"
	"syscall"
	"testing"
	"time"
)

type fakeInfo struct {
	mode os.FileMode
	gid  int
}

func (f fakeInfo) Name() string       { return "harness" }
func (f fakeInfo) Size() int64        { return 0 }
func (f fakeInfo) Mode() os.FileMode  { return f.mode | os.ModeDir }
func (f fakeInfo) ModTime() time.Time { return time.Time{} }
func (f fakeInfo) IsDir() bool        { return true }
func (f fakeInfo) Sys() any           { return &syscall.Stat_t{Gid: uint32(f.gid)} }

func TestTrusted(t *testing.T) {
	own, other := os.Getgid(), os.Getgid()+1
	for _, c := range []struct {
		mode os.FileMode
		gid  int
		want bool
	}{
		{0o755, other, true},
		{0o775, own, true},
		{0o775, other, false},
		{0o757, own, false},
		{0o777, own, false},
	} {
		if got := trusted(fakeInfo{c.mode, c.gid}); got != c.want {
			t.Errorf("mode %o gid %d (own %d): trusted %v, want %v", c.mode, c.gid, own, got, c.want)
		}
	}
}
