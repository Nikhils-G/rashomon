package prove

import (
	"testing"

	"github.com/Nikhils-G/rashomon/reader"
)

// batched wraps a machine so every run of OpByte events with the same rule
// arrives as one OpBytes event. OpBytes means exactly that run, so the prover
// must give the same answers either way.
type batched struct{ reader.Machine }

func coalesce(evs []reader.Event) []reader.Event {
	var out []reader.Event
	for i := 0; i < len(evs); {
		e := evs[i]
		if e.Op != reader.OpByte {
			out = append(out, e)
			i++
			continue
		}
		j, run := i, []byte{}
		for j < len(evs) && evs[j].Op == reader.OpByte && evs[j].Rule == e.Rule {
			run = append(run, evs[j].B)
			j++
		}
		out = append(out, reader.Event{Op: reader.OpBytes, Key: string(run), Rule: e.Rule})
		i = j
	}
	return out
}

func (b batched) Step(s reader.State, c byte, out []reader.Event) (reader.State, []reader.Event) {
	s, evs := b.Machine.Step(s, c, nil)
	return s, append(out, coalesce(evs)...)
}

func (b batched) End(s reader.State, out []reader.Event) []reader.Event {
	return append(out, coalesce(b.Machine.End(s, nil))...)
}

// Canon keeps the wrapped test machines Bounded (every tm is).
func (b batched) Canon(s reader.State, room int) reader.State {
	return b.Machine.(reader.Bounded).Canon(s, room)
}

func TestOpBytesSameAnswers(t *testing.T) {
	sets := [][]reader.Machine{
		{mRaw, mHashcut}, {mSquote, mTrim}, {mRaw, mHashcut, mSquote}, {mSquote}, {mTrim, mHashcut}, {mUnk, mRaw}, {mLost},
	}
	for _, value := range []string{"a#b", "a b", "x", "q'r", "a  ", "$x", "p|q", "\"'#"} {
		for _, set := range sets {
			var wrapped []reader.Machine
			for _, m := range set {
				wrapped = append(wrapped, batched{m})
			}
			lim := Limits{MaxStates: 50_000}
			want := Search("K", []byte(value), set, lim)
			got := Search("K", []byte(value), wrapped, lim)
			if got.Status != want.Status || string(got.Spelling) != string(want.Spelling) || got.Shortest != want.Shortest {
				t.Errorf("%q %v: with OpBytes %v %q, with OpByte %v %q", value, names(set), got.Status, got.Spelling, want.Status, want.Spelling)
			}
		}
	}
}
