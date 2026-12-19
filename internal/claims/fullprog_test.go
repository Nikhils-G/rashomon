// Tests for the full-program comparison fragments (ledger/fullprog) and the
// claim that the in-process readers read as the full programs do.
package claims

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeFullProg(t *testing.T, dir, name string, f any) {
	t.Helper()
	b, err := json.Marshal(f)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name+".json"), b, 0o644); err != nil {
		t.Fatal(err)
	}
}

func fullProgFrag(name string, probe, env0 bool, rs ...FullProgCounts) FullProgFragment {
	return FullProgFragment{Name: name, Probe: probe, Env0: env0, SampleD: 2, SampleF: 1, SampleA: 1, Cases: 4, Readers: rs}
}

func counts(r string, same, differ, unavailable int) FullProgCounts {
	c := FullProgCounts{Reader: r, Cases: same + differ + unavailable, Same: same, Differ: differ, Unavailable: unavailable, FirstDiffers: []string{}}
	for i := 0; i < differ; i++ {
		c.FirstDiffers = append(c.FirstDiffers, "A/000000"+string(rune('0'+i)))
	}
	return c
}

func TestFullProgFragments(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "ledger", "fullprog")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if fs, err := FullProgFragments(root); err != nil || len(fs) != 0 {
		t.Fatalf("no fragments: %v %v", fs, err)
	}
	writeFullProg(t, dir, "all", fullProgFrag("all", false, false, counts("compose", 4, 0, 0), counts("node-env-file", 1, 3, 0), counts("systemd", 0, 0, 4)))
	writeFullProg(t, dir, "node", fullProgFrag("node", false, true, counts("node-env-file", 4, 0, 0)))
	writeFullProg(t, dir, "probe", fullProgFrag("probe", true, false, counts("compose", 3, 1, 0)))
	fs, err := FullProgFragments(root)
	if err != nil {
		t.Fatal(err)
	}
	m := map[string]int64{}
	fullProgClaims(m, fs)
	want := map[string]int64{
		"fullprog-compose-cases": 4, "fullprog-compose-same": 4, "fullprog-compose-differ": 0,
		"fullprog-node-env-file-cases": 4, "fullprog-node-env-file-same": 1, "fullprog-node-env-file-differ": 3,
		"fullprog-env0-node-env-file-cases": 4, "fullprog-env0-node-env-file-same": 4, "fullprog-env0-node-env-file-differ": 0,
	}
	if len(m) != len(want) {
		t.Errorf("claims %v, want %v (no claim from a probe or an unavailable reader)", m, want)
	}
	for k, v := range want {
		if m[k] != v {
			t.Errorf("%s = %d, want %d", k, m[k], v)
		}
	}

	bad := map[string]any{
		"unknown field":  map[string]any{"name": "x", "cases": 0, "readers": []any{}, "extra": 1},
		"sample":         FullProgFragment{Name: "x", SampleD: 1, Cases: 4},
		"unknown reader": fullProgFrag("x", true, false, counts("zsh", 4, 0, 0)),
		"reader twice":   fullProgFrag("x", true, false, counts("compose", 4, 0, 0), counts("compose", 4, 0, 0)),
		"counts":         fullProgFrag("x", true, false, counts("compose", 3, 0, 0)),
		"first differs":  fullProgFrag("x", true, false, FullProgCounts{Reader: "compose", Cases: 4, Same: 3, Differ: 1, FirstDiffers: []string{}}),
		"measured twice": fullProgFrag("x", false, false, counts("compose", 4, 0, 0)),
	}
	for name, f := range bad {
		bdir := filepath.Join(t.TempDir(), "ledger", "fullprog")
		if err := os.MkdirAll(bdir, 0o755); err != nil {
			t.Fatal(err)
		}
		if name == "measured twice" {
			writeFullProg(t, bdir, "a", f)
		}
		writeFullProg(t, bdir, "b", f)
		if _, err := FullProgFragments(filepath.Dir(filepath.Dir(bdir))); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

// imagesLock is the sha256 of oracle/images.lock. A measurement of the real
// programs holds only while the images it ran are still the pinned ones.
func imagesLock(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(root, "oracle", "images.lock"))
	if err != nil {
		t.Fatal(err)
	}
	return fmt.Sprintf("%x", sha256.Sum256(b))
}

// claim: inprocess-vs-full
func TestInProcessIsFullProgram(t *testing.T) {
	fs, err := FullProgFragments(root)
	if err != nil {
		t.Fatal(err)
	}
	lock := imagesLock(t)
	got := map[string]FullProgCounts{}
	for _, f := range fs {
		if f.Probe {
			continue
		}
		if f.ImagesLockSHA256 != lock {
			t.Errorf("%s was measured with other pinned images (images.lock %s, now %s): run tools/fullprog again", f.Name, f.ImagesLockSHA256, lock)
		}
		for _, c := range f.Readers {
			got[fullProgKey(f, c)] = c
		}
	}
	// compose, docker run and systemd: the full program reads every case as
	// the in-process reader does, in both environments. node --env-file: in
	// the empty environment (with variables set, the full program keeps the
	// environment's value, which README "Two tiers" states).
	for _, k := range []string{"fullprog-compose", "fullprog-docker-run", "fullprog-systemd", "fullprog-env0-node-env-file"} {
		c, ok := got[k]
		switch {
		case !ok:
			t.Errorf("%s: no measured fragment in ledger/fullprog (run tools/fullprog)", k)
		case c.Cases < 2000 || c.Unavailable != 0 || c.Differ != 0:
			t.Errorf("%s: %d cases, %d differ, %d unavailable (first %s)", k, c.Cases, c.Differ, c.Unavailable, strings.Join(c.FirstDiffers, " "))
		}
	}
}
