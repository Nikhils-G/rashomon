// Record files on disk, and sparse records. A record file is gzip of
// canonical record lines in case order (docs/PROTOCOL.md "Canonical record").
// A sparse file, sparse-<family>-<from>-<to>.jsonl.gz, is a record file whose
// records hold only some readers: for the cases of a digest-only range, the
// real readings of the readers whose model abstains or disagrees there. Replay
// puts them into the chunk lines it rebuilds from the models, so the chunk
// digest checks every case of the chunk, those included.
package corpus

import (
	"bufio"
	"compress/gzip"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/Nikhils-G/rashomon/reader"
)

// SparseName is the file name of the sparse records of family cases [from, to).
func SparseName(family string, from, to int) string {
	return fmt.Sprintf("sparse-%s-%07d-%07d.jsonl.gz", family, from, to)
}

func isSparse(path string) bool { return strings.HasPrefix(filepath.Base(path), "sparse-") }

// ReadRecords calls fn for every record of a record file, in file order, with
// its 1-based line number. Parsing is strict (ParseRecord); errors name the
// file and line.
func ReadRecords(path string, fn func(line int, rec Record) error) error {
	fh, err := os.Open(path)
	if err != nil {
		return err
	}
	defer fh.Close()
	gz, err := gzip.NewReader(fh)
	if err != nil {
		return fmt.Errorf("%s: not a gzip file: %w", path, err)
	}
	sc := bufio.NewScanner(gz)
	sc.Buffer(make([]byte, 1<<20), 64<<20) // a D or C record can hold long values
	for n := 1; sc.Scan(); n++ {
		rec, err := ParseRecord(sc.Bytes())
		if err != nil {
			return fmt.Errorf("%s:%d: %w", path, n, err)
		}
		if err := fn(n, rec); err != nil {
			return fmt.Errorf("%s:%d: %w", path, n, err)
		}
	}
	if err := sc.Err(); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	return nil
}

// RecordWriter writes a record file: canonical lines, gzip with a zero
// header (the same records give the same bytes), to a temporary file that
// Close renames to the path, so a failed run leaves no partial file.
type RecordWriter struct {
	path string
	tmp  *os.File
	zw   *gzip.Writer
	bw   *bufio.Writer
}

// CreateRecords starts a record file at path.
func CreateRecords(path string) (*RecordWriter, error) {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".rec-")
	if err != nil {
		return nil, err
	}
	zw, _ := gzip.NewWriterLevel(tmp, gzip.BestCompression) // the level is valid
	return &RecordWriter{path: path, tmp: tmp, zw: zw, bw: bufio.NewWriter(zw)}, nil
}

// Write appends one record.
func (w *RecordWriter) Write(r Record) error {
	w.bw.Write(r.Canonical())
	return w.bw.WriteByte('\n')
}

// Close finishes the file and renames it into place. Abort removes it instead.
func (w *RecordWriter) Close() error {
	err := w.bw.Flush()
	if err == nil {
		err = w.zw.Close()
	}
	if err == nil {
		err = w.tmp.Chmod(0o644)
	}
	if err == nil {
		err = w.tmp.Sync()
	}
	if cerr := w.tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(w.tmp.Name(), w.path)
	}
	if err != nil {
		os.Remove(w.tmp.Name())
	}
	return err
}

// Abort drops the file.
func (w *RecordWriter) Abort() {
	w.tmp.Close()
	os.Remove(w.tmp.Name())
}

// readSparse loads sparse files, keyed by case ID. Records must be in
// increasing case order within a file, hold at least one reader, never hold
// Unknown, belong to the family the file is named for, and appear in one
// file only.
func readSparse(paths []string) (map[string]Record, error) {
	out := map[string]Record{}
	for _, path := range paths {
		fam, _, ok := strings.Cut(strings.TrimPrefix(filepath.Base(path), "sparse-"), "-")
		if !ok {
			return nil, fmt.Errorf("%s: a sparse file is named %s", path, SparseName("<family>", 0, 0))
		}
		last := -1
		err := ReadRecords(path, func(_ int, rec Record) error {
			f, i, _ := ParseCaseID(rec.Case) // ParseRecord checked it
			switch {
			case f != fam:
				return fmt.Errorf("sparse record %s in a file of family %s", rec.Case, fam)
			case i <= last:
				return fmt.Errorf("sparse record %s is out of case order", rec.Case)
			case len(rec.Out) == 0:
				return fmt.Errorf("sparse record %s holds no reader", rec.Case)
			}
			if _, dup := out[rec.Case]; dup {
				return fmt.Errorf("sparse record %s is in two sparse files", rec.Case)
			}
			for name, o := range rec.Out {
				if Abstains(o) {
					return fmt.Errorf("sparse reading %s/%s holds Unknown, which only models may emit", rec.Case, name)
				}
			}
			last = i
			out[rec.Case] = rec
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}

// Sparse cuts a full record down to the readers whose model, run on file,
// abstains or reads differently from the real reading: the readings a sparse
// file must hold so that the chunk digests can check every case. A reader
// without a model, or without a reading in rec (quarantined), is left out.
func Sparse(rec Record, file []byte, models []reader.Machine) Record {
	out := Record{Case: rec.Case, Out: map[string]reader.Outcome{}}
	for _, m := range models {
		real, ok := rec.Out[m.Name()]
		if !ok {
			continue
		}
		if got := reader.Run(m, file); Abstains(got) || !real.Equal(got) {
			out.Out[m.Name()] = real
		}
	}
	return out
}
