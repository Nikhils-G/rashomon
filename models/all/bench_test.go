// Benchmarks and a linear-time check of reader.Run over every model.
package all_test

// Benchmarks and a linear-time check for reader.Run over every model, on three
// input shapes: a realistic file, one long line, and many short keys.
//
//	GOMAXPROCS=2 go test -run '^$' -bench . -benchtime 1x ./models/all
//	GOMAXPROCS=2 go test -run TestLinearTime ./models/all

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	_ "github.com/Nikhils-G/rashomon/models/all"
	"github.com/Nikhils-G/rashomon/reader"
)

// realistic is about size bytes of the lines real .env files hold: plain,
// quoted, exported, commented, URLs, empty values, ${...} references to earlier
// keys and an occasional multi-line quoted key.
func realistic(size int) []byte {
	var b strings.Builder
	for i := 0; b.Len() < size; i++ {
		switch i % 10 {
		case 0:
			fmt.Fprintf(&b, "# section %d\n", i)
		case 1:
			fmt.Fprintf(&b, "APP_NAME_%d=service-%d\n", i, i)
		case 2:
			fmt.Fprintf(&b, "export DB_HOST_%d=db%d.internal.example.com\n", i, i)
		case 3:
			fmt.Fprintf(&b, "DB_PASSWORD_%d=\"p@ss w0rd %d with spaces\"\n", i, i)
		case 4:
			fmt.Fprintf(&b, "API_URL_%d=https://api.example.com/v1/items?id=%d#frag\n", i, i)
		case 5:
			fmt.Fprintf(&b, "TOKEN_%d='sk_live_%08x%08x'\n", i, i*7919, i*104729)
		case 6:
			fmt.Fprintf(&b, "EMPTY_%d=\n", i)
		case 7:
			fmt.Fprintf(&b, "FULL_URL_%d=${API_URL_%d}/extra\n", i, i-3)
		case 8:
			fmt.Fprintf(&b, "PORT_%d=%d # inline comment\n", i, 1000+i%60000)
		case 9:
			if i%1000 == 9 {
				fmt.Fprintf(&b, "CERT_%d=\"-----BEGIN CERT-----\nMIIBszCCAVmgAwIBAgIU\n-----END CERT-----\"\n", i)
			} else {
				fmt.Fprintf(&b, "  SPACED_%d  =  padded value  \n", i)
			}
		}
	}
	return []byte(b.String())
}

// longLine is one KEY=value line whose value is about size bytes.
func longLine(size int) []byte {
	return []byte("LONG=" + strings.Repeat("abcdefghij", size/10) + "\n")
}

// manyKeys is n lines K<i>=v<i>.
func manyKeys(n int) []byte {
	var b strings.Builder
	for i := 0; i < n; i++ {
		fmt.Fprintf(&b, "K%d=v%d\n", i, i)
	}
	return []byte(b.String())
}

// resetKeys is manyKeys(n) twice: every key is set again in a big table.
func resetKeys(n int) []byte { k := manyKeys(n); return append(k, k...) }

// blankRun is one value with a run of n blanks inside it.
func blankRun(n int) []byte { return []byte("K=a" + strings.Repeat(" \t", n/2) + "b\nZ=end\n") }

// longRef is a ${...} reference whose name and default are about n bytes each.
func longRef(n int) []byte {
	return []byte("K=${" + strings.Repeat("N", n) + "}\nD=${X:-" + strings.Repeat("d", n) + "}\n")
}

func benchRun(b *testing.B, name string, src []byte) {
	m, ok := reader.Get(name)
	if !ok {
		b.Fatalf("no model %s", name)
	}
	b.SetBytes(int64(len(src)))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		reader.Run(m, src)
	}
}

var (
	big   = realistic(10 << 20)
	line  = longLine(1 << 20)
	keys  = manyKeys(100_000)
	bench = func(b *testing.B, name string) {
		b.Run("realistic10MB", func(b *testing.B) { benchRun(b, name, big) })
		b.Run("line1MB", func(b *testing.B) { benchRun(b, name, line) })
		b.Run("keys100k", func(b *testing.B) { benchRun(b, name, keys) })
	}
)

func BenchmarkRunPythonDotenv(b *testing.B) { bench(b, "python-dotenv") }
func BenchmarkRunNpmDotenv(b *testing.B)    { bench(b, "npm-dotenv") }
func BenchmarkRunNodeEnvFile(b *testing.B)  { bench(b, "node-env-file") }
func BenchmarkRunCompose(b *testing.B)      { bench(b, "compose") }
func BenchmarkRunDockerRun(b *testing.B)    { bench(b, "docker-run") }
func BenchmarkRunBash(b *testing.B)         { bench(b, "bash") }
func BenchmarkRunSystemd(b *testing.B)      { bench(b, "systemd") }

// TestLinearTime fails if doubling an input more than 2.5x the time of Run for
// any reader, on the benchmark shapes and on three that once were quadratic:
// keys set again in a big table, a long blank run, a long ${...} name. Each size is timed as the best of three runs to damp noise.
func TestLinearTime(t *testing.T) {
	// Wall-clock ratios flake on a loaded machine, so this check is opt-in:
	// RASHOMON_PERF=1 go test -run LinearTime ./models/all/
	if testing.Short() || os.Getenv("RASHOMON_PERF") != "1" {
		t.Skip("timing test: set RASHOMON_PERF=1 to run it")
	}
	shapes := []struct {
		name string
		gen  func(n int) []byte
		n    int
	}{
		{"realistic", realistic, 1 << 20},
		{"line", longLine, 256 << 10},
		{"keys", manyKeys, 20_000},
		{"reset", resetKeys, 20_000},
		{"blanks", blankRun, 256 << 10},
		{"ref", longRef, 128 << 10},
	}
	best := func(m reader.Machine, src []byte) time.Duration {
		d := time.Duration(1<<63 - 1)
		for i := 0; i < 3; i++ {
			t0 := time.Now()
			reader.Run(m, src)
			d = min(d, time.Since(t0))
		}
		return d
	}
	for _, m := range reader.All() {
		for _, sh := range shapes {
			t.Run(m.Name()+"/"+sh.name, func(t *testing.T) { // -run TestLinearTime/<reader> picks one reader
				small, large := best(m, sh.gen(sh.n)), best(m, sh.gen(2*sh.n))
				ratio := float64(large) / float64(small)
				t.Logf("%8v -> %8v  x%.2f", small, large, ratio)
				if ratio > 2.5 {
					t.Errorf("doubling the input took x%.2f the time (%v -> %v)", ratio, small, large)
				}
			})
		}
	}
}
