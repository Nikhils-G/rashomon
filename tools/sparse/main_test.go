// Tests for the sparse cutter on a tiny record file made from the models'
// own readings, with one planted wrong reading.
package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Nikhils-G/rashomon/corpus"
	"github.com/Nikhils-G/rashomon/reader"
)

func TestCut(t *testing.T) {
	dir := t.TempDir()
	in := filepath.Join(dir, "A-0000000-0000021.jsonl.gz")
	w, err := corpus.CreateRecords(in)
	if err != nil {
		t.Fatal(err)
	}
	ms := reader.All()
	for i := 0; i < 21; i++ {
		file, _ := corpus.Sources{}.File("A", i)
		rec := corpus.Record{Case: corpus.CaseID("A", i), Out: map[string]reader.Outcome{}}
		for _, m := range ms {
			o := reader.Run(m, file)
			if !corpus.Abstains(o) {
				rec.Out[m.Name()] = o
			}
		}
		if i == 3 {
			rec.Out["systemd"] = reader.Outcome{OK: false} // planted: the model does not refuse
		}
		w.Write(rec)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if code := run([]string{"-out", dir, in}, ms, &out, &out); code != 0 {
		t.Fatalf("exit %d: %s", code, out.String())
	}
	var kept []corpus.Record
	if err := corpus.ReadRecords(filepath.Join(dir, corpus.SparseName("A", 0, 21)), func(_ int, r corpus.Record) error {
		kept = append(kept, r)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if len(kept) != 1 || kept[0].Case != "A/0000003" || len(kept[0].Out) != 1 || kept[0].Out["systemd"].OK {
		t.Fatalf("kept %+v\n%s", kept, out.String())
	}
	if !strings.Contains(out.String(), "21 cases, 1 sparse records") {
		t.Fatalf("report: %s", out.String())
	}
	bad := filepath.Join(dir, "records.jsonl.gz")
	os.WriteFile(bad, nil, 0o644)
	if code := run([]string{"-out", dir, bad}, ms, &out, &out); code != 1 {
		t.Fatalf("a badly named input: exit %d", code)
	}
}
