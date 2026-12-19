// The append-only text buffer that model states keep their strings in. This
// file is copied on purpose into every model package: certcheck's digest of a
// model covers only that model's own directory, so a shared package would be
// outside it. TestCopiesAgree in models/all fails if the copies drift apart.
package compose

import (
	"strings"
	"unsafe"
)

// text is a string that grows by appending and stays comparable, for State.
//
// A short text is a plain string, so equal short texts are equal values. Past
// spillAt bytes it moves to a shared append-only buffer: s views g.b, and an
// append writes only past the end of every view that exists, so no string ever
// changes (the trick strings.Builder.String uses). Appending to the newest view
// is then amortized O(1) instead of a copy of the whole text; appending to an
// older view (a state stepped twice) copies it into a new buffer first.
//
// Spilled texts also compare by buffer identity: two equal long texts from two
// separate reads are different states. Canon drops g, so the prover, which
// relies on equal contents being equal states, only ever sees plain strings.
// A state that holds a spilled text must not be stepped from two goroutines at once.
type text struct {
	s string
	g *spill
}

type spill struct {
	b   []byte
	idx map[string]int // sets only: name -> 0; nil until built
}

const spillAt = 256

// tip reports whether t is the newest view of its buffer.
func (t text) tip() bool { return t.g != nil && len(t.s) == len(t.g.b) }

func (t text) add(x string) text {
	if x == "" {
		return t
	}
	if !t.tip() {
		if len(t.s)+len(x) <= spillAt {
			return text{s: t.s + x}
		}
		g := &spill{b: make([]byte, 0, 2*(len(t.s)+len(x)))}
		t.g, g.b = g, append(g.b, t.s...)
	}
	t.g.b = append(t.g.b, x...)
	return text{s: unsafe.String(unsafe.SliceData(t.g.b), len(t.g.b)), g: t.g}
}

// plain is t as a plain string: equal contents, equal values.
func (t text) plain() text { return text{s: t.s} }

// A set is a text of "\n"-joined names with a leading and a trailing "\n"
// (empty: no names), so a plain scan finds "\n"+name+"\n".

// inSet reports whether set holds name: through the index on the newest view
// of a spilled set (built on first use), else by a scan.
func inSet(set text, name string) bool {
	if !set.tip() {
		return strings.Contains(set.s, "\n"+name+"\n")
	}
	g := set.g
	if g.idx == nil {
		g.idx = map[string]int{}
		for _, n := range strings.Split(set.s[1:len(set.s)-1], "\n") {
			g.idx[n] = 0
		}
	}
	_, ok := g.idx[name]
	return ok
}

// addSet appends name to set, keeping the index current on an in-place append.
func addSet(set text, name string) text {
	if set.s == "" {
		set = set.add("\n")
	}
	g := set.g
	set = set.add(name + "\n")
	if set.g == g && g != nil && g.idx != nil {
		g.idx[name] = 0
	}
	return set
}
