//go:build !unix

// owner: no unix owners or link counts on this platform, so WriteFiles keeps
// only the mode.
package fix

import "io/fs"

func owner(fs.FileInfo) (uid, gid int, links uint64, ok bool) { return 0, 0, 0, false }
