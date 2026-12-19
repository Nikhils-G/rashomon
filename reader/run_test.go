// Tests of Run and Trace on a tiny test-only reader, and of the record
// letters of Kind.
package reader

import "testing"

// lineMachine is a tiny test-only reader: KEY=VALUE per line, '#' line comments,
// '!' refuses the file, '@' runs a command, '^' stops reading, a line without
// '=' is skipped, and the first assignment of a key wins.
type lineMachine struct{}

type lineState struct {
	inValue bool
	key     string
	skip    bool
	seen    string // keys already set, separated by NUL (first wins)
}

func (lineMachine) Name() string { return "test-lines" }
func (lineMachine) Start() State { return lineState{} }

func (lineMachine) Step(s State, b byte, out []Event) (State, []Event) {
	st := s.(lineState)
	switch {
	case b == '!':
		return st, append(out, Event{Op: OpReject, Rule: "t/reject"})
	case b == '@':
		return st, append(out, Event{Op: OpExec, Rule: "t/exec"})
	case b == '^':
		return st, append(out, Event{Op: OpStop, Rule: "t/stop"})
	case b == '?':
		return st, append(out, Event{Op: OpEnvRefuse, Rule: "t/env-refuse"})
	case b == '~':
		return st, append(out, Event{Op: OpUnknown, Rule: "t/lost"})
	case b == '\n':
		if st.inValue {
			out = append(out, Event{Op: OpCommit, Kind: Value, Rule: "t/commit"})
			st.seen += st.key + "\x00"
		} else if st.key != "" && !st.skip {
			out = append(out, Event{Op: OpWarn, Rule: "t/no-equals"})
		}
		return lineState{seen: st.seen}, out
	case st.skip:
		return st, out
	case st.inValue:
		return st, append(out, Event{Op: OpByte, B: b, Rule: "t/byte"})
	case b == '#' && st.key == "":
		st.skip = true
		return st, out
	case b == '=':
		if containsKey(st.seen, st.key) {
			st.skip = true
			return st, out
		}
		st.inValue = true
		return st, append(out, Event{Op: OpBegin, Key: st.key, Rule: "t/begin"})
	default:
		st.key += string(b)
		return st, out
	}
}

func (lineMachine) End(s State, out []Event) []Event {
	st := s.(lineState)
	if st.inValue {
		out = append(out, Event{Op: OpCommit, Kind: Value, Rule: "t/commit"})
	}
	return out
}

func containsKey(seen, key string) bool {
	for len(seen) > 0 {
		i := 0
		for seen[i] != 0 {
			i++
		}
		if seen[:i] == key {
			return true
		}
		seen = seen[i+1:]
	}
	return false
}

func TestRunFoldsEvents(t *testing.T) {
	m := lineMachine{}
	cases := []struct {
		name string
		src  string
		want Outcome
	}{
		{"empty", "", Outcome{OK: true, Vars: []Var{}}},
		{"sorted and first wins", "B=2\nA=1\nB=3\n", Outcome{OK: true, Vars: []Var{{Key: "A", Val: "1"}, {Key: "B", Val: "2"}}}},
		{"no final newline", "A=x", Outcome{OK: true, Vars: []Var{{Key: "A", Val: "x"}}}},
		{"comment and bare key skipped", "#A=1\nB\nC=3\n", Outcome{OK: true, Vars: []Var{{Key: "C", Val: "3"}}}},
		{"reject wins", "A=1\n!\n", Outcome{OK: false}},
		{"exec recorded", "A=@1\n", Outcome{OK: true, Exec: true, Vars: []Var{{Key: "A", Val: "1"}}}},
		{"stop keeps earlier keys", "A=1\n^B=2\n", Outcome{OK: true, Vars: []Var{{Key: "A", Val: "1"}}}},
		{"lost model marks the whole file unknown", "A=1\n~\n", Outcome{OK: true, Unknown: true, Vars: []Var{{Key: "A", Val: "1"}}}},
		{"env refusal makes every key Env", "A=1\nB=?2\n", Outcome{OK: true, Vars: []Var{{Key: "A", Kind: Env}, {Key: "B", Kind: Env}}}},
	}
	for _, c := range cases {
		got := Run(m, []byte(c.src))
		if !got.Equal(c.want) {
			t.Errorf("%s: got %+v, want %+v", c.name, got, c.want)
		}
	}
}

func TestStatesAreComparable(t *testing.T) {
	// The prover uses states as map keys; a state that is not comparable would panic here.
	seen := map[State]bool{}
	m := lineMachine{}
	s := m.Start()
	for _, b := range []byte("K=v\n") {
		s, _ = m.Step(s, b, nil)
		seen[s] = true
	}
	if len(seen) == 0 {
		t.Fatal("no states recorded")
	}
}

func TestTraceKeepsRules(t *testing.T) {
	_, evs := Trace(lineMachine{}, []byte("A\nK=v\n"))
	var rules []RuleID
	for _, e := range evs {
		rules = append(rules, e.Rule)
	}
	want := []RuleID{"t/no-equals", "t/begin", "t/byte", "t/commit"}
	if len(rules) != len(want) {
		t.Fatalf("rules = %v, want %v", rules, want)
	}
	for i := range want {
		if rules[i] != want[i] {
			t.Fatalf("rules = %v, want %v", rules, want)
		}
	}
}

func TestKindLetters(t *testing.T) {
	for _, k := range []Kind{Value, NoValue, Env, Unknown} {
		got, ok := KindFromLetter(k.Letter())
		if !ok || got != k {
			t.Errorf("round trip of %v failed", k)
		}
	}
	if _, ok := KindFromLetter('x'); ok {
		t.Error("unknown letter accepted")
	}
}
