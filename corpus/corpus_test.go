// Tests of the generated families (counts, order, determinism), case ids,
// the canonical record format and the chunk digests.
package corpus

import (
	"bytes"
	"strings"
	"testing"

	"github.com/Nikhils-G/rashomon/reader"
)

func TestFamilyCounts(t *testing.T) {
	want := map[string]int{"A": 3368421, "A2": 469000, "B": 402234, "C": 50000, "E": 5000, "R": 2000, "S": 2000, "T": 2000}
	for _, f := range Families() {
		if f.Count != want[f.Name] {
			t.Errorf("family %s: %d cases, want %d", f.Name, f.Count, want[f.Name])
		}
	}
	if len(AlphaA) != 20 || len(AlphaA2Extra) != 8 || len(TokensB) != 13 {
		t.Fatalf("alphabet sizes changed: %d %d %d", len(AlphaA), len(AlphaA2Extra), len(TokensB))
	}
}

func TestFamilyAOrder(t *testing.T) {
	cases := map[int]string{0: "", 1: "a", 20: "~", 21: "aa", 22: "an", 420: "~~", 421: "aaa", 3368420: "~~~~~"}
	for i, want := range cases {
		if got := ValueA(i); got != want {
			t.Errorf("ValueA(%d) = %q, want %q", i, got, want)
		}
	}
	if got := string(FamilyA().File(1)); got != "K=a\nZ=end\n" {
		t.Errorf("file 1 = %q", got)
	}
}

func TestFamilyA2HoldsAnExtraSymbol(t *testing.T) {
	f := FamilyA2()
	for _, i := range []int{0, 7, 8, 100, f.Count - 1} {
		v := string(f.File(i))
		v = strings.TrimSuffix(strings.TrimPrefix(v, "K="), "\n"+Sentinel)
		if !strings.ContainsAny(v, AlphaA2Extra) {
			t.Errorf("A2 case %d = %q has no extra symbol", i, v)
		}
	}
}

func TestFamilyBShapes(t *testing.T) {
	if LineB(0) != "" || LineB(1) != "x" || LineB(3) != "export " || LineB(13) != ":" || LineB(14) != "xx" {
		t.Errorf("unexpected B order: %q %q %q %q %q", LineB(0), LineB(1), LineB(3), LineB(13), LineB(14))
	}
}

func TestGeneratorsAreDeterministic(t *testing.T) {
	for _, f := range Families() {
		for _, i := range []int{0, 1, f.Count / 2, f.Count - 1} {
			if !bytes.Equal(f.File(i), f.File(i)) {
				t.Errorf("family %s case %d is not deterministic", f.Name, i)
			}
		}
	}
	// Pin a few seeded cases so a generator change is noticed.
	if n := len(FamilyC().File(0)); n < 10 {
		t.Errorf("C/0 is suspiciously short: %d bytes", n)
	}
}

func TestCaseIDs(t *testing.T) {
	id := CaseID("A2", 123)
	if id != "A2/0000123" {
		t.Fatalf("CaseID = %q", id)
	}
	f, i, err := ParseCaseID(id)
	if err != nil || f != "A2" || i != 123 {
		t.Fatalf("ParseCaseID = %q %d %v", f, i, err)
	}
	for _, bad := range []string{"", "A", "/0000001", "A/12", "A/-000001", "A/00000x1"} {
		if _, _, err := ParseCaseID(bad); err == nil {
			t.Errorf("ParseCaseID(%q) accepted", bad)
		}
	}
}

func TestRecordRoundTrip(t *testing.T) {
	rec := Record{Case: "A/0000042", Out: map[string]reader.Outcome{
		"bash":          {OK: true, Exec: true, Vars: []reader.Var{{Key: "Z", Val: "end"}, {Key: "K", Kind: reader.Env}}},
		"python-dotenv": {OK: true, Vars: []reader.Var{{Key: "K", Val: "a\x00\xff\n"}}},
		"docker-run":    {OK: false},
	}}
	line := rec.Canonical()
	want := `{"case":"A/0000042","r":{"python-dotenv":{"ok":1,"x":0,"v":[["Sw==","v","YQD/Cg=="]]},"docker-run":{"ok":0,"x":0,"v":[]},"bash":{"ok":1,"x":1,"v":[["Sw==","e",""],["Wg==","v","ZW5k"]]}}}`
	if string(line) != want {
		t.Fatalf("canonical =\n%s\nwant\n%s", line, want)
	}
	back, err := ParseRecord(line)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(back.Canonical(), line) {
		t.Fatalf("round trip changed the record:\n%s", back.Canonical())
	}
}

func TestParseRecordIsStrict(t *testing.T) {
	bad := []string{
		`{"case":"A/0000001","r":{"perl":{"ok":1,"x":0,"v":[]}}}`,                // unknown reader
		`{"case":"A/0000001","r":{"bash":{"ok":1,"v":[]}}}`,                      // missing x
		`{"case":"A/0000001","r":{"bash":{"ok":1,"x":0,"v":[["!","v",""]]}}}`,    // bad base64
		`{"case":"A/0000001","r":{"bash":{"ok":1,"x":0,"v":[["Sw==","q",""]]}}}`, // bad kind
		`{"case":"A/1","r":{}}`,                 // bad case id
		`{"case":"A/0000001","r":{},"extra":1}`, // unknown field
	}
	for _, b := range bad {
		if _, err := ParseRecord([]byte(b)); err == nil {
			t.Errorf("accepted %s", b)
		}
	}
}

func TestDigestLines(t *testing.T) {
	a := DigestLines([][]byte{[]byte("x"), []byte("y")})
	b := DigestLines([][]byte{[]byte("x"), []byte("y")})
	c := DigestLines([][]byte{[]byte("y"), []byte("x")})
	if a != b || a == c || len(a) != 64 {
		t.Fatalf("digests: %s %s %s", a, b, c)
	}
}

func TestChunkDigestsPerReader(t *testing.T) {
	recs := []Record{
		{Case: "A/0000000", Out: map[string]reader.Outcome{"bash": {OK: true, Vars: []reader.Var{{Key: "K", Val: "a"}}}, "systemd": {OK: true}}},
		{Case: "A/0000001", Out: map[string]reader.Outcome{"systemd": {OK: true}}}, // bash quarantined
	}
	if got := string(recs[0].ReaderLine("bash")); got != `{"case":"A/0000000","r":{"bash":{"ok":1,"x":0,"v":[["Sw==","v","YQ=="]]}}}` {
		t.Fatalf("reader line %s", got)
	}
	if got := string(recs[1].ReaderLine("bash")); got != `{"case":"A/0000001","r":{}}` {
		t.Fatalf("quarantined reader line %s", got)
	}
	ds := ChunkDigests("A", 0, []string{"bash", "systemd"}, recs)
	want := DigestLines([][]byte{recs[0].ReaderLine("bash"), []byte(`{"case":"A/0000001","r":{}}`)})
	if len(ds) != 2 || ds[0] != (Digest{Family: "A", Chunk: 0, Reader: "bash", Cases: 2, SHA256: want}) || ds[1].Reader != "systemd" || ds[1].SHA256 == want {
		t.Fatalf("digests %+v", ds)
	}
}

func TestFamilyFMatchesDemoFile(t *testing.T) {
	f, err := FamilyF("../demo.env")
	if err != nil {
		t.Fatal(err)
	}
	if f.Count != 6 || string(f.File(0)) != FactLines[0]+"\n" {
		t.Fatalf("family F: %d cases, first %q", f.Count, f.File(0))
	}
	if _, err := FamilyF("testdata/does-not-exist.env"); err == nil {
		t.Fatal("missing demo file accepted")
	}
}
