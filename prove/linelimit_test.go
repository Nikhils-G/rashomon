// Tests of the line and file limits a model declares (reader.LineLimited):
// a key and value that cannot fit them are UNDECIDED before any search, never
// IMPOSSIBLE, and get no certificate; a normal key is unaffected.
package prove_test

import (
	"strings"
	"testing"
	"time"

	"github.com/Nikhils-G/rashomon/certcheck"
	"github.com/Nikhils-G/rashomon/prove"
	"github.com/Nikhils-G/rashomon/reader"
)

func machines(t *testing.T, names ...string) []reader.Machine {
	t.Helper()
	var ms []reader.Machine
	for _, n := range names {
		m, ok := reader.Get(n)
		if !ok {
			t.Fatalf("no model %s", n)
		}
		ms = append(ms, m)
	}
	return ms
}

// TestLongKeyIsUndecided: systemd's exact model is Unknown on every spelling
// of a 131,072-byte key, so no answer may be IMPOSSIBLE.
func TestLongKeyIsUndecided(t *testing.T) {
	key, value := strings.Repeat("K", 131072), []byte(`\`)
	ms := machines(t, "node-env-file", "compose", "systemd")
	start := time.Now()
	for name, r := range map[string]prove.Result{
		"Search": prove.Search(key, value, ms, prove.Limits{}),
		"Solve":  prove.Solve(key, value, ms, prove.Limits{}),
	} {
		if r.Status != prove.Undecided || r.Stop != prove.LineLimit || len(r.Tree.Parent) != 0 ||
			!strings.Contains(r.Reason, "systemd") || !strings.Contains(r.Reason, "131071") {
			t.Errorf("%s: %v stop %d %q, %d nodes", name, r.Status, r.Stop, r.Reason, len(r.Tree.Parent))
		}
	}
	c := prove.MinimalConflicts(key, value, ms, prove.Limits{})
	for _, set := range c.Minimal {
		for _, i := range set {
			if i == 2 {
				t.Errorf("minimal conflict %v holds systemd", set)
			}
		}
	}
	if _, ok := prove.Certificate(key, value, ms, prove.Result{Status: prove.Impossible}); ok {
		t.Error("a certificate was made for a key over systemd's line limit")
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Errorf("took %v: the guard must answer before any search", d)
	}
}

// TestLineLimitBoundary: an assignment of exactly 131,071 bytes is searched
// (and read back); one byte more is UNDECIDED.
func TestLineLimitBoundary(t *testing.T) {
	ms := machines(t, "systemd")
	value := []byte("v")
	key := strings.Repeat("K", 131071-len("=v"))
	if r := prove.Solve(key, value, ms, prove.Limits{}); r.Status != prove.SAT || string(r.Spelling) != "v" {
		t.Errorf("at the limit: %v %q %s", r.Status, r.Spelling, r.Reason)
	}
	if r := prove.Search(key+"K", value, ms, prove.Limits{}); r.Stop != prove.LineLimit {
		t.Errorf("over the limit: %v stop %d %s", r.Status, r.Stop, r.Reason)
	}
}

// fileLimited declares a tiny file limit, to reach the file guard and its
// lower bound (2 bytes less per U+FFFD); its Machine methods are systemd's.
type fileLimited struct {
	reader.Machine
	file int
}

func (fileLimited) MaxLine() int   { return 1 << 30 }
func (f fileLimited) MaxFile() int { return f.file }

func TestFileLimitGuard(t *testing.T) {
	sd := machines(t, "systemd")[0]
	value := []byte("\uFFFD\uFFFD") // 6 bytes, shortest spelling at least 2
	least := len("KEY=") + 2 + len("\nZ=end\n")
	for _, file := range []int{least, least - 1} {
		r := prove.Search("KEY", value, []reader.Machine{fileLimited{sd, file}}, prove.Limits{MaxStates: 1000})
		if over := file < least; (r.Stop == prove.LineLimit) != over || over && !strings.Contains(r.Reason, "file") {
			t.Errorf("file limit %d (least %d): stop %d %q", file, least, r.Stop, r.Reason)
		}
	}
	// An empty value's smallest witness file is KEY= and the tail.
	if r := prove.Search("KEY", nil, []reader.Machine{fileLimited{sd, len("KEY=\nZ=end\n")}}, prove.Limits{MaxStates: 1000}); r.Stop == prove.LineLimit {
		t.Errorf("empty value at the file limit: %q", r.Reason)
	}
}

// TestNormalKeyCertificate: a key well within the limits still gets a
// certificate with systemd in the set, and it verifies.
func TestNormalKeyCertificate(t *testing.T) {
	c := proverCert(t, "K", "a\nb", "docker-run", "systemd")
	if err := certcheck.Check(c, []byte("a\nb")); err != nil {
		t.Fatal(err)
	}
}
