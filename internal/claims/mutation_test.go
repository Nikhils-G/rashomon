// Tests for the mutation testing fragments: every package of the trusted core
// has one, its tests kill at least 95% of the valid mutants, and every
// survivor has a written reason.
package claims

import "testing"

// claim: mutation
func TestMutation(t *testing.T) {
	frags, err := MutationFragments(root)
	if err != nil {
		t.Fatal(err)
	}
	src, err := SourceHash(root)
	if err != nil {
		t.Fatal(err)
	}
	have := map[string]bool{}
	var valid, killed int
	for _, f := range frags {
		have[f.Package] = true
		if f.SourceSHA256 != "" && f.SourceSHA256 != src {
			t.Errorf("%s was measured on other code (source %s, now %s): run go run ./tools/mutate again", f.Package, f.SourceSHA256[:12], src[:12])
		}
		valid += f.Mutants - f.Invalid
		killed += f.Killed
		for _, s := range f.Survivors {
			if s.Why == "" {
				t.Errorf("%s: survivor %s:%d:%d %s -> %s has no reason in ledger/mutation/survivors.json", f.Package, s.File, s.Line, s.Col, s.From, s.To)
			}
		}
	}
	for _, p := range []string{"reader", "prove", "certcheck"} {
		if !have[p] {
			t.Errorf("no fragment for %s in ledger/mutation (run go run ./tools/mutate)", p)
		}
	}
	if killed*100 < valid*95 {
		t.Errorf("the tests kill %d of %d valid mutants, under 95%%", killed, valid)
	}
}
