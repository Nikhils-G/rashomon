// TestCompareOutcome: every branch of the abstention rule (docs/PROTOCOL.md).
// A reading with Unknown keys abstains, but each key it is sure of must be in
// the real reading with the same kind and value; a refusal or a whole-file
// Unknown compares nothing.
package corpus

import (
	"testing"

	"github.com/Nikhils-G/rashomon/reader"
)

func TestCompareOutcome(t *testing.T) {
	v := func(k, val string) reader.Var { return reader.Var{Key: k, Kind: reader.Value, Val: val} }
	u := func(k string) reader.Var { return reader.Var{Key: k, Kind: reader.Unknown} }
	real := reader.Outcome{OK: true, Vars: []reader.Var{v("K", "x"), v("Z", "end")}}
	for _, c := range []struct {
		name           string
		real, model    reader.Outcome
		match, abstain bool
	}{
		{"exact", real, real, true, false},
		{"exact but one byte off", real, reader.Outcome{OK: true, Vars: []reader.Var{v("K", "y"), v("Z", "end")}}, false, false},
		{"sure key agrees next to an unknown one", real, reader.Outcome{OK: true, Vars: []reader.Var{u("K"), v("Z", "end")}}, true, true},
		{"sure key wrong next to an unknown one", real, reader.Outcome{OK: true, Vars: []reader.Var{u("K"), v("Z", "END")}}, false, true},
		{"sure key missing from the real reading", reader.Outcome{OK: true, Vars: []reader.Var{v("K", "x")}}, reader.Outcome{OK: true, Vars: []reader.Var{u("K"), v("Z", "end")}}, false, true},
		{"sure key of another kind", real, reader.Outcome{OK: true, Vars: []reader.Var{u("K"), {Key: "Z", Kind: reader.Env}}}, false, true},
		{"real key the model does not name", real, reader.Outcome{OK: true, Vars: []reader.Var{u("K")}}, true, true},
		{"real program refused the file", reader.Outcome{OK: false}, reader.Outcome{OK: true, Vars: []reader.Var{u("K"), v("Z", "end")}}, true, true},
		{"exec not compared next to an unknown key", reader.Outcome{OK: true, Exec: true, Vars: real.Vars}, reader.Outcome{OK: true, Vars: []reader.Var{u("K"), v("Z", "end")}}, true, true},
		{"whole file unknown compares nothing", real, reader.Outcome{OK: true, Unknown: true, Vars: []reader.Var{v("K", "wrong")}}, true, true},
	} {
		if match, abstain := CompareOutcome(c.real, c.model); match != c.match || abstain != c.abstain {
			t.Errorf("%s: match %v abstain %v, want %v %v", c.name, match, abstain, c.match, c.abstain)
		}
	}
}
