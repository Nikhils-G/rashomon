// Driver tests against testdata/fake-harness, linked in as all seven readers:
// records, ok:false, null values, env differences becoming Env, quarantine,
// strict-parse failures, digest stability, and families D and F.
package main

import (
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Nikhils-G/rashomon/corpus"
	"github.com/Nikhils-G/rashomon/reader"
)

func setup(t *testing.T) config {
	t.Helper()
	fake, err := filepath.Abs("testdata/fake-harness")
	if err != nil {
		t.Fatal(err)
	}
	h := t.TempDir()
	for _, r := range reader.Names {
		if err := os.Symlink(fake, filepath.Join(h, r)); err != nil {
			t.Fatal(err)
		}
	}
	shm := t.TempDir()
	out := t.TempDir()
	return config{harnessDir: h, outDir: out, ledgerDir: filepath.Join(out, "ledger"), shmDir: shm,
		lockFile: filepath.Join(shm, "lock"), imagesLock: filepath.Join(out, "none"),
		to: -1, workers: 3, shardSize: 2, readers: reader.Names}
}

func fam(files ...string) corpus.Family {
	return corpus.Family{Name: "T", Count: len(files), File: func(i int) []byte { return []byte(files[i]) }}
}

func records(t *testing.T, c config, f corpus.Family) []string {
	t.Helper()
	gzf, err := os.Open(filepath.Join(c.outDir, fmt.Sprintf("T-%07d-%07d.jsonl.gz", 0, f.Count)))
	if err != nil {
		t.Fatal(err)
	}
	defer gzf.Close()
	zr, err := gzip.NewReader(gzf)
	if err != nil {
		t.Fatal(err)
	}
	b, err := io.ReadAll(zr)
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSuffix(string(b), "\n"), "\n")
}

// line builds the expected canonical record when every reader reads the same,
// except for the readers in other.
func line(id, same string, other map[string]string) string {
	var parts []string
	for _, r := range reader.Names {
		o, ok := other[r]
		if !ok {
			o = same
		}
		parts = append(parts, fmt.Sprintf("%q:%s", r, o))
	}
	return fmt.Sprintf(`{"case":%q,"r":{%s}}`, id, strings.Join(parts, ","))
}

func TestRecords(t *testing.T) {
	c := setup(t)
	f := fam(
		"K=abc\nZ=end\n",
		"!refuse\nK=1\n",
		"BARE\n",
		"K=$HOME\nP=@zzz\nQ=$nope_not_set\n", // zzz and nope_not_set are words of the file, so env1 sets them
		"!exec\nK=1\n",
		"[bash]K=b\n[npm-dotenv]K=n\n",
	)
	if err := drive(c, f, nil); err != nil {
		t.Fatal(err)
	}
	want := []string{
		line("T/0000000", `{"ok":1,"x":0,"v":[["Sw==","v","YWJj"],["Wg==","v","ZW5k"]]}`, nil),
		line("T/0000001", `{"ok":0,"x":0,"v":[]}`, nil),
		line("T/0000002", `{"ok":1,"x":0,"v":[["QkFSRQ==","n",""]]}`, nil),
		line("T/0000003", `{"ok":1,"x":0,"v":[["Sw==","e",""],["UA==","e",""],["UQ==","e",""]]}`, nil),
		line("T/0000004", `{"ok":1,"x":0,"v":[["Sw==","v","MQ=="]]}`, map[string]string{"bash": `{"ok":1,"x":1,"v":[["Sw==","v","MQ=="]]}`}),
		line("T/0000005", `{"ok":1,"x":0,"v":[]}`, map[string]string{
			"bash":       `{"ok":1,"x":0,"v":[["Sw==","v","Yg=="]]}`,
			"npm-dotenv": `{"ok":1,"x":0,"v":[["Sw==","v","bg=="]]}`}),
	}
	got := records(t, c, f)
	if len(got) != len(want) {
		t.Fatalf("%d records, want %d", len(got), len(want))
	}
	var recs []corpus.Record
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("case %d:\n got %s\nwant %s", i, got[i], want[i])
		}
		r, err := corpus.ParseRecord([]byte(got[i]))
		if err != nil {
			t.Errorf("case %d: %v", i, err)
		}
		recs = append(recs, r)
	}

	// One digest per reader, over that reader's lines only.
	var ds []corpus.Digest
	readJSON(t, filepath.Join(c.outDir, "digests-T.json"), &ds)
	wantDs := corpus.ChunkDigests("T", 0, reader.Names, recs)
	if len(ds) != len(reader.Names) {
		t.Fatalf("digests: %+v", ds)
	}
	for i := range ds {
		if ds[i] != wantDs[i] || ds[i].Reader != reader.Names[i] || ds[i].Cases != 6 {
			t.Errorf("digest %d: %+v, want %+v", i, ds[i], wantDs[i])
		}
	}
	var q []Quarantined
	readJSON(t, filepath.Join(c.outDir, "quarantine-T.json"), &q)
	if len(q) != 0 {
		t.Errorf("quarantine: %+v", q)
	}
	var led Ledger
	readJSON(t, filepath.Join(c.ledgerDir, "T.json"), &led)
	b := led.Readers["bash"]
	if led.Cases != 6 || b.Version != "fake-bash 1.0" || b.Refused != 1 || b.Exec != 1 ||
		b.Kinds["v"] != 4 || b.Kinds["n"] != 1 || b.Kinds["e"] != 3 || led.ImagesLock != nil {
		t.Errorf("ledger: %+v bash %+v", led, b)
	}
}

func TestEnvRefuse(t *testing.T) {
	c := setup(t)
	f := fam("K=1\n", "!refuse-env1\nK=1\nB\n")
	if err := drive(c, f, nil); err != nil {
		t.Fatal(err)
	}
	// Refused in env1 only: ok 1 and every key e, nothing quarantined.
	want := line("T/0000001", `{"ok":1,"x":0,"v":[["Qg==","e",""],["Sw==","e",""]]}`, nil)
	if got := records(t, c, f); got[1] != want {
		t.Errorf("record:\n got %s\nwant %s", got[1], want)
	}
	var q []Quarantined
	readJSON(t, filepath.Join(c.outDir, "quarantine-T.json"), &q)
	if len(q) != 0 {
		t.Errorf("quarantine: %+v", q)
	}
}

func TestTwice(t *testing.T) {
	f := fam("K=abc\n", "K=$K\n", "BARE\n", "!refuse\n", "!exec\n")
	var sums []string
	for i := 0; i < 2; i++ { // two separate invocations must write the same bytes
		c := setup(t)
		c.twice = true
		if err := drive(c, f, nil); err != nil {
			t.Fatal(err)
		}
		rec, _ := os.ReadFile(filepath.Join(c.outDir, "T-0000000-0000005.jsonl.gz"))
		dig, _ := os.ReadFile(filepath.Join(c.outDir, "digests-T.json"))
		sums = append(sums, string(rec)+string(dig))
	}
	if sums[0] != sums[1] {
		t.Error("two invocations wrote different record or digest bytes")
	}

	// A key that differs between the runs becomes e; nothing is quarantined.
	c := setup(t)
	c.twice = true
	f = fam("K=1\n", "!flaky\n")
	if err := drive(c, f, nil); err != nil {
		t.Fatalf("flaky key: %v", err)
	}
	if got, want := records(t, c, f)[1], line("T/0000001", `{"ok":1,"x":0,"v":[["RkxBS1k=","e",""]]}`, nil); got != want {
		t.Errorf("flaky key:\n got %s\nwant %s", got, want)
	}

	// x differing between the runs stays quarantined, and the reader is left out.
	c = setup(t)
	c.twice = true
	f = fam("K=1\n", "!flaky-x\n")
	if err := drive(c, f, nil); !errors.Is(err, errQuarantine) {
		t.Fatalf("flaky x: err = %v, want quarantine", err)
	}
	var q []Quarantined
	readJSON(t, filepath.Join(c.outDir, "quarantine-T.json"), &q)
	if len(q) != 1 || q[0].Case != "T/0000001" || q[0].Reader != "bash" || len(q[0].Detail) != 2 {
		t.Errorf("quarantine: %+v", q)
	}
	if got := records(t, c, f)[1]; strings.Contains(got, `"bash"`) {
		t.Errorf("quarantined reader recorded: %s", got)
	}
}

func TestTwiceEvery(t *testing.T) {
	// Shards of 2 cases, every 2nd shard (0 and 2) runs twice. !flaky-x gives
	// bash x in its first env1 call only, so it is quarantined exactly when its
	// shard runs twice.
	for _, c := range []struct {
		at        int
		twiceRuns bool
	}{{0, true}, {2, false}, {4, true}} {
		cfg := setup(t)
		cfg.twiceEvery = 2
		files := []string{"K=1\n", "K=2\n", "K=3\n", "K=4\n", "K=5\n", "K=6\n"}
		files[c.at] = "!flaky-x\n"
		err := drive(cfg, fam(files...), nil)
		if c.twiceRuns != errors.Is(err, errQuarantine) {
			t.Errorf("flaky-x at case %d: err = %v, want quarantine %v", c.at, err, c.twiceRuns)
		}
		var led Ledger
		readJSON(t, filepath.Join(cfg.ledgerDir, "T.json"), &led)
		if led.TwiceEvery != 2 || led.TwiceCases != 4 || led.Twice {
			t.Errorf("ledger: twice %v every %d cases %d", led.Twice, led.TwiceEvery, led.TwiceCases)
		}
	}
	cfg := setup(t)
	cfg.twice, cfg.twiceEvery = true, 2
	if err := drive(cfg, fam("K=1\n"), nil); err == nil {
		t.Error("-twice with -twice-every accepted")
	}
}

func TestCompareModels(t *testing.T) {
	// The real models read case 0 exactly as the fake harness does; case 1 is
	// the fake's own syntax (KEY without '=' is null for the fake), so a model
	// that drops or reads it differently is a mismatch.
	c := setup(t)
	c.compareModels = true
	c.recordsDir = filepath.Join(t.TempDir(), "recs")
	f := fam("K=abc\nZ=end\n", "[bash]K=b\n")
	if err := drive(c, f, nil); err != nil {
		t.Fatal(err)
	}
	var led Ledger
	readJSON(t, filepath.Join(c.ledgerDir, "T.json"), &led)
	if led.Records != filepath.Join(c.recordsDir, "T-0000000-0000002.jsonl.gz") {
		t.Errorf("records path %s", led.Records)
	}
	if _, err := os.Stat(led.Records); err != nil {
		t.Error(err)
	}
	for _, r := range reader.Names {
		m := led.Readers[r].Models
		if m == nil || m.Matched+m.Mismatched+m.Abstained != 2 || m.Matched < 1 || len(m.First) != m.Mismatched {
			t.Errorf("%s: %+v", r, m)
		}
	}
	if b := led.Readers["bash"].Models; b.Mismatched != 1 || b.First[0] != "T/0000001" {
		t.Errorf("bash: %+v", b) // the fake gives bash K=b, the bash model a command attempt
	}
}

func TestMergeRuns(t *testing.T) {
	v := func(k, val string) reader.Var { return reader.Var{Key: k, Kind: reader.Value, Val: val} }
	e := func(k string) reader.Var { return reader.Var{Key: k, Kind: reader.Env} }
	a := reader.Outcome{OK: true, Vars: []reader.Var{v("", ""), v("A", "1"), v("P", "7")}}
	b := reader.Outcome{OK: true, Vars: []reader.Var{v("A", "1"), v("P", "8"), v("Q", "x")}}
	got, ok := mergeRuns(a, b)
	want := reader.Outcome{OK: true, Vars: []reader.Var{e(""), v("A", "1"), e("P"), e("Q")}}
	if !ok || !got.Equal(want) {
		t.Errorf("got %+v %v, want %+v", got, ok, want)
	}
	if _, ok := mergeRuns(a, reader.Outcome{OK: true, Exec: true, Vars: a.Vars}); ok {
		t.Error("x differing between runs was merged")
	}
	if _, ok := mergeRuns(a, reader.Outcome{}); ok {
		t.Error("ok differing between runs was merged")
	}
}

func TestStrictFailures(t *testing.T) {
	for _, kind := range []string{"b64", "noncanon", "order", "okfalse-vars", "missing-ok",
		"extra-field", "x", "dupkey", "number", "extra-line", "exit"} {
		c := setup(t)
		f := fam("K=1\n", "K=2\n", "!bad="+kind+"\n")
		err := drive(c, f, nil)
		t.Logf("%s: %v", kind, err)
		if err == nil || errors.Is(err, errQuarantine) {
			t.Errorf("%s: err = %v, want a hard error", kind, err)
		}
		if _, statErr := os.Stat(filepath.Join(c.outDir, "T-0000000-0000003.jsonl.gz")); statErr == nil {
			t.Errorf("%s: a record file was written after a failure", kind)
		}
	}
}

func TestArgs(t *testing.T) {
	c := setup(t)
	c.from = 1
	if err := drive(c, fam("K=1\n", "K=1\n"), nil); err == nil {
		t.Error("unaligned -from accepted")
	}
	c = setup(t)
	c.readers = []string{"nope"}
	if err := drive(c, fam("K=1\n"), nil); err == nil {
		t.Error("unknown reader accepted")
	}
	c = setup(t)
	c.harnessDir = t.TempDir()
	if err := drive(c, fam("K=1\n"), nil); err == nil {
		t.Error("missing harness accepted")
	}
}

func TestMergeDigests(t *testing.T) {
	p := filepath.Join(t.TempDir(), "d.json")
	old := []corpus.Digest{{Family: "T", Chunk: 0, Reader: "bash", Cases: 4000, SHA256: "a"},
		{Family: "T", Chunk: 1, Reader: "bash", Cases: 4000, SHA256: "b"}, {Family: "T", Chunk: 1, Reader: "systemd", Cases: 4000, SHA256: "d"}}
	if err := writeJSON(p, old); err != nil {
		t.Fatal(err)
	}
	// A bash-only re-run of chunk 1 replaces bash's digest there and keeps systemd's.
	if err := mergeDigests(p, []corpus.Digest{{Family: "T", Chunk: 1, Reader: "bash", Cases: 10, SHA256: "c"}}); err != nil {
		t.Fatal(err)
	}
	var got []corpus.Digest
	readJSON(t, p, &got)
	if len(got) != 3 || got[0].SHA256 != "a" || got[1].SHA256 != "c" || got[2].SHA256 != "d" {
		t.Errorf("merged: %+v", got)
	}
}

func TestMergeQuarantine(t *testing.T) {
	p := filepath.Join(t.TempDir(), "q.json")
	old := []Quarantined{{Case: "T/0000001", Reason: "old"}, {Case: "T/0004001", Reason: "old"}}
	if err := writeJSON(p, old); err != nil {
		t.Fatal(err)
	}
	if err := mergeQuarantine(p, 4000, 8000, []Quarantined{{Case: "T/0004002", Reason: "new"}}); err != nil {
		t.Fatal(err)
	}
	var got []Quarantined
	readJSON(t, p, &got)
	if len(got) != 2 || got[0].Case != "T/0000001" || got[1].Case != "T/0004002" {
		t.Errorf("merged: %+v", got)
	}
}

func TestFamilies(t *testing.T) {
	c := setup(t)
	c.family, c.demo = "F", "../../demo.env"
	if f, _, err := family(c); err != nil || f.Count != 6 {
		t.Errorf("F: %d cases, %v", f.Count, err)
	}
	d := t.TempDir()
	os.WriteFile(filepath.Join(d, "b.env"), []byte("K=1\n"), 0o644)
	c.family, c.hostileDir = "D", d
	if f, paths, err := family(c); err != nil || f.Count != 1 || len(paths) != 1 || paths[0] != "b.env" {
		t.Errorf("D: %v %v", paths, err)
	}
	c.family = "nope"
	if _, _, err := family(c); err == nil {
		t.Error("unknown family accepted")
	}
	if err := drive(c, corpus.Family{Name: "T"}, nil); err != nil {
		t.Errorf("empty family: %v", err)
	}
}

func readJSON(t *testing.T, path string, v any) {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, v); err != nil {
		t.Fatal(err)
	}
}
