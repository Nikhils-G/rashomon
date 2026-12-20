// Tests for the compose model. Table cases come from compose-go v2.9.1
// dotenv/godotenv_test.go (TestParsing L312-L417, TestLinesToIgnore L444,
// TestUnterminatedQuotes L427, TestUTF8BOM L673, TestInherited* L495-L567,
// godotenv_var_expansion_test.go) and from the parser itself, dotenv/parser.go
// and template/template.go, whose lines rules.go links per rule.
// Expected outcomes were also checked against the real compose-go (oracle/goreal).
package compose

import (
	"os"
	"strings"
	"testing"

	"github.com/Nikhils-G/rashomon/reader"
)

type kv = reader.Var

func val(k, v string) kv { return kv{Key: k, Kind: reader.Value, Val: v} }
func env(k string) kv    { return kv{Key: k, Kind: reader.Env} }
func unk(k string) kv    { return kv{Key: k, Kind: reader.Unknown} }

func ok(vs ...kv) reader.Outcome {
	o := reader.Outcome{OK: true, Vars: append([]kv{}, vs...)}
	if o.Vars == nil {
		o.Vars = []kv{}
	}
	reader.SortVars(o.Vars)
	return o
}

var rejected = reader.Outcome{OK: false}

// whole is ok with the whole file Unknown (OpUnknown).
func whole(vs ...kv) reader.Outcome {
	o := ok(vs...)
	o.Unknown = true
	return o
}

var cases = []struct {
	name string
	in   string
	want reader.Outcome
}{
	// godotenv_test.go TestParsing
	{"plain", "FOO=bar", ok(val("FOO", "bar"))},
	{"space before eq", "FOO =bar", ok(val("FOO", "bar"))},
	{"space after eq", "FOO= bar", ok(val("FOO", "bar"))},
	{"dquote", `FOO="bar"`, ok(val("FOO", "bar"))},
	{"squote", "FOO='bar'", ok(val("FOO", "bar"))},
	{"escaped dquote", `FOO="escaped\"bar"`, ok(val("FOO", `escaped"bar`))},
	{"quoted quotes", `FOO="\"quoted\""`, ok(val("FOO", `"quoted"`))},
	{"squote in dquote", `FOO="'d'"`, ok(val("FOO", `'d'`))},
	{"yaml colon", "OPTION_A: 1", ok(val("OPTION_A", "1"))},
	{"yaml colon eq", "OPTION_A: Foo=bar", ok(val("OPTION_A", "Foo=bar"))},
	{"colon in value", "OPTION_A=1:B", ok(val("OPTION_A", "1:B"))},
	{"export", "export OPTION_A=2", ok(val("OPTION_A", "2"))},
	{"export squote", `export OPTION_B='\n'`, ok(val("OPTION_B", `\n`))},
	{"export word", "export exportFoo=2", ok(val("exportFoo", "2"))},
	{"exportFOO", "exportFOO=2", ok(val("exportFOO", "2"))},
	{"export_FOO", "export_FOO =2", ok(val("export_FOO", "2"))},
	{"export.FOO", "export.FOO= 2", ok(val("export.FOO", "2"))},
	{"export tab", "export\tOPTION_A=2", ok(val("OPTION_A", "2"))},
	{"indented export", "  export OPTION_A=2", ok(val("OPTION_A", "2"))},
	{"export in value", `export OPTION_A="export A"`, ok(val("OPTION_A", "export A"))},
	{"dquote newline escape", `FOO="bar\nbaz"`, ok(val("FOO", "bar\nbaz"))},
	{"unquoted no escapes", `FOO=a\tb`, ok(val("FOO", `a\tb`))},
	{"dquote tab escape", `FOO="a\tb"`, ok(val("FOO", "a\tb"))},
	{"all escapes", `KEY="Z\aZ\bZ\fZ\nZ\rZ\tZ\vZ\\Z\0123Z"`, ok(val("KEY", "Z\aZ\bZ\fZ\nZ\rZ\tZ\vZ\\ZSZ"))},
	{"dot key", "FOO.BAR=foobar", ok(val("FOO.BAR", "foobar"))}, // gitleaks:allow (test name and a fake value, not a secret)
	{"trailing eq", "FOO=foobar=", ok(val("FOO", "foobar="))},
	{"trailing space", "FOO=bar ", ok(val("FOO", "bar"))},
	{"inline comment", "FOO=bar # this is foo", ok(val("FOO", "bar"))},
	{"inline comment no space after", "FOO=bar #this is foo", ok(val("FOO", "bar"))},
	{"bare hash comment", "FOO=bar #", ok(val("FOO", "bar"))},
	{"hash without space", "FOO=123#not-an-inline-comment", ok(val("FOO", "123#not-an-inline-comment"))},
	{"hash in dquote", `FOO="bar#baz"`, ok(val("FOO", "bar#baz"))},
	{"hash after dquote", `FOO="bar#baz"#`, ok(val("FOO", "bar#baz"))},
	{"comment after squote", "FOO='bar#baz' # comment", ok(val("FOO", "bar#baz"))},
	{"unknown escapes kept", `FOO="bar\n\ b\az"`, ok(val("FOO", "bar\n\\ b\az"))},
	{"escaped backslash", `FOO="bar\\\n\ b\az"`, ok(val("FOO", "bar\\\n\\ b\az"))},
	{"backslash at end", `FOO="bar\nbaz\\"`, ok(val("FOO", "bar\nbaz\\"))},
	{"empty key", `="value"`, ok(val("", "value"))},
	{"indented key", " KEY =value", ok(val("KEY", "value"))},
	{"tab indent", "\tKEY=value", ok(val("KEY", "value"))},
	{"octal", `KEY="\0123"`, ok(val("KEY", "S"))},
	{"no hex escape", `KEY="\x07"`, ok(val("KEY", `\x07`))},
	{"no unicode escape", `KEY="\u12e4"`, ok(val("KEY", `\u12e4`))},
	// TestLinesToIgnore
	{"only comments", "# comment\n  # indented\n\n\t\n", ok()},
	// TestUnterminatedQuotes
	{"unterminated dquote", `FOO="bar`, rejected},
	{"unterminated squote", "FOO='bar\nZ=end\n", rejected},
	{"escaped closing quote", `FOO="bar\"`, rejected},
	// TestInheritedEnvVariable*: a bare key reads the environment.
	{"bare key", "FOO\n", ok(env("FOO"))},
	{"bare key crlf", "FOO\r\nZ=end\n", ok(env("FOO"), val("Z", "end"))},
	{"bare key not identifier", "a.b\n", ok(unk("a.b"))},
	// godotenv_var_expansion_test.go and spec §2.5
	{"dollar var", "K=$a\n", ok(env("K"))},
	{"braced var", "K=x${a}y\n", ok(env("K"))},
	{"default", "K=${a:-x}\n", ok(env("K"))},
	{"default unset", "K=${a-x}\n", ok(env("K"))},
	{"alt empty", "K=${a:+}x\n", ok(val("K", "x"))},
	{"alt", "K=${a+y}\n", ok(env("K"))},
	// ${NAME?e}: env0 refuses, env1 accepts, so every key is Env (PROTOCOL merge rule).
	{"required env-refuse", "A=1\nB=${C:?missing}\nZ=end\n", ok(env("A"), env("B"), env("Z"))},
	{"required no colon", "B=${C?missing}\nZ=end\n", ok(env("B"), env("Z"))},
	{"required empty message", "K=${a?}x\n", ok(env("K"))},
	// env0 refuses when the earlier a is empty, so a may read as Env: the whole file abstains
	{"required colon after own empty key abstains", "a=\nK=${a:?err}\n", whole(val("a", ""), unk("K"))},
	{"required after own key", "a=\nK=${a?err}\n", ok(val("a", ""), env("K"))},
	{"required with unknown key abstains", "K=${a?e}\na.b\n", ok(env("K"), unk("a.b"))},
	{"required then invalid", "K=${a?e}\nZ=${\n", rejected},
	{"required nested abstains", "K=${a?{}\n", whole(unk("K"))},
	// a '?' in a part of a value the model does not follow may be ${NAME?e} (checked with compose-go, oracle/kat/compose.jsonl rt-skip-*)
	{"required after alt-defined", "A=1\nK=${N+x}${Z?}\n", whole(val("A", "1"), unk("K"))},
	{"required after fold", "A=1\nK=$\u017f${Z?}\n", whole(val("A", "1"), unk("K"))},
	{"required after nested default", "A=1\nK=${N-{a}}${Z?}\n", whole(val("A", "1"), unk("K"))},
	{"question mark after alt-defined", "A=1\nK=${N+x}?\n", whole(val("A", "1"), unk("K"))},
	// an octal escape can build a name that is no word of the file (oracle/kat/compose.jsonl rt-oct-*)
	{"octal letter starts a name", `K="$\0103"`, ok(unk("K"))},
	{"octal digit goes on a name", `K="$C\0061"`, ok(unk("K"))},
	{"octal letter starts a braced name", `K="${\0103-x}"`, ok(unk("K"))},
	{"octal letter in an alternate", `K="${N+$\0103}"`, ok(unk("K"))},
	{"octal letter then required", "A=1\nK=\"${C\\0061?}\"\n", whole(val("A", "1"), unk("K"))},
	{"octal dollar then a raw name", `K="\0044C"`, ok(env("K"))},
	{"octal letter in a default", `K="${N-\0101}"`, ok(env("K"))},
	{"octal mark ends a name", `K="$C\0041"`, ok(env("K"))},
	{"long bare key is unset", strings.Repeat("a", 1025) + "\n", ok()},
	{"required unclosed", "K=${a?err\n", rejected},
	{"dollar dollar", "K=$$a\n", ok(val("K", "$a"))},
	{"dquote backslash dollar", `K="\$a"`, ok(val("K", "$a"))},
	{"unquoted backslash dollar", `K=\$a`, ok(env("K"))},
	{"dollar digit", "K=$1\n", ok(val("K", "$1"))},
	{"trailing dollar", "K=a$\n", ok(val("K", "a$"))},
	{"squote no interpolation", "K='$a ${'\n", ok(val("K", "$a ${"))},
	{"invalid template", "K=${\n", rejected},
	{"invalid template name", "K=${1}\n", rejected},
	{"invalid after var", "K=$a${ b}\n", rejected},
	{"default across lines", "K=\"${a:-x\n}\"\n", rejected},
	{"octal dollar", `K="\0044{a}"`, ok(env("K"))},
	{"two octal digits lose the 0", `K="\044"`, ok(val("K", `\44`))},
	{"dollar before backslash dollar", `K="$\${a}"`, ok(env("K"))},
	{"octal above 177 is utf8", `K="\0377"`, ok(val("K", "\u00ff"))},
	{"octal too big", `K="\0777"`, ok(val("K", `\777`))},
	{"bare backslash zero", `K="a\0\08x"`, ok(val("K", `a\\8x`))},
	{"backslash c", `K="\c"`, ok(val("K", `\c`))},
	{"nested default abstains", "K=${a:-${b}}\n", ok(unk("K"))},
	// spec §2.3 and §2.4 quirks
	{"key space rejects", "A B=1\n", rejected},
	{"key tab accepted", "A\tB=1\n", ok(val("A\tB", "1"))},
	{"bad key char", "A$=1\n", rejected},
	{"leading digit key", "1A=x\n", ok(val("1A", "x"))},
	{"comment value", "A= # c\n", ok(val("A", "# c"))},
	{"tab hash kept", "A=x\t#c\n", ok(val("A", "x\t#c"))},
	{"after dquote statement", `A="x" B=2`, ok(val("A", "x"), val("B", "2"))},
	{"after dquote junk", "A=\"x\"junk\n", ok(val("A", "x"), env("junk"))},
	{"last line no terminator", "A=1\nFOO", ok(val("A", "1"), val("", "FOO"))},
	{"last line spaces", "A B ", ok(val("", "A B"))},
	{"export eof", "export ", rejected},
	{"export newline", "export\nA=1\n", ok(val("A", "1"))},
	{"export eq", "export=1\n", ok(val("export", "1"))},
	{"duplicate last wins", "A=1\nA=2\n", ok(val("A", "2"))},
	{"bare after assign", "A=1\nA\n", ok(env("A"))},
	{"multiline dquote", "A=\"a\r\nb\"\nZ=end\n", ok(val("A", "a\r\nb"), val("Z", "end"))},
	{"nbsp trimmed", "A=\u00a0x\u00a0\n", ok(val("A", "x"))},
	{"ideographic space trimmed", "A=x\u3000\n", ok(val("A", "x"))},
	{"unicode key", "ÄÖ=1\n", ok(val("ÄÖ", "1"))},
	{"fold char abstains", "A=$\u017f\n", ok(unk("A"))},
	{"kelvin fold abstains", "A=${\u212a}\n", ok(unk("A"))},
	{"brace then u2028 rejects", "A=${\u2028}\n", rejected},
	{"c5 lead not folding", "A=$\u0141\n", ok(val("A", "$\u0141"))},
}

// The five demo.env lines (corpus.FactLines), as in the real readings of family F (testdata/real/F-0000000-0000006.jsonl.gz).
var facts = []struct{ line, key, want string }{
	{"PASSWORD=p@ss#word$1", "PASSWORD", "p@ss#word$1"},
	{`PRIVATE_KEY="line1\nline2"`, "PRIVATE_KEY", "line1\nline2"},
	{`QUOTED="abc"`, "QUOTED", "abc"},
	{"CMD=$(whoami)", "CMD", "$(whoami)"},
	{"NOTE=hello # comment", "NOTE", "hello"},
}

func TestCases(t *testing.T) {
	if len(cases) < 30 {
		t.Fatalf("only %d cases", len(cases))
	}
	for _, c := range cases {
		check(t, c.name, c.in, c.want)
	}
}

func TestFacts(t *testing.T) {
	var all []kv
	for _, f := range facts {
		check(t, f.line, f.line+"\n", ok(val(f.key, f.want)))
		all = append(all, val(f.key, f.want))
	}
	demo, err := os.ReadFile("../../demo.env")
	if err != nil {
		t.Fatal(err)
	}
	check(t, "demo.env", string(demo), ok(all...))
}

// Each tricky value in the generated shape "K=<v>\nZ=end\n".
func TestSentinel(t *testing.T) {
	z := val("Z", "end")
	for _, c := range []struct {
		v    string
		want reader.Outcome
	}{
		{"", ok(val("K", ""), z)},
		{`"`, rejected},
		{`'a`, rejected},
		{`"a\`, rejected},
		{`\`, ok(val("K", `\`), z)},
		{`"a`, rejected},
		{`'a\'`, rejected},
		{`"a"Z`, ok(val("K", "a"), z)}, // bare Z, then Z=end wins
		{" #x", ok(val("K", "#x"), z)},
		{"a #x", ok(val("K", "a"), z)},
		{"a\r", ok(val("K", "a"), z)},
		{"${", rejected},
		{"$", ok(val("K", "$"), z)},
		{"$$", ok(val("K", "$"), z)},
		{"${a}", ok(env("K"), z)},
		{"'\n'", ok(val("K", "\n"), z)},
		{"\"\\\"\"", ok(val("K", `"`), z)},
		{"`a`", ok(val("K", "`a`"), z)},
		{"~", ok(val("K", "~"), z)},
	} {
		check(t, c.v, "K="+c.v+"\nZ=end\n", c.want)
	}
}

func TestBytes(t *testing.T) {
	check(t, "empty", "", ok())
	check(t, "crlf", "A=1\r\nB='2'\r\nC=\"3\"\r\n", ok(val("A", "1"), val("B", "2"), val("C", "3")))
	check(t, "bom", "\xEF\xBB\xBFA=1\n", ok(val("A", "1")))
	check(t, "second bom", "\xEF\xBB\xBF\xEF\xBB\xBFA=1\n", rejected)
	check(t, "half bom", "\xEF\xBBA=1\n", rejected)
	check(t, "bom only", "\xEF\xBB\xBF", ok())
	check(t, "nul value", "A=a\x00b\n", ok(val("A", "a\x00b")))
	check(t, "nul key", "A\x00=1\n", rejected)
	check(t, "invalid utf8 value", "A=\xff\xfe\n", ok(val("A", "\xff\xfe")))
	check(t, "invalid utf8 key", "\xffA=1\n", rejected)
	check(t, "truncated rune at eof", "A=x\xe2\x80", ok(val("A", "x\xe2\x80")))
	check(t, "u2028 between statements", "A=1\n\u2028B=2\n", ok(val("A", "1"), val("B", "2")))
}

func check(t *testing.T, name, in string, want reader.Outcome) {
	t.Helper()
	got, evs := reader.Trace(Machine{}, []byte(in))
	if want.Vars == nil {
		want.Vars = []kv{}
	}
	if !got.OK {
		got.Vars = []kv{}
	}
	if !got.Equal(want) {
		t.Errorf("%s: %q\n got  %+v\n want %+v", name, in, got, want)
	}
	for _, e := range evs {
		if _, ok := reader.RuleFor(e.Rule); !ok {
			t.Errorf("%s: event %+v has an unregistered rule", name, e)
		}
	}
}

func TestStatesComparable(t *testing.T) {
	m := Machine{}
	seen := map[reader.State]int{}
	s := m.Start()
	for _, b := range []byte("\xEF\xBB\xBFexport K=\"a\\0\\$${x:-y}\" b  \u00a0#c\nZ='q") {
		s, _ = m.Step(s, b, nil)
		seen[s]++
	}
	if len(seen) < 10 {
		t.Fatalf("expected distinct states, got %d", len(seen))
	}
}

func TestCanon(t *testing.T) {
	m := Machine{}
	run := func(src string) reader.State {
		s := m.Start()
		for _, b := range []byte(src) {
			s, _ = m.Step(s, b, nil)
		}
		return s
	}
	long, short := run("K=a      "), run("K=a   ")
	if m.Canon(long, 2) != m.Canon(short, 2) {
		t.Fatal("Canon(room=2) should merge 6 and 3 pending spaces")
	}
	if m.Canon(run("K=a  "), 2) == m.Canon(short, 2) {
		t.Fatal("Canon must keep buffers up to room+1 bytes")
	}
	if c := m.Canon(long, 2).(state); c.ws.s != "   " {
		t.Fatalf("capped buffer %q, want 3 spaces", c.ws.s)
	}
	// The capped state must still see " #" as a comment.
	s := m.Canon(long, 0)
	var evs []reader.Event
	for _, b := range []byte("#x\n") {
		s, evs = m.Step(s, b, evs)
	}
	if len(evs) == 0 || evs[0].Op != reader.OpCommit {
		t.Fatalf("after Canon, ' #' should end the value: %+v", evs)
	}
	if _, ok := reader.Get(Name); !ok {
		t.Fatal("not registered")
	}
}
