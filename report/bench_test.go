// Benchmarks of check on large generated files.
package report_test

import (
	"fmt"
	"io"
	"strings"
	"testing"

	_ "github.com/Nikhils-G/rashomon/models/all"
	"github.com/Nikhils-G/rashomon/reader"
	"github.com/Nikhils-G/rashomon/report"
)

// benchCheck is rashomon check on n lines K0=v .. K<n-1>=v with every model.
func benchCheck(b *testing.B, n int) {
	var sb strings.Builder
	for i := 0; i < n; i++ {
		fmt.Fprintf(&sb, "K%d=v\n", i)
	}
	src := []byte(sb.String())
	ms := reader.All()
	o := report.Options{FPKey: make([]byte, 32)}
	b.SetBytes(int64(len(src)))
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if err := report.WriteText(io.Discard, report.Build(src, ms), o); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkCheck10k(b *testing.B)  { benchCheck(b, 10_000) }
func BenchmarkCheck100k(b *testing.B) { benchCheck(b, 100_000) }
