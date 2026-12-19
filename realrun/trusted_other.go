//go:build !unix

package realrun

import "os"

// trusted: without Unix groups, any group or world write bit refuses.
func trusted(fi os.FileInfo) bool { return fi.Mode().Perm()&0o022 == 0 }
