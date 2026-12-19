// Tests for family R: count, determinism, the 4 KiB size limit, the line
// count, and a floor on the share of files holding each realistic feature, so
// the family really covers what docs/PROTOCOL.md says it does.
package corpus

import (
	"bytes"
	"fmt"
	"sort"
	"strings"
	"testing"
)

// rFloors is the lowest share (in percent of the 2,000 files) of files that
// must hold each feature; the measured shares are a little above.
var rFloors = map[string]float64{
	"comment": 45, "blank": 30, "export": 45, "upper-key": 95, "lower-key": 50,
	"url-query-fragment": 35, "db-url-password": 35, "json-single": 14, "json-double": 16,
	"base64": 30, "jwt": 24, "hex": 30, "pem-escaped": 21, "pem-multiline": 15,
	"inline-comment": 40, "spaces": 26, "empty-unquoted": 11, "empty-quoted": 16,
	"ref-earlier": 34, "ref-unknown": 20, "ref-default": 18, "dollar-name": 17,
	"unicode": 35, "tab": 42, "trailing-ws": 29, "duplicate-key": 35,
	"crlf": 9, "bom": 1.5, "no-final-newline": 7,
}

func TestFamilyR(t *testing.T) {
	f, ok := FamilyByName("R")
	if !ok || f.Count != 2000 {
		t.Fatalf("family R: found %v, %d cases", ok, f.Count)
	}
	count := map[string]int{}
	for i := 0; i < f.Count; i++ {
		b, feats := realisticFile(seedR, i)
		if !bytes.Equal(b, f.File(i)) || !bytes.Equal(b, FamilyR().File(i)) {
			t.Fatalf("R/%d is not deterministic", i)
		}
		if len(b) > 4096 {
			t.Errorf("R/%d: %d bytes, over 4 KiB", i, len(b))
		}
		if n := bytes.Count(b, []byte("\n")); n < 2 {
			t.Errorf("R/%d: %d line ends, want at least 3 lines", i, n)
		}
		for k := range feats {
			if _, known := rFloors[k]; !known {
				t.Errorf("R/%d: feature %q has no floor", i, k)
			}
			count[k]++
		}
	}
	var report []string
	for k, floor := range rFloors {
		share := 100 * float64(count[k]) / float64(f.Count)
		report = append(report, fmt.Sprintf("%s %.1f", k, share))
		if share < floor {
			t.Errorf("feature %s in %.1f%% of files, floor %.1f%%", k, share, floor)
		}
	}
	sort.Strings(report)
	t.Logf("feature shares (%% of files): %s", strings.Join(report, ", "))
	if bytes.Equal(f.File(0), f.File(1)) {
		t.Error("R/0 and R/1 are the same file")
	}
}
