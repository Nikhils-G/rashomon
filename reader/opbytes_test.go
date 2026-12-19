// Test that one OpBytes event means exactly a run of OpByte events.
package reader

import "testing"

// coalesce turns every run of OpByte events with the same rule into one
// OpBytes event: what a model releasing a held value may emit instead.
func coalesce(evs []Event) []Event {
	var out []Event
	for i := 0; i < len(evs); {
		e := evs[i]
		if e.Op != OpByte {
			out = append(out, e)
			i++
			continue
		}
		j, run := i, []byte{}
		for j < len(evs) && evs[j].Op == OpByte && evs[j].Rule == e.Rule {
			run = append(run, evs[j].B)
			j++
		}
		out = append(out, Event{Op: OpBytes, Key: string(run), Rule: e.Rule})
		i = j
	}
	return out
}

// batched wraps a machine so that every Step and End result is coalesced.
type batched struct{ Machine }

func (b batched) Step(s State, c byte, out []Event) (State, []Event) {
	s, evs := b.Machine.Step(s, c, nil)
	return s, append(out, coalesce(evs)...)
}

func (b batched) End(s State, out []Event) []Event {
	return append(out, coalesce(b.Machine.End(s, nil))...)
}

func TestOpBytesIsARunOfOpByte(t *testing.T) {
	m := lineMachine{}
	for _, src := range []string{"", "A=xyz\n", "B=1\nA=abc\nB=2\n", "A=@q\n", "A=1\n!\n", "K=v\n~\n", "A=1\nB=?2\n"} {
		want := Run(m, []byte(src))
		got := Run(batched{m}, []byte(src))
		if !got.Equal(want) {
			t.Errorf("%q: OpBytes gives %+v, OpByte gives %+v", src, got, want)
		}
	}
}
