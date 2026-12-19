//go:build unix

package realrun

import (
	"os"
	"syscall"
)

// trusted: a directory nobody else can write to. Group write is allowed only
// for the user's own primary group, because a umask of 002 (the Ubuntu
// default, with one private group per user) gives every new directory group
// write.
func trusted(fi os.FileInfo) bool {
	perm := fi.Mode().Perm()
	switch {
	case perm&0o002 != 0:
		return false
	case perm&0o020 == 0:
		return true
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	return ok && int(st.Gid) == os.Getgid()
}
