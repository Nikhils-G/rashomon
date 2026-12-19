// Tests of provereal: witness generation with the real models on a tiny
// sample, the value list, and the read-back and tally with fake harnesses.
package main

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Nikhils-G/rashomon/corpus"
	"github.com/Nikhils-G/rashomon/internal/claims"
	"github.com/Nikhils-G/rashomon/prove"
	"github.com/Nikhils-G/rashomon/reader"
)

func pick(names ...string) []reader.Machine {
	var ms []reader.Machine
	for _, n := range names {
		m, ok := reader.Get(n)
		if !ok {
			panic(n)
		}
		ms = append(ms, m)
	}
	return ms
}

var testLim = prove.Limits{MaxStates: 20_000}

func TestGenerate(t *testing.T) {
	vals := []value{{"x/0", []byte("abc")}, {"x/1", []byte("p@ss#word$1")}, {"x/2", []byte("abc")}}
	sets := [][]reader.Machine{pick("compose"), pick("npm-dotenv", "docker-run"), pick("bash", "systemd")}
	counts, ws := generate(vals, sets, testLim, 10*time.Second, 2, io.Discard)
	// {npm-dotenv, docker-run} cannot share p@ss#word$1 (prove TestG1).
	if counts[1][1].Status != prove.Impossible {
		t.Errorf("npm-dotenv+docker-run on p@ss#word$1: %v", counts[1][1].Status)
	}
	perSet := make([]int, len(sets))
	for _, w := range ws {
		perSet[w.Set]++
		if !w.modelOK {
			t.Errorf("set %d value %d: the models do not read the witness back", w.Set, w.Value)
		}
		if !bytes.HasPrefix(w.File, []byte("K=")) || !bytes.HasSuffix(w.File, []byte("\n"+corpus.Sentinel)) {
			t.Errorf("witness file %q", w.File)
		}
		for _, m := range sets[w.Set] {
			if !reader.Run(m, w.File).Equal(expected(vals[w.Value].v)) {
				t.Errorf("%s does not read %q as the value", m.Name(), w.File)
			}
		}
	}
	// "abc" twice is one witness per set; p@ss#word$1 adds one where SAT.
	if !reflect.DeepEqual(perSet, []int{2, 1, 2}) {
		t.Errorf("witnesses per set %v", perSet)
	}
	_, again := generate(vals, sets, testLim, 10*time.Second, 1, io.Discard)
	if !reflect.DeepEqual(ws, again) {
		t.Error("generation is not deterministic")
	}
}

func TestValues(t *testing.T) {
	vals, err := values("../..", 1)
	if err != nil {
		t.Fatal(err)
	}
	// 8,421 family A values, PASSWORD PRIVATE_KEY QUOTED CMD NOTE, 20 secrets.
	if len(vals) != 8421+5+20 {
		t.Errorf("%d values", len(vals))
	}
	if vals[0].id != "A/0000000" || len(vals[0].v) != 0 || vals[8421].id != "demo/CMD" || vals[len(vals)-1].id != "secret/19" {
		t.Errorf("order: %s %s %s", vals[0].id, vals[8421].id, vals[len(vals)-1].id)
	}
	all := strings.Join(secrets, "")
	for _, c := range "'\"#$\\ =~`{}" {
		if !strings.ContainsRune(all, c) {
			t.Errorf("no secret holds %q", c)
		}
	}
	if len(readerSets()) != 13 {
		t.Errorf("%d reader sets", len(readerSets()))
	}
}

// fakeHarness writes a harness that reads each case's first line after "K="
// as K's value (right for a bare spelling) and Z=end, or with wrong set, the
// value "wrong" for every case.
func fakeHarness(t *testing.T, dir, name string, wrong bool) {
	t.Helper()
	val := `$(head -n 1 "$1/cases/$n.env" | cut -d= -f2- | tr -d '\n' | base64 -w0)`
	if wrong {
		val = "d3Jvbmc="
	}
	body := `#!/bin/sh
[ "$1" = --version ] && exit 0
cut -f1 "$1/manifest.tsv" | while read -r n; do
  printf '{"n":%s,"ok":true,"x":false,"vars":{"Sw==":"%s","Wg==":"ZW5k"}}\n' "$n" "` + val + `"
done
`
	if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
}

func TestReadRealAndTally(t *testing.T) {
	dir := t.TempDir()
	fakeHarness(t, dir, "compose", false)
	fakeHarness(t, dir, "systemd", true)
	// bash has no harness here, so its witnesses stay unchecked.
	vals := []value{{"x/0", []byte("abc")}, {"x/1", []byte("hello")}}
	sets := [][]reader.Machine{pick("compose"), pick("systemd"), pick("compose", "systemd"), pick("bash")}
	counts, ws := generate(vals, sets, testLim, 10*time.Second, 2, io.Discard)
	if len(ws) != 8 {
		t.Fatalf("%d witnesses", len(ws))
	}
	unavailable, err := readReal(dir, ws, vals, sets, 1, 2, &bytes.Buffer{})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(unavailable, []string{"bash"}) {
		t.Errorf("unavailable %v", unavailable)
	}
	frag := claims.ProveRealFragment{Name: "t", Values: len(vals), Unavailable: unavailable}
	tally(&frag, counts, ws, vals, sets)
	type c struct{ checked, ok, mismatch int }
	want := []c{{2, 2, 0}, {2, 0, 2}, {2, 0, 2}, {0, 0, 0}}
	for i, s := range frag.Sets {
		if got := (c{s.RealChecked, s.RealOK, s.RealMismatch}); got != want[i] {
			t.Errorf("%s: %+v, want %+v", s.Set, got, want[i])
		}
		if s.SAT != 2 || s.Witnesses != 2 || s.ModelOK != 2 {
			t.Errorf("%s: %+v", s.Set, s)
		}
	}
	wantFirst := []claims.ProveRealCase{{Set: "systemd", Case: "x/0", Len: 3}, {Set: "systemd", Case: "x/1", Len: 5},
		{Set: "compose+systemd", Case: "x/0", Len: 3}, {Set: "compose+systemd", Case: "x/1", Len: 5}}
	if !reflect.DeepEqual(frag.FirstMismatches, wantFirst) {
		t.Errorf("first mismatches %+v", frag.FirstMismatches)
	}

	// The fragment written the way run writes it parses back.
	root := t.TempDir()
	if err := writeFragment(root, frag); err != nil {
		t.Fatal(err)
	}
	got, err := claims.ProveRealFragments(root)
	if err != nil || len(got) != 1 || !reflect.DeepEqual(got[0].Sets, frag.Sets) {
		t.Fatalf("round trip: %v %+v", err, got)
	}
	b, _ := os.ReadFile(filepath.Join(root, "ledger", "provereal", "t.json"))
	if bytes.Contains(b, []byte("hello")) {
		t.Error("the fragment holds a value")
	}

	// A harness that fails a call stops the run.
	os.WriteFile(filepath.Join(dir, "compose"), []byte("#!/bin/sh\n[ \"$1\" = --version ] && exit 0\nexit 3\n"), 0o755)
	if _, err := readReal(dir, ws, vals, sets, 1, 2, &bytes.Buffer{}); err == nil {
		t.Error("a failing harness was not an error")
	}
}

func TestSpread(t *testing.T) {
	ws := make([]witness, 1000)
	for i := range ws {
		ws[i].Value = i
	}
	got := spread(ws, 300)
	if len(got) != 300 || got[0].Value != 0 || got[299].Value != 996 {
		t.Errorf("%d, first %d, last %d", len(got), got[0].Value, got[len(got)-1].Value)
	}
	if len(spread(ws[:10], 300)) != 10 {
		t.Error("a short list was cut")
	}
}

func TestHarnessDir(t *testing.T) {
	if _, err := harnessDir("relative/dir"); err == nil {
		t.Error("relative -harness accepted")
	}
	open := t.TempDir()
	os.Chmod(open, 0o757)
	if _, err := harnessDir(open); err == nil {
		t.Error("world-writable harness dir accepted")
	}
	dir, err := harnessDir("")
	if err != nil || !strings.HasSuffix(dir, filepath.Join("oracle", "harness")) {
		t.Errorf("default: %q %v", dir, err)
	}
}

func TestAnswersFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "work", "answers.json")
	vals := []value{{"x/0", []byte("abc")}, {"x/1", []byte("a b")}}
	sets := [][]reader.Machine{pick("compose"), pick("bash", "systemd")}
	c1, w1, err := solve(path, vals, sets, testLim, 10*time.Second, 2, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Stat(path); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("answers file: %v %v", fi, err)
	}
	c2, w2, err := solve(path, vals, sets, testLim, 10*time.Second, 2, io.Discard)
	if err != nil || !reflect.DeepEqual(c1, c2) || !reflect.DeepEqual(w1, w2) {
		t.Errorf("reloaded answers differ: %v", err)
	}
	if _, _, err := solve(path, vals[:1], sets, testLim, 10*time.Second, 2, io.Discard); err == nil {
		t.Error("answers for other values were reused")
	}
}
