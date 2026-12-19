// Tests for the replay CLI against the synthetic records in corpus/testdata/replay.
package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Nikhils-G/rashomon/reader"
)

// silent reads nothing from any file: every recorded reading is a mismatch.
type silent string

func (m silent) Name() string        { return string(m) }
func (m silent) Start() reader.State { return 0 }
func (m silent) Step(s reader.State, b byte, out []reader.Event) (reader.State, []reader.Event) {
	return s, out
}
func (m silent) End(s reader.State, out []reader.Event) []reader.Event { return out }

func silentModels() []reader.Machine {
	var ms []reader.Machine
	for _, n := range reader.Names {
		ms = append(ms, silent(n))
	}
	return ms
}

const fixture = "../../corpus/testdata/replay"

func TestReplayReportsMismatches(t *testing.T) {
	var out, errb bytes.Buffer
	code := run([]string{"-dir", fixture, "-only-family", "A", "-show", "2"}, silentModels(), &out, &errb)
	if code != 1 {
		t.Fatalf("exit %d, stderr %s", code, errb.String())
	}
	// 21 cases x 7 readers, minus docker-run's quarantined A/0000007
	for _, want := range []string{"mismatches: 146; the 2 shortest:", "--- A/0000000 bash (9 bytes)", "DIGEST DIFFERS A chunk 1"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("output lacks %q:\n%s", want, out.String())
		}
	}
}

func TestReplayReaderFilter(t *testing.T) {
	var out, errb bytes.Buffer
	if code := run([]string{"-dir", fixture, "-only-family", "A", "-reader", "bash"}, silentModels(), &out, &errb); code != 1 {
		t.Fatalf("exit %d: %s", code, errb.String())
	}
	if !strings.Contains(out.String(), "mismatches: 21;") || !strings.Contains(out.String(), "12 unchecked") {
		t.Fatalf("output:\n%s", out.String())
	}
}

func TestReplayHardFailures(t *testing.T) {
	hostile := t.TempDir()
	os.WriteFile(filepath.Join(hostile, "x.env"), []byte("K=v\n"), 0o644)
	cases := []struct {
		args   []string
		models []reader.Machine
		want   string
	}{
		{[]string{"-dir", filepath.Join(t.TempDir(), "none")}, silentModels(), "the real readings are missing"},
		{[]string{"-dir", fixture, "-reader", "perl"}, silentModels(), `no model for reader "perl"`},
		{[]string{"-dir", fixture}, nil, "no models are registered"},
		{[]string{"-dir", fixture, "-hostile", filepath.Join(t.TempDir(), "none")}, silentModels(), "family D:"},
		{[]string{"-dir", fixture, "-hostile", hostile}, silentModels(), "outside family D"},
	}
	for _, c := range cases {
		var out, errb bytes.Buffer
		if code := run(c.args, c.models, &out, &errb); code != 2 || !strings.Contains(errb.String(), c.want) {
			t.Errorf("%v: exit %d, stderr %q, want 2 and %q", c.args, code, errb.String(), c.want)
		}
	}
}
