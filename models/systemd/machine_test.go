// Tests of the systemd 255 EnvironmentFile= model: a table of cases, the
// demo.env lines, the sentinel shape and the real-program known answers.
package systemd

import (
	"bufio"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Nikhils-G/rashomon/corpus"
	"github.com/Nikhils-G/rashomon/reader"
)

var m Machine

func val(k, v string) reader.Var { return reader.Var{Key: k, Kind: reader.Value, Val: v} }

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

var z = val("Z", "end")

// Sources: test-env-file.c = systemd v255 src/test/test-env-file.c (strings and
// expected strv copied, then filtered as strv_env_clean does); spec = read from
// the v255 parser, src/basic/env-file.c, whose lines rules.go links per rule;
// utf8.c = the v255 src/basic/utf8.c checks.
var table = []struct {
	name, src string
	want      reader.Outcome
}{
	{"test-env-file.c env_file_1",
		"a=a\na=b\na=b\na=a\nb=b\\\nc\nd= d\\\ne  \\\nf  \ng=g\\ \nh= ąęół\\ śćńźżμ \ni=i\\",
		ok(val("a", "a"), val("b", "bc"), val("d", "de  f"), val("g", "g "), val("h", "ąęół śćńźżμ"), val("i", "i"))},
	{"test-env-file.c env_file_2", "a=a\\\n", ok(val("a", "a"))},
	{"test-env-file.c env_file_3",
		"#SPAMD_ARGS=\"-d --socketpath=/var/lib/bulwark/spamd \\\n#--nouser-config                                     \\\nnormal1=line\\\n111\n;normal=ignored                                      \\\nnormal2=line222\nnormal ignored                                       \\\n",
		ok(val("normal1", "line111"), val("normal2", "line222"))},
	{"test-env-file.c env_file_4",
		"# Generated\n\nHWMON_MODULES=\"coretemp f71882fg\"\n\n# For compatibility reasons\n\nMODULE_0=coretemp\nMODULE_1=f71882fg",
		ok(val("HWMON_MODULES", "coretemp f71882fg"), val("MODULE_0", "coretemp"), val("MODULE_1", "f71882fg"))},
	{"test-env-file.c env_file_5", "a=\nb=", ok(val("a", ""), val("b", ""))},
	{"test-env-file.c env_file_6",
		"a=\\ \\n \\t \\x \\y \\' \nb= \\$'                  \nc= ' \\n\\t\\$\\`\\\\\n'   \nd= \" \\n\\t\\$\\`\\\\\n\"   \n",
		ok(val("a", " n t x y '"), val("b", "$'"), val("c", " \\n\\t\\$\\`\\\\\n"), val("d", " \\n\\t$`\\\n"))},
	{"test-env-file.c invalid_utf8 key", "fo\uFFFEo=bar", rejected},
	{"test-env-file.c invalid_utf8 value", "foo=b\uFFFFar", rejected},
	{"test-env-file.c invalid_utf8 trailing", "baz=hello world\uFFFE", rejected},
	{"spec \"a\" \"b\"", `K="a" "b"` + "\n", ok(val("K", "ab"))},
	{"spec \"a\" b c", `K="a" b c ` + "\n", ok(val("K", "ab c"))},
	{"spec x\"y\"", `K=x"y"` + "\n", ok(val("K", `x"y"`))},
	{"spec \"a\"b\"c\"", `K="a"b"c"` + "\n", ok(val("K", `ab"c"`))},
	{"spec K= 'x'", "K= 'x'\n", ok(val("K", "x"))},
	{"spec continuation keeps leading blanks", "K=a\\\n  b\n", ok(val("K", "a  b"))},
	{"spec K= and K=\"\"", "K=\nL=\"\"\n", ok(val("K", ""), val("L", ""))},
	{"spec export dropped", "export K=v\nZ=end\n", ok(z)},
	{"spec A B=1 invalid", "A B=1\nZ=end\n", ok(z)},
	{"spec A =1", "A =1\n", ok(val("A", "1"))},
	{"spec no '=' dropped", "K\nZ=end\n", ok(z)},
	{"spec unterminated quote takes the rest", "K='abc\nZ=end\n", ok(val("K", "abc\nZ=end\n"))},
	{"spec CR kept in double quotes", "K=\"a\r\nb\"\n", ok(val("K", "a\r\nb"))},
	{"spec dq backslash-CR keeps both", "K=\"a\\\r\"\n", ok(val("K", "a\\\r"))},
	{"spec comment never continues (v254+)", "# c \\\nK=v\n", ok(val("K", "v"))},
	{"spec ; comment", "; c\nK=v\n", ok(val("K", "v"))},
	{"spec # not a comment mid-value", "K=v #c\n", ok(val("K", "v #c"))},
	{"spec NUL rejects", "K=a\x00b\nZ=end\n", rejected},
	{"spec NUL in a comment rejects", "#\x00\nK=v\n", rejected},
	{"spec BOM joins the first key", "\uFEFFK=v\nZ=end\n", ok(z)},
	{"spec BOM before a comment", "\uFEFF# c\nK=v\n", ok(val("K", "v"))},
	{"spec duplicate last wins", "K=a\nK=b\n", ok(val("K", "b"))},
	{"spec no expansion", "K=$HOME ${K1}\n", ok(val("K", "$HOME ${K1}"))},
	{"spec control characters allowed", "K=a\x01\x7fb\n", ok(val("K", "a\x01\x7fb"))},
	{"utf8.c surrogate rejects", "K=\xed\xa0\x80\n", rejected},
	{"utf8.c overlong rejects", "K=\xc0\xaf\n", rejected},
	{"utf8.c U+FDD0 rejects", "K=\uFDD0\n", rejected},
	{"utf8.c U+10FFFF rejects", "K=\U0010FFFF\n", rejected},
	{"utf8.c U+10FFFD ok", "K=\U0010FFFD\n", ok(val("K", "\U0010FFFD"))},
	{"utf8.c above U+10FFFF rejects", "K=\xf4\x90\x80\x80\n", rejected},
	{"utf8.c truncated before space rejects", "K=\xc3 \n", rejected},
	{"utf8.c truncated at EOF rejects", "K=\xc3", rejected},
	{"invalid UTF-8 without '=' is never pushed", "\xff\nK=v\n", ok(val("K", "v"))},
	{"invalid UTF-8 in a comment is ignored", "#\xff\nK=v\n", ok(val("K", "v"))},
	{"invalid UTF-8 key with '=' rejects", "\xff=v\n", rejected},
	{"invalid name still has its value checked", "1K=\xff\n", rejected},
	{"key starting with '='", "=x=1\nK=v\n", ok(val("K", "v"))},
	{"escaped CR then LF ends the line", "K=a\\\r\nb\nZ=end\n", ok(val("K", "a"), z)},
	{"escaped space is never trimmed", "K=a \\ \t\n", ok(val("K", "a  "))},
	{"single quote keeps backslash-newline", "K='a\\\nb'\n", ok(val("K", "a\\\nb"))},
	{"dq escape at EOF drops the backslash", "K=\"a\\", ok(val("K", "a"))},
	{"blank value line with continuation", "K=\\\n   \nZ=end\n", ok(val("K", ""), z)},
	{"CR alone ends a line", "K=v\rZ=end\r", ok(val("K", "v"), z)},
	{"CRLF", "K=v\r\nZ=end\r\n", ok(val("K", "v"), z)},
	{"empty file", "", ok()},
	{"only whitespace", " \t\r\n", ok()},
	{"leading underscore and digits", "_a1=x\n", ok(val("_a1", "x"))},
}

func TestTable(t *testing.T) {
	if len(table) < 30 {
		t.Fatalf("only %d table cases", len(table))
	}
	for _, c := range table {
		if got := reader.Run(m, []byte(c.src)); !got.Equal(c.want) {
			t.Errorf("%s: %q\n got %s\nwant %s", c.name, c.src, show(got), show(c.want))
		}
	}
}

// The five demo.env lines (corpus.FactLines), each alone and as the demo file,
// as in the real readings of family F (testdata/real/F-0000000-0000006.jsonl.gz).
var facts = []struct{ line, key, val string }{
	{"PASSWORD=p@ss#word$1", "PASSWORD", "p@ss#word$1"},
	{`PRIVATE_KEY="line1\nline2"`, "PRIVATE_KEY", `line1\nline2`},
	{`QUOTED="abc"`, "QUOTED", "abc"},
	{"CMD=$(whoami)", "CMD", "$(whoami)"},
	{"NOTE=hello # comment", "NOTE", "hello # comment"},
}

func TestFacts(t *testing.T) {
	var all []reader.Var
	for _, f := range facts {
		want := ok(val(f.key, f.val))
		if got := reader.Run(m, []byte(f.line+"\n")); !got.Equal(want) {
			t.Errorf("%q: got %s want %s", f.line, show(got), show(want))
		}
		all = append(all, val(f.key, f.val))
	}
	src, err := os.ReadFile(filepath.Join("..", "..", "demo.env"))
	if err != nil {
		t.Fatal(err)
	}
	if got, want := reader.Run(m, src), ok(all...); !got.Equal(want) {
		t.Errorf("demo.env: got %s want %s", show(got), show(want))
	}
}

// TestSentinel checks the generated shape "K=<v>\nZ=end\n" for values that
// swallow the next line or eat bytes.
func TestSentinel(t *testing.T) {
	cases := []struct {
		v    string
		want reader.Outcome
	}{
		{`"abc`, ok(val("K", "abc\nZ=end\n"))},
		{`'a`, ok(val("K", "a\nZ=end\n"))},
		{`a\`, ok(val("K", "aZ=end"))},
		{`"a\`, ok(val("K", "aZ=end\n"))},
		{`\`, ok(val("K", "Z=end"))},
		{"a \t", ok(val("K", "a"), z)},
		{"\r", ok(val("K", ""), z)},
		{"a\r#", ok(val("K", "a"), z)},
		{"\n=", ok(val("K", ""), z)},
		{`""'"'`, ok(val("K", `"`), z)},
		{`"\$"`, ok(val("K", "$"), z)},
		{"#;", ok(val("K", "#;"), z)},
		{"\x00", rejected},
		{"\xe2\x82", rejected},
	}
	for _, c := range cases {
		src := "K=" + c.v + "\n" + corpus.Sentinel
		if got := reader.Run(m, []byte(src)); !got.Equal(c.want) {
			t.Errorf("%q: got %s want %s", src, show(got), show(c.want))
		}
	}
}

// TestKAT replays the known answers the systemd harness checked against the
// real libsystemd-shared-255 (oracle/kat/systemd.jsonl).
func TestKAT(t *testing.T) {
	f, err := os.Open(filepath.Join("..", "..", "oracle", "kat", "systemd.jsonl"))
	if err != nil {
		t.Skip(err)
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(nil, 1<<24) // a known answer can hold a long file
	n := 0
	for sc.Scan() {
		var k struct {
			Name, File string
			Want       struct {
				OK   bool
				Vars map[string]string
			}
		}
		if err := json.Unmarshal(sc.Bytes(), &k); err != nil {
			t.Fatal(err)
		}
		src, _ := base64.StdEncoding.DecodeString(k.File)
		want := reader.Outcome{OK: k.Want.OK}
		for bk, bv := range k.Want.Vars {
			key, _ := base64.StdEncoding.DecodeString(bk)
			v, _ := base64.StdEncoding.DecodeString(bv)
			want.Vars = append(want.Vars, val(string(key), string(v)))
		}
		reader.SortVars(want.Vars)
		if got := reader.Run(m, src); !got.Equal(want) {
			t.Errorf("%s: %q\n got %s\nwant %s", k.Name, src, show(got), show(want))
		}
		n++
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err) // a too-long line would otherwise end the loop silently
	}
	if n == 0 {
		t.Fatal("no KAT cases")
	}
}

func TestRulesExist(t *testing.T) {
	srcs := []string{"K=\"a\\\"\\x\\\nb\" c \\\n d\\ \n#c\n x\nexport y=1\n1=\\\nL='q'"}
	for _, c := range table {
		srcs = append(srcs, c.src)
	}
	for _, src := range srcs {
		_, evs := reader.Trace(m, []byte(src))
		for _, e := range evs {
			if _, found := reader.RuleFor(e.Rule); !found {
				t.Errorf("%q: event %v has unknown rule %q", src, e.Op, e.Rule)
			}
		}
	}
}

// TestStatesComparable puts every state reached on the table into a map, which
// panics if a state is not comparable.
func TestStatesComparable(t *testing.T) {
	seen := map[reader.State]bool{}
	for _, c := range table {
		s := m.Start()
		for _, b := range []byte(c.src) {
			seen[s] = true
			s, _ = m.Step(s, b, nil)
		}
		seen[s] = true
	}
	if len(seen) < 10 {
		t.Fatalf("only %d distinct states", len(seen))
	}
}

func TestCanon(t *testing.T) {
	s := State{St: stValue, Valid: true, Pend: text{s: " \t \t "}}
	if got := m.Canon(s, 2).(State).Pend.s; got != " \t " {
		t.Errorf("Canon(room 2) Pend = %q", got)
	}
	if got := m.Canon(s, 10).(State); got != s {
		t.Errorf("Canon(room 10) changed the state to %+v", got)
	}
	if got := m.Canon(State{St: stDoubleQuote, Valid: true}, 0).(State); got != (State{St: stDoubleQuote, Valid: true}) {
		t.Errorf("Canon changed a state without a buffer: %+v", got)
	}
}

// TestCorpusSmoke runs every case of family B (whole lines) and a slice of C
// through the model: no panics, rules all known.
func TestCorpusSmoke(t *testing.T) {
	for _, name := range []string{"B", "C", "E"} {
		fam, found := corpus.FamilyByName(name)
		if !found {
			t.Fatalf("no family %s", name)
		}
		n := fam.Count
		if n > 20000 {
			n = 20000
		}
		for i := 0; i < n; i++ {
			_, evs := reader.Trace(m, fam.File(i))
			for _, e := range evs {
				if e.Op == reader.OpCommit && e.Kind != reader.Value {
					t.Fatalf("%s/%d: commit kind %v", name, i, e.Kind)
				}
			}
		}
	}
}
