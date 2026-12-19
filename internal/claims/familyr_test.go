// Families R and S, the out-of-sample checks: realistic .env files read by
// the seven real programs. R was generated after the models were built; the
// bash model was then extended for two constructs R showed (an unquoted &
// and ${NAME:-word}), and S, the same generator with a new seed, was
// recorded after that change, so S is out of sample for it too.
package claims

import (
	"encoding/json"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/Nikhils-G/rashomon/corpus"
	"github.com/Nikhils-G/rashomon/reader"
)

// claim: family-r, family-s, family-t
// TestFamilyROutOfSample replays this build's models on every family R and
// S record and fails on any mismatch; ledger.json's R and S numbers must be
// that replay's (ledgercheck holds the rest of ledger.json to Measure).
func TestFamilyROutOfSample(t *testing.T) {
	for _, fam := range []corpus.Family{corpus.FamilyR(), corpus.FamilyS(), corpus.FamilyT()} {
		t.Run(fam.Name, func(t *testing.T) { outOfSample(t, fam) })
	}
}

// claim: family-t
// TestFamilyTSeed: family T's seed is the model code's hash, so no change to
// these models can have been made after seeing T (it would change T).
func TestFamilyTSeed(t *testing.T) {
	h, err := ModelHash(root)
	if err != nil {
		t.Fatal(err)
	}
	want, err := strconv.ParseUint(h[:16], 16, 64)
	if err != nil {
		t.Fatal(err)
	}
	if corpus.SeedT != want {
		t.Fatalf("the model code changed since family T was recorded: set SeedT = %#x in corpus/familyr.go, record T again (nice -n 15 go run ./oracle/run -family T -twice -workers 4), then go run ./cmd/ledger", want)
	}
}

func outOfSample(t *testing.T, fam corpus.Family) {
	p := strings.ToLower(fam.Name)
	rep, err := corpus.Replay(corpus.ReplayOptions{Dir: filepath.Join(root, "testdata", "real"), Models: reader.All(), Source: corpus.Sources{}, Family: fam.Name})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Cases != fam.Count {
		t.Errorf("%d family %s cases recorded, want %d", rep.Cases, fam.Name, fam.Count)
	}
	for _, mm := range rep.Shortest {
		t.Errorf("%s %s: model %+v, real %+v, file %q", mm.Case, mm.Reader, mm.Model, mm.Real, mm.File)
	}
	var l Ledger
	if err := json.Unmarshal([]byte(read(t, "ledger.json")), &l); err != nil {
		t.Fatal(err)
	}
	if l.Claims["real-"+p+"-cases"] != int64(rep.Cases) {
		t.Errorf("ledger real-%s-cases = %d, replay %d", p, l.Claims["real-"+p+"-cases"], rep.Cases)
	}
	for _, n := range reader.Names {
		c := rep.Readers[n]
		if c == nil || c.Matched+c.Mismatched+c.Unknown != rep.Cases {
			t.Errorf("%s: not every %s case compared (%+v)", n, fam.Name, c)
			continue
		}
		if c.Mismatched != 0 {
			t.Errorf("%s: %d family %s mismatches", n, c.Mismatched, fam.Name)
		}
		if l.Claims[p+"-"+n+"-mismatched"] != int64(c.Mismatched) || l.Claims[p+"-"+n+"-abstained"] != int64(c.Unknown) {
			t.Errorf("%s: ledger %s-*-mismatched/abstained = %d/%d, replay %d/%d", n, p,
				l.Claims[p+"-"+n+"-mismatched"], l.Claims[p+"-"+n+"-abstained"], c.Mismatched, c.Unknown)
		}
	}
}
