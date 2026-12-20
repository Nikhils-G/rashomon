// Tests of the prover-versus-real fragment parser and the claims it gives.
package claims

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const goodProveReal = `{"name":"all","probe":false,"dry":false,"start":"2026-12-19T09:00:00Z","seconds":12.5,
"images_lock_sha256":"ab","max_states":500000,"timeout_seconds":20,"values":3,"unavailable":null,
"sets":[{"set":"bash","readers":["bash"],"values":3,"sat":2,"impossible":1,"undecided":0,"timed_out":0,
"witnesses":2,"model_ok":2,"real_checked":2,"real_ok":1,"real_mismatch":1},
{"set":"compose+systemd","readers":["compose","systemd"],"values":3,"sat":1,"impossible":1,"undecided":1,"timed_out":1,
"witnesses":1,"model_ok":1,"real_checked":1,"real_ok":1,"real_mismatch":0}],
"first_mismatches":[{"set":"bash","case":"A/0000007","len":1}]}`

func TestProveRealFragments(t *testing.T) {
	root := t.TempDir()
	if fs, err := ProveRealFragments(root); err != nil || fs != nil {
		t.Fatalf("no directory: %v %v", fs, err)
	}
	m := map[string]int64{}
	proveRealClaims(m, nil)
	if len(m) != 0 {
		t.Errorf("claims without a fragment: %v", m)
	}

	dir := filepath.Join(root, "ledger", "provereal")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	write := func(name, s string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("all.json", goodProveReal)
	write("probe.json", strings.Replace(goodProveReal, `"probe":false`, `"probe":true`, 1))
	// The realistic sample gives its own claims and leaves prover-real-* alone.
	realistic := strings.NewReplacer(`"name":"all"`, `"name":"realistic","sample":"realistic"`,
		`"impossible":1,"undecided":0,`, `"impossible":1,"undecided":0,"certified":1,`).Replace(goodProveReal)
	write("realistic.json", realistic)
	fs, err := ProveRealFragments(root)
	if err != nil || len(fs) != 3 {
		t.Fatalf("%d fragments, %v", len(fs), err)
	}
	proveRealClaims(m, fs)
	want := map[string]int64{"prover-real-values": 3, "prover-real-sets": 2, "prover-real-witnesses": 3, "prover-real-mismatches": 1, "prover-real-impossible": 2, "prover-real-undecided": 1,
		"prover-realistic-values": 3, "prover-realistic-sets": 2, "prover-realistic-witnesses": 3, "prover-realistic-mismatches": 1, "prover-realistic-impossible": 2, "prover-realistic-certified": 1, "prover-realistic-undecided": 1}
	for k, v := range want {
		if m[k] != v {
			t.Errorf("%s = %d, want %d", k, m[k], v)
		}
	}
	if len(m) != len(want) {
		t.Errorf("claims %v", m)
	}

	// The probe alone gives no claims.
	m = map[string]int64{}
	proveRealClaims(m, fs[1:2])
	if len(m) != 0 {
		t.Errorf("probe gave claims: %v", m)
	}

	for name, bad := range map[string]string{
		"unknown field":      strings.Replace(goodProveReal, `"seconds"`, `"value":"x","seconds"`, 1),
		"answers":            strings.Replace(goodProveReal, `"sat":2`, `"sat":3`, 1),
		"real counts":        strings.Replace(goodProveReal, `"real_ok":1,"real_mismatch":1`, `"real_ok":2,"real_mismatch":1`, 1),
		"list too short":     strings.Replace(goodProveReal, `[{"set":"bash","case":"A/0000007","len":1}]`, `[]`, 1),
		"dry with real runs": strings.Replace(goodProveReal, `"dry":false`, `"dry":true`, 1),
		"no sets":            `{"name":"x","values":0,"sets":[]}`,
		"unknown sample":     strings.Replace(goodProveReal, `"name":"all"`, `"name":"all","sample":"other"`, 1),
		"too many certified": strings.Replace(realistic, `"certified":1`, `"certified":1,"cert_invalid":1`, 1),
	} {
		write("bad.json", bad)
		if _, err := ProveRealFragments(root); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

// claim: prover-vs-real, prover-realistic-vs-real
func TestProveRealNoMismatches(t *testing.T) {
	frags, err := ProveRealFragments(root)
	if err != nil {
		t.Fatal(err)
	}
	m := map[string]int64{}
	proveRealClaims(m, frags)
	if len(m) == 0 {
		t.Fatal("no measured fragment in ledger/provereal (probe and dry runs do not count)")
	}
	lock := imagesLock(t)
	src, err := SourceHash(root)
	if err != nil {
		t.Fatal(err)
	}
	realistic := false
	for _, f := range frags {
		if f.Probe || f.Dry {
			continue
		}
		if f.SourceSHA256 != src {
			t.Errorf("%s was measured on other code (source %.12s, now %.12s): run tools/provereal again", f.Name, f.SourceSHA256, src)
		}
		realistic = realistic || f.Sample == SampleRealistic
		if f.ImagesLockSHA256 != lock {
			t.Errorf("%s was measured with other pinned images (images.lock %s, now %s): run tools/provereal again", f.Name, f.ImagesLockSHA256, lock)
		}
		if len(f.Unavailable) > 0 {
			t.Errorf("%s: readers not run: %v", f.Name, f.Unavailable)
		}
		for _, s := range f.Sets {
			if s.RealChecked != s.Witnesses || s.RealMismatch != 0 {
				t.Errorf("%s, set %s: %d witnesses, %d read by the real programs, %d mismatches", f.Name, s.Set, s.Witnesses, s.RealChecked, s.RealMismatch)
			}
			if s.CertInvalid != 0 {
				t.Errorf("%s, set %s: %d IMPOSSIBLE answers with a certificate missing or rejected by certcheck", f.Name, s.Set, s.CertInvalid)
			}
		}
		for _, c := range f.FirstMismatches {
			t.Errorf("%s: mismatch %s %s (%d bytes)", f.Name, c.Set, c.Case, c.Len)
		}
	}
	// Absent until measured; once ledger.json has its numbers, required.
	ledger, err := LoadLedger(filepath.Join(root, "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := ledger["prover-realistic-values"]; ok && !realistic {
		t.Error("ledger.json has prover-realistic-* but ledger/provereal has no measured realistic fragment")
	}
}
