// Tests for tools/fullprog with fake harnesses: they read only the manifest,
// never a case file, and the full-program fake refuses every odd case.
package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fake writes a harness script named reader into dir. With refuseOdd, odd
// cases are refused (ok false); every other case reads as no keys.
func fake(t *testing.T, dir, reader string, refuseOdd bool) {
	t.Helper()
	ok := `true`
	if refuseOdd {
		ok = `$([ $((n % 2)) = 0 ] && echo true || echo false)`
	}
	script := "#!/bin/bash\n[ \"$1\" = --version ] && { echo fake; exit 0; }\n" +
		"while IFS=$'\\t' read -r n id; do echo \"{\\\"n\\\":$n,\\\"ok\\\":" + ok + ",\\\"x\\\":false,\\\"vars\\\":{}}\"; done < \"$1/manifest.tsv\"\n"
	if err := os.WriteFile(filepath.Join(dir, reader), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
}

func TestProbeCounts(t *testing.T) {
	in, full, out := t.TempDir(), t.TempDir(), t.TempDir()
	fake(t, in, "compose", false)
	fake(t, full, "compose", true)
	// docker-run has no full-program harness here: unavailable.
	fake(t, in, "docker-run", false)
	var log bytes.Buffer
	code := run([]string{"-root", "../..", "-a", "4", "-probe", "10", "-name", "t", "-out", out,
		"-inproc", in, "-full", full, "-only", "compose,docker-run"}, &log)
	if code != 0 {
		t.Fatalf("exit %d: %s", code, log.String())
	}
	b, err := os.ReadFile(filepath.Join(out, "t.json"))
	if err != nil {
		t.Fatal(err)
	}
	var f Fragment
	if err := json.Unmarshal(b, &f); err != nil {
		t.Fatal(err)
	}
	if !f.Probe || f.Cases != 10 || f.SampleA != 4 || f.SampleD == 0 || f.SampleF != 6 || len(f.Readers) != 2 {
		t.Fatalf("fragment %+v", f)
	}
	c, d := f.Readers[0], f.Readers[1]
	if c.Cases != 10 || c.Same != 5 || c.Differ != 5 || c.Unavailable != 0 || len(c.FirstDiffers) != 5 {
		t.Errorf("compose counts %+v", c)
	}
	if d.Unavailable != 10 || d.Same+d.Differ != 0 {
		t.Errorf("docker-run counts %+v", d)
	}
}

func TestProbeWithoutNameWritesNothing(t *testing.T) {
	in, full, out := t.TempDir(), t.TempDir(), t.TempDir()
	fake(t, in, "compose", false)
	fake(t, full, "compose", false)
	var log bytes.Buffer
	if code := run([]string{"-root", "../..", "-a", "0", "-probe", "3", "-out", out, "-inproc", in, "-full", full, "-only", "compose"}, &log); code != 0 {
		t.Fatalf("exit %d: %s", code, log.String())
	}
	if es, _ := os.ReadDir(out); len(es) != 0 || !strings.Contains(log.String(), "same     3") {
		t.Errorf("files %v, log %s", es, log.String())
	}
}

func TestSampleSpread(t *testing.T) {
	cs, f, err := sample("../..", 4)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, c := range cs[f.SampleD+f.SampleF:] {
		ids = append(ids, c.id)
	}
	// 168,421 values of length 0 to 4, four cases evenly spread.
	if want := "A/0000000 A/0042105 A/0084210 A/0126315"; strings.Join(ids, " ") != want {
		t.Errorf("A cases %v, want %s", ids, want)
	}
	if cs[0].id != "D/0000000" || len(cs) != f.SampleD+f.SampleF+4 {
		t.Errorf("first %s, %d cases", cs[0].id, len(cs))
	}
}
