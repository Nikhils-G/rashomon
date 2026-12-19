// Tests of Solve's one-reader check (alone): it only turns UNDECIDED into
// IMPOSSIBLE, never changes another answer, and its IMPOSSIBLE is certified
// through MinimalConflicts.
package prove

import (
	"bytes"
	"testing"
	"time"

	"github.com/Nikhils-G/rashomon/certcheck"
	"github.com/Nikhils-G/rashomon/corpus"
	"github.com/Nikhils-G/rashomon/reader"
)

// TestAloneKeepsAnswers: 200 values of family A up to length 3, over a few
// reader sets, Solve with and without alone. Every answer is the same (status,
// spelling, shortest), except UNDECIDED may become IMPOSSIBLE.
func TestAloneKeepsAnswers(t *testing.T) {
	sets := [][]string{
		reader.Names,
		{"python-dotenv", "systemd"},
		{"docker-run", "bash"},
		{"npm-dotenv", "compose", "docker-run"},
	}
	n := 200
	if testing.Short() {
		n = 20
	}
	total := 0
	for k := 0; k <= 3; k++ {
		total += pow(len(corpus.AlphaA), k)
	}
	lim := Limits{MaxStates: 2_000}
	defer func() { useAlone = true }()
	changed := 0
	for _, names := range sets {
		var ms []reader.Machine
		for _, nm := range names {
			m, ok := reader.Get(nm)
			if !ok {
				t.Fatalf("no model %s", nm)
			}
			ms = append(ms, m)
		}
		for i := 0; i < n; i++ {
			v := []byte(corpus.ValueA(i * total / n))
			useAlone = false
			old := Solve("K", v, ms, lim)
			useAlone = true
			got := Solve("K", v, ms, lim)
			if old.Status == Undecided && got.Status == Impossible {
				changed++
				continue
			}
			if got.Status != old.Status || !bytes.Equal(got.Spelling, old.Spelling) || got.Shortest != old.Shortest {
				t.Errorf("%v %q: without alone %v %q, with alone %v %q (%s)", names, v, old.Status, old.Spelling, got.Status, got.Spelling, got.Reason)
			}
		}
	}
	t.Logf("%d answers went from UNDECIDED to IMPOSSIBLE", changed)
}

func pow(b, e int) int {
	out := 1
	for ; e > 0; e-- {
		out *= b
	}
	return out
}

// TestAloneIsFast: docker-run cannot hold a newline. With six other readers
// alone answers the whole set IMPOSSIBLE, and MinimalConflicts certifies
// {docker-run}. (The full search is quick here too: with today's models every
// value family A has that one reader alone cannot hold dies as fast in the
// whole set; alone pays off where a reader's search alone closes and the
// set's does not.)
func TestAloneIsFast(t *testing.T) {
	v := []byte("-----BEGIN-----\nabc\n-----END-----")
	ms := reader.All()
	t0 := time.Now()
	r := Solve("K", v, ms, Limits{MaxStates: 500_000, Deadline: time.Now().Add(20 * time.Second)})
	if r.Status != Impossible || r.Reason != "docker-run alone cannot hold the value" || time.Since(t0) > 2*time.Second {
		t.Fatalf("Solve: %v after %v (%s), want IMPOSSIBLE at once", r.Status, time.Since(t0), r.Reason)
	}
	c := MinimalConflicts("K", v, ms, Limits{MaxStates: 20_000})
	found := false
	for i, set := range c.Minimal {
		if len(set) == 1 && ms[set[0]].Name() == "docker-run" {
			found = true
			cert, ok := Certificate("K", v, []reader.Machine{ms[set[0]]}, c.Proofs[i])
			if !ok {
				t.Fatal("no certificate for {docker-run}")
			}
			if err := certcheck.Check(cert, v); err != nil {
				t.Fatalf("certcheck: %v", err)
			}
		}
	}
	if !found {
		t.Fatalf("minimal sets %v: no {docker-run}", c.Minimal)
	}
}
