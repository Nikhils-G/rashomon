// Replays real bash readings (canonical records) through the model. It reads
// testdata/real/*.jsonl and *.jsonl.gz when present, plus any files listed in
// RASHOMON_BASH_RECORDS (comma-separated). Only generated families are replayed,
// because their case bytes are rebuilt from corpus.FamilyByName.
package bash

import (
	"bufio"
	"compress/gzip"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Nikhils-G/rashomon/corpus"
	"github.com/Nikhils-G/rashomon/reader"
)

func recordFiles() []string {
	var fs []string
	for _, pat := range []string{"*.jsonl", "*.jsonl.gz"} {
		m, _ := filepath.Glob(filepath.Join("..", "..", "testdata", "real", pat))
		fs = append(fs, m...)
	}
	if extra := os.Getenv("RASHOMON_BASH_RECORDS"); extra != "" {
		fs = append(fs, strings.Split(extra, ",")...)
	}
	return fs
}

// compare is exact except for keys the model marks Unknown; a model outcome
// with any Unknown key also abstains on the Exec flag, and one the model lost
// track of as a whole (Outcome.Unknown) abstains on everything, as in
// corpus.Abstains.
func compare(model, real reader.Outcome) (ok bool, abstained int) {
	if model.Unknown {
		return true, 1
	}
	if model.OK != real.OK {
		return false, 0
	}
	rv := map[string]reader.Var{}
	for _, v := range real.Vars {
		rv[v.Key] = v
	}
	for _, v := range model.Vars {
		if v.Kind == reader.Unknown {
			abstained++
			delete(rv, v.Key)
			continue
		}
		if r, in := rv[v.Key]; !in || r != v {
			return false, abstained
		}
		delete(rv, v.Key)
	}
	if len(rv) > 0 {
		return false, abstained
	}
	return abstained > 0 || model.Exec == real.Exec, abstained
}

func TestRealRecords(t *testing.T) {
	files := recordFiles()
	if len(files) == 0 {
		t.Skip("no real records yet (testdata/real is empty)")
	}
	m := Machine{}
	fams := map[string]corpus.Family{}
	var cases, bad, abst int
	for _, f := range files {
		fh, err := os.Open(f)
		if err != nil {
			t.Fatal(err)
		}
		var r io.Reader = fh
		if strings.HasSuffix(f, ".gz") {
			if r, err = gzip.NewReader(fh); err != nil {
				t.Fatal(err)
			}
		}
		sc := bufio.NewScanner(r)
		sc.Buffer(make([]byte, 1<<20), 1<<26)
		for sc.Scan() {
			rec, err := corpus.ParseRecord(sc.Bytes())
			if err != nil {
				t.Fatalf("%s: %v", f, err)
			}
			real, has := rec.Out["bash"]
			if !has {
				continue
			}
			fam, i, _ := corpus.ParseCaseID(rec.Case)
			family, known := fams[fam]
			if !known {
				family, known = corpus.FamilyByName(fam) // slow: build each family once
				fams[fam] = family
			}
			if !known || family.File == nil || i >= family.Count {
				continue
			}
			src := family.File(i)
			got := reader.Run(m, src)
			cases++
			ok, a := compare(got, real)
			if a > 0 {
				abst++
			}
			if !ok {
				bad++
				if bad <= 40 {
					t.Errorf("%s %q:\n model %+v\n real  %+v", rec.Case, src, got, real)
				}
			}
		}
		fh.Close()
		if err := sc.Err(); err != nil {
			t.Fatal(err)
		}
	}
	t.Logf("bash: %d cases, %d mismatches, %d with an Unknown key (%.2f%%)", cases, bad, abst, 100*float64(abst)/float64(max(cases, 1)))
}
