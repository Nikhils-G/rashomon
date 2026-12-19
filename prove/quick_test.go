// Tests of the quick path: the lower bound it rests on, its witnesses, the
// shortness check (never Impossible), and that Canon keeps readings.
package prove

import (
	"math/rand"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Nikhils-G/rashomon/corpus"
	"github.com/Nikhils-G/rashomon/reader"
)

// TestLowerBound backs quick's argument: whenever a model reads a spelling as
// K=v and Z=end, len(v) <= len(spelling) + 2 * (number of U+FFFD in v).
func TestLowerBound(t *testing.T) {
	const bytesTried = "\t\n\r\v\f !\"#$&'()*+-:;<=>?[\\]^`{|}~nrtuxNU0179abKZ=_.@/" +
		"\x00\x80\xbf\xc3\xa9\xe2\x80\xa8\xef\xbb\xbf\xf0\x9f\xff"
	n := 20_000
	if testing.Short() {
		n = 4_000
	}
	rng := rand.New(rand.NewSource(1))
	for _, m := range reader.All() {
		for i := 0; i < n; i++ {
			s := make([]byte, rng.Intn(13))
			for j := range s {
				s[j] = bytesTried[rng.Intn(len(bytesTried))]
			}
			o := reader.Run(m, append(append([]byte("K="), s...), "\n"+corpus.Sentinel...))
			var v *reader.Var
			z := false
			for i := range o.Vars {
				switch k := &o.Vars[i]; {
				case k.Key == "K" && k.Kind == reader.Value:
					v = k
				case k.Key == "Z" && k.Kind == reader.Value && k.Val == "end":
					z = true
				}
			}
			if o.OK && !o.Exec && z && v != nil && len(v.Val) > len(s)+2*strings.Count(v.Val, "\uFFFD") {
				t.Fatalf("%s reads %q as %q: more value bytes than the bound allows", m.Name(), s, v.Val)
			}
		}
	}
}

func TestQuick(t *testing.T) {
	cases := []struct {
		value, readers string
		want           string
		shortest       bool
	}{
		// The motivating case: UNDECIDED after 500,000 states before the quick path.
		{"hunter2-zz9", "python-dotenv,npm-dotenv,compose", "hunter2-zz9", true},
		{"hunter2-zz9", strings.Join(reader.Names, ","), "hunter2-zz9", true},
		{"aB3dE5gH7jK9mN1pQ3rS5tU7vW9xY1zA3bC5dE7f", strings.Join(reader.Names, ","), "aB3dE5gH7jK9mN1pQ3rS5tU7vW9xY1zA3bC5dE7f", true},
		// Quoted witness, shortness decided by the bounded search.
		{"#", "npm-dotenv", `"#"`, true},
		{"a b", "bash", `"a b"`, false}, // bash keeps open quotes: the check stops at its limit
		// U+FFFD: npm-dotenv alone reads one invalid byte as it, so the bare value
		// is not shortest; the bounded search finds the one-byte spelling.
		{"\uFFFD", "npm-dotenv", "\x80", true},
	}
	for _, c := range cases {
		ms := models(t, strings.Split(c.readers, ",")...)
		t0 := time.Now()
		r := Solve("S1", []byte(c.value), ms, Limits{MaxStates: 500_000})
		// The state count is the deterministic guard; wall time only with RASHOMON_PERF=1.
		if d := time.Since(t0); d > 2*time.Second && os.Getenv("RASHOMON_PERF") == "1" {
			t.Errorf("%q: %v", c.value, d)
		}
		if n := len(r.Tree.Parent); n > shortStates {
			t.Errorf("%q: %d states, more than the shortness check's %d", c.value, n, shortStates)
		}
		if r.Status != SAT || string(r.Spelling) != c.want || r.Shortest != c.shortest || r.Shortest != (r.Alphabet == nil) {
			t.Errorf("%q %s: got %v %q shortest=%v alphabet=%d (%s), want %q shortest=%v",
				c.value, c.readers, r.Status, r.Spelling, r.Shortest, len(r.Alphabet), r.Reason, c.want, c.shortest)
		}
		if !ReadsBack("S1", []byte(c.value), r.Spelling, ms) {
			t.Errorf("%q: %q does not read back", c.value, r.Spelling)
		}
	}
}

// TestShortnessCheckNeverImpossible: a length-limited search that finds
// nothing is not a proof of anything beyond its length.
func TestShortnessCheckNeverImpossible(t *testing.T) {
	r := Search(testKey, []byte("a#b"), []reader.Machine{mHashcut}, Limits{maxLen: 5})
	if r.Status != Undecided || r.Reason != "no spelling shorter than 5 bytes" {
		t.Errorf("got %v %q %q", r.Status, r.Spelling, r.Reason)
	}
	if r := Search(testKey, []byte("a#b"), []reader.Machine{mHashcut}, Limits{maxLen: 6}); r.Status != SAT || string(r.Spelling) != `"a#b"` {
		t.Errorf("maxLen 6: got %v %q", r.Status, r.Spelling)
	}
}

// TestCanonKeepsReadings: on random spellings, a reading that reader.Run
// accepts and that the prover's path keeps without Canon also survives the path (Step, fold and Canon after every
// byte, then the tail): Canon never kills a spelling that works. The value is
// what the model reads, so most spellings are accepted for some value.
func TestCanonKeepsReadings(t *testing.T) {
	const bytesTried = "\t\n\r\v !\"#$'\\`=:abK Z\xe2\x80\xa8"
	n := 40_000
	if testing.Short() {
		n = 5_000
	}
	rng := rand.New(rand.NewSource(2))
	for _, m := range reader.All() {
		for i := 0; i < n; i++ {
			s := make([]byte, rng.Intn(16))
			for j := range s {
				s[j] = bytesTried[rng.Intn(len(bytesTried))]
			}
			o := reader.Run(m, append(append([]byte("K="), s...), "\n"+corpus.Sentinel...))
			var v *reader.Var
			for i := range o.Vars {
				if o.Vars[i].Key == "K" && o.Vars[i].Kind == reader.Value {
					v = &o.Vars[i]
				}
			}
			if v == nil || !ReadsBack("K", []byte(v.Val), s, []reader.Machine{m}) {
				continue
			}
			// The fragment drops some readings anyway (another key set on a later
			// line); only those the path without Canon keeps must survive Canon.
			// Canon may turn it into an Unknown (python-dotenv forgets values it
			// would need for a replay): that only ever costs an IMPOSSIBLE.
			if pathAccepts(noCanon{m}, "K", []byte(v.Val), s) == live && pathAccepts(m, "K", []byte(v.Val), s) == dead {
				t.Fatalf("%s: %q reads back as %q, but the prover's path with Canon kills it", m.Name(), s, v.Val)
			}
		}
	}
}

// pathAccepts follows one spelling through a lane exactly as Search does.
func pathAccepts(m reader.Machine, key string, value, s []byte) verdict {
	l := newLane(m, key, value)
	st, v := slot{st: m.Start()}, live
	for _, b := range append([]byte(key+"="), s...) {
		if st, v = l.feed(st, b, false); v != live {
			return v
		}
	}
	return l.accepts(st)
}

// TestEscapedFallback: a value with a CR whose search runs out of states gets
// the \r-escaped double-quoted spelling, marked as maybe not the shortest; the
// fallback never answers for no readers.
func TestEscapedFallback(t *testing.T) {
	py, _ := reader.Get("python-dotenv")
	v := []byte(" #\r")
	r := Solve("K", v, []reader.Machine{py}, Limits{MaxStates: 2000})
	if r.Status != SAT || string(r.Spelling) != `" #\r"` || r.Shortest || !strings.HasPrefix(r.Reason, "maybe not the shortest") {
		t.Errorf("got %v %q shortest %v reason %q", r.Status, r.Spelling, r.Shortest, r.Reason)
	}
	if r := Solve("K", v, nil, Limits{}); r.Status != Undecided {
		t.Errorf("no readers: got %v", r.Status)
	}
	if got := string(escaped([]byte("a\"\\$`\r\n\tb"))); got != `"a\"\\\$\`+"`"+`\r\n`+"\t"+`b"` {
		t.Errorf("escaped: %q", got)
	}
}
