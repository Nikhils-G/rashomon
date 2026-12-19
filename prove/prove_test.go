// Tests of Search and MinimalConflicts on the test machines. Every SAT witness
// and every IMPOSSIBLE answer is checked with reader.Run on whole files, never
// against the search's own bookkeeping.
package prove

import (
	"bytes"
	"reflect"
	"strings"
	"testing"

	"github.com/Nikhils-G/rashomon/corpus"
	"github.com/Nikhils-G/rashomon/reader"
)

const testKey = "K"

// readsAs reports whether every machine reads spelling s exactly as K=v, Z=end.
func readsAs(ms []reader.Machine, s, v []byte) bool {
	want := reader.Outcome{OK: true, Vars: []reader.Var{
		{Key: testKey, Kind: reader.Value, Val: string(v)},
		{Key: "Z", Kind: reader.Value, Val: "end"},
	}}
	file := append(append([]byte(testKey+"="), s...), "\n"+corpus.Sentinel...)
	for _, m := range ms {
		if !reader.Run(m, file).Equal(want) {
			return false
		}
	}
	return true
}

// brute calls f on every word over alpha of length 0..maxLen, shortest first,
// then in alpha order; it stops when f returns false.
func brute(alpha string, maxLen int, f func([]byte) bool) {
	words := [][]byte{{}}
	for l := 0; l <= maxLen; l++ {
		var next [][]byte
		for _, w := range words {
			if !f(w) {
				return
			}
			for i := 0; i < len(alpha) && l < maxLen; i++ {
				next = append(next, append(append([]byte{}, w...), alpha[i]))
			}
		}
		words = next
	}
}

// alpha holds every byte the test machines treat specially, plus line structure.
const alpha = "\n \"#'=KZab"

func TestSAT(t *testing.T) {
	cases := []struct {
		ms        []reader.Machine
		val, want string
	}{
		{[]reader.Machine{mRaw}, "a#b", "a#b"},
		{[]reader.Machine{mHashcut}, "a#b", `"a#b"`},
		{[]reader.Machine{mHashcut}, "a", "a"},
		{[]reader.Machine{mRaw, mHashcut}, "ab", "ab"},
		{[]reader.Machine{mSquote}, "a\nb", "'a\nb'"},
		{[]reader.Machine{mSquote}, "a'", "a'"},
		{[]reader.Machine{mRaw, mTrim}, "a b", "a b"},
		{[]reader.Machine{mRaw, mSquote, mTrim}, "#", "#"},
		{[]reader.Machine{mRaw, mHashcut, mSquote, mTrim}, "", ""},
		{[]reader.Machine{mUnk}, "a", "a"},
	}
	for _, c := range cases {
		r := Search(testKey, []byte(c.val), c.ms, Limits{})
		if r.Status != SAT || string(r.Spelling) != c.want {
			t.Errorf("%q %v: got %v %q (%s), want sat %q", c.val, names(c.ms), r.Status, r.Spelling, r.Reason, c.want)
			continue
		}
		if !readsAs(c.ms, r.Spelling, []byte(c.val)) {
			t.Errorf("%q: witness %q does not read back", c.val, r.Spelling)
		}
		if got := r.Tree.Spelling(len(r.Tree.Parent) - 1); !bytes.Equal(got, r.Spelling) {
			t.Errorf("%q: last tree node spells %q", c.val, got)
		}
		// No shorter or equal-length smaller word over alpha may read back.
		brute(alpha, len(r.Spelling), func(w []byte) bool {
			if bytes.Equal(w, r.Spelling) {
				return false
			}
			if readsAs(c.ms, w, []byte(c.val)) {
				t.Errorf("%q: %q reads back and comes before witness %q", c.val, w, r.Spelling)
				return false
			}
			return true
		})
	}
}

func TestImpossible(t *testing.T) {
	cases := []struct {
		ms  []reader.Machine
		val string
	}{
		{[]reader.Machine{mRaw, mHashcut}, "a#b"}, // raw needs it bare, hashcut needs it quoted
		{[]reader.Machine{mHashcut, mSquote}, "#"},
		{[]reader.Machine{mRaw}, "a\nb"},
		{[]reader.Machine{mSquote}, "'"},  // a leading quote always opens a quote
		{[]reader.Machine{mTrim}, "a "},   // finite only thanks to Canon
		{[]reader.Machine{mTrim}, "a   "}, // likewise, longer buffer
	}
	maxLen := 5
	if testing.Short() {
		maxLen = 4
	}
	for _, c := range cases {
		r := Search(testKey, []byte(c.val), c.ms, Limits{})
		if r.Status != Impossible {
			t.Errorf("%q %v: got %v %q (%s), want impossible", c.val, names(c.ms), r.Status, r.Spelling, r.Reason)
			continue
		}
		if len(r.Tree.Parent) == 0 {
			t.Errorf("%q: empty tree", c.val)
		}
		// Real readings, also outside the fragment (several lines): none reads back.
		brute(alpha, maxLen, func(w []byte) bool {
			if readsAs(c.ms, w, []byte(c.val)) {
				t.Errorf("%q %v: %q reads back but the prover said impossible", c.val, names(c.ms), w)
				return false
			}
			return true
		})
	}
}

func TestPrefixKills(t *testing.T) {
	// The key "Z" is the usual sentinel's: its witness file ends with Z0=end instead.
	if r := Search("Z", []byte("a"), []reader.Machine{mRaw}, Limits{}); r.Status != SAT || string(r.Spelling) != "a" {
		t.Errorf("key Z: got %v %q", r.Status, r.Spelling)
	}
	// "K\n=" is a line break and an assignment of the empty key: nothing can follow.
	if r := Search("K\n", []byte("a"), []reader.Machine{mRaw}, Limits{}); r.Status != Impossible {
		t.Errorf(`key "K\n": got %v, want impossible`, r.Status)
	}
}

func TestUndecided(t *testing.T) {
	// Without Canon the trim reader's pending spaces grow without bound.
	r := Search(testKey, []byte("a "), []reader.Machine{noCanon{mTrim}}, Limits{MaxStates: 200})
	if r.Status != Undecided || r.Stop != StateLimit || !strings.Contains(r.Reason, "state limit 200") || len(r.Tree.Parent) != 200 {
		t.Errorf("no canon: got %v %q with %d nodes", r.Status, r.Reason, len(r.Tree.Parent))
	}
	r = Search(testKey, []byte("0123456789"), []reader.Machine{mRaw}, Limits{MaxValue: 5})
	if r.Status != Undecided || !strings.Contains(r.Reason, "longer than 5") {
		t.Errorf("max value: got %v %q", r.Status, r.Reason)
	}
	// The unk reader cannot be followed past '$': never impossible.
	r = Search(testKey, []byte("$"), []reader.Machine{mUnk}, Limits{})
	if r.Status != Undecided || !reflect.DeepEqual(r.Unknown, []string{"unk"}) {
		t.Errorf("unknown: got %v %q %v", r.Status, r.Reason, r.Unknown)
	}
	// An Unknown on a byte another reader kills anyway does not matter.
	// raw emits every '$' unk sees in a value, and '$' is never the next value byte.
	r = Search(testKey, []byte("a#b"), []reader.Machine{mUnk, mRaw, mHashcut}, Limits{})
	if r.Status != Impossible || r.Unknown != nil {
		t.Errorf("unknown masked: got %v %q %v", r.Status, r.Reason, r.Unknown)
	}
	if r := Search(testKey, nil, nil, Limits{}); r.Status != Undecided {
		t.Errorf("no readers: got %v", r.Status)
	}
}

func TestDeterministic(t *testing.T) {
	ms := []reader.Machine{mRaw, mTrim, mSquote}
	for _, v := range []string{"a b#", "a\n"} {
		a := Search(testKey, []byte(v), ms, Limits{})
		b := Search(testKey, []byte(v), ms, Limits{})
		if !reflect.DeepEqual(a, b) {
			t.Errorf("%q: two runs differ", v)
		}
	}
}

func TestMinimalConflicts(t *testing.T) {
	ms := []reader.Machine{mRaw, mHashcut, mSquote, mTrim}
	// '#' alone is fine for each; hashcut needs quotes nobody else strips.
	c := MinimalConflicts(testKey, []byte("#"), ms, Limits{})
	c.Proofs = nil // checked by TestG1 through certcheck
	want := Conflicts{Minimal: [][]int{{0, 1}, {1, 2}, {1, 3}}}
	if !reflect.DeepEqual(c, want) {
		t.Errorf("got %v, want %v", c, want)
	}
	c = MinimalConflicts(testKey, []byte("a\nb"), ms, Limits{})
	c.Proofs = nil
	want = Conflicts{Minimal: [][]int{{0}, {1}, {3}}}
	if !reflect.DeepEqual(c, want) {
		t.Errorf("newline: got %v, want %v", c, want)
	}
}

func names(ms []reader.Machine) []string {
	var out []string
	for _, m := range ms {
		out = append(out, m.Name())
	}
	return out
}
