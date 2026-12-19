package prove

import (
	"testing"
	"time"

	"github.com/Nikhils-G/rashomon/certcheck"
	"github.com/Nikhils-G/rashomon/corpus"
	"github.com/Nikhils-G/rashomon/reader"
)

// FuzzProve: over the real models, any SAT spelling reads back as the value
// with every selected model (checked here with reader.Run, not with ReadsBack),
// and any IMPOSSIBLE answer over all 256 bytes yields a certificate that
// certcheck accepts. mask picks the readers (bit i = reader.Names[i]).
func FuzzProve(f *testing.F) {
	for _, s := range []struct {
		v    string
		mask uint8
	}{
		{"abc", 0x7f}, {"a#b", 0x11}, {"'", 0x01}, {g1Value, 0x12}, {"a\nb", 0x10},
		{"", 0x7f}, {"$HOME", 0x7f}, {"a b", 0x48}, {`"q"`, 0x09}, {"x\\", 0x20},
	} {
		f.Add([]byte(s.v), s.mask)
	}
	all := reader.All()
	if len(all) != len(reader.Names) {
		f.Fatalf("%d models registered, want %d", len(all), len(reader.Names))
	}
	// Each prover call also stops at a deadline: without it the seeds
	// 1f797b972e002efa and 3e084caa94d4d66c (all 7 readers, 127 subsets in
	// MinimalConflicts) took 10-12 s, over the fuzzer's 10 s hang limit. An
	// answer cut by the deadline is Undecided, which no check below trusts.
	lim := Limits{MaxStates: 1_000}
	callTime := 800 * time.Millisecond
	if testing.Short() {
		callTime = 100 * time.Millisecond // keeps the two slow seeds cheap in go test -short
	}
	within := func() Limits { l := lim; l.Deadline = time.Now().Add(callTime); return l }
	f.Fuzz(func(t *testing.T, value []byte, mask uint8) {
		if len(value) > 8 {
			value = value[:8]
		}
		var ms []reader.Machine
		for i, m := range all {
			if mask&(1<<i) != 0 {
				ms = append(ms, m)
			}
		}
		if len(ms) == 0 {
			return
		}
		r := Solve("K", value, ms, within())
		switch r.Status {
		case SAT:
			file := append(append([]byte("K="), r.Spelling...), "\n"+corpus.Sentinel...)
			want := reader.Outcome{OK: true, Vars: []reader.Var{{Key: "K", Kind: reader.Value, Val: string(value)}, {Key: "Z", Kind: reader.Value, Val: "end"}}}
			for _, m := range ms {
				if got := reader.Run(m, file); !got.Equal(want) {
					t.Fatalf("%v: SAT spelling %q for %q: %s reads %+v", names(ms), r.Spelling, value, m.Name(), got)
				}
			}
		case Impossible:
			if r.Alphabet != nil {
				t.Fatalf("IMPOSSIBLE over a restricted alphabet")
			}
			for _, s := range []string{string(value), "'" + string(value) + "'", `"` + string(value) + `"`} {
				if ReadsBack("K", value, []byte(s), ms) {
					t.Fatalf("%v: IMPOSSIBLE for %q, but %q reads back", names(ms), value, s)
				}
			}
			// Solve's one-reader check answers with that reader's tree only, so
			// certify as the CLI does: every minimal set of MinimalConflicts.
			mc := MinimalConflicts("K", value, ms, within())
			if len(mc.Minimal) == 0 && len(mc.Undecided) == 0 {
				t.Fatalf("%v: IMPOSSIBLE for %q, but no minimal set", names(ms), value)
			}
			for i, set := range mc.Minimal {
				sub := make([]reader.Machine, len(set))
				for j, k := range set {
					sub[j] = ms[k]
				}
				c, ok := Certificate("K", value, sub, mc.Proofs[i])
				if !ok {
					t.Fatal("no certificate for an IMPOSSIBLE answer")
				}
				if err := certcheck.Check(c, value); err != nil {
					t.Fatalf("%v: certcheck rejects the certificate for %q: %v", names(sub), value, err)
				}
			}
		}
	})
}
