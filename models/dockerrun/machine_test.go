// Tests of the docker run --env-file model: a table of cases, demo.env, the
// sentinel shape, kvfile itself on the families, spellings and real records.
package dockerrun

import (
	"bufio"
	"compress/gzip"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/Nikhils-G/rashomon/corpus"
	"github.com/Nikhils-G/rashomon/reader"
)

var m Machine

func val(k, v string) reader.Var { return reader.Var{Key: k, Kind: reader.Value, Val: v} }
func env(k string) reader.Var    { return reader.Var{Key: k, Kind: reader.Env} }

func ok(vs ...reader.Var) reader.Outcome {
	reader.SortVars(vs)
	return reader.Outcome{OK: true, Vars: vs}
}

var rejected = reader.Outcome{}

func show(o reader.Outcome) string {
	var b strings.Builder
	fmt.Fprintf(&b, "ok=%v x=%v", o.OK, o.Exec)
	for _, v := range o.Vars {
		fmt.Fprintf(&b, " %q:%s:%q", v.Key, v.Kind, v.Val)
	}
	return b.String()
}

var big = strings.Repeat("a", MaxLine)

// Sources: kvfile_test.go = docker/cli v29.1.3 pkg/kvfile/kvfile_test.go;
// spec = the kvfile.go source (rules.go permalinks); fact = the verified demo.env
// facts, recorded as the fact-* cases of oracle/kat/docker-run.jsonl.
var table = []struct {
	name, src string
	want      reader.Outcome
}{
	{"kvfile_test.go TestParseWithLookup", "# comment=\nVAR=VAR_VALUE\nEMPTY_VAR=\nUNDEFINED_VAR\nDEFINED_VAR\n",
		ok(val("VAR", "VAR_VALUE"), val("EMPTY_VAR", ""), env("UNDEFINED_VAR"), env("DEFINED_VAR"))},
	{"kvfile_test.go TestParseFromReaderGoodFile", "foo=bar\n    baz=quux\n# comment\n\n_foobar=foobaz\nwith.dots=working\nand_underscore=working too\n\n    \t  ",
		ok(val("foo", "bar"), val("baz", "quux"), val("_foobar", "foobaz"), val("with.dots", "working"), val("and_underscore", "working too"))},
	{"kvfile_test.go TestParseFromReaderEmptyFile", "", ok()},
	{"kvfile_test.go TestParseFromReaderBadlyFormattedFile", "foo=bar\n    f   =quux\n", rejected},
	{"kvfile_test.go TestParseFromReaderLineTooLongFile", "foo=" + strings.Repeat("a", 64*1024+42), rejected},
	{"kvfile_test.go TestParseFromReaderRandomFile", "first line\nanother invalid line", rejected},
	{"kvfile_test.go TestParseFromReaderWithNoName", "# comment=\n=blank variable names are an error case\n", rejected},
	{"fact PASSWORD", "PASSWORD=p@ss#word$1\n", ok(val("PASSWORD", "p@ss#word$1"))},
	{"fact PRIVATE_KEY", `PRIVATE_KEY="line1\nline2"` + "\n", ok(val("PRIVATE_KEY", `"line1\nline2"`))},
	{"fact QUOTED", "QUOTED=\"abc\"\n", ok(val("QUOTED", `"abc"`))},
	{"fact CMD", "CMD=$(whoami)\n", ok(val("CMD", "$(whoami)"))},
	{"fact NOTE", "NOTE=hello # comment\n", ok(val("NOTE", "hello # comment"))},
	{"spec no inline comment", "A=1 # x\n", ok(val("A", "1 # x"))},
	{"spec export rejects", "export A=1\n", rejected},
	{"spec space before = rejects", "A =1\n", rejected},
	{"spec tab in key rejects", "A\tB=1\n", rejected},
	{"spec empty value", "A=\n", ok(val("A", ""))},
	{"spec trailing whitespace kept", "A= 1 \t\n", ok(val("A", " 1 \t"))},
	{"spec single quotes kept", "A='a b'\n", ok(val("A", "'a b'"))},
	{"spec no multi-line value", "K=\"a\nZ=end\"\n", ok(val("K", `"a`), val("Z", `end"`))},
	{"spec no escapes", `K=a\` + "\nZ=end\n", ok(val("K", `a\`), val("Z", "end"))},
	{"spec only first = splits", "K==a=b\n", ok(val("K", "=a=b"))},
	{"spec odd key bytes", "$K#'\"\v=1\n", ok(val("$K#'\"\v", "1"))},
	{"spec no colon syntax", "K: v\n", rejected},
	{"spec bare identifier is Env", "K\n", ok(env("K"))},
	{"spec bare non-identifier is absent", "a.b\n1x\n", ok()},
	{"spec bare key with trailing space rejects", "K \n", rejected},
	{"spec comment", "#K=1\n  # K=2\n\t#\n", ok()},
	{"spec # inside key", "K#=1\n", ok(val("K#", "1"))},
	{"spec leading space trimmed", " \t\v\f\rK=1\n", ok(val("K", "1"))},
	{"spec NBSP and U+3000 trimmed", "\u00a0\u3000\u2028\u0085K=1\n", ok(val("K", "1"))},
	{"spec zero-width space is a key byte", "\u200bK=1\n", ok(val("\u200bK", "1"))},
	{"spec NBSP inside key is allowed", "K\u00a0=1\n", ok(val("K\u00a0", "1"))},
	{"BOM line 1 stripped", "\uFEFFK=1\n", ok(val("K", "1"))},
	{"BOM line 1 then space", "\uFEFF K=1\n", ok(val("K", "1"))},
	{"BOM after space kept", " \uFEFFK=1\n", ok(val("\uFEFFK", "1"))},
	{"second BOM kept", "\uFEFF\uFEFFK=1\n", ok(val("\uFEFFK", "1"))},
	{"BOM line 2 kept", "A=1\n\uFEFFK=1\n", ok(val("A", "1"), val("\uFEFFK", "1"))},
	{"BOM after empty line 1 kept", "\n\uFEFFK=1\n", ok(val("\uFEFFK", "1"))},
	{"BOM only", "\uFEFF", ok()},
	{"BOM then =", "\uFEFF=1\n", rejected},
	{"CRLF", "A=1\r\nB=2\r\n", ok(val("A", "1"), val("B", "2"))},
	{"CRCRLF keeps one CR", "A=1\r\r\n", ok(val("A", "1\r"))},
	{"lone CR is not a line end", "A=1\rB=2\n", ok(val("A", "1\rB=2"))},
	{"CR at EOF dropped", "A=1\r", ok(val("A", "1"))},
	{"CR in key", "A\rB=1\n", ok(val("A\rB", "1"))},
	{"CR before =", "A\r=1\n", ok(val("A\r", "1"))},
	{"bare key CRLF", "K\r\n", ok(env("K"))},
	{"no final newline", "K=v", ok(val("K", "v"))},
	{"duplicates: last wins", "K=1\nK=2\n", ok(val("K", "2"))},
	{"bare after value is Env", "K=1\nK\n", ok(env("K"))},
	{"value after bare wins", "K\nK=1\n", ok(val("K", "1"))},
	// runc refuses the entry it keeps for a name when it holds a NUL (probed 19 Dec, docker 29.1.3).
	{"NUL in value", "K=a\x00b\n", rejected},
	{"NUL in key", "K\x00=1\n", rejected},
	{"NUL line is a bare non-identifier", "\x00\n", ok()},
	{"NUL in a bare name", "A\x00B\nZ=1\n", ok(val("Z", "1"))},
	{"NUL in a comment", "#\x00\nZ=1\n", ok(val("Z", "1"))},
	{"NUL value overwritten", "A=\x00\nB=\x00\nA=1\nB=2\n", ok(val("A", "1"), val("B", "2"))},
	{"NUL value kept last", "A=1\nA=\x00\nZ=1\n", rejected},
	{"NUL value twice then clean", "A=\x00\nA=\x00\nA=2\n", ok(val("A", "2"))},
	{"NUL value at EOF", "A=\x00", rejected},
	{"NUL value with CRLF", "A=\x00\r\nZ=1\n", rejected},
	{"NUL key twice", "A\x00=1\nA\x00=2\n", rejected},
	{"NUL value then bare: env0 refuses", "A=\x00\nA\n", reader.Outcome{OK: true, Vars: []reader.Var{env("A")}}},
	{"NUL value, bare, value", "A=\x00\nA\nA=\x00\n", rejected},
	{"NUL value, bare, clean", "A=\x00\nA\nA=3\nB=\x00\nB=4\n", ok(val("A", "3"), val("B", "4"))},
	{"NUL value then bare, other NUL kept", "A=\x00\nA\nB=\x00\n", rejected},
	{"multi-byte value", "K=é€😀\n", ok(val("K", "é€😀"))},
	{"invalid byte in value", "K=\xff\n", rejected},
	{"invalid byte in comment", "#\xff\nK=1\n", rejected},
	{"truncated rune before LF", "K=\xe2\x82\nZ=end\n", rejected},
	{"truncated rune before CRLF", "K=\xe2\x82\r\n", rejected},
	{"truncated rune at EOF", "K=\xe2\x82", rejected},
	{"truncated rune in leading position", "\xc2\n", rejected},
	{"surrogate", "K=\xed\xa0\x80\n", rejected},
	{"overlong", "K=\xc0\xaf\n", rejected},
	{"above U+10FFFF", "K=\xf4\x90\x80\x80\n", rejected},
	{"line of 65535 bytes", "K=" + big[:MaxLine-3] + "\n", ok(val("K", big[:MaxLine-3]))},
	{"line of 65535 bytes at EOF", "K=" + big[:MaxLine-3], ok(val("K", big[:MaxLine-3]))},
	{"line of 65535 bytes plus CR", "K=" + big[:MaxLine-4] + "\r\n", ok(val("K", big[:MaxLine-4]))},
	{"line of 65536 bytes", "K=" + big[:MaxLine-2] + "\n", rejected},
	// the \r ScanLines drops still fills the buffer (checked with kvfile, 20 Dec)
	{"line of 65536 bytes with its CR", "K=" + big[:MaxLine-3] + "\r\n", rejected},
	{"line of 65536 bytes at EOF", "K=" + big[:MaxLine-2], rejected},
	{"long comment", "#" + big + "\n", rejected},
}

func TestTable(t *testing.T) {
	for _, c := range table {
		got := reader.Run(m, []byte(c.src))
		if !got.Equal(c.want) {
			t.Errorf("%s:\n got %s\nwant %s", c.name, show(got), show(c.want))
		}
		if real := realOutcome([]byte(c.src)); !real.Equal(c.want) {
			t.Errorf("%s: the table disagrees with kvfile itself: %s", c.name, show(real))
		}
	}
}

func TestDemoFile(t *testing.T) {
	src, err := os.ReadFile(filepath.Join("..", "..", "demo.env"))
	if err != nil {
		t.Skip("demo.env:", err)
	}
	want := ok(val("PASSWORD", "p@ss#word$1"), val("PRIVATE_KEY", `"line1\nline2"`), val("QUOTED", `"abc"`),
		val("CMD", "$(whoami)"), val("NOTE", "hello # comment"))
	if got := reader.Run(m, src); !got.Equal(want) {
		t.Errorf("demo.env: got %s", show(got))
	}
}

// TestSentinel: tricky values in the generated-case shape keep Z=end intact.
func TestSentinel(t *testing.T) {
	for _, v := range []string{"", "\"", "'", "`", "\\", "\\n", "${a}", "$(a)", "#", "=", " ", "a ", "\t", "\r", "a\r", "\r\r", "\"a\"", "'a'"} {
		src := "K=" + v + "\n" + corpus.Sentinel
		want := ok(val("K", strings.TrimSuffix(v, "\r")), val("Z", "end"))
		if got := reader.Run(m, []byte(src)); !got.Equal(want) {
			t.Errorf("%q: got %s", src, show(got))
		}
	}
}

// diff runs the model and the copied kvfile code on every file of a family.
func diff(t *testing.T, name string, n int, file func(int) []byte) {
	t.Helper()
	bad := 0
	for i := 0; i < n; i++ {
		src := file(i)
		got, want := reader.Run(m, src), realOutcome(src)
		if !got.Equal(want) {
			if bad++; bad <= 10 {
				t.Errorf("%s %q:\n got %s\nwant %s", corpus.CaseID(name, i), src, show(got), show(want))
			}
		}
	}
	if bad > 0 {
		t.Errorf("%s: %d of %d cases differ", name, bad, n)
	}
}

// TestFamiliesVsKvfile: family A up to length 4, and all of A2, B, C and E.
func TestFamiliesVsKvfile(t *testing.T) {
	a, _ := corpus.FamilyByName("A")
	limitA := 1 + 20 + 400 + 8000 + 160000
	if testing.Short() {
		limitA = 8421
	}
	diff(t, "A", limitA, a.File)
	if testing.Short() {
		return
	}
	for _, name := range []string{"A2", "B", "C", "E"} {
		f, _ := corpus.FamilyByName(name)
		diff(t, name, f.Count, f.File)
	}
}

// TestRules: every event of every family-B and C reading names a documented rule.
func TestRules(t *testing.T) {
	seen := map[reader.RuleID]bool{}
	for _, name := range []string{"B", "C"} {
		f, _ := corpus.FamilyByName(name)
		for i := 0; i < f.Count; i += 7 {
			_, evs := reader.Trace(m, f.File(i))
			for _, e := range evs {
				if _, ok := reader.RuleFor(e.Rule); !ok {
					t.Fatalf("event %+v has an undocumented rule", e)
				}
				seen[e.Rule] = true
			}
		}
	}
	if len(seen) < 8 {
		t.Errorf("only %d rules fired: %v", len(seen), seen)
	}
}

func TestRegistered(t *testing.T) {
	if got, ok := reader.Get(Name); !ok || got.Name() != Name {
		t.Fatal("docker-run is not registered")
	}
}

// TestStatesComparable: states work as map keys, and equal prefixes of equal
// meaning reach equal states (unused fields are zero).
func TestStatesComparable(t *testing.T) {
	seen := map[reader.State]int{}
	walk := func(src string) reader.State {
		s := m.Start()
		for i := 0; i < len(src); i++ {
			s, _ = m.Step(s, src[i], nil)
		}
		return s
	}
	for _, src := range []string{"", "K=", "K=a", " K=a", "K", "#x", "\xc2", "K=\xc2", "K=a\r", "x\n", "\uFEFF", "K=\xff"} {
		seen[walk(src)]++
	}
	if walk("x\n") == walk("") {
		t.Error("line 2 start must differ from the file start (BOM)")
	}
	if walk("A=1\n") != walk("#c\n") || walk("K=\xff") != walk("=") {
		t.Error("equivalent states differ")
	}
	if len(seen) < 10 {
		t.Errorf("states collapsed: %d", len(seen))
	}
}

func TestCanon(t *testing.T) {
	s := State{Phase: phValue, N: 40000}
	if got := m.Canon(s, 10).(State); got.N != 0 {
		t.Errorf("room 10: N = %d, want 0", got.N)
	}
	if got := m.Canon(s, MaxLine).(State); got.N != 40000 {
		t.Errorf("room MaxLine: N changed to %d", got.N)
	}
	k := State{Phase: phKey, N: 7, Key: text{s: "abcdefg"}}
	if m.Canon(k, 0) != k {
		t.Error("Canon changed a key state")
	}
	// After Canon, a value that fits in room still reads the same.
	st := m.Start()
	for _, b := range []byte("K=" + strings.Repeat("b", 30000)) {
		st, _ = m.Step(st, b, nil)
	}
	st = m.Canon(st, 5)
	var evs []reader.Event
	for _, b := range []byte("abcde\n") {
		st, evs = m.Step(st, b, evs)
	}
	for _, e := range evs {
		if e.Op == reader.OpReject {
			t.Error("Canon state rejected a fitting value")
		}
	}
}

// TestSpellings checks the lemma against the machine: every s of length up to
// 4 over corpus.AlphaA without '\n' is read, and for every value of length up
// to 3 the set of s that read as it must be exactly Spellings(value).
func TestSpellings(t *testing.T) {
	readers := map[string][]string{}
	all := []string{""}
	frontier := []string{""}
	for l := 0; l < 4; l++ {
		var next []string
		for _, w := range frontier {
			for i := 0; i < len(corpus.AlphaA); i++ {
				next = append(next, w+corpus.AlphaA[i:i+1])
			}
		}
		all = append(all, next...)
		frontier = next
	}
	for _, s := range all {
		if strings.Contains(s, "\n") {
			continue
		}
		o := reader.Run(m, []byte("K="+s+"\n"+corpus.Sentinel))
		if !o.OK {
			t.Fatalf("K=%q rejected", s)
		}
		for _, v := range o.Vars {
			if v.Key == "K" && v.Kind == reader.Value {
				readers[v.Val] = append(readers[v.Val], s)
			}
		}
	}
	checked := 0
	for _, v := range all {
		if len(v) > 3 {
			continue
		}
		got := Spellings(v)
		want := readers[v]
		sort.Slice(want, func(i, j int) bool {
			return len(want[i]) < len(want[j]) || len(want[i]) == len(want[j]) && want[i] < want[j]
		})
		if strings.Join(got, "|") != strings.Join(want, "|") {
			t.Errorf("Spellings(%q) = %q, machine says %q", v, got, want)
		}
		s, has := OnlySpelling(v)
		if has != (len(want) > 0) || has && s != want[0] {
			t.Errorf("OnlySpelling(%q) = %q, %v", v, s, has)
		}
		checked++
	}
	if checked != 1+20+400+8000 {
		t.Errorf("checked %d values", checked)
	}
	if _, has := OnlySpelling("a\nb"); has {
		t.Error("a newline has no line spelling")
	}
	if _, has := OnlySpelling("a\x00b"); has || reader.Run(m, []byte("K=a\x00b\n"+corpus.Sentinel)).OK {
		t.Error("a NUL has no spelling: runc refuses the file")
	}
	if _, has := OnlySpelling("\xff"); has {
		t.Error("invalid UTF-8 has no spelling")
	}
	if _, has := OnlySpelling(big[:MaxLine-2]); has {
		t.Error("a value too long for one line has no spelling")
	}
}

// TestRealRecords checks the model against committed real readings when the
// driver has written them (testdata/real/*.jsonl or *.jsonl.gz).
func TestRealRecords(t *testing.T) {
	paths, _ := filepath.Glob(filepath.Join("..", "..", "testdata", "real", "*.jsonl*"))
	if len(paths) == 0 {
		t.Skip("no real records yet")
	}
	n, bad := 0, 0
	for _, p := range paths {
		f, err := os.Open(p)
		if err != nil {
			t.Fatal(err)
		}
		var r io.Reader = f
		if strings.HasSuffix(p, ".gz") {
			if r, err = gzip.NewReader(f); err != nil {
				t.Fatal(p, err)
			}
		}
		sc := bufio.NewScanner(r)
		sc.Buffer(nil, 1<<24)
		for sc.Scan() {
			rec, err := corpus.ParseRecord(sc.Bytes())
			if err != nil {
				t.Fatal(p, err)
			}
			want, has := rec.Out[Name]
			fam, i, _ := corpus.ParseCaseID(rec.Case)
			family, known := corpus.FamilyByName(fam)
			if !has || !known {
				continue
			}
			n++
			if got := reader.Run(m, family.File(i)); !got.Equal(want) {
				if bad++; bad <= 10 {
					t.Errorf("%s:\n got %s\nwant %s", rec.Case, show(got), show(want))
				}
			}
		}
		if err := sc.Err(); err != nil {
			t.Fatal(p, err)
		}
		f.Close()
	}
	t.Logf("%d real records, %d mismatches", n, bad)
}
