// TestAppendReaderLine: the replay's direct line encoder writes exactly the
// bytes of Record.ReaderLine, so a digest recomputed with it is the digest the
// driver wrote.
package corpus

import (
	"bytes"
	"math/rand"
	"testing"

	"github.com/Nikhils-G/rashomon/reader"
)

func TestAppendReaderLine(t *testing.T) {
	rng := rand.New(rand.NewSource(7))
	pieces := []string{"", "K", "Z", "a b", "\"", "\\", "<", ">&", "é", "\xff", "\x00", "\n", "v1_K", "=", "日本"}
	word := func() string {
		s := ""
		for n := rng.Intn(4); n > 0; n-- {
			s += pieces[rng.Intn(len(pieces))]
		}
		return s
	}
	ids := []string{"A/0168000", "D/0000154", "F/0000005", "x<y/1", "q\"/2", "é/3"}
	kinds := []reader.Kind{reader.Value, reader.NoValue, reader.Env, reader.Unknown}
	var buf []byte
	for i := 0; i < 20000; i++ {
		o := reader.Outcome{OK: rng.Intn(2) == 0, Exec: rng.Intn(3) == 0}
		seen := map[string]bool{}
		for n := rng.Intn(5); n > 0; n-- {
			k := word()
			if seen[k] {
				continue
			}
			seen[k] = true
			v := reader.Var{Key: k, Kind: kinds[rng.Intn(len(kinds))]}
			if v.Kind == reader.Value {
				v.Val = word()
			}
			o.Vars = append(o.Vars, v)
		}
		if rng.Intn(2) == 0 {
			reader.SortVars(o.Vars) // models give sorted vars; unsorted ones are sorted too
		}
		id, name, has := ids[rng.Intn(len(ids))], reader.Names[rng.Intn(len(reader.Names))], rng.Intn(10) > 0
		rec := Record{Case: id, Out: map[string]reader.Outcome{}}
		if has {
			rec.Out[name] = o
		}
		want := rec.ReaderLine(name)
		buf = appendReaderLine(buf[:0], id, name, o, has)
		if !bytes.Equal(buf, want) {
			t.Fatalf("case %d:\n got  %s\n want %s", i, buf, want)
		}
	}
}
