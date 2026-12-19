// Prover-versus-real fragments: ledger/provereal/<name>.json, written by
// tools/provereal, and the number claims they give. A fragment counts, per
// set of readers, the prover's answers over a fixed list of values and how
// many SAT witness files the real programs read back exactly. It holds case
// ids and lengths only, never value bytes. Probe and dry-run fragments are
// parsed (and so checked) but give no claims.
package claims

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

// ProveRealCase names one (set, value) pair without its bytes.
type ProveRealCase struct {
	Set  string `json:"set"`
	Case string `json:"case"` // for example A/0000123, demo/PASSWORD, secret/07
	Len  int    `json:"len"`  // value length in bytes
}

// ProveRealSet is the count for one reader set.
type ProveRealSet struct {
	Set          string   `json:"set"` // the reader names joined by "+"
	Readers      []string `json:"readers"`
	Values       int      `json:"values"`
	SAT          int      `json:"sat"`
	Impossible   int      `json:"impossible"`
	Undecided    int      `json:"undecided"`
	TimedOut     int      `json:"timed_out"` // answers cut by the time limit (these may differ between runs)
	Witnesses    int      `json:"witnesses"` // distinct SAT witness files
	ModelOK      int      `json:"model_ok"`  // witnesses every model of the set reads back exactly
	RealChecked  int      `json:"real_checked"`
	RealOK       int      `json:"real_ok"`
	RealMismatch int      `json:"real_mismatch"`
	Certified    int      `json:"certified,omitempty"`    // realistic sample: IMPOSSIBLE answers whose certificates all pass certcheck
	CertInvalid  int      `json:"cert_invalid,omitempty"` // and those with one missing or rejected (the rest: none found in the limits)
}

// SampleRealistic marks a fragment of tools/provereal -sample realistic.
const SampleRealistic = "realistic"

// ProveRealFragment is one run of tools/provereal.
type ProveRealFragment struct {
	Name             string          `json:"name"`
	Sample           string          `json:"sample,omitempty"` // SampleRealistic, or empty: family A, demo.env, 20 secrets
	Probe            bool            `json:"probe"`            // a small sample, not the measurement
	Dry              bool            `json:"dry"`              // models only, no real program ran
	Start            string          `json:"start"`
	Seconds          float64         `json:"seconds"`
	ImagesLockSHA256 string          `json:"images_lock_sha256"`
	SourceSHA256     string          `json:"source_sha256,omitempty"` // SourceHash of the code the prover ran on
	MaxStates        int             `json:"max_states"`
	TimeoutSeconds   float64         `json:"timeout_seconds"`
	Values           int             `json:"values"`
	Unavailable      []string        `json:"unavailable"`
	Sets             []ProveRealSet  `json:"sets"`
	FirstMismatches  []ProveRealCase `json:"first_mismatches"` // the first 20
}

// ProveRealFragments reads every ledger/provereal/*.json, in name order. None
// is no error. Unknown fields and counts that do not add up are errors.
func ProveRealFragments(root string) ([]ProveRealFragment, error) {
	paths, err := filepath.Glob(filepath.Join(root, "ledger", "provereal", "*.json"))
	if err != nil {
		return nil, err
	}
	var out []ProveRealFragment
	for _, p := range paths {
		b, err := os.ReadFile(p)
		if err != nil {
			return nil, err
		}
		f, err := parseProveReal(b)
		if err != nil {
			return nil, fmt.Errorf("%s: %v", p, err)
		}
		out = append(out, f)
	}
	return out, nil
}

func parseProveReal(b []byte) (ProveRealFragment, error) {
	var f ProveRealFragment
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&f); err != nil {
		return f, err
	}
	if f.Name == "" || len(f.Sets) == 0 || (f.Sample != "" && f.Sample != SampleRealistic) {
		return f, fmt.Errorf("no name, no sets or an unknown sample")
	}
	mismatches := 0
	for _, s := range f.Sets {
		switch {
		case s.Values != f.Values || s.SAT+s.Impossible+s.Undecided != s.Values:
			return f, fmt.Errorf("set %s: %d values, %d SAT + %d IMPOSSIBLE + %d UNDECIDED (fragment: %d values)", s.Set, s.Values, s.SAT, s.Impossible, s.Undecided, f.Values)
		case s.Witnesses > s.SAT || s.ModelOK > s.Witnesses || s.RealChecked > s.Witnesses || s.RealOK+s.RealMismatch != s.RealChecked:
			return f, fmt.Errorf("set %s: witness counts do not add up", s.Set)
		case s.Certified+s.CertInvalid > s.Impossible:
			return f, fmt.Errorf("set %s: %d certified + %d invalid, but %d IMPOSSIBLE", s.Set, s.Certified, s.CertInvalid, s.Impossible)
		case f.Dry && s.RealChecked > 0:
			return f, fmt.Errorf("set %s: a dry run checked %d witnesses with real programs", s.Set, s.RealChecked)
		}
		mismatches += s.RealMismatch
	}
	if len(f.FirstMismatches) != min(mismatches, 20) {
		return f, fmt.Errorf("%d mismatches but %d listed (want the first 20)", mismatches, len(f.FirstMismatches))
	}
	return f, nil
}

// proveRealClaims adds the prover-versus-real claims from the fragments that
// are neither probes nor dry runs, prover-real-* from the family A sample and
// prover-realistic-* from the realistic one; with none, it adds nothing.
// Witnesses and mismatches are summed, values is the largest value count.
func proveRealClaims(m map[string]int64, frags []ProveRealFragment) {
	for _, g := range []struct{ prefix, sample string }{{"prover-real-", ""}, {"prover-realistic-", SampleRealistic}} {
		sets := map[string]bool{}
		var values, witnesses, mismatches, impossible, certified, undecided int64
		n := 0
		for _, f := range frags {
			if f.Probe || f.Dry || f.Sample != g.sample {
				continue
			}
			n++
			values = max(values, int64(f.Values))
			for _, s := range f.Sets {
				sets[s.Set] = true
				witnesses += int64(s.RealChecked)
				mismatches += int64(s.RealMismatch)
				impossible += int64(s.Impossible)
				certified += int64(s.Certified)
				undecided += int64(s.Undecided)
			}
		}
		if n == 0 {
			continue
		}
		m[g.prefix+"values"] = values
		m[g.prefix+"sets"] = int64(len(sets))
		m[g.prefix+"witnesses"] = witnesses
		m[g.prefix+"mismatches"] = mismatches
		m[g.prefix+"impossible"] = impossible // answers with no line to read back
		m[g.prefix+"undecided"] = undecided
		if g.sample == SampleRealistic { // only this sample checks certificates
			m[g.prefix+"certified"] = certified
		}
	}
}
