// Tests of Outcome.Equal, StandIn and the model registry.
package reader

import (
	"slices"
	"testing"
)

// TestEqual: two outcomes that differ in any one field are not equal.
func TestEqual(t *testing.T) {
	vars := func(vs ...Var) []Var { return vs }
	a, b := Var{Key: "A", Val: "1"}, Var{Key: "B", Kind: Env}
	base := Outcome{OK: true, Vars: vars(a, b)}
	if !base.Equal(Outcome{OK: true, Vars: vars(a, b)}) {
		t.Fatal("equal outcomes differ")
	}
	for name, o := range map[string]Outcome{
		"OK":         {OK: false, Vars: vars(a, b)},
		"Exec":       {OK: true, Exec: true, Vars: vars(a, b)},
		"Unknown":    {OK: true, Unknown: true, Vars: vars(a, b)},
		"a var less": {OK: true, Vars: vars(a)},
		"a value":    {OK: true, Vars: vars(Var{Key: "A", Val: "2"}, b)},
		"a kind":     {OK: true, Vars: vars(a, Var{Key: "B", Kind: Unknown})},
		"a key":      {OK: true, Vars: vars(a, Var{Key: "C", Kind: Env})},
	} {
		if base.Equal(o) || o.Equal(base) {
			t.Errorf("%s differs, yet Equal holds", name)
		}
	}
}

// TestStandIn: a key that is no prefix of any of keys becomes n underscores,
// n one more than the longest of keys, so neither it nor a continuation of it
// is one of keys; a prefix of one of keys (the key itself included) is kept.
func TestStandIn(t *testing.T) {
	for _, c := range []struct {
		k    string
		keys []string
		want string
		ok   bool
	}{
		{"X", []string{"PASSWORD", "Z"}, "_________", true},
		{"_x", []string{"___", "Z"}, "____", true},
		{"PASS", []string{"PASSWORD", "Z"}, "", false},
		{"Z", []string{"K", "Z"}, "", false},
		{"x", nil, "_", true},
	} {
		got, ok := StandIn(c.k, c.keys)
		if got != c.want || ok != c.ok {
			t.Errorf("StandIn(%q, %q) = %q, %v; want %q, %v", c.k, c.keys, got, ok, c.want, c.ok)
		}
	}
}

// named is the line reader registered under another name.
type named struct {
	lineMachine
	name string
}

func (m named) Name() string { return m.name }

// TestRegistry: All returns exactly the registered models named in Names, in
// Names order.
func TestRegistry(t *testing.T) {
	defer func(saved map[string]Machine) { machines = saved }(machines)
	machines = map[string]Machine{}
	for _, n := range []string{"systemd", "bash", "zsh"} { // zsh is not one of Names
		Register(named{name: n})
	}
	var got []string
	for _, m := range All() {
		got = append(got, m.Name())
	}
	if !slices.Equal(got, []string{"bash", "systemd"}) {
		t.Errorf("All() = %v, want [bash systemd]", got)
	}
}
