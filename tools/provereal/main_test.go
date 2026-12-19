// Tests of provereal: witness generation with the real models on a tiny
// sample, the value list, and the read-back and tally with fake harnesses.
package main

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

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
	counts, ws := generate(vals, sets, testLim, 10*time.Second, 2, true, io.Discard)
	// {npm-dotenv, docker-run} cannot share p@ss#word$1 (prove TestG1), and
	// certcheck accepts the certificate.
	if a := counts[1][1]; a.Status != prove.Impossible || !a.Certified || a.CertInvalid {
		t.Errorf("npm-dotenv+docker-run on p@ss#word$1: %+v", a)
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
	_, again := generate(vals, sets, testLim, 10*time.Second, 1, false, io.Discard)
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

// realisticDigest pins the 300 measured values: a change to the generator or
// its seed fails here, and ledger/provereal/realistic.json must be run again.
const realisticDigest = "c237ad3c94cd2ca6f5b6ee545043fc171f32673ea279c18e4ab81a0271997b42"

func TestRealisticSecrets(t *testing.T) {
	vals := realisticValues(300)
	h := sha256.New()
	seen := map[string]bool{}
	for _, v := range vals {
		fmt.Fprintf(h, "%d:%s\n", len(v.v), v.v)
		if len(v.v) < 12 || len(v.v) > 64 || !utf8.Valid(v.v) || seen[string(v.v)] {
			t.Errorf("%s: %d bytes, valid UTF-8 %v, repeated %v", v.id, len(v.v), utf8.Valid(v.v), seen[string(v.v)])
		}
		seen[string(v.v)] = true
	}
	if got := fmt.Sprintf("%x", h.Sum(nil)); got != realisticDigest {
		t.Errorf("realistic values digest %s, want %s", got, realisticDigest)
	}
	if vals[0].id != "realistic/000" || vals[299].id != "realistic/299" || !reflect.DeepEqual(realisticValues(10), vals[:10]) {
		t.Errorf("ids %s %s, or the first values depend on n", vals[0].id, vals[299].id)
	}
	// NUL joins the values, so "\x00 " is a leading blank and " \x00" a trailing one.
	all := ""
	for _, v := range vals {
		all += "\x00" + string(v.v)
	}
	all += "\x00"
	for c := byte(0x21); c < 0x7f; c++ {
		if !strings.ContainsRune(all, rune(c)) {
			t.Errorf("no value holds %q", c)
		}
	}
	for _, s := range []string{"eyJ", "==", "${", " #", "\x00 ", " \x00", "\t", "😀", "\u00a0", "\u2028", "\r", "\n", "postgres://u:"} {
		if !strings.Contains(all, s) {
			t.Errorf("no value holds %q", s)
		}
	}
	var names []string
	for _, s := range realisticSets() {
		names = append(names, setName(s))
	}
	want := []string{setName(reader.All()), "python-dotenv+npm-dotenv+node-env-file+compose+bash+systemd",
		"python-dotenv+compose", "npm-dotenv+node-env-file", "bash+systemd", "compose+docker-run"}
	if !reflect.DeepEqual(names, want) {
		t.Errorf("sets %v", names)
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
	counts, ws := generate(vals, sets, testLim, 10*time.Second, 2, false, io.Discard)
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

func TestAnswersFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "work", "answers.json")
	vals := []value{{"x/0", []byte("abc")}, {"x/1", []byte("a b")}}
	sets := [][]reader.Machine{pick("compose"), pick("bash", "systemd")}
	c1, w1, err := solve(path, vals, sets, testLim, 10*time.Second, 2, false, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Stat(path); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("answers file: %v %v", fi, err)
	}
	c2, w2, err := solve(path, vals, sets, testLim, 10*time.Second, 2, false, io.Discard)
	if err != nil || !reflect.DeepEqual(c1, c2) || !reflect.DeepEqual(w1, w2) {
		t.Errorf("reloaded answers differ: %v", err)
	}
	if _, _, err := solve(path, vals[:1], sets, testLim, 10*time.Second, 2, false, io.Discard); err == nil {
		t.Error("answers for other values were reused")
	}
}
