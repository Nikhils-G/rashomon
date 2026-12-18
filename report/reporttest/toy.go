// Package reporttest holds test-only reader machines for the report and CLI
// tests. They model no real program: they read "KEY=VALUE" lines with a few
// switches that reproduce the kinds of disagreement real readers have, so the
// tests do not depend on the real models, which are written in parallel.
package reporttest

import (
	"strings"

	"github.com/Nikhils-G/rashomon/reader"
)

// Toy reads one "KEY=VALUE" per line; "#" starts a comment line; a line
// without "=" is a key with no value.
type Toy struct {
	ReaderName string
	CutHash    bool // the value ends at '#', trailing spaces trimmed
	KeepQuotes bool // surrounding double quotes stay in the value
	Shell      bool // "$(" runs a command (value empty); any other "$" depends on the env
	Abstain    bool // a '?' in the value is outside the fragment: Unknown
	Strict     bool // a line starting with '!' refuses the whole file
	SkipLower  bool // a line starting with a lowercase letter is skipped
}

// state buffers the current line. Quadratic per line, fine for tests.
type state struct{ line string }

func (t Toy) Name() string        { return t.ReaderName }
func (t Toy) Start() reader.State { return state{} }

func (t Toy) Step(s reader.State, b byte, out []reader.Event) (reader.State, []reader.Event) {
	st := s.(state)
	if b != '\n' {
		return state{st.line + string(b)}, out
	}
	return state{}, t.line(st.line, out)
}

func (t Toy) End(s reader.State, out []reader.Event) []reader.Event {
	return t.line(s.(state).line, out)
}

func (t Toy) line(l string, out []reader.Event) []reader.Event {
	rule := reader.RuleID("toy/line")
	if l == "" || l[0] == '#' {
		return out
	}
	if t.SkipLower && l[0] >= 'a' && l[0] <= 'z' {
		return out
	}
	if l[0] == '!' {
		if t.Strict {
			return append(out, reader.Event{Op: reader.OpReject, Rule: rule})
		}
		return out
	}
	k, v, ok := strings.Cut(l, "=")
	out = append(out, reader.Event{Op: reader.OpBegin, Key: k, Rule: rule})
	if !ok {
		return append(out, reader.Event{Op: reader.OpCommit, Kind: reader.NoValue, Rule: rule})
	}
	if t.CutHash {
		if i := strings.IndexByte(v, '#'); i >= 0 {
			v = strings.TrimRight(v[:i], " ")
		}
	}
	if !t.KeepQuotes && len(v) >= 2 && v[0] == '"' && v[len(v)-1] == '"' {
		v = v[1 : len(v)-1]
	}
	commit := func(k reader.Kind) []reader.Event {
		return append(out, reader.Event{Op: reader.OpCommit, Kind: k, Rule: rule})
	}
	switch {
	case t.Abstain && strings.Contains(v, "?"):
		return commit(reader.Unknown)
	case t.Shell && strings.Contains(v, "$("):
		out = append(out, reader.Event{Op: reader.OpExec, Rule: rule})
		return commit(reader.Value)
	case t.Shell && strings.Contains(v, "$"):
		return commit(reader.Env)
	}
	for i := 0; i < len(v); i++ {
		out = append(out, reader.Event{Op: reader.OpByte, B: v[i], Rule: rule})
	}
	return commit(reader.Value)
}

// Seven returns one toy per name in reader.Names, in that order.
func Seven() []reader.Machine {
	return []reader.Machine{
		Toy{ReaderName: "python-dotenv"},
		Toy{ReaderName: "npm-dotenv", CutHash: true},
		Toy{ReaderName: "node-env-file", CutHash: true, Abstain: true},
		Toy{ReaderName: "compose"},
		Toy{ReaderName: "docker-run", KeepQuotes: true, Strict: true},
		Toy{ReaderName: "bash", Shell: true},
		Toy{ReaderName: "systemd"},
	}
}

// RegisterSeven registers the toys under all seven names, replacing any real
// model, so a CLI test's output does not change when models are merged.
func RegisterSeven() {
	for _, m := range Seven() {
		reader.Register(m)
	}
}
