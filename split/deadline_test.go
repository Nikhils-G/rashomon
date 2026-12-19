// TestAnalyzeSharesTheDeadline: a key whose search does not close (it's, for
// docker-run with bash) may not use up the deadline of the keys after it. With
// one worker and that key first, the easy keys (a newline, which docker run can
// never hold) must still be decided.
package split

import (
	"runtime"
	"testing"
	"time"

	_ "github.com/Nikhils-G/rashomon/models/all"
	"github.com/Nikhils-G/rashomon/prove"
	"github.com/Nikhils-G/rashomon/reader"
)

func TestAnalyzeSharesTheDeadline(t *testing.T) {
	defer runtime.GOMAXPROCS(runtime.GOMAXPROCS(1))
	var readers []reader.Machine
	for _, n := range []string{"docker-run", "bash"} {
		m, ok := reader.Get(n)
		if !ok {
			t.Fatalf("no model %s", n)
		}
		readers = append(readers, m)
	}
	wants := []Want{{Key: "HARD", Value: []byte("it's")}}
	for _, k := range []string{"E1", "E2", "E3"} {
		wants = append(wants, Want{Key: k, Value: []byte("a\nb")})
	}
	f := Analyze(wants, readers, prove.Limits{MaxStates: 500_000, Deadline: time.Now().Add(3 * time.Second)})
	for _, k := range f.Keys[1:] {
		if len(k.C.Undecided) > 0 || len(k.C.Minimal) != 1 {
			t.Errorf("%s: minimal %v, undecided %v (stops %v): the hard key used its time", k.Key, k.C.Minimal, k.C.Undecided, k.C.Stops)
		}
	}
	if len(f.Keys[0].C.Undecided) == 0 {
		t.Logf("HARD was decided: %+v (the prover got better; pick a harder key)", f.Keys[0].C)
	}
}
