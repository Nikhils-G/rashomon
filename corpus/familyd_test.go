// Tests for FamilyD and for the committed fixtures in testdata/hostile:
// pinned count and order, a reason per fixture, the size limit, and the exact
// line lengths around docker run's 64 KiB scanner buffer.
package corpus

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

const hostileDir = "../testdata/hostile"

// hostileCount pins family D: adding or removing a fixture shifts case ids,
// so the real D records must be re-recorded when this changes.
const hostileCount = 204

// maxHostile is 64 KiB plus room for the newline and the sentinel.
const maxHostile = 64<<10 + 64

func TestFamilyDFixtures(t *testing.T) {
	f, paths, err := FamilyD(hostileDir)
	if err != nil {
		t.Fatal(err)
	}
	if f.Name != "D" || f.Count != hostileCount || len(paths) != hostileCount {
		t.Fatalf("family %q: %d cases, %d paths, want %d", f.Name, f.Count, len(paths), hostileCount)
	}
	categories := map[string]bool{"empty": true, "malformed": true, "ambiguous": true, "exec": true, "unicode": true, "crlf": true, "size": true}
	for i, p := range paths {
		if i > 0 && paths[i-1] >= p {
			t.Errorf("paths not strictly sorted at %d: %q then %q", i, paths[i-1], p)
		}
		cat, name, ok := strings.Cut(p, "/")
		if !ok || !categories[cat] || strings.Contains(name, "/") {
			t.Errorf("%s: want <category>/<name>.env with a known category", p)
		}
		disk, err := os.ReadFile(filepath.Join(hostileDir, p))
		if err != nil || !bytes.Equal(disk, f.File(i)) {
			t.Errorf("case %d is not the bytes of %s (%v)", i, p, err)
		}
		if len(disk) > maxHostile {
			t.Errorf("%s: %d bytes, over %d", p, len(disk), maxHostile)
		}
		why, err := os.ReadFile(filepath.Join(hostileDir, strings.TrimSuffix(p, ".env")+".why"))
		reason := strings.TrimSuffix(string(why), "\n")
		if err != nil || strings.TrimSpace(reason) == "" || strings.Contains(reason, "\n") {
			t.Errorf("%s: want a one-line reason in its .why file (%v)", p, err)
		}
	}
	_, again, err := FamilyD(hostileDir)
	if err != nil || !reflect.DeepEqual(paths, again) {
		t.Errorf("second enumeration differs: %v", err)
	}
}

func TestHostileNoOrphanWhy(t *testing.T) {
	whys, err := filepath.Glob(filepath.Join(hostileDir, "*", "*.why"))
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range whys {
		if _, err := os.Stat(strings.TrimSuffix(w, ".why") + ".env"); err != nil {
			t.Errorf("%s has no .env", w)
		}
	}
	if len(whys) != hostileCount {
		t.Errorf("%d .why files, want %d", len(whys), hostileCount)
	}
}

// The size fixtures must sit exactly on either side of docker run's limit:
// bufio.Scanner fails once a line plus its newline exceeds 65,536 bytes.
func TestHostileSizeBoundaries(t *testing.T) {
	cases := map[string]struct {
		line    int
		newline bool
	}{
		"line-65535":            {65535, true},
		"line-65536":            {65536, true},
		"line-65535-no-newline": {65535, false},
	}
	for name, c := range cases {
		b, err := os.ReadFile(filepath.Join(hostileDir, "size", name+".env"))
		if err != nil {
			t.Fatal(err)
		}
		first, rest, found := bytes.Cut(b, []byte("\n"))
		if len(first) != c.line || found != c.newline || !bytes.HasPrefix(first, []byte("K=a")) {
			t.Errorf("%s: first line %d bytes (newline %v), want %d (%v)", name, len(first), found, c.line, c.newline)
		}
		if c.newline && string(rest) != Sentinel {
			t.Errorf("%s: want the sentinel after the long line", name)
		}
	}
	keys, err := os.ReadFile(filepath.Join(hostileDir, "size", "keys-4000.env"))
	if err != nil || bytes.Count(keys, []byte("\n")) != 4001 {
		t.Errorf("keys-4000: want 4,000 keys plus the sentinel (%v)", err)
	}
}

// Same order as the driver's familyD test: "a-b/x.env" sorts before "a/x.env".
func TestFamilyDOrderAndFilter(t *testing.T) {
	d := t.TempDir()
	for _, p := range []string{"a/x.env", "a-b/x.env", "a/y.why", "b.env", "a/z.env.bak"} {
		os.MkdirAll(filepath.Dir(filepath.Join(d, p)), 0o755)
		os.WriteFile(filepath.Join(d, p), []byte(p), 0o644)
	}
	os.Symlink(filepath.Join(d, "b.env"), filepath.Join(d, "link.env"))
	f, paths, err := FamilyD(d)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"a-b/x.env", "a/x.env", "b.env"}; !reflect.DeepEqual(paths, want) || f.Count != 3 || string(f.File(1)) != "a/x.env" {
		t.Errorf("paths %v, want %v", paths, want)
	}
	if f, paths, err := FamilyD(t.TempDir()); err != nil || f.Count != 0 || len(paths) != 0 {
		t.Errorf("empty dir: %d %v %v", f.Count, paths, err)
	}
	if _, _, err := FamilyD(filepath.Join(d, "missing")); err == nil {
		t.Error("missing root accepted")
	}
}
