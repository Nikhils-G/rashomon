// Tests for the node-env-file model. Expected readings come from the upstream
// tests at v24.19.0 (test/parallel/test-util-parse-env.js with its fixture
// test/fixtures/dotenv/valid.env, copied to testdata/valid.env), from the parser
// source (node_dotenv.cc, linked from rules.go), and from the verified demo.env
// facts (the fact-* cases of oracle/kat/node-env-file.jsonl). Every expectation was also checked against Node 24.19.0 util.parseEnv or,
// for files that are not clean UTF-8, against oracle/harness/node-env-file.
package nodeenv

import (
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/Nikhils-G/rashomon/reader"
)

const u = "\x00unknown" // marks an expected Unknown in a want map

func read(t *testing.T, src string) map[string]string {
	t.Helper()
	o, evs := reader.Trace(Machine{}, []byte(src))
	for _, e := range evs {
		if _, ok := reader.RuleFor(e.Rule); !ok {
			t.Fatalf("%q: event %+v has unregistered rule %q", src, e, e.Rule)
		}
	}
	if !o.OK || o.Exec {
		t.Fatalf("%q: outcome %+v, want ok and no exec", src, o)
	}
	got := map[string]string{}
	for _, v := range o.Vars {
		switch v.Kind {
		case reader.Value:
			got[v.Key] = v.Val
		case reader.Unknown:
			got[v.Key] = u
		default:
			t.Fatalf("%q: key %q has kind %v; node never expands variables", src, v.Key, v.Kind)
		}
	}
	return got
}

func check(t *testing.T, src string, want map[string]string) {
	t.Helper()
	if got := read(t, src); !reflect.DeepEqual(got, want) {
		t.Errorf("%q:\n got  %q\n want %q", src, got, want)
	}
}

type kv = map[string]string

func TestTable(t *testing.T) {
	cases := []struct {
		src  string
		want kv
	}{
		// test-util-parse-env.js
		{"", kv{}},
		{"FOO=bar\nFOO=baz\n", kv{"FOO": "baz"}},
		// spec 1.4 B: only the first '=' splits; no key grammar; no colon syntax
		{"A=B=C\n", kv{"A": "B=C"}},
		{"A B=1\n", kv{"A B": "1"}},
		{"\"A\"=1\n", kv{"\"A\"": "1"}},
		{"A: 1\nB=2\n", kv{"B": "2"}},
		{"A\n", kv{}},
		{"A", kv{}},
		// spec 1.4 C: empty value is stored before export stripping and the empty-key check
		{"export FOO=\n", kv{"export FOO": ""}},
		// util.parseEnv returns the empty key, but node --env-file cannot set it
		// (setenv refuses an empty name) and the harness drops it on both paths.
		{"=\n", kv{}},
		{"=", kv{}},
		{"A=", kv{"A": ""}},
		// spec 1.4 D/E: the value trim eats newlines; an empty key re-parses the value
		{"A= \nB=2\n", kv{"A": "B=2"}},
		{"=A=1\n", kv{"A": "1"}},
		{"=  \n  x=1\n", kv{"x": "1"}},
		{"A=  \n", kv{"A": ""}},
		{"export A=  ", kv{"export A": ""}},
		// spec 1.4 F: export needs exactly one space
		{"export\tFOO=1\n", kv{"export\tFOO": "1"}},
		{"export =1\n", kv{"export": "1"}},
		{"export   FOO=bar\n", kv{"FOO": "bar"}},
		// spec 1.4 H: double quotes, \n is the only escape, rest of the line discarded
		{"A=\"foo\\nbar\"\n", kv{"A": "foo\nbar"}},
		{"A=\"x\\\\ny\"\n", kv{"A": "x\\\ny"}},
		{"A=\"a\\tb\\\"c\"\nB=1\n", kv{"A": "a\\tb\\", "B": "1"}},
		{"A=\"foo\nB=2\nC=\"x\"\nD=3\n", kv{"A": "foo\nB=2\nC=", "D": "3"}},
		{"A=\"q\" trailing junk\nB=2\n", kv{"A": "q", "B": "2"}},
		// spec 1.4 I: single quotes and backticks are raw; an unclosed quote keeps it
		{"A='a\\nb'\n", kv{"A": "a\\nb"}},
		{"A=`multi\nline`\n", kv{"A": "multi\nline"}},
		{"A='abc\nB=2\n", kv{"A": "'abc", "B": "2"}},
		{"A=\"abc # x\n", kv{"A": "\"abc # x"}},
		{"A=\"abc  \nZ=end\n", kv{"A": "\"abc  ", "Z": "end"}},
		{"A=\"abc  \n  ", kv{"A": "\"abc"}},
		{"A=\"x\nB='y\nC=3\n", kv{"A": "\"x", "B": "'y", "C": "3"}},
		// spec 1.4 J: unquoted values end at the first '#' and are trimmed
		{"A=foo#bar\n", kv{"A": "foo"}},
		{"A=x\"y\"\n", kv{"A": "x\"y\""}},
		{"A=   spaced   out  \n", kv{"A": "spaced   out"}},
		{"  A  =  v  # c\n", kv{"A": "v"}},
		{"A= #x\n", kv{"A": ""}},
		// spec 1.4 K: no re-trim after a comment or a closed quote
		{"#c\n   # X=1\n", kv{"# X": "1"}},
		{"A='x'\n   # X=1\n", kv{"A": "x", "# X": "1"}},
		{"A=1\n   # X=1\n", kv{"A": "1"}},
		// spec 1.3: CR is deleted everywhere, the BOM is kept
		{"A=1\rB=2\n", kv{"A": "1B=2"}},
		{"A=1\r\nB=\"x\r\ny\"\r\n", kv{"A": "1", "B": "x\ny"}},
		{"\ufeffA=1\n", kv{"\ufeffA": "1"}},
		{"\ufeff# c\nB=1\n", kv{"B": "1"}},
		// util.parseEnv builds a plain object: __proto__ is lost, other names are kept
		{"__proto__=x\nconstructor=y\n6=z\n", kv{"constructor": "y", "6": "z"}},
	}
	for _, c := range cases {
		check(t, c.src, c.want)
	}
}

// TestNotCleanUTF8 covers the node --env-file path of the harness.
func TestNotCleanUTF8(t *testing.T) {
	cases := []struct {
		src  string
		want kv
	}{
		{"K=a\x00b\nZ=end\n", kv{"K": "a", "Z": "end"}},
		{"K=a\xffb\nZ=end\n", kv{"K": "a\uFFFDb", "Z": "end"}},
		{"K=\xe2\x82A\n", kv{"K": "\uFFFDA"}},                // one U+FFFD per maximal subpart
		{"K=\"\xf0\x9f\x98\"\n", kv{"K": "\uFFFD"}},          // cut at the closing quote
		{"K=\xed\xa0\x80\n", kv{"K": "\uFFFD\uFFFD\uFFFD"}},  // a surrogate is three errors
		{"K=\xe2\r\x82\xac\n", kv{"K": "\u20ac"}},            // raw file invalid, parsed value valid
		{"K\xff=1\nZ=end\n", kv{"K\uFFFD": "1", "Z": "end"}}, // a lone repaired key is exact
		{"K\x00a=1\nK=2\n", kv{"K": u}},                      // two keys meet on one name
		{"K\x00a=1\n", kv{"K": "1"}},                         // a NUL cuts the key
		{"=\n6=a\nK=\xff\n", kv{"K": "\uFFFD"}},              // empty and index names vanish
		{"NODE_OPTIONS=x\nK=\xff\n", kv{"NODE_OPTIONS": u, "K": "\uFFFD"}},
		{"__proto__=x\nK=\xff\n", kv{"K": "\uFFFD"}},
		{"K='unclosed\n\xff=1\n", kv{"K": "'unclosed", "\uFFFD": "1"}}, // replay after an unclosed quote
		{"K=\xe2", kv{"K": "\uFFFD"}},                                  // incomplete at end of file
	}
	for _, c := range cases {
		check(t, c.src, c.want)
	}
}

// The five verified demo.env facts (oracle/kat/node-env-file.jsonl fact-*), each line alone and in demo.env.
var facts = []struct{ line, key, val string }{
	{"PASSWORD=p@ss#word$1", "PASSWORD", "p@ss"},
	{"PRIVATE_KEY=\"line1\\nline2\"", "PRIVATE_KEY", "line1\nline2"},
	{"QUOTED=\"abc\"", "QUOTED", "abc"},
	{"CMD=$(whoami)", "CMD", "$(whoami)"},
	{"NOTE=hello # comment", "NOTE", "hello"},
}

func TestVerifiedFacts(t *testing.T) {
	all := kv{}
	for _, f := range facts {
		check(t, f.line+"\n", kv{f.key: f.val})
		all[f.key] = f.val
	}
	demo, err := os.ReadFile("../../demo.env")
	if err != nil {
		t.Fatal(err)
	}
	check(t, string(demo), all)
}

// TestSentinel: tricky values in the corpus shape K=<v>\nZ=end\n.
func TestSentinel(t *testing.T) {
	cases := []struct{ v, want string }{
		{"", ""},
		{"\"", "\""},
		{"'", "'"},
		{"`", "`"},
		{"\"a", "\"a"},
		{"''", ""},
		{"\" \"", " "},
		{"#x", ""},
		{"\" # \"", " # "},
		{"\\", "\\"},
		{"a\\nb", "a\\nb"},
		{"\"\\n\"", "\n"},
		{"\"\\\\n\"", "\\\n"},
		{"$a", "$a"},
		{"${a}", "${a}"},
		{" a ", "a"},
		{"\ta\t#", "a"},
		{"a\rb", "ab"},
	}
	for _, c := range cases {
		check(t, "K="+c.v+"\nZ=end\n", kv{"K": c.want, "Z": "end"})
	}
	// A quote closed on the sentinel line swallows it.
	check(t, "K=\"a\nZ=end\"\n", kv{"K": "a\nZ=end"})
	check(t, "K=\"a\nZ=\"end\n", kv{"K": "a\nZ="})
	// Blank values take the next line (spec 1.4 D).
	check(t, "K= \nZ=end\n", kv{"K": "Z=end"})
	check(t, "K=\t\n\nZ=end\n", kv{"K": "Z=end"})
	check(t, "K=\nZ=end\n", kv{"K": "", "Z": "end"})
}

func TestValidEnvFixture(t *testing.T) {
	src, err := os.ReadFile("testdata/valid.env")
	if err != nil {
		t.Fatal(err)
	}
	check(t, string(src), kv{
		"A": "B=C", "B": "C=D", "AFTER_LINE": "after_line", "BACKTICKS": "backticks",
		"BACKTICKS_INSIDE_DOUBLE": "`backticks` work inside double quotes",
		"BACKTICKS_INSIDE_SINGLE": "`backticks` work inside single quotes",
		"BACKTICKS_SPACED":        "    backticks    ", "BASIC": "basic",
		"DONT_EXPAND_SQUOTED": "dontexpand\\nnewlines", "DONT_EXPAND_UNQUOTED": "dontexpand\\nnewlines",
		"DOUBLE_AND_SINGLE_QUOTES_INSIDE_BACKTICKS": "double \"quotes\" and single 'quotes' work inside backticks",
		"DOUBLE_QUOTES":                       "double_quotes",
		"DOUBLE_QUOTES_INSIDE_BACKTICKS":      "double \"quotes\" work inside backticks",
		"DOUBLE_QUOTES_INSIDE_SINGLE":         "double \"quotes\" work inside single quotes",
		"DOUBLE_QUOTES_SPACED":                "    double quotes    ",
		"DOUBLE_QUOTES_WITH_NO_SPACE_BRACKET": "{ port: $MONGOLAB_PORT}",
		"EDGE_CASE_INLINE_COMMENTS":           "VALUE1", "EMAIL": "therealnerdybeast@example.tld",
		"EMPTY": "", "EMPTY_BACKTICKS": "", "EMPTY_DOUBLE_QUOTES": "", "EMPTY_SINGLE_QUOTES": "",
		"EQUAL_SIGNS": "equals==", "EXPORT_EXAMPLE": "ignore export", "EXPAND_NEWLINES": "expand\nnew\nlines",
		"INLINE_COMMENTS":               "inline comments",
		"INLINE_COMMENTS_BACKTICKS":     "inline comments outside of #backticks",
		"INLINE_COMMENTS_DOUBLE_QUOTES": "inline comments outside of #doublequotes",
		"INLINE_COMMENTS_SINGLE_QUOTES": "inline comments outside of #singlequotes",
		"INLINE_COMMENTS_SPACE":         "inline comments start with a",
		"MULTI_BACKTICKED":              "THIS\nIS\nA\n\"MULTILINE'S\"\nSTRING",
		"MULTI_DOUBLE_QUOTED":           "THIS\nIS\nA\nMULTILINE\nSTRING",
		"MULTI_NOT_VALID":               "THIS", "MULTI_NOT_VALID_QUOTE": "\"",
		"MULTI_SINGLE_QUOTED":              "THIS\nIS\nA\nMULTILINE\nSTRING",
		"RETAIN_INNER_QUOTES":              "{\"foo\": \"bar\"}",
		"RETAIN_INNER_QUOTES_AS_BACKTICKS": "{\"foo\": \"bar's\"}",
		"RETAIN_INNER_QUOTES_AS_STRING":    "{\"foo\": \"bar\"}",
		"SINGLE_QUOTES":                    "single_quotes",
		"SINGLE_QUOTES_INSIDE_BACKTICKS":   "single 'quotes' work inside backticks",
		"SINGLE_QUOTES_INSIDE_DOUBLE":      "single 'quotes' work inside double quotes",
		"SINGLE_QUOTES_SPACED":             "    single quotes    ", "SPACED_KEY": "parsed",
		"SPACE_BEFORE_DOUBLE_QUOTES": "space before double quotes",
		"TRIM_SPACE_FROM_UNQUOTED":   "some spaced out string",
	})
}

func TestStatesAreComparable(t *testing.T) {
	m := Machine{}
	seen := map[reader.State]int{}
	for _, src := range []string{string(mustRead(t, "testdata/valid.env")), "K=\"a\xff\x00\nZ=end\n", "=\n6=a\nK=a  b\n"} {
		s := m.Start()
		seen[s]++
		for i := 0; i < len(src); i++ {
			s, _ = m.Step(s, src[i], nil)
			seen[s]++
		}
	}
	if len(seen) < 100 {
		t.Fatalf("only %d distinct states", len(seen))
	}
}

func mustRead(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// runCanon reads src calling Canon(room) after every byte, as the prover does.
func runCanon(src string, room int) reader.Outcome {
	m := Machine{}
	o, _ := reader.Trace(canonMachine{m, room}, []byte(src))
	return o
}

type canonMachine struct {
	reader.Machine // the interface: an embedded Machine would bring StepAll, and Run would skip this Step
	room           int
}

func (c canonMachine) Step(s reader.State, b byte, out []reader.Event) (reader.State, []reader.Event) {
	s, out = c.Machine.Step(s, b, out)
	return Machine{}.Canon(s, c.room), out
}

func TestCanon(t *testing.T) {
	m := Machine{}
	// Trailing whitespace is capped at room+1 bytes.
	s := m.Start()
	for _, b := range []byte("K=a          ") {
		s, _ = m.Step(s, b, nil)
	}
	if got := m.Canon(s, 3).(State).ws.s; got != "    " {
		t.Errorf("ws after Canon(3) = %q, want 4 spaces", got)
	}
	// Two states that differ only beyond the cap become equal.
	a, b := m.Start(), m.Start()
	for _, c := range []byte("K='abcdefgh") {
		a, _ = m.Step(a, c, nil)
	}
	for _, c := range []byte("K='abcdefgX") {
		b, _ = m.Step(b, c, nil)
	}
	if m.Canon(a, 4) != m.Canon(b, 4) {
		t.Error("Canon(4) kept bytes beyond room+1 in a single-quote buffer")
	}
	if got := len(m.Canon(a, 2).(State).buf.s); got != 3 {
		t.Errorf("single-quote buffer after Canon(2) has %d bytes, want 3", got)
	}
	// A double-quote buffer keeps 2*(room+1) bytes: "\n" pairs emit one byte each.
	d := m.Start()
	for _, c := range []byte("K=\"\\n\\n\\n\\n") {
		d, _ = m.Step(d, c, nil)
	}
	if got := len(m.Canon(d, 2).(State).buf.s); got != 6 {
		t.Errorf("double-quote buffer after Canon(2) has %d bytes, want 6", got)
	}
	// Short values read the same with Canon; a capped unclosed quote refuses.
	for _, src := range []string{"K='ab'", "K=\"\\n\\n\\n\"", "K=a  b", "K='ab"} {
		if got, want := runCanon(src, 4), reader.Run(m, []byte(src)); !got.Equal(want) {
			t.Errorf("%q with Canon(4): %+v, want %+v", src, got, want)
		}
	}
	if o := runCanon("K='abcdefgh\nZ=end", 2); o.OK {
		t.Errorf("capped unclosed quote read as %+v, want a refusal", o)
	}
	// Not cut, because the lines after an unclosed quote then still matter: a
	// line end or NUL in the kept part, a held key, __proto__.
	for _, src := range []string{"K='v\n#xxxxxxxx\nZ=end\n", "K='v\x00xxxxxxxx\nZ=end\n", "6='xxxxxxxx\nZ=end\n", "__proto__='xxxxxxxx\nZ=end\n"} {
		if got, want := runCanon(src, 2), reader.Run(m, []byte(src)); !got.Equal(want) {
			t.Errorf("%q with Canon(2): %+v, want %+v", src, got, want)
		}
	}
}

// TestStartupNames: in a file read by node --env-file (not clean UTF-8), node
// itself applies NODE_OPTIONS and NODE_CHANNEL_FD as it starts, so the whole
// reading is unknown, and it rewrites NODE_V8_COVERAGE (oracle/kat rt-opts-*,
// rt-chanfd-*, rt-cov-*). In a clean file (util.parseEnv) they are plain values.
func TestStartupNames(t *testing.T) {
	cases := []struct {
		src   string
		whole bool // Outcome.Unknown
		want  kv
	}{
		{"NODE_OPTIONS=x\nK=\xff\n", true, kv{"NODE_OPTIONS": u, "K": "\uFFFD"}},
		{"NODE_CHANNEL_FD=0\nK=\xff\n", true, kv{"NODE_CHANNEL_FD": u, "K": "\uFFFD"}},
		{"K=\xff\nNODE_CHANNEL_FD=0\n", true, kv{"NODE_CHANNEL_FD": u, "K": "\uFFFD"}}, // dirty before the key
		{"NODE_CHANNEL_FD\x00x=0\n", true, kv{"NODE_CHANNEL_FD": u}},                   // a NUL cuts the name
		{"export NODE_CHANNEL_FD=\nK=\xff\n", false, kv{"export NODE_CHANNEL_FD": "", "K": "\uFFFD"}},
		{"NODE_V8_COVERAGE=x\nK=\xff\n", false, kv{"NODE_V8_COVERAGE": u, "K": "\uFFFD"}},
		{"NODE_CHANNEL_SERIALIZATION_MODE=json\nK=\xff\n", false, kv{"NODE_CHANNEL_SERIALIZATION_MODE": "json", "K": "\uFFFD"}},
		{"NODE_OPTIONS=x\nNODE_CHANNEL_FD=0\nNODE_V8_COVERAGE=x\n", false, kv{"NODE_OPTIONS": "x", "NODE_CHANNEL_FD": "0", "NODE_V8_COVERAGE": "x"}},
	}
	for _, c := range cases {
		check(t, c.src, c.want)
		if o := reader.Run(Machine{}, []byte(c.src)); o.Unknown != c.whole {
			t.Errorf("%q: Outcome.Unknown = %v, want %v", c.src, o.Unknown, c.whole)
		}
	}
}

// TestRules: every rule has a sentence and a permalink at the pinned tag.
func TestRules(t *testing.T) {
	for _, id := range []reader.RuleID{ruleCRLF, ruleTrimFile, ruleComment, ruleNoEquals, ruleKey,
		ruleEmptyValue, ruleValueTrim, ruleEmptyKey, ruleExport, ruleDQuote, ruleExpandNewline,
		ruleQuote, ruleUnclosed, ruleUnquoted, ruleHash, ruleTrimValue, ruleUTF8, ruleUnset,
		ruleProto, ruleDefer, ruleCollide, ruleNodeOptions, ruleChannelFD, ruleCoverage, ruleCapped} {
		r, ok := reader.RuleFor(id)
		if !ok || r.Text == "" || !strings.HasPrefix(r.Source, "https://github.com/nodejs/node/blob/v24.19.0/") ||
			!strings.HasPrefix(string(id), Name+"/") {
			t.Errorf("rule %q: %+v", id, r)
		}
	}
	if m, ok := reader.Get(Name); !ok || m.Name() != Name {
		t.Error("model not registered")
	}
}

func TestEmptyAndOddFiles(t *testing.T) {
	check(t, "", kv{})
	check(t, " \t\n\n ", kv{})
	check(t, "\x00", kv{})
	check(t, "K=\x00\n", kv{"K": ""})
	check(t, "\xff\xfe\n", kv{})
	check(t, "# only a comment", kv{})
}

// eachLast must leave what the rewritten list did before: each commit of a held
// key replaced any earlier entry of its name and went to the end.
func TestEachLastIsLastWins(t *testing.T) {
	set := func(list, name, value string) string { // the old list, rewritten per commit
		f := strings.Split(list, "\x00")
		var b strings.Builder
		for i := 0; i+1 < len(f); i += 2 {
			if f[i] != name {
				b.WriteString(f[i] + "\x00" + f[i+1] + "\x00")
			}
		}
		return b.String() + name + "\x00" + value + "\x00"
	}
	names := []string{"", "0", "1", "NODE_OPTIONS"}
	for i := 0; i < 2000; i++ {
		log, want := "", ""
		for j, x := 0, i; j < i%9; j, x = j+1, x/3+j {
			name, value := names[x%4], strings.Repeat("v", x%3)
			log += name + "\x00" + value + "\x00"
			want = set(want, name, value)
		}
		got := ""
		eachLast(log, func(name, value string) { got += name + "\x00" + value + "\x00" })
		if got != want {
			t.Fatalf("log %q: got %q, want %q", log, got, want)
		}
		if c := (Machine{}).Canon(State{deferred: text{s: log}}, 0).(State).deferred; c != (text{s: want}) {
			t.Fatalf("Canon of log %q: got %q, want %q", log, c.s, want)
		}
	}
}

// Many held keys, each set twice, read in linear time: the deferred log is
// appended to, never rewritten (once about 26 s for 20,000 keys).
func TestManyHeldKeys(t *testing.T) {
	var b strings.Builder
	for i := 0; i < 50_000; i++ {
		b.WriteString(strings.Repeat("1", 1+i%3) + "=" + "v\n")
	}
	src := b.String() + "NODE_OPTIONS=" + strings.Repeat("o", 1<<20) + "\n"
	o := reader.Run(Machine{}, []byte(src+src))
	if len(o.Vars) != 4 || o.Vars[3].Key != "NODE_OPTIONS" || len(o.Vars[3].Val) != 1<<20 {
		t.Fatalf("got %d vars", len(o.Vars))
	}
}
