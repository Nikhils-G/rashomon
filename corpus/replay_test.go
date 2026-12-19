// Tests for replay.go against small synthetic records. The real records do not
// exist yet, so stub models stand in for both the models and the "real"
// programs: testdata/replay is built from the stubs' own readings with known
// faults injected (go test ./corpus -run Fixture -update rewrites it).
package corpus

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"flag"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Nikhils-G/rashomon/reader"
)

var update = flag.Bool("update", false, "rewrite testdata/replay")

// stub reads "KEY=VALUE" lines; lines without '=' are ignored.
type stub struct {
	name          string
	hashComment   bool // the value stops at '#'
	unknownDollar bool // a value holding '$' is committed as Unknown
}

type stubState struct {
	inVal, skip, dollar bool
	key                 string
}

func (m stub) Name() string        { return m.name }
func (m stub) Start() reader.State { return stubState{} }

func (m stub) commit(s stubState, out []reader.Event) []reader.Event {
	k := reader.Value
	if s.dollar && m.unknownDollar {
		k = reader.Unknown
	}
	return append(out, reader.Event{Op: reader.OpCommit, Kind: k})
}

func (m stub) Step(st reader.State, b byte, out []reader.Event) (reader.State, []reader.Event) {
	s := st.(stubState)
	switch {
	case b == '\n':
		if s.inVal {
			out = m.commit(s, out)
		}
		return stubState{}, out
	case !s.inVal && b == '=':
		s.inVal = true
		out = append(out, reader.Event{Op: reader.OpBegin, Key: s.key})
	case !s.inVal:
		s.key += string(b)
	case m.hashComment && b == '#':
		s.skip = true
	case !s.skip:
		s.dollar = s.dollar || b == '$'
		out = append(out, reader.Event{Op: reader.OpByte, B: b})
	}
	return s, out
}

func (m stub) End(st reader.State, out []reader.Event) []reader.Event {
	if s := st.(stubState); s.inVal {
		out = m.commit(s, out)
	}
	return out
}

func stubs() []reader.Machine {
	var ms []reader.Machine
	for _, n := range reader.Names {
		ms = append(ms, stub{name: n, hashComment: n == "python-dotenv"})
	}
	return ms
}

var familyDStub = Family{Name: "D", Count: 2, File: func(i int) []byte {
	return [][]byte{[]byte("PASSWORD=p@ss#word$1\n"), []byte("QUOTED=\"abc\"\n")}[i]
}}

// stubRecord is what the stubs read for case i, minus the readers in skip.
func stubRecord(t *testing.T, ms []reader.Machine, src CaseSource, fam string, i int, skip ...string) Record {
	file, err := src.File(fam, i)
	if err != nil {
		t.Fatal(err)
	}
	rec := Record{Case: CaseID(fam, i), Out: map[string]reader.Outcome{}}
	for _, m := range ms {
		if !slices.Contains(skip, m.Name()) {
			rec.Out[m.Name()] = reader.Run(m, file)
		}
	}
	return rec
}

func writeGz(t *testing.T, path string, recs []Record) {
	var b bytes.Buffer
	zw := gzip.NewWriter(&b) // zero header: the bytes are deterministic
	for _, r := range recs {
		zw.Write(append(r.Canonical(), '\n'))
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, b.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
}

func writeJSONFile(t *testing.T, path string, v any) {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, append(b, '\n'), 0o644); err != nil {
		t.Fatal(err)
	}
}

// buildFixture writes:
//   - A-0000000-0000021.jsonl.gz: A cases 0-20; python-dotenv's A/0000005 is
//     wrong (1 mismatch) and docker-run is left out of A/0000007 (quarantined).
//   - digests-A.json: one digest per reader for chunk 0 (python-dotenv's
//     differs, because of A/0000005) and chunk 1 (docker-run's matches only if
//     A/0004001 is rebuilt without docker-run, as quarantined).
//   - D-0000000-0000002.jsonl.gz and digests-D.json: covered by the records.
func buildFixture(t *testing.T, dir string) {
	ms, src := stubs(), Sources{familyDStub}
	var a []Record
	for i := 0; i < ChunkSize; i++ {
		var r Record
		switch i {
		case 7:
			r = stubRecord(t, ms, src, "A", i, "docker-run")
		default:
			r = stubRecord(t, ms, src, "A", i)
		}
		if i == 5 {
			o := r.Out["python-dotenv"]
			o.Vars = append([]reader.Var(nil), o.Vars...)
			o.Vars[0].Val += "!"
			r.Out["python-dotenv"] = o
		}
		a = append(a, r)
	}
	var a1 []Record
	for i := ChunkSize; i < 2*ChunkSize; i++ {
		if i == ChunkSize+1 {
			a1 = append(a1, stubRecord(t, ms, src, "A", i, "docker-run"))
		} else {
			a1 = append(a1, stubRecord(t, ms, src, "A", i))
		}
	}
	d := []Record{stubRecord(t, ms, src, "D", 0), stubRecord(t, ms, src, "D", 1)}
	writeGz(t, filepath.Join(dir, "A-0000000-0000021.jsonl.gz"), a[:21])
	writeGz(t, filepath.Join(dir, "D-0000000-0000002.jsonl.gz"), d)
	writeJSONFile(t, filepath.Join(dir, "digests-A.json"), append(ChunkDigests("A", 0, reader.Names, a), ChunkDigests("A", 1, reader.Names, a1)...))
	writeJSONFile(t, filepath.Join(dir, "digests-D.json"), ChunkDigests("D", 0, reader.Names, d))
	writeJSONFile(t, filepath.Join(dir, "quarantine-A.json"), []map[string]any{
		{"case": "A/0000007", "reader": "docker-run", "reason": "ok differs between env0 and env1"},
		{"case": "A/0004001", "reader": "docker-run", "reason": "ok differs between env0 and env1"},
		{"case": "A/0000009", "reason": "the two runs differ", "detail": []string{"x", "y"}},
	})
	writeJSONFile(t, filepath.Join(dir, "quarantine-D.json"), []any{})
}

const fixtureDir = "testdata/replay"

func TestReplayFixtureIsCurrent(t *testing.T) {
	if *update {
		if err := os.MkdirAll(fixtureDir, 0o755); err != nil {
			t.Fatal(err)
		}
		buildFixture(t, fixtureDir)
	}
	tmp := t.TempDir()
	buildFixture(t, tmp)
	names, _ := filepath.Glob(filepath.Join(tmp, "*"))
	for _, p := range names {
		want := fixtureContent(t, p)
		got := fixtureContent(t, filepath.Join(fixtureDir, filepath.Base(p)))
		if got == nil || !bytes.Equal(got, want) {
			t.Errorf("%s/%s is stale or missing; run go test ./corpus -run Fixture -update", fixtureDir, filepath.Base(p))
		}
	}
}

// fixtureContent reads a fixture file, decompressing .gz files: compress/flate
// output differs between Go releases, so only the content may be compared.
func fixtureContent(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	if !strings.HasSuffix(path, ".gz") {
		return b
	}
	zr, err := gzip.NewReader(bytes.NewReader(b))
	if err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	out, err := io.ReadAll(zr)
	if err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	return out
}

func TestReplayFixture(t *testing.T) {
	rep, err := Replay(ReplayOptions{Dir: fixtureDir, Models: stubs(), Source: Sources{familyDStub}})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Cases != 23 || len(rep.RecordFiles) != 2 || len(rep.DigestFiles) != 2 {
		t.Fatalf("cases %d, files %v %v", rep.Cases, rep.RecordFiles, rep.DigestFiles)
	}
	for _, n := range reader.Names {
		want := ReaderCounts{Matched: 23}
		switch n {
		case "python-dotenv":
			want = ReaderCounts{Matched: 22, Mismatched: 1}
		case "docker-run":
			want = ReaderCounts{Matched: 22, NotRecorded: 1}
		}
		if got := *rep.Readers[n]; got != want {
			t.Errorf("%s: %+v, want %+v", n, got, want)
		}
	}
	if rep.Mismatches != 1 || len(rep.Shortest) != 1 || rep.Shortest[0].Case != "A/0000005" {
		t.Fatalf("mismatches %d %+v", rep.Mismatches, rep.Shortest)
	}
	if rep.Covered != 7 || rep.Unchecked != 0 || len(rep.Digests) != 14 {
		t.Fatalf("covered %d unchecked %d digests %+v", rep.Covered, rep.Unchecked, rep.Digests)
	}
	for _, d := range rep.Digests {
		wantDiff := d.Chunk == 0 && d.Reader == "python-dotenv"
		if d.Differs() != wantDiff || d.Abstained != 0 || wantDiff && len(d.Lines) != 3 {
			t.Errorf("chunk %d %s: differs %v abstained %d lines %d", d.Chunk, d.Reader, d.Differs(), d.Abstained, len(d.Lines))
		}
	}
	if !rep.Failed() {
		t.Fatal("report with a mismatch is not Failed")
	}

	var out bytes.Buffer
	rep.WriteReport(&out)
	for _, want := range []string{
		"python-dotenv          22          1          0    0.00%            0",
		"7 covered by records, 13 recomputed and matched, 1 differ, 0 undecided",
		"DIGEST DIFFERS A chunk 0 python-dotenv (A/0000000..A/0003999)",
		`  model: {"case":"A/0000000","r":{"python-dotenv":{`,
		"re-run on the real programs: go run ./oracle/run -family A -from 0 -to 4000 -readers python-dotenv -twice -out rerun -ledger rerun",
		`--- A/0000005 python-dotenv (10 bytes) "K=\t\nZ=end\n"`,
		`"K": real value "\t!", model value "\t"; first difference at byte 1: real "!" (0x21), model end`,
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("report lacks %q:\n%s", want, out.String())
		}
	}
}

func TestReplayUnknownIsAbstention(t *testing.T) {
	// PROTOCOL: a case where the model reads any key as Unknown is an
	// abstention for that reader, but the keys it is sure of must still match
	// (unless the real program refused the file); a case without Unknown must
	// match exactly.
	dir := t.TempDir()
	plain := stub{name: "bash"}
	abst := stub{name: "bash", unknownDollar: true}
	files := [][]byte{[]byte("K=$x\nZ=end\n"), []byte("K=$x\nZ=end\n"), []byte("K=$x\nZ=end\n"), []byte("K=x\nZ=end\n")}
	src := Sources{{Name: "D", Count: len(files), File: func(i int) []byte { return files[i] }}}
	good := stubRecord(t, []reader.Machine{plain}, src, "D", 0)
	badZ := stubRecord(t, []reader.Machine{plain}, src, "D", 1)
	o := badZ.Out["bash"]
	o.Vars = []reader.Var{o.Vars[0], {Key: "Z", Val: "END"}}
	badZ.Out["bash"] = o
	refused := Record{Case: CaseID("D", 2), Out: map[string]reader.Outcome{"bash": {OK: false}}}
	// no Unknown in the model's reading here, so a difference is a mismatch
	wrong := stubRecord(t, []reader.Machine{plain}, src, "D", 3)
	o = wrong.Out["bash"]
	o.Vars = []reader.Var{{Key: "K", Val: "y"}, o.Vars[1]}
	wrong.Out["bash"] = o
	writeGz(t, filepath.Join(dir, "D-0000000-0000004.jsonl.gz"), []Record{good, badZ, refused, wrong})

	rep, err := Replay(ReplayOptions{Dir: dir, Models: []reader.Machine{abst}, Source: src})
	if err != nil {
		t.Fatal(err)
	}
	// good and refused abstain; badZ (Z sure but wrong next to an Unknown K)
	// and wrong (no Unknown) are mismatches.
	if got := *rep.Readers["bash"]; got != (ReaderCounts{Unknown: 2, Mismatched: 2}) {
		t.Fatalf("bash: %+v", got)
	}
	var out bytes.Buffer
	rep.WriteReport(&out)
	for _, want := range []string{`"K": real value "y", model value "x"`, `"Z": real value "END", model value "end"`} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("diff should hold %s:\n%s", want, out.String())
		}
	}
}

func TestReplayDigestWithoutModel(t *testing.T) {
	// A reader without a model leaves only its own digests unchecked.
	rep, err := Replay(ReplayOptions{Dir: fixtureDir, Models: stubs()[:6], Source: Sources{familyDStub}})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Unchecked != 2 || len(rep.Digests) != 12 || strings.Join(rep.MissingModel, ",") != "systemd" {
		t.Fatalf("unchecked %d digests %d missing %v", rep.Unchecked, len(rep.Digests), rep.MissingModel)
	}
	for _, d := range rep.Digests {
		if d.Reader == "systemd" {
			t.Fatalf("systemd digest checked without its model: %+v", d)
		}
	}
}

func TestReplayDigestUndecidedPerReader(t *testing.T) {
	// bash reads every '$' value as Unknown, and both A chunks hold some: only
	// bash's two digests are undecided. Every other reader is still verified
	// on its own: python-dotenv's chunk 0 differs, the rest match.
	ms := stubs()
	ms[5] = stub{name: "bash", unknownDollar: true}
	rep, err := Replay(ReplayOptions{Dir: fixtureDir, Models: ms, Source: Sources{familyDStub}, Family: "A"})
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Digests) != 14 {
		t.Fatalf("digests %+v", rep.Digests)
	}
	for _, d := range rep.Digests {
		switch {
		case d.Reader == "bash":
			if d.Abstained == 0 || d.Differs() {
				t.Errorf("bash chunk %d: abstained %d differs %v, want undecided", d.Chunk, d.Abstained, d.Differs())
			}
		case d.Abstained != 0 || d.Differs() != (d.Chunk == 0 && d.Reader == "python-dotenv"):
			t.Errorf("%s chunk %d: abstained %d differs %v", d.Reader, d.Chunk, d.Abstained, d.Differs())
		}
	}
	var out bytes.Buffer
	rep.WriteReport(&out)
	for _, want := range []string{"11 recomputed and matched, 1 differ, 2 undecided", "UNDECIDED bash: 2 chunks", "DIGEST DIFFERS A chunk 0 python-dotenv"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("report lacks %q:\n%s", want, out.String())
		}
	}
	if !rep.Failed() {
		t.Fatal("a differing python-dotenv digest must fail the replay despite bash abstaining")
	}
}

func TestReplayHardFailures(t *testing.T) {
	src := Sources{familyDStub}
	empty := t.TempDir()
	noQuar := t.TempDir()
	buildFixture(t, noQuar)
	os.Remove(filepath.Join(noQuar, "quarantine-A.json"))
	unk := t.TempDir()
	r := stubRecord(t, stubs(), src, "A", 1)
	r.Out["bash"] = reader.Outcome{OK: true, Vars: []reader.Var{{Key: "K", Kind: reader.Unknown}}}
	writeGz(t, filepath.Join(unk, "A-0000000-0000001.jsonl.gz"), []Record{r})
	oldFormat := t.TempDir()
	buildFixture(t, oldFormat)
	os.WriteFile(filepath.Join(oldFormat, "digests-A.json"), []byte(`[{"family":"A","chunk":1,"cases":4000,"sha256":"`+strings.Repeat("0", 64)+`"}]`), 0o644)
	corrupt := t.TempDir()
	os.WriteFile(filepath.Join(corrupt, "A-0000000-0000001.jsonl.gz"), []byte("not gzip"), 0o644)

	cases := []struct {
		name string
		o    ReplayOptions
		want string
	}{
		{"missing dir", ReplayOptions{Dir: filepath.Join(empty, "nope"), Models: stubs(), Source: src}, "the real readings are missing"},
		{"empty dir", ReplayOptions{Dir: empty, Models: stubs(), Source: src}, "the real readings are missing"},
		{"family not recorded", ReplayOptions{Dir: fixtureDir, Models: stubs(), Source: src, Family: "C"}, "for family C"},
		{"no D source", ReplayOptions{Dir: fixtureDir, Models: stubs(), Source: Sources{}}, "no source for family D"},
		{"D source too small", ReplayOptions{Dir: fixtureDir, Models: stubs(), Source: Sources{{Name: "D", Count: 1, File: familyDStub.File}}}, "outside family D"},
		{"no quarantine", ReplayOptions{Dir: noQuar, Models: stubs(), Source: src}, "quarantine-A.json"},
		{"Unknown in a real record", ReplayOptions{Dir: unk, Models: stubs(), Source: src}, "only models may emit"},
		{"old all-reader digest", ReplayOptions{Dir: oldFormat, Models: stubs(), Source: src}, "old all-reader format"},
		{"corrupt gzip", ReplayOptions{Dir: corrupt, Models: stubs(), Source: src}, "gzip"},
		{"no models", ReplayOptions{Dir: fixtureDir, Source: src}, "no models"},
	}
	for _, c := range cases {
		_, err := Replay(c.o)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: err = %v, want it to mention %q", c.name, err, c.want)
		}
	}
}

func TestShortestMismatchesAreKept(t *testing.T) {
	rep := &ReplayReport{show: 2}
	for i, n := range []int{5, 1, 4, 1, 3, 2, 9} {
		rep.addMismatch(Mismatch{Case: CaseID("A", i), File: make([]byte, n)})
	}
	rep.trim()
	if rep.Mismatches != 7 || len(rep.Shortest) != 2 || rep.Shortest[0].Case != "A/0000001" || rep.Shortest[1].Case != "A/0000003" {
		t.Fatalf("%d %+v", rep.Mismatches, rep.Shortest)
	}
}
