// Tests that a refused compose file costs one OpReject, not one per byte.
package compose

import (
	"strings"
	"testing"

	"github.com/Nikhils-G/rashomon/reader"
)

// TestRefusedBlankRunOneReject: a blank run after an invalid ${ is refused
// once. It used to give one OpReject per blank (313 MB on 2 MB of blanks).
func TestRefusedBlankRunOneReject(t *testing.T) {
	for _, src := range []string{"K=${" + strings.Repeat(" ", 1000) + "x\n", "K=${" + strings.Repeat("\t ", 500) + "x"} {
		o, evs := reader.Trace(Machine{}, []byte(src))
		rejects := 0
		for _, e := range evs {
			if e.Op == reader.OpReject {
				rejects++
			}
		}
		if o.OK || rejects != 1 {
			t.Errorf("%q...: OK=%v, %d OpReject events, want a refusal with one", src[:6], o.OK, rejects)
		}
	}
}
