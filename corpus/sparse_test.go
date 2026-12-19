// Tests for sparse records: synthetic digest-only chunks of family A, with
// stub machines standing in for the real programs and the models.
package corpus

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Nikhils-G/rashomon/reader"
)

// Two digest-only chunks, 0 and 1, of perChunk cases each (a chunk may be
// shorter than ChunkSize, as at the end of a range): enough '$' values for
// the stub bash model to abstain in both.
const perChunk = 500
const sparseCases = 2 * perChunk

// sparseFixture writes digests-A.json (the "real" readings of real for
// those cases), an empty quarantine, and the sparse file that Sparse
// makes for models, after edit has changed its records. It returns the dir.
func sparseFixture(t *testing.T, real, models []reader.Machine, edit func([]Record) []Record) string {
	t.Helper()
	dir := t.TempDir()
	src := Sources{}
	var recs, sparse []Record
	var ds []Digest
	for chunk := 0; chunk < 2; chunk++ {
		for i := chunk * ChunkSize; i < chunk*ChunkSize+perChunk; i++ {
			rec := stubRecord(t, real, src, "A", i)
			recs = append(recs, rec)
			file, _ := src.File("A", i)
			if s := Sparse(rec, file, models); len(s.Out) > 0 {
				sparse = append(sparse, s)
			}
		}
		ds = append(ds, ChunkDigests("A", chunk, reader.Names, recs)...)
		recs = nil
	}
	if edit != nil {
		sparse = edit(sparse)
	}
	writeJSONFile(t, filepath.Join(dir, "digests-A.json"), ds)
	writeJSONFile(t, filepath.Join(dir, "quarantine-A.json"), []any{})
	writeGz(t, filepath.Join(dir, SparseName("A", 0, sparseCases)), sparse)
	return dir
}

// dollarBash is a bash model that abstains on every value holding '$'.
func dollarBash() []reader.Machine {
	ms := stubs()
	ms[5] = stub{name: "bash", unknownDollar: true}
	return ms
}

func replaySparse(t *testing.T, dir string, ms []reader.Machine) *ReplayReport {
	t.Helper()
	rep, err := Replay(ReplayOptions{Dir: dir, Models: ms, Source: Sources{}})
	if err != nil {
		t.Fatal(err)
	}
	return rep
}

func TestSparseTurnsUndecidedIntoChecked(t *testing.T) {
	ms := dollarBash()
	without := replaySparse(t, sparseFixture(t, stubs(), ms, func([]Record) []Record { return nil }), ms)
	for _, d := range without.Digests {
		if d.Reader == "bash" && d.Abstained == 0 {
			t.Fatalf("without sparse readings bash chunk %d should be undecided: %+v", d.Chunk, d)
		}
	}

	rep := replaySparse(t, sparseFixture(t, stubs(), ms, nil), ms)
	if rep.Failed() || len(rep.Digests) != 14 {
		t.Fatalf("failed %v digests %d", rep.Failed(), len(rep.Digests))
	}
	sparse := 0
	for _, d := range rep.Digests {
		if d.Abstained != 0 || d.Differs() {
			t.Errorf("%s chunk %d: abstained %d differs %v", d.Reader, d.Chunk, d.Abstained, d.Differs())
		}
		if (d.Sparse > 0) != (d.Reader == "bash") {
			t.Errorf("%s chunk %d: %d sparse cases", d.Reader, d.Chunk, d.Sparse)
		}
		sparse += d.Sparse
	}
	// Every case is counted: bash's abstentions as unknown, the rest matched.
	for _, n := range reader.Names {
		c := *rep.Digested[n]
		want := ReaderCounts{Matched: sparseCases}
		if n == "bash" {
			want = ReaderCounts{Matched: sparseCases - sparse, Unknown: sparse}
		}
		if c != want {
			t.Errorf("%s: %+v, want %+v", n, c, want)
		}
	}
	var out strings.Builder
	rep.WriteReport(&out)
	for _, want := range []string{"1 sparse files", "14 recomputed and matched (2 of them with sparse readings), 0 differ, 0 undecided", "cases of the matched digest-only chunks"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("report lacks %q:\n%s", want, out.String())
		}
	}
}

func TestSparseMismatchIsCounted(t *testing.T) {
	// Real bash stops values at '#', the model does not: Sparse keeps those
	// cases too, the digests match, and each one is a counted mismatch.
	real := stubs()
	real[5] = stub{name: "bash", hashComment: true}
	ms := dollarBash()
	rep := replaySparse(t, sparseFixture(t, real, ms, nil), ms)
	c := rep.Digested["bash"]
	if c.Mismatched == 0 || c.Mismatched != rep.Mismatches || !rep.Failed() {
		t.Fatalf("bash %+v, mismatches %d, failed %v", *c, rep.Mismatches, rep.Failed())
	}
	for _, d := range rep.Digests {
		if d.Differs() || d.Abstained != 0 {
			t.Errorf("%s chunk %d: abstained %d differs %v", d.Reader, d.Chunk, d.Abstained, d.Differs())
		}
	}
}

func TestSparseCannotHideAWrongModel(t *testing.T) {
	// The sparse file covers only bash's abstentions; a model mistake outside
	// it changes the rebuilt lines, so the digest differs.
	real := stubs()
	real[5] = stub{name: "bash", hashComment: true}
	ms := dollarBash()
	onlyAbstentions := func(recs []Record) []Record {
		var out []Record
		for _, r := range recs {
			file, _ := Sources{}.File("A", mustIndex(t, r.Case))
			if Abstains(reader.Run(ms[5], file)) {
				out = append(out, r)
			}
		}
		return out
	}
	rep := replaySparse(t, sparseFixture(t, real, ms, onlyAbstentions), ms)
	assertBashDiffers(t, rep)
	if c := rep.Digested["bash"]; *c != (ReaderCounts{}) {
		t.Errorf("a differing chunk must add no counts: %+v", *c)
	}
}

func TestSparseTamperedRecordDiffers(t *testing.T) {
	ms := dollarBash()
	tamper := func(recs []Record) []Record {
		o := recs[len(recs)/2].Out["bash"]
		o.Vars = append([]reader.Var(nil), o.Vars...)
		o.Vars[0].Val += "x"
		recs[len(recs)/2].Out["bash"] = o
		return recs
	}
	assertBashDiffers(t, replaySparse(t, sparseFixture(t, stubs(), ms, tamper), ms))
}

func assertBashDiffers(t *testing.T, rep *ReplayReport) {
	t.Helper()
	differs := 0
	for _, d := range rep.Digests {
		if d.Differs() {
			differs++
			if d.Reader != "bash" {
				t.Errorf("%s chunk %d differs", d.Reader, d.Chunk)
			}
		}
	}
	if differs == 0 || !rep.Failed() {
		t.Fatalf("want a differing bash digest, got %d (failed %v)", differs, rep.Failed())
	}
}

func mustIndex(t *testing.T, id string) int {
	_, i, err := ParseCaseID(id)
	if err != nil {
		t.Fatal(err)
	}
	return i
}

func TestSparseHardFailures(t *testing.T) {
	ms := dollarBash()
	cases := []struct {
		name string
		edit func([]Record) []Record
		want string
	}{
		{"out of order", func(r []Record) []Record { r[0], r[1] = r[1], r[0]; return r }, "out of case order"},
		{"Unknown", func(r []Record) []Record {
			r[0].Out["bash"] = reader.Outcome{OK: true, Vars: []reader.Var{{Key: "K", Kind: reader.Unknown}}}
			return r
		}, "only models may emit"},
		{"no reader", func(r []Record) []Record { r[0].Out = map[string]reader.Outcome{}; return r }, "holds no reader"},
		{"outside the digests", func(r []Record) []Record {
			return append(r, Record{Case: CaseID("A", ChunkSize+perChunk), Out: r[0].Out})
		}, "not in a digest-only chunk"},
		{"other family", func(r []Record) []Record { r[0].Case = CaseID("B", 0); return r }, "file of family A"},
	}
	for _, c := range cases {
		_, err := Replay(ReplayOptions{Dir: sparseFixture(t, stubs(), ms, c.edit), Models: ms, Source: Sources{}})
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: err = %v, want it to mention %q", c.name, err, c.want)
		}
	}

	// A sparse reading for a reader the driver quarantined on that case.
	dir := sparseFixture(t, stubs(), ms, nil)
	first := ""
	ReadRecords(filepath.Join(dir, SparseName("A", 0, sparseCases)), func(_ int, r Record) error {
		if first == "" {
			first = r.Case
		}
		return nil
	})
	writeJSONFile(t, filepath.Join(dir, "quarantine-A.json"), []map[string]any{{"case": first, "reader": "bash", "reason": "test", "detail": []string{}}})
	if _, err := Replay(ReplayOptions{Dir: dir, Models: ms, Source: Sources{}}); err == nil || !strings.Contains(err.Error(), "quarantine") {
		t.Errorf("quarantined: err = %v", err)
	}
}

func TestRecordWriterIsDeterministic(t *testing.T) {
	dir := t.TempDir()
	recs := []Record{stubRecord(t, stubs(), Sources{}, "A", 1), stubRecord(t, stubs(), Sources{}, "A", 2)}
	var got [2][]Record
	for k, name := range []string{"a.jsonl.gz", "b.jsonl.gz"} {
		w, err := CreateRecords(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range recs {
			w.Write(r)
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		if err := ReadRecords(filepath.Join(dir, name), func(_ int, r Record) error { got[k] = append(got[k], r); return nil }); err != nil {
			t.Fatal(err)
		}
	}
	a, _ := os.ReadFile(filepath.Join(dir, "a.jsonl.gz"))
	b, _ := os.ReadFile(filepath.Join(dir, "b.jsonl.gz"))
	if len(a) == 0 || string(a) != string(b) || len(got[0]) != 2 || string(got[0][1].Canonical()) != string(recs[1].Canonical()) {
		t.Fatalf("not deterministic or not read back: %d records", len(got[0]))
	}
}
