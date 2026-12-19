// WriteFiles: how package fix puts its planned files on disk, atomically and
// all-or-nothing, never through a symlink, keeping the owner and group.
package fix

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/Nikhils-G/rashomon/report"
)

// Target is one file to write.
type Target struct {
	Path string
	Data []byte
	Perm fs.FileMode
	// Old, when not nil, is what Path must still hold just before the rename:
	// the file may not change between reading and replacing it.
	Old []byte
	// Fresh: Path must not exist when it is written (a file the user did not
	// name is never replaced). It is placed with link(2), which fails if the
	// name exists, so a file that appears after the check is not replaced.
	Fresh bool
	// Like, when not "", is the file whose owner and group the written file
	// takes (fix gives every file the owner and group of FILE).
	Like string
	// Force allows replacing a file that has other hard links: the other
	// names keep the old content.
	Force bool
}

// beforePlace runs between the last check and the first file put in place
// (a test hook for the race a check cannot close).
var beforePlace = func() {}

// WriteFiles writes every target atomically and all-or-nothing as far as the
// file system allows: each goes to a temp file in its own directory with the
// target's mode and its Like file's owner and group, and is fsynced; only
// when all are complete, every Old still matches and no Fresh target exists
// are they put in place (Fresh ones first, by link, so a failure there leaves
// nothing written), and the directories fsynced. A target that is a symlink,
// not a regular file, or (without Force) a file with other hard links is
// refused before anything is written, and so is an owner or group that cannot
// be kept.
func WriteFiles(ts []Target) (err error) {
	tmps := make([]string, len(ts))
	defer func() {
		for _, t := range tmps {
			if t != "" {
				os.Remove(t)
			}
		}
	}()
	for _, t := range ts {
		fi, err := os.Lstat(t.Path)
		switch {
		case err == nil && fi.Mode()&fs.ModeSymlink != 0:
			return fmt.Errorf("%s is a symlink; refusing to replace it", report.Escape(t.Path))
		case err == nil && !fi.Mode().IsRegular():
			return fmt.Errorf("%s is not a regular file", report.Escape(t.Path))
		case err != nil && !errors.Is(err, fs.ErrNotExist):
			return fmt.Errorf("%s: %v", report.Escape(t.Path), unwrapPath(err))
		}
		if err == nil && !t.Force {
			if _, _, links, ok := owner(fi); ok && links > 1 {
				return fmt.Errorf("%s has %d hard links; replacing it would leave the other names with the old content (--force replaces it anyway); nothing written", report.Escape(t.Path), links)
			}
		}
	}
	for i, t := range ts {
		f, err := os.CreateTemp(filepath.Dir(t.Path), "."+filepath.Base(t.Path)+".rashomon-*")
		if err != nil {
			return fmt.Errorf("%s: %v", report.Escape(t.Path), unwrapPath(err))
		}
		tmps[i] = f.Name()
		err = f.Chmod(t.Perm)
		if err == nil && t.Like != "" {
			err = keepOwner(f, t.Like)
		}
		if err == nil {
			_, err = f.Write(t.Data)
		}
		if err == nil {
			err = f.Sync()
		}
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			return fmt.Errorf("%s: %v; nothing written", report.Escape(t.Path), unwrapPath(err))
		}
	}
	for _, t := range ts {
		if _, err := os.Lstat(t.Path); t.Fresh && err == nil {
			return fmt.Errorf("%s exists; refusing to replace it; nothing written", report.Escape(t.Path))
		}
		if t.Old == nil {
			continue
		}
		if cur, err := os.ReadFile(t.Path); err != nil || !bytes.Equal(cur, t.Old) {
			return fmt.Errorf("%s changed while it was being fixed; nothing written", report.Escape(t.Path))
		}
	}
	beforePlace()
	var placed []string
	for i, t := range ts {
		if !t.Fresh {
			continue
		}
		if err := os.Link(tmps[i], t.Path); err != nil {
			for _, p := range placed {
				os.Remove(p) // a new file of this call: removing it restores the old state
			}
			if errors.Is(err, fs.ErrExist) {
				return fmt.Errorf("%s exists; refusing to replace it; nothing written", report.Escape(t.Path))
			}
			return fmt.Errorf("%s: %v; nothing written", report.Escape(t.Path), unwrapPath(err))
		}
		placed = append(placed, t.Path)
		os.Remove(tmps[i])
		tmps[i] = ""
	}
	for i, t := range ts {
		if t.Fresh {
			continue
		}
		if err := os.Rename(tmps[i], t.Path); err != nil {
			return fmt.Errorf("%s: %v", report.Escape(t.Path), unwrapPath(err))
		}
		tmps[i] = ""
	}
	for _, t := range ts {
		d, err := os.Open(filepath.Dir(t.Path))
		if err == nil {
			err = d.Sync()
			d.Close()
		}
		if err != nil {
			return fmt.Errorf("the files were written, but the fsync of the directory of %s failed: %v", report.Escape(t.Path), unwrapPath(err))
		}
	}
	return nil
}

// keepOwner gives the open temp file f the owner and group of the file at
// like, when they differ from f's. A change the user may not make (another
// user's file, a group the user is not in) is an error: the file is never
// written with an owner its readers might not accept.
func keepOwner(f *os.File, like string) error {
	lfi, err := os.Stat(like)
	if err != nil {
		return err
	}
	uid, gid, _, ok := owner(lfi)
	if !ok {
		return nil // no owners on this platform
	}
	tfi, err := f.Stat()
	if err != nil {
		return err
	}
	if tuid, tgid, _, _ := owner(tfi); tuid == uid && tgid == gid {
		return nil
	}
	if err := f.Chown(uid, gid); err != nil {
		return fmt.Errorf("cannot keep the owner and group (%d:%d) of %s: %v", uid, gid, report.Escape(like), unwrapPath(err))
	}
	return nil
}

// unwrapPath drops the raw path from a *fs.PathError; callers print it escaped.
func unwrapPath(err error) error {
	var pe *fs.PathError
	if errors.As(err, &pe) {
		return pe.Err
	}
	return err
}
