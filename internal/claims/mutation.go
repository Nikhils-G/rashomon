// Mutation testing fragments: ledger/mutation/<pkg>.json, written by
// tools/mutate (one per package of the trusted core), and the number claims
// they give, summed over the packages: mutants, killed, survived, invalid.
package claims

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// MutationSite is one mutant a fragment lists as a survivor.
type MutationSite struct {
	File string `json:"file"`
	Line int    `json:"line"`
	Col  int    `json:"col"`
	Op   string `json:"op"`
	From string `json:"from"`
	To   string `json:"to"`
	Why  string `json:"why"`
}

// MutationFragment is one package's run of tools/mutate. Killed includes
// Timeouts, and Killed + Survived + Invalid = Mutants.
type MutationFragment struct {
	Package   string         `json:"package"`
	Files     []string       `json:"files"`
	Every     int            `json:"every"`
	Mutants   int            `json:"mutants"`
	Killed    int            `json:"killed"`
	Timeouts  int            `json:"timeouts"`
	Survived  int            `json:"survived"`
	Invalid   int            `json:"invalid"`
	Seconds   int            `json:"seconds"`
	GoVersion string         `json:"go_version"`
	Command   string         `json:"command"`
	TimeoutS  int            `json:"timeout_seconds"`
	Finished  string         `json:"finished_utc"`
	TimedOut  []string       `json:"timed_out"`
	Survivors []MutationSite `json:"survivors"`
	// SourceSHA256 is SourceHash of the code mutated (absent in older fragments).
	SourceSHA256 string `json:"source_sha256,omitempty"`
}

// MutationFragments reads every ledger/mutation/*.json in name order, except
// survivors.json (the reasons tools/mutate merges in). None is no error;
// unknown fields, counts that do not add up, a fragment named after another
// package, or a path that is absolute or outside the package are errors.
func MutationFragments(root string) ([]MutationFragment, error) {
	paths, err := filepath.Glob(filepath.Join(root, "ledger", "mutation", "*.json"))
	if err != nil {
		return nil, err
	}
	var out []MutationFragment
	for _, p := range paths {
		if filepath.Base(p) == "survivors.json" {
			continue
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return nil, err
		}
		var f MutationFragment
		dec := json.NewDecoder(bytes.NewReader(b))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&f); err != nil {
			return nil, fmt.Errorf("%s: %v", p, err)
		}
		switch {
		case f.Package == "" || filepath.Base(p) != strings.ReplaceAll(f.Package, "/", ".")+".json":
			return nil, fmt.Errorf("%s: package %q does not match the file name", p, f.Package)
		case len(f.Files) == 0 || f.Mutants <= f.Invalid || f.Every < 1:
			return nil, fmt.Errorf("%s: no files, no valid mutant, or every %d", p, f.Every)
		case f.Killed < 0 || f.Survived < 0 || f.Invalid < 0 || f.Killed+f.Survived+f.Invalid != f.Mutants:
			return nil, fmt.Errorf("%s: killed %d + survived %d + invalid %d is not %d mutants", p, f.Killed, f.Survived, f.Invalid, f.Mutants)
		case f.Timeouts < 0 || f.Timeouts > f.Killed || len(f.TimedOut) != f.Timeouts || len(f.Survivors) != f.Survived:
			return nil, fmt.Errorf("%s: the timed_out or survivors list does not match its count", p)
		}
		files := append([]string{}, f.Files...)
		for _, s := range f.Survivors {
			files = append(files, s.File)
		}
		for _, file := range files {
			if !strings.HasPrefix(file, f.Package+"/") {
				return nil, fmt.Errorf("%s: %q is not a file of package %s", p, file, f.Package)
			}
		}
		out = append(out, f)
	}
	return out, nil
}

// mutationClaims adds mutation-mutants, mutation-killed, mutation-survived and
// mutation-invalid, summed over the packages, when there is at least one fragment.
func mutationClaims(m map[string]int64, frags []MutationFragment) {
	if len(frags) == 0 {
		return
	}
	var mutants, killed, survived, invalid int64
	for _, f := range frags {
		mutants += int64(f.Mutants)
		killed += int64(f.Killed)
		survived += int64(f.Survived)
		invalid += int64(f.Invalid)
	}
	m["mutation-mutants"] = mutants
	m["mutation-killed"] = killed
	m["mutation-survived"] = survived
	m["mutation-invalid"] = invalid
}
