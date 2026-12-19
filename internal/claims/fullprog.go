// Full-program comparison fragments: ledger/fullprog/<name>.json, written by
// tools/fullprog. Each compares a reader's in-process harness (oracle/harness)
// with the whole program (oracle/fullprog) on the same cases. A measured
// fragment gives fullprog-<reader>-{cases,same,differ} (env0 and env1 merged
// as the driver merges them) or, from a run with -env0,
// fullprog-env0-<reader>-{cases,same,differ} (the empty environment alone).
package claims

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"github.com/Nikhils-G/rashomon/reader"
)

// FullProgFragment is one run of tools/fullprog.
type FullProgFragment struct {
	Name             string           `json:"name"`
	Probe            bool             `json:"probe"`
	Env0             bool             `json:"env0,omitempty"` // env0 alone: no env1 reading, no merge
	Start            string           `json:"start"`
	Seconds          float64          `json:"seconds"`
	ImagesLockSHA256 string           `json:"images_lock_sha256"`
	SampleD          int              `json:"sample_d"`
	SampleF          int              `json:"sample_f"`
	SampleA          int              `json:"sample_a"`
	Cases            int              `json:"cases"`
	Readers          []FullProgCounts `json:"readers"`
}

// FullProgCounts is one reader's comparison. Same + Differ + Unavailable = Cases.
type FullProgCounts struct {
	Reader       string   `json:"reader"`
	InProcess    string   `json:"in_process"` // the in-process harness's --version
	Full         string   `json:"full"`       // the full-program harness's --version
	Cases        int      `json:"cases"`
	Same         int      `json:"same"`
	Differ       int      `json:"differ"`
	Unavailable  int      `json:"unavailable"`
	FirstDiffers []string `json:"first_differs"` // the first 20 case ids
}

// FullProgFragments reads every ledger/fullprog/*.json in name order. None is
// no error. Unknown fields, counts that do not add up, an unknown reader, or a
// reader measured twice (twice in one fragment, or in two measured fragments
// of the same kind) are errors.
func FullProgFragments(root string) ([]FullProgFragment, error) {
	paths, err := filepath.Glob(filepath.Join(root, "ledger", "fullprog", "*.json"))
	if err != nil {
		return nil, err
	}
	var out []FullProgFragment
	measured := map[string]bool{}
	for _, p := range paths {
		b, err := os.ReadFile(p)
		if err != nil {
			return nil, err
		}
		var f FullProgFragment
		dec := json.NewDecoder(bytes.NewReader(b))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&f); err != nil {
			return nil, fmt.Errorf("%s: %v", p, err)
		}
		if !f.Probe && f.Cases != f.SampleD+f.SampleF+f.SampleA {
			return nil, fmt.Errorf("%s: %d cases, but the sample is %d+%d+%d", p, f.Cases, f.SampleD, f.SampleF, f.SampleA)
		}
		seen := map[string]bool{}
		for _, c := range f.Readers {
			switch {
			case !slices.Contains(reader.Names, c.Reader):
				return nil, fmt.Errorf("%s: unknown reader %q", p, c.Reader)
			case seen[c.Reader]:
				return nil, fmt.Errorf("%s: reader %s twice", p, c.Reader)
			case c.Cases != f.Cases || c.Same+c.Differ+c.Unavailable != c.Cases:
				return nil, fmt.Errorf("%s: %s counts do not add up to %d cases", p, c.Reader, f.Cases)
			case len(c.FirstDiffers) != min(c.Differ, 20):
				return nil, fmt.Errorf("%s: %s lists %d first differences for %d", p, c.Reader, len(c.FirstDiffers), c.Differ)
			}
			seen[c.Reader] = true
			if k := fullProgKey(f, c); !f.Probe {
				if measured[k] {
					return nil, fmt.Errorf("%s: %s is measured in two fragments", p, k)
				}
				measured[k] = true
			}
		}
		out = append(out, f)
	}
	return out, nil
}

// fullProgKey is the claim prefix of one reader of one fragment.
func fullProgKey(f FullProgFragment, c FullProgCounts) string {
	if f.Env0 {
		return "fullprog-env0-" + c.Reader
	}
	return "fullprog-" + c.Reader
}

// fullProgClaims adds the counts of every reader of every measured (not probe)
// fragment. A reader with unavailable cases gives no claim.
func fullProgClaims(m map[string]int64, frags []FullProgFragment) {
	for _, f := range frags {
		if f.Probe {
			continue
		}
		for _, c := range f.Readers {
			if c.Unavailable > 0 {
				continue
			}
			k := fullProgKey(f, c)
			m[k+"-cases"], m[k+"-same"], m[k+"-differ"] = int64(c.Cases), int64(c.Same), int64(c.Differ)
		}
	}
}
