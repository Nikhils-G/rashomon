// Command replay checks the reader models against the committed real-program
// readings (corpus.Replay) and prints, per reader, matched / mismatched /
// unknown counts, the digest checks and the shortest mismatches as byte-level
// diffs. Exit status: 0 all good, 1 a mismatch or a differing digest, 2 the
// testdata or the arguments are missing or bad.
//
//	go run ./tools/replay [-dir testdata/real] [-reader bash,systemd] [-only-family A] [-show 20]
//
// Families D and F are rebuilt exactly as the driver builds them
// (oracle/run/families.go, which is package main and cannot be imported).
package main

import (
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/Nikhils-G/rashomon/corpus"
	_ "github.com/Nikhils-G/rashomon/models/all"
	"github.com/Nikhils-G/rashomon/reader"
)

func main() { os.Exit(run(os.Args[1:], reader.All(), os.Stdout, os.Stderr)) }

func run(args []string, models []reader.Machine, stdout, stderr io.Writer) int {
	fl := flag.NewFlagSet("replay", flag.ContinueOnError)
	fl.SetOutput(stderr)
	dir := fl.String("dir", "testdata/real", "records, digests and quarantine files")
	only := fl.String("reader", "", "comma-separated readers to check (default: every registered model)")
	family := fl.String("only-family", "", "check only this family (A, A2, B, C, D, E or F)")
	show := fl.Int("show", 20, "how many shortest mismatches to print")
	hostile := fl.String("hostile", "testdata/hostile", "family D fixtures")
	demo := fl.String("demo", "demo.env", "family F source")
	if err := fl.Parse(args); err != nil {
		return 2
	}
	if *only != "" {
		var picked []reader.Machine
		for _, n := range strings.Split(*only, ",") {
			m, ok := find(models, n)
			if !ok {
				fmt.Fprintf(stderr, "replay: no model for reader %q (want one of %s)\n", n, strings.Join(reader.Names, ", "))
				return 2
			}
			picked = append(picked, m)
		}
		models = picked
	}
	if len(models) == 0 {
		fmt.Fprintln(stderr, "replay: no models are registered (models/all imports none yet)")
		return 2
	}
	rep, err := corpus.Replay(corpus.ReplayOptions{Dir: *dir, Models: models, Source: newSource(*hostile, *demo), Family: *family, Show: *show})
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 2
	}
	rep.WriteReport(stdout)
	if rep.Failed() {
		return 1
	}
	return 0
}

func find(ms []reader.Machine, name string) (reader.Machine, bool) {
	for _, m := range ms {
		if m.Name() == name {
			return m, true
		}
	}
	return nil, false
}

// source serves the generated families plus D and F. A D or F build error is
// only reported when a D or F case is actually needed.
type source struct {
	corpus.Sources
	errs map[string]error
}

func newSource(hostile, demo string) source {
	s := source{errs: map[string]error{}}
	if d, err := familyD(hostile); err != nil {
		s.errs["D"] = err
	} else {
		s.Sources = append(s.Sources, d)
	}
	if f, err := familyF(demo); err != nil {
		s.errs["F"] = err
	} else {
		s.Sources = append(s.Sources, f)
	}
	return s
}

func (s source) File(family string, i int) ([]byte, error) {
	if err := s.errs[family]; err != nil {
		return nil, fmt.Errorf("family %s: %w", family, err)
	}
	return s.Sources.File(family, i)
}

// factLines: keep in sync with oracle/run/families.go factLines.
var factLines = []string{
	`PASSWORD=p@ss#word$1`,
	`PRIVATE_KEY="line1\nline2"`,
	`QUOTED="abc"`,
	`CMD=$(echo ran-a-command)`,
	`NOTE=hello # comment`,
}

// familyF mirrors oracle/run/families.go familyF: cases 0-4 are each fact
// line alone as "<line>\n", case 5 is the whole demo file.
func familyF(demo string) (corpus.Family, error) {
	whole, err := os.ReadFile(demo)
	if err != nil {
		return corpus.Family{}, err
	}
	files := make([][]byte, 0, len(factLines)+1)
	for _, l := range factLines {
		if !strings.Contains(string(whole), l+"\n") {
			return corpus.Family{}, fmt.Errorf("%s no longer holds the line %q", demo, l)
		}
		files = append(files, []byte(l+"\n"))
	}
	files = append(files, whole)
	return corpus.Family{Name: "F", Count: len(files), File: func(i int) []byte { return files[i] }}, nil
}

// familyD mirrors oracle/run/families.go familyD: every regular *.env under
// dir, in sorted full-path order.
func familyD(dir string) (corpus.Family, error) {
	var paths []string
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.Type().IsRegular() && strings.HasSuffix(p, ".env") {
			paths = append(paths, p)
		}
		return nil
	})
	if err != nil {
		return corpus.Family{}, err
	}
	sort.Strings(paths)
	files := make([][]byte, len(paths))
	for i, p := range paths {
		if files[i], err = os.ReadFile(p); err != nil {
			return corpus.Family{}, err
		}
	}
	return corpus.Family{Name: "D", Count: len(files), File: func(i int) []byte { return files[i] }}, nil
}
