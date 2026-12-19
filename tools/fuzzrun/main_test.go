// Tests for fuzzrun's parsers of `go test -list` and of the fuzzer's status lines.
package main

import (
	"reflect"
	"testing"
)

func TestParseList(t *testing.T) {
	in := "ok  \tgithub.com/Nikhils-G/rashomon/certcheck\t0.007s\nFuzzFix\nok  \tgithub.com/Nikhils-G/rashomon/fix\t0.006s\nFuzzRead\nok  \tgithub.com/Nikhils-G/rashomon/models/bash\t0.004s\n"
	got := parseList(in)
	want := []Target{{module + "/fix", "FuzzFix"}, {module + "/models/bash", "FuzzRead"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	if f := got[1].file(); f != "models.bash.FuzzRead" {
		t.Fatalf("file %q", f)
	}
}

func TestParseStatus(t *testing.T) {
	in := "fuzz: elapsed: 0s, gathering baseline coverage: 0/171 completed\n" +
		"fuzz: elapsed: 3s, execs: 1203 (401/sec), new interesting: 2 (total: 173)\n" +
		"fuzz: elapsed: 1m0s, execs: 24117 (380/sec), new interesting: 7 (total: 178)\nPASS\n"
	s, e, n := parseStatus(in)
	if s != 60 || e != 24117 || n != 7 {
		t.Fatalf("got %d %d %d", s, e, n)
	}
	if s, e, n := parseStatus("no status\n"); s != 0 || e != 0 || n != 0 {
		t.Fatalf("empty: %d %d %d", s, e, n)
	}
}
