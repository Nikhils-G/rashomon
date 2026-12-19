// Fuzz campaign fragments: ledger/fuzz/<pkg>.<Target>.json, written by
// tools/fuzzrun (one per fuzz target of the root module), and the number
// claims they give: targets fuzzed, total execs, total seconds, crashers.
package claims

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

// FuzzFragment is one target's run of tools/fuzzrun.
type FuzzFragment struct {
	Package        string `json:"package"`
	Target         string `json:"target"`
	Seconds        int    `json:"seconds"`
	Execs          int64  `json:"execs"`
	NewInteresting int    `json:"new_interesting"`
	Crashers       int    `json:"crashers"`
	Failure        string `json:"failure,omitempty"`
	GoVersion      string `json:"go_version"`
	CacheBefore    int    `json:"cache_corpus_before"`
	CacheAfter     int    `json:"cache_corpus_after"`
	SeedsBefore    int    `json:"testdata_corpus_before"`
	SeedsAfter     int    `json:"testdata_corpus_after"`
	Command        string `json:"command"`
	Finished       string `json:"finished_utc"`
	SourceSHA256   string `json:"source_sha256,omitempty"` // SourceHash of the code fuzzed
}

// FuzzFragments reads every ledger/fuzz/*.json in name order. None is no
// error; unknown fields, a missing target or zero execs are errors.
func FuzzFragments(root string) ([]FuzzFragment, error) {
	paths, err := filepath.Glob(filepath.Join(root, "ledger", "fuzz", "*.json"))
	if err != nil {
		return nil, err
	}
	var out []FuzzFragment
	for _, p := range paths {
		b, err := os.ReadFile(p)
		if err != nil {
			return nil, err
		}
		var f FuzzFragment
		dec := json.NewDecoder(bytes.NewReader(b))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&f); err != nil {
			return nil, fmt.Errorf("%s: %v", p, err)
		}
		if f.Target == "" || f.Package == "" || f.Execs <= 0 || f.Seconds <= 0 {
			return nil, fmt.Errorf("%s: no target, package, execs or seconds", p)
		}
		out = append(out, f)
	}
	return out, nil
}

// fuzzClaims adds fuzz-targets-run, fuzz-execs, fuzz-seconds, fuzz-min-seconds
// and fuzz-crashers when there is at least one fragment.
func fuzzClaims(m map[string]int64, frags []FuzzFragment) {
	if len(frags) == 0 {
		return
	}
	var execs, secs, crashers int64
	minSecs := int64(frags[0].Seconds)
	for _, f := range frags {
		execs += f.Execs
		secs += int64(f.Seconds)
		crashers += int64(f.Crashers)
		minSecs = min(minSecs, int64(f.Seconds))
	}
	m["fuzz-targets-run"] = int64(len(frags))
	m["fuzz-execs"] = execs
	m["fuzz-seconds"] = secs
	m["fuzz-min-seconds"] = minSecs
	m["fuzz-crashers"] = crashers
}
