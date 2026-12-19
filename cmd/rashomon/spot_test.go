//go:build unix

package main

import (
	"bytes"
	"compress/gzip"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/Nikhils-G/rashomon/corpus"
	"github.com/Nikhils-G/rashomon/reader"
	"github.com/Nikhils-G/rashomon/realrun"
)

// fakeHarness speaks the wire format for files of one line "K=<value>\n":
// every reader reads K as the value, except the reader named in FAKE_DIFFER,
// which appends "!" to it. It runs under /bin/sh by absolute path, so it
// never looks a shell up on PATH (TestNeverSpawnsShell).
const fakeHarness = `#!/bin/sh
set -eu
me=$(basename "$0")
if [ "${1-}" = --version ]; then echo "fake-$me 1.0"; exit 0; fi
while IFS='	' read -r n id; do
	v=$(sed -n 's/^K=//p' "$1/cases/$n.env")
	if [ "$me" = "${FAKE_DIFFER-}" ]; then v="$v!"; fi
	printf '{"n":%s,"ok":true,"x":false,"vars":{"Sw==":"%s"}}\n' "$n" "$(printf %s "$v" | base64)"
done < "$1/manifest.tsv"
`

// fakeRepo writes testdata/hostile (D cases "K=v0\n".."K=v<n-1>\n"), one record
// file saying every reader reads K as that value, and a harness directory.
func fakeRepo(t *testing.T, n int) (repo, harness string) {
	t.Helper()
	repo = filepath.Join(t.TempDir(), "a repo")
	harness = filepath.Join(repo, "oracle", "harness")
	for _, d := range []string{harness, filepath.Join(repo, "testdata", "real"), filepath.Join(repo, "testdata", "hostile", "x")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	var lines bytes.Buffer
	for i := 0; i < n; i++ {
		v := "v" + string(rune('a'+i))
		name := filepath.Join(repo, "testdata", "hostile", "x", string(rune('a'+i))+".env")
		if err := os.WriteFile(name, []byte("K="+v+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		rec := corpus.Record{Case: corpus.CaseID("D", i), Out: map[string]reader.Outcome{}}
		for _, r := range reader.Names {
			rec.Out[r] = reader.Outcome{OK: true, Vars: []reader.Var{{Key: "K", Kind: reader.Value, Val: v}}}
		}
		lines.Write(rec.Canonical())
		lines.WriteByte('\n')
	}
	var gz bytes.Buffer
	z := gzip.NewWriter(&gz)
	z.Write(lines.Bytes())
	z.Close()
	if err := os.WriteFile(filepath.Join(repo, "testdata", "real", "D-0000000-0000005.jsonl.gz"), gz.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, r := range reader.Names {
		if err := os.WriteFile(filepath.Join(harness, r), []byte(fakeHarness), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(repo, "go.mod"), []byte("module "+realrun.ModulePath+"\n\ngo 1.22\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return repo, harness
}

func TestSpot(t *testing.T) {
	repo, harness := fakeRepo(t, 5)
	out, errOut, code := runCLI("spot", "--repo", repo, "--n", "3", "--seed", "7")
	if code != exitAgree || errOut != "" || !strings.Contains(out, "3 of 5 committed cases, seed 7") || !strings.Contains(out, "PASS") {
		t.Fatalf("exit %d, stderr %q:\n%s", code, errOut, out)
	}
	if !regexp.MustCompile(`(?m)^systemd +3 +0 +0$`).MatchString(out) {
		t.Errorf("no per-reader counts:\n%s", out)
	}
	again, _, _ := runCLI("spot", "--repo", repo, "--n", "3", "--seed", "7")
	if !sameSample(out, again) {
		t.Errorf("the same seed drew a different sample")
	}

	t.Setenv("FAKE_DIFFER", "systemd")
	out, _, code = runCLI("spot", "--repo", repo, "--harness-dir", harness, "--n", "50", "--seed", "1")
	if code != exitDiffer || !strings.Contains(out, "5 of 5") || !strings.Contains(out, "--- D/0000000 systemd") ||
		!strings.Contains(out, `"K": real value "va", model value "va!"`) || !strings.Contains(out, "FAIL: 5 readings differ") {
		t.Errorf("exit %d:\n%s", code, out)
	}
	if strings.Count(out, "--- ") != 3 {
		t.Errorf("want the first 3 differences only:\n%s", out)
	}

	os.Remove(filepath.Join(harness, "bash"))
	_, errOut, code = runCLI("spot", "--repo", repo)
	if code != exitInput || !strings.Contains(errOut, "the harness for bash is unavailable") {
		t.Errorf("missing harness: exit %d, stderr %q", code, errOut)
	}
	os.WriteFile(filepath.Join(harness, "bash"), []byte("#!/bin/sh\nprintf 'no docker\\033]0;x\\007\\n' >&2\nexit 1\n"), 0o755)
	_, errOut, code = runCLI("spot", "--repo", repo)
	terminalSafe(t, "spot stderr", errOut)
	if code != exitInput || !strings.Contains(errOut, `no docker\x1b]0;x`) {
		t.Errorf("failing --version: exit %d, stderr %q", code, errOut)
	}
	// --version works but reading fails: also exit 2, never a verdict.
	os.WriteFile(filepath.Join(harness, "bash"), []byte("#!/bin/sh\n[ \"$1\" = --version ] && exit 0\nexit 3\n"), 0o755)
	_, errOut, code = runCLI("spot", "--repo", repo)
	if code != exitInput || !strings.Contains(errOut, "the harness for bash failed") {
		t.Errorf("failing harness: exit %d, stderr %q", code, errOut)
	}

	for _, args := range [][]string{{"--n", "0"}, {"extra"}, {"--bogus"}} {
		if _, _, code := runCLI(append([]string{"spot", "--repo", repo}, args...)...); code != exitUsage {
			t.Errorf("%v: exit %d, want %d", args, code, exitUsage)
		}
	}
	if _, errOut, code := runCLI("spot", "--repo", t.TempDir(), "--harness-dir", harness); code != exitInput || errOut == "" {
		t.Errorf("no records: exit %d, stderr %q", code, errOut)
	}
}

// sameSample compares the sample lines (everything but the timings).
func sameSample(a, b string) bool {
	strip := regexp.MustCompile(`\([0-9.]+ s\)`)
	return strip.ReplaceAllString(a, "") == strip.ReplaceAllString(b, "")
}

func TestSampleRecords(t *testing.T) {
	repo, _ := fakeRepo(t, 5)
	dir := filepath.Join(repo, "testdata", "real")
	seen := map[string]bool{}
	for seed := int64(1); seed <= 40; seed++ {
		a, total, err := sampleRecords(dir, 2, seed)
		if err != nil || total != 5 || len(a) != 2 || a[0].Case >= a[1].Case {
			t.Fatalf("seed %d: %v %d %v", seed, err, total, a)
		}
		b, _, _ := sampleRecords(dir, 2, seed)
		if a[0].Case != b[0].Case || a[1].Case != b[1].Case {
			t.Fatalf("seed %d is not deterministic", seed)
		}
		seen[a[0].Case+a[1].Case] = true
	}
	if len(seen) < 6 {
		t.Errorf("40 seeds drew only %d of the 10 pairs", len(seen))
	}
}
