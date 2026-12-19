// Memory checks of reader.Run over every model on huge hostile input.
package all_test

// Memory checks for reader.Run on huge hostile input: a held value (an
// unterminated quote, a long key, a long blank run) must cost memory in
// proportion to its size, never a copy of the whole text per byte.
//
//	GOMAXPROCS=2 go test -run 'PeakHeap|AllocLinear' -v ./models/all

import (
	"fmt"
	"runtime"
	"runtime/debug"
	"runtime/metrics"
	"strings"
	"testing"
	"time"

	"github.com/Nikhils-G/rashomon/reader"
)

// peakHeap runs f and returns the largest heap seen above the heap before it,
// sampled every 100 microseconds. The caller lowers GOGC, so the heap stays
// close to the live objects and garbage does not count.
func peakHeap(f func()) uint64 {
	sample := []metrics.Sample{{Name: "/memory/classes/heap/objects:bytes"}}
	read := func() uint64 { metrics.Read(sample); return sample[0].Value.Uint64() }
	runtime.GC()
	base := read()
	stop, done := make(chan struct{}), make(chan uint64)
	go func() {
		peak := base
		tick := time.NewTicker(100 * time.Microsecond)
		defer tick.Stop()
		for {
			select {
			case <-stop:
				done <- max(peak, read()) - base
				return
			case <-tick.C:
				peak = max(peak, read())
			}
		}
	}()
	f()
	close(stop)
	return <-done
}

// TestPeakHeap: reading a 2 MB unterminated quote, line or blank run keeps the heap
// under 40 MB per model: a held value is released as one OpBytes event, not one
// 48-byte event per byte (measured: 6 to 28 MB).
func TestPeakHeap(t *testing.T) {
	if testing.Short() {
		t.Skip("large inputs")
	}
	defer debug.SetGCPercent(debug.SetGCPercent(10))
	const n = 2 << 20
	for _, sh := range []struct{ name, src string }{
		{"unterminated-quote", `K="` + strings.Repeat("a", n)},
		{"line", "K=" + strings.Repeat("a", n) + "\n"},
		{"blanks", "K=a" + strings.Repeat(" ", n) + "b\n"},
		{"unterminated-quote-then-line", "K=\"x\n" + strings.Repeat("a", n)},
		{"refused-blanks", "K=${" + strings.Repeat(" ", n) + "x\n"},
	} {
		src := []byte(sh.src)
		for _, m := range reader.All() {
			t.Run(m.Name()+"/"+sh.name, func(t *testing.T) {
				peak := int(peakHeap(func() { reader.Run(m, src) }))
				t.Logf("peak %.1f MB", float64(peak)/(1<<20))
				if peak > 40<<20 {
					t.Errorf("peak heap %d bytes on %d input bytes: over 40 MB", peak, len(src))
				}
			})
		}
	}
}

// TestAllocLinear: on inputs that once cost a copy of the held text per byte
// (long keys, a long NODE_OPTIONS value, many array-index keys) or a slice
// regrown per event (long blank runs, ${X:-...} defaults), every model allocates
// at most 128 bytes per input byte plus 24 MB in total (the event buffer).
// A quadratic copy of a 128 KB key allocates about 8 GB.
func TestAllocLinear(t *testing.T) {
	if testing.Short() {
		t.Skip("large inputs")
	}
	const n = 128 << 10
	var idx strings.Builder
	for i := 0; idx.Len() < n; i++ {
		fmt.Fprintf(&idx, "%d=v\n", i)
	}
	shapes := []struct{ name, src string }{
		{"key", strings.Repeat("K", n) + "=v\n"},
		{"key-eof", strings.Repeat("K", n)},
		{"key-spaces", strings.Repeat("K ", n/2) + "=v\n"},
		{"export-key", "export " + strings.Repeat("K", n) + "=v\n"},
		{"squote-key", "'" + strings.Repeat("a", n)},
		{"node-options", "NODE_OPTIONS=" + strings.Repeat("a", n) + "\n"},
		{"index-keys", idx.String()},
		{"index-keys-twice", idx.String() + idx.String()},
		{"blanks", "K=a" + strings.Repeat(" ", n) + "b\n"},
		{"line-separators", "K=a" + strings.Repeat("\u2028", n/3) + "b\n"},
		{"ref-default", "K=${X:-" + strings.Repeat("d", n) + "}\n"},
		{"unterminated-quote", `K="` + strings.Repeat("a", n)},
		{"closed-quote-then-text", `K="` + strings.Repeat("a", n) + "\"x\n"},
	}
	for _, m := range reader.All() {
		for _, sh := range shapes {
			t.Run(m.Name()+"/"+sh.name, func(t *testing.T) {
				src := []byte(sh.src)
				var before, after runtime.MemStats
				runtime.ReadMemStats(&before)
				reader.Run(m, src)
				runtime.ReadMemStats(&after)
				alloc := after.TotalAlloc - before.TotalAlloc
				t.Logf("%.1f bytes per input byte", float64(alloc)/float64(len(src)))
				if limit := uint64(128*len(src) + 24<<20); alloc > limit {
					t.Errorf("allocated %d bytes on %d input bytes (limit %d)", alloc, len(src), limit)
				}
			})
		}
	}
}
