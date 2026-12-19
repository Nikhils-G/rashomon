// The harness directory lookup: the default is the build checkout's
// oracle/harness from any current directory, and the trust rule accepts group
// write only for the user's own group.
package realrun

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// plantHarness makes DIR/oracle/harness with one script per name.
func plantHarness(t *testing.T, dir string) {
	t.Helper()
	h := filepath.Join(dir, "oracle", "harness")
	if err := os.MkdirAll(h, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"python-dotenv", "systemd"} {
		if err := os.WriteFile(filepath.Join(h, n), []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
}

// chdirTemp moves into a fresh temporary directory for the rest of the test.
func chdirTemp(t *testing.T) {
	t.Helper()
	old, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chdir(old) })
}

// TestHarnessDirDefault: the default is the build checkout's oracle/harness,
// whatever the current directory; group write for the user's own group is
// fine (umask 002), and the real build root is this repository.
func TestHarnessDirDefault(t *testing.T) {
	if _, file, _, _ := runtime.Caller(0); filepath.IsAbs(file) && (BuiltRoot == "" || !isRashomonRoot(BuiltRoot)) {
		t.Errorf("BuiltRoot %q is not this checkout", BuiltRoot)
	}
	root := filepath.Join(t.TempDir(), "repo")
	plantHarness(t, root)
	os.WriteFile(filepath.Join(root, "go.mod"), []byte("// a comment\nmodule \""+ModulePath+"\" // quoted\n"), 0o644)
	h := filepath.Join(root, "oracle", "harness")
	os.Chmod(h, 0o775)
	old := BuiltRoot
	BuiltRoot = root
	t.Cleanup(func() { BuiltRoot = old })
	chdirTemp(t)
	if got, err := HarnessDir("", ""); err != nil || got != h {
		t.Errorf("HarnessDir: %q, %v; want %q", got, err, h)
	}
	if got, err := HarnessDir(h, ""); err != nil || got != h {
		t.Errorf("explicit 0775 dir of our own group: %q, %v", got, err)
	}
}
