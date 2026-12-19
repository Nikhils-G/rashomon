//go:build unix

// owner: a file's owner, group and link count, for WriteFiles (unix).
package fix

import (
	"io/fs"
	"syscall"
)

// owner returns fi's uid, gid and hard-link count; ok is false when fi carries
// no unix stat (it always does on unix).
func owner(fi fs.FileInfo) (uid, gid int, links uint64, ok bool) {
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, 0, 0, false
	}
	return int(st.Uid), int(st.Gid), uint64(st.Nlink), true
}
