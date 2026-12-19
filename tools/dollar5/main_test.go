// Tests for the parts of dollar5 that run without a harness: the run-twice
// fold and the record and digest rewrite.
package main

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/Nikhils-G/rashomon/corpus"
	"github.com/Nikhils-G/rashomon/reader"
)

func TestMergeRuns(t *testing.T) {
	a := reader.Outcome{OK: true, Vars: []reader.Var{{Key: "K", Val: "1"}, {Key: "Z", Val: "end"}}}
	b := reader.Outcome{OK: true, Vars: []reader.Var{{Key: "K", Val: "2"}, {Key: "Z", Val: "end"}}}
	o, ok := mergeRuns(a, b)
	if !ok || o.Vars[0].Kind != reader.Env || o.Vars[1] != a.Vars[1] {
		t.Fatalf("%+v %v", o, ok)
	}
	if _, ok := mergeRuns(a, reader.Outcome{OK: false}); ok {
		t.Fatal("ok differing must be quarantined")
	}
}

func TestRewrite(t *testing.T) {
	dir := t.TempDir()
	in := filepath.Join(dir, "A-0000000-0000010.jsonl.gz")
	w, _ := corpus.CreateRecords(in)
	var recs []corpus.Record
	for i := 0; i < 10; i++ {
		rec := corpus.Record{Case: corpus.CaseID("A", i), Out: map[string]reader.Outcome{}}
		for _, n := range reader.Names {
			rec.Out[n] = reader.Outcome{OK: true, Vars: []reader.Var{{Key: "K", Val: n}}}
		}
		recs = append(recs, rec)
		w.Write(rec)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	committed := map[string]corpus.Digest{}
	for _, d := range corpus.ChunkDigests("A", 0, reader.Names, recs) {
		committed[key(0, d.Reader)] = d
	}
	env := reader.Outcome{OK: true, Vars: []reader.Var{{Key: "K", Kind: reader.Env}}}
	got := map[string]reader.Outcome{"A/0000002": env, "A/0000003": recs[3].Out["bash"]}
	fresh := map[string]corpus.Digest{}
	out := filepath.Join(dir, "out.jsonl.gz")
	n, err := rewrite(in, out, got, map[string]bool{"A/0000005": true}, committed, fresh)
	if err != nil || n != 2 {
		t.Fatalf("changed %d, err %v", n, err)
	}
	var back []corpus.Record
	corpus.ReadRecords(out, func(_ int, r corpus.Record) error { back = append(back, r); return nil })
	if _, has := back[5].Out["bash"]; has || !back[2].Out["bash"].Equal(env) || len(back) != 10 {
		t.Fatalf("records not rewritten: %+v", back[2])
	}
	for _, name := range reader.Names {
		if (fresh[key(0, name)].SHA256 != committed[key(0, name)].SHA256) != (name == "bash") {
			t.Errorf("%s: digest changed %v", name, name != "bash")
		}
	}

	stale := map[string]corpus.Digest{}
	for k, d := range committed {
		d.SHA256 = strings.Repeat("0", 64)
		stale[k] = d
	}
	if _, err := rewrite(in, out, got, nil, stale, map[string]corpus.Digest{}); err == nil || !strings.Contains(err.Error(), "out of step") {
		t.Fatalf("stale digests: %v", err)
	}
}
