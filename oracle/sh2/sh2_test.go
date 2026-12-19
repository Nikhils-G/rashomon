//go:build real

// Proofs for the bash sandbox v2 (oracle/harness/bash since the swap from v1), run against the real
// harness in docker, one container at a time:
//
//	TestKAT      oracle/kat/bash.jsonl and bash-v2-extra.jsonl, with a negative control
//	TestRecords  family A 0..8420 and family F: the bash reader line equals the committed record
//	TestFamilyD  every D fixture: the bash reader line equals the committed record
//	TestModelV2  every D fixture and family F through v2 (two passes), against the bash model
//
// Shards are written here with wire.WriteShard (PROTOCOL shard layout) and runs
// are merged with copies of the driver's merge rules, so the running driver and
// its lock are never touched. RASHOMON_KAT_HARNESS=PATH runs TestKAT against
// another bash harness.
//
// Run: GOMAXPROCS=2 go test -tags real -count=1 -timeout 2h ./oracle/sh2 -run TestKAT -v
package sh2

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"testing"
	"time"

	"github.com/Nikhils-G/rashomon/corpus"
	"github.com/Nikhils-G/rashomon/models/bash"
	"github.com/Nikhils-G/rashomon/oracle/run/wire"
	"github.com/Nikhils-G/rashomon/reader"
)

const root = "../.."

var v2 = filepath.Join(root, "oracle", "harness", "bash")

// runHarness runs one harness on one shard of cases in one env and times it.
func runHarness(t *testing.T, harness, env string, cs []wire.Case) ([]wire.Result, float64) {
	t.Helper()
	dir := t.TempDir()
	if err := wire.WriteShard(dir, cs); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	t0 := time.Now()
	got, err := wire.Run(ctx, harness, dir, env, len(cs), true)
	if err != nil {
		t.Fatalf("%s %s: %v", harness, env, err)
	}
	return got, time.Since(t0).Seconds()
}

// --- known answers ---------------------------------------------------------

type want struct {
	OK   *bool              `json:"ok"`
	X    *bool              `json:"x"`
	Vars map[string]*string `json:"vars"`
}

type katCase struct {
	Name string            `json:"name"`
	File string            `json:"file"`
	Env  string            `json:"env"`
	Env1 map[string]string `json:"env1"`
	Want want              `json:"want"`
	Why  string            `json:"why"`
}

func TestKAT(t *testing.T) {
	harness := v2
	if h := os.Getenv("RASHOMON_KAT_HARNESS"); h != "" {
		harness = filepath.Join(root, h)
	}
	for _, name := range []string{"bash.jsonl", "bash-v2-extra.jsonl"} {
		t.Run(name, func(t *testing.T) {
			cases := loadKAT(t, filepath.Join(root, "oracle", "kat", name))
			checked := false
			for _, env := range []string{"env0", "env1"} {
				var sel []katCase
				var cs []wire.Case
				for _, c := range cases {
					if c.Env != env {
						continue
					}
					file, err := base64.StdEncoding.DecodeString(c.File)
					if err != nil {
						t.Fatalf("%s: file: %v", c.Name, err)
					}
					wc := wire.Case{ID: fmt.Sprintf("K/%07d", len(cs)), File: file}
					if env == "env1" {
						wc.Env1 = wire.EncodeEnv(c.Env1)
					}
					sel, cs = append(sel, c), append(cs, wc)
				}
				if len(cs) == 0 {
					continue
				}
				got, secs := runHarness(t, harness, env, cs)
				t.Logf("%s: %d cases in %.1fs", env, len(cs), secs)
				for i, c := range sel {
					if d := diff(got[i], c.Want); d != "" {
						t.Errorf("%s (%s): %s  err=%q\n  why: %s", c.Name, env, d, got[i].Err, c.Why)
					}
				}
				if !checked { // a comparator that accepts everything must fail here
					checked = true
					if diff(got[0], flipOneByte(sel[0].Want)) == "" {
						t.Errorf("negative control: %s still matches after one expected byte was flipped", sel[0].Name)
					}
				}
			}
			t.Logf("%d known answers", len(cases))
		})
	}
}

// loadKAT reads a KAT file strictly (as oracle/katrun does) and decodes want.vars.
func loadKAT(t *testing.T, path string) []katCase {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var cases []katCase
	for ln, line := range bytes.Split(bytes.TrimSpace(b), []byte("\n")) {
		var c katCase
		dec := json.NewDecoder(bytes.NewReader(line))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&c); err != nil {
			t.Fatalf("%s:%d: %v", path, ln+1, err)
		}
		if c.Name == "" || c.Why == "" || c.Want.OK == nil || c.Want.X == nil || c.Want.Vars == nil ||
			(c.Env != "env0" && c.Env != "env1") || (c.Env == "env0" && c.Env1 != nil) {
			t.Fatalf("%s:%d: needs name, why, env0|env1, want.ok/x/vars, and env1 only for env1", path, ln+1)
		}
		vars := map[string]*string{}
		for k, v := range c.Want.Vars {
			key, err := base64.StdEncoding.DecodeString(k)
			if err != nil {
				t.Fatalf("%s:%d: key %q: %v", path, ln+1, k, err)
			}
			if v == nil {
				vars[string(key)] = nil
				continue
			}
			val, err := base64.StdEncoding.DecodeString(*v)
			if err != nil {
				t.Fatalf("%s:%d: value of %q: %v", path, ln+1, key, err)
			}
			s := string(val)
			vars[string(key)] = &s
		}
		c.Want.Vars = vars
		cases = append(cases, c)
	}
	return cases
}

func diff(g wire.Result, w want) string {
	if g.OK != *w.OK || g.X != *w.X {
		return fmt.Sprintf("ok/x = %v/%v, want %v/%v", g.OK, g.X, *w.OK, *w.X)
	}
	if show(g.Vars) != show(w.Vars) {
		return fmt.Sprintf("vars = %s, want %s", show(g.Vars), show(w.Vars))
	}
	return ""
}

func show(vs map[string]*string) string {
	keys := make([]string, 0, len(vs))
	for k := range vs {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b bytes.Buffer
	for _, k := range keys {
		if vs[k] == nil {
			fmt.Fprintf(&b, "%q:null ", k)
		} else {
			fmt.Fprintf(&b, "%q:%q ", k, *vs[k])
		}
	}
	return b.String()
}

// flipOneByte: the first byte of the first non-empty value, else of the first
// non-empty key, else ok itself (same rule as oracle/katrun).
func flipOneByte(w want) want {
	keys := make([]string, 0, len(w.Vars))
	for k := range w.Vars {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := want{OK: w.OK, X: w.X, Vars: map[string]*string{}}
	for k, v := range w.Vars {
		out.Vars[k] = v
	}
	for _, k := range keys {
		if v := w.Vars[k]; v != nil && *v != "" {
			s := string([]byte{(*v)[0] ^ 1}) + (*v)[1:]
			out.Vars[k] = &s
			return out
		}
	}
	for _, k := range keys {
		if k != "" {
			out.Vars[string([]byte{k[0] ^ 1})+k[1:]] = w.Vars[k]
			delete(out.Vars, k)
			return out
		}
	}
	notOK := !*w.OK
	out.OK = &notOK
	return out
}

// --- records ---------------------------------------------------------------

// bashOutcomes runs a family slice through harness in env0 and env1, passes
// times, and merges like the driver; ok is false where two passes disagree
// on ok or x (the driver quarantines those).
func bashOutcomes(t *testing.T, harness string, fam corpus.Family, from, to, passes int) (outs []reader.Outcome, ok []bool, rate float64) {
	t.Helper()
	cs := make([]wire.Case, to-from)
	for i := range cs {
		f := fam.File(from + i)
		cs[i] = wire.Case{ID: corpus.CaseID(fam.Name, from+i), File: f, Env1: wire.Env1(f)}
	}
	outs, ok = make([]reader.Outcome, len(cs)), make([]bool, len(cs))
	for p := 0; p < passes; p++ {
		r0, s0 := runHarness(t, harness, "env0", cs)
		r1, s1 := runHarness(t, harness, "env1", cs)
		r := float64(2*len(cs)) / (s0 + s1)
		t.Logf("%s %s pass %d: env0 %.1fs, env1 %.1fs: %.0f case-runs/s", filepath.Base(harness), fam.Name, p+1, s0, s1, r)
		if p == 0 {
			rate = r
		}
		for i := range cs {
			o := merge(r0[i], r1[i])
			if p == 0 {
				outs[i], ok[i] = o, true
			} else if ok[i] {
				outs[i], ok[i] = mergeRuns(outs[i], o)
			}
		}
	}
	return outs, ok, rate
}

// bashLines runs a family slice through harness in env0 and env1, twice (the
// records were made with -twice), merges like the driver and returns the bash
// reader line of every case plus the cases/s of the first pass.
func bashLines(t *testing.T, harness string, fam corpus.Family, from, to, passes int) ([][]byte, float64) {
	t.Helper()
	outs, ok, rate := bashOutcomes(t, harness, fam, from, to, passes)
	lines := make([][]byte, len(outs))
	for i := range outs {
		rec := corpus.Record{Case: corpus.CaseID(fam.Name, from+i), Out: map[string]reader.Outcome{}}
		if ok[i] {
			rec.Out["bash"] = outs[i]
		}
		lines[i] = rec.ReaderLine("bash")
	}
	return lines, rate
}

// recordedLines reads the bash reader lines of a committed records file.
func recordedLines(t *testing.T, path string, n int) [][]byte {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	sc := bufio.NewScanner(gz)
	sc.Buffer(nil, 1<<26)
	var out [][]byte
	for len(out) < n && sc.Scan() {
		rec, err := corpus.ParseRecord(sc.Bytes())
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, rec.ReaderLine("bash"))
	}
	if len(out) != n {
		t.Fatalf("%s: %d records, want %d (%v)", path, len(out), n, sc.Err())
	}
	return out
}

func same(t *testing.T, what string, got, rec [][]byte) {
	t.Helper()
	bad := 0
	for i := range got {
		if !bytes.Equal(got[i], rec[i]) {
			if bad++; bad <= 10 {
				t.Errorf("%s case %d differs:\n  v2:     %s\n  record: %s", what, i, got[i], rec[i])
			}
		}
	}
	t.Logf("%s: %d of %d bash lines identical to the records", what, len(got)-bad, len(got))
}

func TestRecords(t *testing.T) {
	a, _ := corpus.FamilyByName("A")
	const n = 8421
	rec := recordedLines(t, filepath.Join(root, "testdata/real/A-0000000-0168421.jsonl.gz"), n)
	got, r2 := bashLines(t, v2, a, 0, n, 2)
	same(t, "A 0..8420", got, rec)
	t.Logf("speed on A 0..8420: %.0f case-runs/s", r2)

	f, err := corpus.FamilyF(filepath.Join(root, "demo.env"))
	if err != nil {
		t.Fatal(err)
	}
	gotF, _ := bashLines(t, v2, f, 0, f.Count, 2)
	same(t, "F", gotF, recordedLines(t, filepath.Join(root, "testdata/real/F-0000000-0000006.jsonl.gz"), f.Count))
}

func TestFamilyD(t *testing.T) {
	d, _, err := corpus.FamilyD(filepath.Join(root, "testdata", "hostile"))
	if err != nil {
		t.Fatal(err)
	}
	got, _ := bashLines(t, v2, d, 0, d.Count, 2)
	same(t, "D", got, recordedLines(t, filepath.Join(root, "testdata/real/D-0000000-0000204.jsonl.gz"), d.Count))
}

// TestModelV2: the bash model against v2's readings of every D fixture and of
// family F (the five demo.env lines and the whole file): exact or abstaining,
// never wrong.
func TestModelV2(t *testing.T) {
	d, paths, err := corpus.FamilyD(filepath.Join(root, "testdata", "hostile"))
	if err != nil {
		t.Fatal(err)
	}
	f, err := corpus.FamilyF(filepath.Join(root, "demo.env"))
	if err != nil {
		t.Fatal(err)
	}
	for _, fam := range []corpus.Family{d, f} {
		outs, ok, _ := bashOutcomes(t, v2, fam, 0, fam.Count, 2)
		matched, unknown, unstable := 0, 0, 0
		for i, real := range outs {
			name := corpus.CaseID(fam.Name, i)
			if fam.Name == "D" {
				name += " " + paths[i]
			}
			if !ok[i] {
				unstable++
				continue
			}
			got := reader.Run(bash.Machine{}, fam.File(i))
			match, abstain := corpus.CompareOutcome(real, got)
			switch {
			case !match:
				t.Errorf("%s: model %+v, real (v2, env0+env1) %+v", name, got, real)
			case abstain:
				unknown++
			default:
				matched++
			}
		}
		t.Logf("family %s through v2: %d matched, %d unknown, %d unstable between passes, of %d", fam.Name, matched, unknown, unstable, fam.Count)
	}
}

// --- copies of oracle/run/driver.go merge and mergeRuns (package main there) ---

func merge(e0, e1 wire.Result) reader.Outcome {
	o := reader.Outcome{OK: e0.OK || e1.OK, Exec: e0.X || e1.X}
	keys := map[string]bool{}
	for k := range e0.Vars {
		keys[k] = true
	}
	for k := range e1.Vars {
		keys[k] = true
	}
	for k := range keys {
		v0, in0 := e0.Vars[k]
		v1, in1 := e1.Vars[k]
		v := reader.Var{Key: k, Kind: reader.Env}
		switch {
		case e0.OK != e1.OK:
		case in0 && in1 && v0 == nil && v1 == nil:
			v.Kind = reader.NoValue
		case in0 && in1 && v0 != nil && v1 != nil && *v0 == *v1:
			v.Kind, v.Val = reader.Value, *v0
		}
		o.Vars = append(o.Vars, v)
	}
	reader.SortVars(o.Vars)
	return o
}

func mergeRuns(a, b reader.Outcome) (reader.Outcome, bool) {
	if a.OK != b.OK || a.Exec != b.Exec {
		return a, false
	}
	inA, inB := map[string]reader.Var{}, map[string]reader.Var{}
	for _, v := range a.Vars {
		inA[v.Key] = v
	}
	for _, v := range b.Vars {
		inB[v.Key] = v
	}
	vars := map[string]reader.Var{}
	for _, m := range []map[string]reader.Var{inA, inB} {
		for k := range m {
			va, okA := inA[k]
			vb, okB := inB[k]
			if okA && okB && va == vb {
				vars[k] = va
			} else {
				vars[k] = reader.Var{Key: k, Kind: reader.Env}
			}
		}
	}
	o := reader.Outcome{OK: a.OK, Exec: a.Exec}
	for _, v := range vars {
		o.Vars = append(o.Vars, v)
	}
	reader.SortVars(o.Vars)
	return o, true
}
