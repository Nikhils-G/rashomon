// Family R, the out-of-sample check: realistic .env files that were never
// used to build or tune the models, read by the seven real programs. Goes to
// internal/claims/familyr_test.go (package claims, next to claims_test.go,
// whose root, read and Ledger it uses).
package claims

import (
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/Nikhils-G/rashomon/corpus"
	"github.com/Nikhils-G/rashomon/reader"
)

// claim: family-r
// TestFamilyROutOfSample replays this build's models on every family R
// record and fails on any mismatch; ledger.json's R numbers must be that
// replay's (ledgercheck holds the rest of ledger.json to Measure).
func TestFamilyROutOfSample(t *testing.T) {
	rep, err := corpus.Replay(corpus.ReplayOptions{Dir: filepath.Join(root, "testdata", "real"), Models: reader.All(), Source: corpus.Sources{}, Family: "R"})
	if err != nil {
		t.Fatal(err)
	}
	if want := corpus.FamilyR().Count; rep.Cases != want {
		t.Errorf("%d family R cases recorded, want %d", rep.Cases, want)
	}
	for _, mm := range rep.Shortest {
		t.Errorf("%s %s: model %+v, real %+v, file %q", mm.Case, mm.Reader, mm.Model, mm.Real, mm.File)
	}
	var l Ledger
	if err := json.Unmarshal([]byte(read(t, "ledger.json")), &l); err != nil {
		t.Fatal(err)
	}
	if l.Claims["real-r-cases"] != int64(rep.Cases) {
		t.Errorf("ledger real-r-cases = %d, replay %d", l.Claims["real-r-cases"], rep.Cases)
	}
	for _, n := range reader.Names {
		c := rep.Readers[n]
		if c == nil || c.Matched+c.Mismatched+c.Unknown != rep.Cases {
			t.Errorf("%s: not every R case compared (%+v)", n, c)
			continue
		}
		if c.Mismatched != 0 {
			t.Errorf("%s: %d family R mismatches", n, c.Mismatched)
		}
		if l.Claims["r-"+n+"-mismatched"] != int64(c.Mismatched) || l.Claims["r-"+n+"-abstained"] != int64(c.Unknown) {
			t.Errorf("%s: ledger r-*-mismatched/abstained = %d/%d, replay %d/%d", n,
				l.Claims["r-"+n+"-mismatched"], l.Claims["r-"+n+"-abstained"], c.Mismatched, c.Unknown)
		}
	}
}
