// TestSourceHash: SourceHash changes with any .go file under the library
// directories, and not with testdata or files elsewhere.
package claims

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSourceHash(t *testing.T) {
	dir := t.TempDir()
	put := func(p, s string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, p)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, p), []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	hash := func() string {
		t.Helper()
		h, err := SourceHash(dir)
		if err != nil {
			t.Fatal(err)
		}
		return h
	}
	put("prove/prove.go", "package prove\n")
	put("models/bash/machine_test.go", "package bash\n")
	h0 := hash()
	put("prove/testdata/fuzz/FuzzProve/x", "seed")
	put("cmd/rashomon/main.go", "package main\n")
	if hash() != h0 {
		t.Error("testdata or a file outside the library directories changed the hash")
	}
	put("models/bash/machine_test.go", "package bash // changed\n")
	if hash() == h0 {
		t.Error("a changed test file of a library package left the hash alone")
	}
}
