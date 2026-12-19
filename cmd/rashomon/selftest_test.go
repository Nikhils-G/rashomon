package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestSelftest(t *testing.T) {
	// A failing replay is tested in internal/selftest (the toys here are slow on the big D files).
	if _, _, code := runCLI("selftest", "extra"); code != exitUsage {
		t.Errorf("selftest extra: exit %d, want %d", code, exitUsage)
	}
	realModels(t)
	out, errOut, code := runCLI("selftest")
	if code != exitAgree || !strings.Contains(out, "mismatches: 0") || errOut != "" || strings.Contains(out, "digests (") {
		t.Fatalf("real models: exit %d, stderr %q:\n%s", code, errOut, out)
	}
	t.Log(out)
}

// The release binary must work with no repository around it.
func TestSelftestOutsideTheRepo(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the binary")
	}
	dir := t.TempDir()
	bin := filepath.Join(dir, "rashomon")
	build := exec.Command("go", "build", "-buildvcs=false", "-o", bin, ".")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}
	cmd := exec.Command(bin, "selftest")
	cmd.Dir = dir
	cmd.Env = []string{"PATH=/nonexistent", "GOMAXPROCS=2"}
	out, err := cmd.CombinedOutput()
	if err != nil || !strings.Contains(string(out), "PASS") {
		t.Fatalf("selftest outside the repo: %v\n%s", err, out)
	}
	if _, err := os.Stat(filepath.Join(dir, "testdata")); err == nil {
		t.Fatal("selftest left files behind")
	}
}
