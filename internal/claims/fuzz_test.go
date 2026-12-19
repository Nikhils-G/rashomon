// Tests for the fuzz campaign fragments: every fuzz target ran and none failed.
package claims

import (
	"os"
	"path/filepath"
	"regexp"
	"testing"
)

// claim: fuzz
func TestFuzzCampaign(t *testing.T) {
	frags, err := FuzzFragments(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(frags) == 0 {
		t.Skip("no fragment in ledger/fuzz yet")
	}
	src, err := SourceHash(root)
	if err != nil {
		t.Fatal(err)
	}
	ran := map[string]bool{}
	for _, f := range frags {
		if f.SourceSHA256 != "" && f.SourceSHA256 != src {
			t.Errorf("%s.%s was fuzzed on other code (source %s, now %s): run go run ./tools/fuzzrun again", f.Package, f.Target, f.SourceSHA256[:12], src[:12])
		}
		ran[f.Package+"."+f.Target] = true
		if f.Crashers != 0 || f.Failure != "" || f.SeedsAfter != f.SeedsBefore {
			t.Errorf("%s.%s: %d crashers (%s)", f.Package, f.Target, f.Crashers, f.Failure)
		}
	}
	// Every fuzz target of the module (a func FuzzX(f *testing.F) in a test
	// file of a root-module package) has a fragment. Read from the source, so
	// the test builds nothing.
	fuzz := regexp.MustCompile(`(?m)^func (Fuzz\w+)\(f \*testing\.F\)`)
	found := 0
	for _, dir := range goPackageDirs(t) {
		files, _ := filepath.Glob(filepath.Join(root, dir, "*_test.go"))
		for _, f := range files {
			b, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			for _, m := range fuzz.FindAllSubmatch(b, -1) {
				found++
				if !ran[dir+"."+string(m[1])] {
					t.Errorf("fuzz target %s.%s has no fragment in ledger/fuzz", dir, m[1])
				}
			}
		}
	}
	if found != len(frags) {
		t.Errorf("%d fuzz targets in the source, %d fragments in ledger/fuzz", found, len(frags))
	}
}
