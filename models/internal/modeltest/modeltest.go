// Package modeltest holds the checks every model's tests share: StepAll must
// produce exactly the events of Step byte by byte, and reading is deterministic.
package modeltest

import (
	"testing"

	"github.com/Nikhils-G/rashomon/reader"
)

// Events reads src with Step, one byte at a time, then End.
func Events(m reader.Machine, src []byte) []reader.Event {
	st := m.Start()
	var out []reader.Event
	for _, b := range src {
		st, out = m.Step(st, b, out)
	}
	return m.End(st, out)
}

// BatchEvents reads src with StepAll in chunks of the given sizes (cycled;
// a size below 1 counts as 1), then End.
func BatchEvents(m reader.Machine, src []byte, sizes []int) []reader.Event {
	bm := m.(reader.Batcher)
	st := m.Start()
	var out []reader.Event
	for i := 0; len(src) > 0; i++ {
		n := min(max(1, sizes[i%len(sizes)]), len(src))
		st, out = bm.StepAll(st, src[:n], out)
		src = src[n:]
	}
	return m.End(st, out)
}

// Check fails t unless m is a Batcher whose StepAll gives exactly the events
// of Step, Step gives the same events twice, and Run gives the same Outcome twice.
func Check(t testing.TB, m reader.Machine, src []byte, sizes []int) {
	t.Helper()
	if _, ok := m.(reader.Batcher); !ok {
		t.Fatalf("%s: no StepAll", m.Name())
	}
	want := Events(m, src)
	if i, ok := same(want, Events(m, src)); !ok {
		t.Fatalf("%s: Step is not deterministic at event %d on %q", m.Name(), i, clip(src))
	}
	if i, ok := same(want, BatchEvents(m, src, sizes)); !ok {
		t.Fatalf("%s: StepAll (chunks %v) differs from Step at event %d on %q", m.Name(), sizes, i, clip(src))
	}
	if !reader.Run(m, src).Equal(reader.Run(m, src)) {
		t.Fatalf("%s: Run is not deterministic on %q", m.Name(), clip(src))
	}
}

// Expand returns evs with every OpBytes replaced by the run of OpByte events
// it stands for, so tests can compare events byte by byte.
func Expand(evs []reader.Event) []reader.Event {
	var out []reader.Event
	for _, e := range evs {
		if e.Op != reader.OpBytes {
			out = append(out, e)
			continue
		}
		for i := 0; i < len(e.Key); i++ {
			out = append(out, reader.Event{Op: reader.OpByte, B: e.Key[i], Rule: e.Rule})
		}
	}
	return out
}

// same returns the index of the first differing event.
func same(a, b []reader.Event) (int, bool) {
	for i := 0; i < len(a) && i < len(b); i++ {
		if a[i] != b[i] {
			return i, false
		}
	}
	return min(len(a), len(b)), len(a) == len(b)
}

func clip(src []byte) []byte {
	if len(src) > 200 {
		return src[:200]
	}
	return src
}
