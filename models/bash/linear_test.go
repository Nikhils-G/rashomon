package bash

import (
	"fmt"
	"runtime"
	"strings"
	"testing"

	"github.com/Nikhils-G/rashomon/reader"
)

// TestLinear: inputs that once cost a copy per byte or per assignment (a long
// key, a long $(...) or `...`, a lost line's long key, many assignments on one
// line or one simple command) allocate at most 128 bytes per input byte plus
// 24 MB, and a long held value is a few OpBytes events, not one per byte.
func TestLinear(t *testing.T) {
	if testing.Short() {
		t.Skip("large inputs")
	}
	const n = 1 << 20
	var many, manySC strings.Builder
	for i := 0; many.Len() < n/4; i++ {
		fmt.Fprintf(&many, "A%d=v ", i)
		fmt.Fprintf(&manySC, "A%d=v;", i)
	}
	for _, sh := range []struct{ name, src string }{
		{"key", strings.Repeat("K", n) + "=v\n"},
		{"subst", "K=$(" + strings.Repeat("a", n) + ")\n"},
		{"backticks", "K=`" + strings.Repeat("a", n) + "`\n"},
		{"lost-key", "a|b\n" + strings.Repeat("K", n) + "=v\n"},
		{"assignments", many.String() + "\n"},
		{"simple-commands", manySC.String() + "\n"},
		{"line", "K=" + strings.Repeat("a", n) + "\n"},
	} {
		t.Run(sh.name, func(t *testing.T) {
			src := []byte(sh.src)
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			_, trace := reader.Trace(Machine{}, src)
			runtime.ReadMemStats(&after)
			alloc := after.TotalAlloc - before.TotalAlloc
			t.Logf("%.1f bytes per input byte, %d events", float64(alloc)/float64(len(src)), len(trace))
			if limit := uint64(128*len(src) + 24<<20); alloc > limit {
				t.Errorf("allocated %d bytes on %d input bytes (limit %d)", alloc, len(src), limit)
			}
			if sh.name == "line" && len(trace) > 8 {
				t.Errorf("a 1 MB value took %d events", len(trace))
			}
		})
	}
}
