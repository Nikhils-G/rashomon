package fix

import (
	"fmt"
	"strings"
	"testing"

	"github.com/Nikhils-G/rashomon/prove"
	"github.com/Nikhils-G/rashomon/reader"
)

// manyKeys is n lines K0=v .. K<n-1>=v, the shape of the hostile 1M-keys file.
func manyKeys(n int) []byte {
	var b strings.Builder
	for i := 0; i < n; i++ {
		fmt.Fprintf(&b, "K%d=v\n", i)
	}
	return []byte(b.String())
}

// benchFix plans the file as rashomon fix (Split false) and rashomon split
// (Split true) do: python-dotenv is the truth, every model is a reader.
func benchFix(b *testing.B, n int, split bool) {
	src := manyKeys(n)
	truth, _ := reader.Get("python-dotenv")
	o := Options{Truth: truth, Readers: reader.All(), Split: split, Limits: prove.Limits{MaxStates: 100_000}}
	b.SetBytes(int64(len(src)))
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if _, err := Fix(src, o); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkFix10k(b *testing.B)    { benchFix(b, 10_000, false) }
func BenchmarkFix100k(b *testing.B)   { benchFix(b, 100_000, false) }
func BenchmarkSplit10k(b *testing.B)  { benchFix(b, 10_000, true) }
func BenchmarkSplit100k(b *testing.B) { benchFix(b, 100_000, true) }
