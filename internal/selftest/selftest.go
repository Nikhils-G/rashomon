// Package selftest carries a copy of a committed subset of the real readings
// (families F, A up to length 3, and D, with the D fixtures and demo.env that
// produce their bytes) inside the binary, so rashomon selftest can replay them
// with the models on a machine with no repository, Go, Docker or network.
// TestEmbeddedCopiesAreCurrent keeps the copy byte-identical to testdata/real.
package selftest

import (
	"embed"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/Nikhils-G/rashomon/corpus"
	"github.com/Nikhils-G/rashomon/reader"
)

// data holds real/<record files>, hostile/<category>/<name>.env and demo.env,
// copied from testdata/real, testdata/hostile and demo.env.
//
//go:embed data
var data embed.FS

// Records are the embedded record files, as named in testdata/real.
var Records = []string{"F-0000000-0000006.jsonl.gz", "A-0000000-0008421.jsonl.gz", "D-0000000-0000204.jsonl.gz"}

// Run replays every embedded record with ms (corpus.Replay: exact comparison,
// Unknown is an abstention) and returns the report. The embedded files are
// written to a temporary directory first, because Replay reads a directory.
func Run(ms []reader.Machine) (*corpus.ReplayReport, error) {
	dir, err := os.MkdirTemp("", "rashomon-selftest-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	if err := extract(dir); err != nil {
		return nil, err
	}
	d, _, err := corpus.FamilyD(filepath.Join(dir, "hostile"))
	if err != nil {
		return nil, err
	}
	f, err := corpus.FamilyF(filepath.Join(dir, "demo.env"))
	if err != nil {
		return nil, err
	}
	rep, err := corpus.Replay(corpus.ReplayOptions{Dir: filepath.Join(dir, "real"), Models: ms, Source: corpus.Sources{d, f}})
	if err != nil {
		return nil, err
	}
	rep.Dir = "embedded copy of testdata/real (F, A up to length 3, D)"
	return rep, nil
}

func extract(dir string) error {
	return fs.WalkDir(data, "data", func(p string, e fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel("data", filepath.FromSlash(p))
		if err != nil {
			return err
		}
		dst := filepath.Join(dir, rel)
		if e.IsDir() {
			return os.MkdirAll(dst, 0o700)
		}
		if !e.Type().IsRegular() {
			return errors.New("selftest: unexpected embedded entry " + p)
		}
		src, err := data.Open(p)
		if err != nil {
			return err
		}
		defer src.Close()
		out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err != nil {
			return err
		}
		if _, err := io.Copy(out, src); err != nil {
			out.Close()
			return err
		}
		return out.Close()
	})
}
