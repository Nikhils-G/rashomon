// Tests for the fuzz campaign fragments: every fuzz target ran and none failed.
package claims

import (
	"os/exec"
	"strings"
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
	ran := map[string]bool{}
	for _, f := range frags {
		ran[f.Package+"."+f.Target] = true
		if f.Crashers != 0 || f.Failure != "" || f.SeedsAfter != f.SeedsBefore {
			t.Errorf("%s.%s: %d crashers (%s)", f.Package, f.Target, f.Crashers, f.Failure)
		}
	}
	if testing.Short() {
		return
	}
	// Every fuzz target of the module has a fragment (go test -list is offline).
	cmd := exec.Command("go", "test", "-list", "^Fuzz", "./...")
	cmd.Dir = root
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("go test -list: %v\n%s", err, out)
	}
	var pending []string
	for _, line := range strings.Split(string(out), "\n") {
		fs := strings.Fields(line)
		switch {
		case len(fs) == 1 && strings.HasPrefix(fs[0], "Fuzz"):
			pending = append(pending, fs[0])
		case len(fs) >= 2 && fs[0] == "ok":
			pkg := strings.TrimPrefix(strings.TrimPrefix(fs[1], "github.com/Nikhils-G/rashomon"), "/")
			for _, name := range pending {
				if !ran[pkg+"."+name] {
					t.Errorf("fuzz target %s.%s has no fragment in ledger/fuzz", pkg, name)
				}
			}
			pending = nil
		}
	}
}
