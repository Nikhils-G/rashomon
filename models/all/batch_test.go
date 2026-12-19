// Tests that every model's StepAll gives exactly the events of Step.
package all_test

import (
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Nikhils-G/rashomon/corpus"
	"github.com/Nikhils-G/rashomon/models/internal/modeltest"
	"github.com/Nikhils-G/rashomon/reader"
)

// sizes are the StepAll chunkings tried on every input: byte by byte, small
// odd chunks, and reader.Run's own chunk.
var sizes = [][]int{{1}, {2, 3, 5, 7}, {4096}, {64 << 10}}

func checkAll(t *testing.T, src []byte) {
	t.Helper()
	for _, m := range reader.All() {
		for _, sz := range sizes {
			modeltest.Check(t, m, src, sz)
		}
	}
}

// TestStepAllRandom: random files over the bytes that matter to some reader.
func TestStepAllRandom(t *testing.T) {
	alpha := append(append([]string{}, corpus.TokensB...),
		"K", "export", "${", "}", ":-", ":?", "?", "+", "(", ")", "`", ";", "~", "[", "]",
		"\x00", "\xef\xbb\xbf", "\xc5\xbf", "\xe2\x84\xaa", "\xc2\xa0", "\xff", "\xc3", "0", "_", ".", "-")
	r := rand.New(rand.NewSource(1))
	n := 3000
	if testing.Short() {
		n = 300
	}
	for i := 0; i < n; i++ {
		var b strings.Builder
		for j := r.Intn(60); j > 0; j-- {
			b.WriteString(alpha[r.Intn(len(alpha))])
		}
		checkAll(t, []byte(b.String()))
	}
}

// TestStepAllCorpus: a spread of every generated family, and every hostile fixture.
func TestStepAllCorpus(t *testing.T) {
	per := 400
	if testing.Short() {
		per = 40
	}
	for _, f := range corpus.Families() {
		step := max(1, f.Count/per)
		for i := 0; i < f.Count; i += step {
			checkAll(t, f.File(i))
		}
	}
	files, err := filepath.Glob("../../testdata/hostile/*/*.env")
	if err != nil || len(files) == 0 {
		t.Fatalf("no hostile fixtures: %v", err)
	}
	for _, p := range files {
		src, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		checkAll(t, src)
	}
}

// TestStepAllHuge: inputs that cross many 64 KiB chunks.
func TestStepAllHuge(t *testing.T) {
	if testing.Short() {
		t.Skip("large inputs")
	}
	for _, src := range [][]byte{realistic(1 << 20), longLine(300 << 10), manyKeys(20_000),
		[]byte("K=\"" + strings.Repeat("a\\n ", 50_000) + "\"\n")} {
		for _, m := range reader.All() {
			// One Check (one byte-by-byte reference run): chunks cycle 64 KiB, 1000, 7.
			modeltest.Check(t, m, src, []int{64 << 10, 1000, 7})
		}
	}
}
