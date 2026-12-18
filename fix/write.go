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
}

// WriteFiles writes every target atomically and all-or-nothing as far as the
// file system allows: each goes to a temp file in its own directory and is
// fsynced; only when all are complete and every Old still matches are they
// renamed into place, and the directories fsynced. A target that is a symlink
// or not a regular file is refused before anything is written.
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
	}
	for i, t := range ts {
		f, err := os.CreateTemp(filepath.Dir(t.Path), "."+filepath.Base(t.Path)+".rashomon-*")
		if err != nil {
			return fmt.Errorf("%s: %v", report.Escape(t.Path), unwrapPath(err))
		}
		tmps[i] = f.Name()
		err = f.Chmod(t.Perm)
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
			return fmt.Errorf("%s: %v", report.Escape(t.Path), unwrapPath(err))
		}
	}
	for _, t := range ts {
		if t.Old == nil {
			continue
		}
		if cur, err := os.ReadFile(t.Path); err != nil || !bytes.Equal(cur, t.Old) {
			return fmt.Errorf("%s changed while it was being fixed; nothing written", report.Escape(t.Path))
		}
	}
	for i, t := range ts {
		if err := os.Rename(tmps[i], t.Path); err != nil {
			return fmt.Errorf("%s: %v", report.Escape(t.Path), unwrapPath(err))
		}
		tmps[i] = ""
	}
	for _, t := range ts {
		d, err := os.Open(filepath.Dir(t.Path))
		if err != nil {
			return err
		}
		err = d.Sync()
		d.Close()
		if err != nil {
			return fmt.Errorf("fsync of the directory of %s: %v", report.Escape(t.Path), unwrapPath(err))
		}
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
