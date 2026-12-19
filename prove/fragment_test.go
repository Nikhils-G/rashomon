// Tests of the fragment's edges: OpUnknown, the self-reference exclusion of
// "shortest", the time limit, and an exhaustive differential test of every
// model's Canon on short spellings.
package prove

import (
	"strings"
	"testing"
	"time"

	"github.com/Nikhils-G/rashomon/corpus"
	"github.com/Nikhils-G/rashomon/models/bash"
	"github.com/Nikhils-G/rashomon/models/pydotenv"
	"github.com/Nikhils-G/rashomon/reader"
)

// TestOpUnknownNeverSAT: a reader that loses track of the file (OpUnknown)
// never lets a spelling through, and turns IMPOSSIBLE into UNDECIDED.
func TestOpUnknownNeverSAT(t *testing.T) {
	if o := reader.Run(mLost, []byte("K=a|b\n")); !o.Unknown {
		t.Fatalf("the test machine does not emit OpUnknown: %+v", o)
	}
	for _, f := range []func() Result{
		func() Result { return Search(testKey, []byte("a|b"), []reader.Machine{mLost}, Limits{}) },
		func() Result { return Solve(testKey, []byte("a|b"), []reader.Machine{mLost}, Limits{}) },
	} {
		r := f()
		if r.Status != Undecided || len(r.Unknown) != 1 || r.Unknown[0] != "lost" {
			t.Errorf("value a|b: got %v %q unknown %v reason %q", r.Status, r.Spelling, r.Unknown, r.Reason)
		}
	}
	if r := Solve(testKey, []byte("ab"), []reader.Machine{mLost}, Limits{}); r.Status != SAT || string(r.Spelling) != "ab" {
		t.Errorf("value ab: got %v %q", r.Status, r.Spelling)
	}
	// A conflict with an OpUnknown reader is never certified.
	c := MinimalConflicts(testKey, []byte("a|b"), []reader.Machine{mLost, mRaw}, Limits{})
	if len(c.Minimal) != 0 || len(c.Undecided) == 0 {
		t.Errorf("conflicts %+v", c)
	}
}

// TestSelfReferenceIsOutsideFragment documents the exclusion in the package
// comment: a spelling that assigns the key and then references it reads back
// and is shorter than the answer Solve calls shortest within the fragment.
func TestSelfReferenceIsOutsideFragment(t *testing.T) {
	ms := []reader.Machine{pydotenv.Machine{}, bash.Machine{}}
	value := []byte(strings.Repeat("a", 64))
	self := []byte("aaaaaaaa\nK=${K}${K}${K}${K}${K}${K}${K}${K}")
	if !ReadsBack("K", value, self, ms) {
		t.Fatal("the self-referencing spelling no longer reads back; update the package comment")
	}
	r := Solve("K", value, ms, Limits{})
	if r.Status != SAT || !r.Shortest || len(r.Spelling) != len(value) || len(self) >= len(r.Spelling) {
		t.Fatalf("got %v shortest %v len %d", r.Status, r.Shortest, len(r.Spelling))
	}
	// Why it is outside: each reader commits K twice, first with a wrong value.
	for _, m := range ms {
		_, evs := reader.Trace(m, append(append([]byte("K="), self...), "\n"+corpus.Sentinel...))
		commits := 0
		for _, e := range evs {
			if e.Op == reader.OpCommit {
				commits++
			}
		}
		if commits != 3 { // K, K again, Z
			t.Errorf("%s: %d commits, want 3", m.Name(), commits)
		}
		if v := pathAccepts(m, "K", value, self); v != dead {
			t.Errorf("%s: the prover's path gives %v, want dead", m.Name(), v)
		}
	}
}

func TestDeadline(t *testing.T) {
	// The trim machine without Canon has infinitely many states: only a limit stops it.
	lim := Limits{MaxStates: 1 << 30, Deadline: time.Now().Add(50 * time.Millisecond)}
	t0 := time.Now()
	r := Solve(testKey, []byte("a#b"), []reader.Machine{noCanon{mTrim}, mHashcut}, lim)
	if r.Status != Undecided || r.Stop != TimeLimit || !strings.HasPrefix(r.Reason, "time limit reached") {
		t.Errorf("got %v %q", r.Status, r.Reason)
	}
	if d := time.Since(t0); d > 10*time.Second {
		t.Errorf("took %v after a 50 ms deadline", d)
	}
}

// TestCanonDifferential: for every spelling up to canonLen bytes over a
// hostile alphabet, the prover's path through each real model gives the same
// verdict with Canon as without it, for the value the model reads (and for
// that value plus a blank, so a capped buffer that might be emitted is
// exercised). The path without Canon is the exact model; Canon may only turn
// a verdict into unknown (python-dotenv forgets values a replay would need),
// which costs an answer but never makes one wrong.
func TestCanonDifferential(t *testing.T) {
	if testing.Short() {
		t.Skip("exhaustive; about 15 s")
	}
	const hostile = "\t\n\r \"#$'\\`={}aK"
	const canonLen = 4
	for _, m := range reader.All() {
		if _, ok := m.(reader.Bounded); !ok {
			continue
		}
		m := m
		t.Run(m.Name(), func(t *testing.T) {
			t.Parallel()
			n := 0
			brute(hostile, canonLen, func(s []byte) bool {
				o := reader.Run(m, append(append([]byte("K="), s...), "\n"+corpus.Sentinel...))
				val := "a"
				for _, v := range o.Vars {
					if v.Key == "K" && v.Kind == reader.Value {
						val = v.Val
					}
				}
				for _, v := range []string{val, val + " "} {
					exact := pathAccepts(noCanon{m}, "K", []byte(v), s)
					if got := pathAccepts(m, "K", []byte(v), s); got != exact && got != unknown {
						t.Fatalf("%q for value %q: %v with Canon, %v without", s, v, got, exact)
					}
				}
				n++
				return true
			})
			t.Logf("%d spellings", n)
		})
	}
}

// TestCanonKeysDifferential: the same check for reader.KeyBounded models, over
// an alphabet of the bytes that decide a key (separators, name and non-name
// bytes, blanks, CR, the first bytes of NBSP and U+3000), for the key K and
// for the sentinel's own key Z (whose sentinel is Z0), and for spellings that
// already opened a second line with a prefix of either key (or of python-
// dotenv's "export"). systemd also gets bytes that decide a UTF-8 class: a
// stray continuation byte, the last one of U+FFFF, and the leads of the
// surrogates and of plane 16 (its CanonKeys collapses non-ASCII keys and
// unfinished sequences in values). Up to the
// over-approximation reader.KeyBounded allows (none on spellings this short),
// CanonKeys gives the verdict of the exact model, or unknown.
func TestCanonKeysDifferential(t *testing.T) {
	if testing.Short() {
		t.Skip("exhaustive; about 20 s")
	}
	const keyAlpha = "\n\r \t=#'\"\\aKZ0_-\xc2\xa0\xe3\x80"
	extra := map[string]string{"systemd": "\xbf\xed\xf4"}
	for _, m := range reader.All() {
		if _, ok := m.(reader.KeyBounded); !ok {
			continue
		}
		m, keyAlpha := m, keyAlpha+extra[m.Name()]
		t.Run(m.Name(), func(t *testing.T) {
			t.Parallel()
			n := 0
			for _, key := range []string{"K", "Z"} {
				for _, pre := range []string{"", "a\n", "a\nK", "a\nZ", "a\nexport"} {
					maxLen := 4
					if pre != "" {
						maxLen = 3
					}
					brute(keyAlpha, maxLen, func(w []byte) bool {
						s := append([]byte(pre), w...)
						tail := "\n" + Sentinel(key).Key + "=" + Sentinel(key).Val + "\n"
						o := reader.Run(m, append(append([]byte(key+"="), s...), tail...))
						val := "a"
						for _, v := range o.Vars {
							if v.Key == key && v.Kind == reader.Value {
								val = v.Val
							}
						}
						for _, v := range []string{val, val + " "} {
							exact := pathAccepts(noCanon{m}, key, []byte(v), s)
							if got := pathAccepts(m, key, []byte(v), s); got != exact && got != unknown {
								t.Fatalf("key %s, %q for value %q: %v with CanonKeys, %v without", key, s, v, got, exact)
							}
						}
						n++
						return true
					})
				}
			}
			t.Logf("%d spellings", n)
		})
	}
}

// TestDockerRunKeysCollapse: on it's for {docker-run, bash}, bash's open quote
// keeps the search going past line 1, and docker-run then reads later lines
// as keys. Without CanonKeys nearly every tuple held a new docker-run key
// (199,800 of 200,000); with it docker-run keeps a few dozen states.
func TestDockerRunKeysCollapse(t *testing.T) {
	dr, _ := reader.Get("docker-run")
	defer func() { onFinish = nil }()
	sizes := map[string]int{}
	onFinish = func(lanes []*lane) {
		for _, l := range lanes {
			sizes[l.m.Name()] = len(l.slots)
		}
	}
	r := Search("K", []byte("it's"), []reader.Machine{dr, bash.Machine{}}, Limits{MaxStates: 20_000})
	if r.Status == SAT || sizes["docker-run"] > 200 {
		t.Errorf("got %v, lane sizes %v", r.Status, sizes)
	}
}
