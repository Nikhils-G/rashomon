// Families the driver adds to corpus.Families: F (the headline facts of the
// README table, PROTOCOL has no row for it) and D (testdata/hostile/**/*.env,
// PROTOCOL "Inputs"), both as corpus.Family values.
package main

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/Nikhils-G/rashomon/corpus"
)

// factLines are the five demo lines whose readings were checked by hand on
// the real programs on 17 Dec; demo.env holds them under one comment line.
var factLines = []string{
	`PASSWORD=p@ss#word$1`,
	`PRIVATE_KEY="line1\nline2"`,
	`QUOTED="abc"`,
	`CMD=$(echo ran-a-command)`,
	`NOTE=hello # comment`,
}

// familyF: cases 0-4 are each fact line alone as "<line>\n", case 5 is demo.env.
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

// familyD reads every *.env under dir, in sorted path order (not WalkDir
// order: "a-b/x.env" sorts before "a/x.env"). It also returns the paths, which
// the ledger records so a D case id can be traced back to its file.
func familyD(dir string) (corpus.Family, []string, error) {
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
		return corpus.Family{}, nil, err
	}
	sort.Strings(paths)
	files := make([][]byte, len(paths))
	for i, p := range paths {
		if files[i], err = os.ReadFile(p); err != nil {
			return corpus.Family{}, nil, err
		}
	}
	return corpus.Family{Name: "D", Count: len(files), File: func(i int) []byte { return files[i] }}, paths, nil
}

// family returns the family named in c, plus the D file paths.
func family(c config) (corpus.Family, []string, error) {
	switch c.family {
	case "F":
		f, err := familyF(c.demo)
		return f, nil, err
	case "D":
		return familyD(c.hostileDir)
	}
	if f, ok := corpus.FamilyByName(c.family); ok {
		return f, nil, nil
	}
	return corpus.Family{}, nil, fmt.Errorf("unknown family %q (want A, A2, B, C, E, D or F)", c.family)
}
