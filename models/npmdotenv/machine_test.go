// Tests of the npm dotenv 18.0.10 model. Expected values come from three places,
// cited per case: lib/main.js at v18.0.10, whose lines rules.go links ("spec"), the
// upstream tests tests/test-parse.js and tests/test-parse-multiline.js at
// v18.0.10 ("upstream"; their fixtures are copied in testdata/), and the real
// package run in rashomon/js:1 ("real", as in oracle/kat/npm-dotenv.jsonl).
package npmdotenv

import (
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Nikhils-G/rashomon/corpus"
	"github.com/Nikhils-G/rashomon/models/internal/modeltest"
	"github.com/Nikhils-G/rashomon/reader"
)

const unknown = "\x00<unknown>" // marks a key the model must commit as Unknown

func run(src string) reader.Outcome { return reader.Run(Machine{}, []byte(src)) }

func outcome(want map[string]string) reader.Outcome {
	o := reader.Outcome{OK: true, Vars: []reader.Var{}}
	for k, v := range want {
		if v == unknown {
			o.Vars = append(o.Vars, reader.Var{Key: k, Kind: reader.Unknown})
		} else {
			o.Vars = append(o.Vars, reader.Var{Key: k, Kind: reader.Value, Val: v})
		}
	}
	reader.SortVars(o.Vars)
	return o
}

// agree compares a machine outcome with an exact one, treating the machine's
// Unknown keys as abstentions. It also reports whether any key was Unknown.
func agree(m, exact reader.Outcome) (ok, abstained bool) {
	if m.OK != exact.OK || m.Exec != exact.Exec || len(m.Vars) != len(exact.Vars) {
		return false, false
	}
	for i, v := range m.Vars {
		e := exact.Vars[i]
		if v.Key != e.Key {
			return false, abstained
		}
		if v.Kind == reader.Unknown {
			abstained = true
			continue
		}
		if v != e {
			return false, abstained
		}
	}
	return true, abstained
}

var table = []struct {
	src, from string
	want      map[string]string
}{
	{"BASIC=basic", "upstream", map[string]string{"BASIC": "basic"}},
	{"A=${B}", "spec B.1", map[string]string{"A": "${B}"}},
	{"A=\r\nB=1\rC=2", "spec B.2", map[string]string{"A": "", "B": "1", "C": "2"}},
	{"\ufeffA=1", "spec B.2 BOM", map[string]string{"A": "1"}},
	{"A=a\x00b", "spec B.2 NUL", map[string]string{"A": "a\x00b"}},
	{"A.b-c=1\n1A=2", "spec B.3 keys", map[string]string{"A.b-c": "1", "1A": "2"}},
	{"\u00c9=1", "spec B.3 keys", map[string]string{}},
	{"export\nA=1", "spec B.3 export", map[string]string{"A": "1"}},
	{"export=1", "spec B.3 export", map[string]string{"export": "1"}},
	{"A\n=b", "spec B.3 separator", map[string]string{"A": "b"}},
	{"A: b", "spec B.3 colon", map[string]string{"A": "b"}},
	{"A:b", "spec B.3 colon", map[string]string{}},
	{"A:\nB=c", "spec B.3 colon", map[string]string{"A": "B=c"}},
	{"A B=1\nA\tB=1\n=x", "spec B.3", map[string]string{}},
	{"__proto__=x", "spec B.3 __proto__", map[string]string{}},
	{"A=\n\"x\"", "spec B.3 quotes", map[string]string{"A": "x"}},
	{"A=foo#bar", "spec B.3 unquoted", map[string]string{"A": "foo"}},
	{"A=", "spec B.3 unquoted", map[string]string{"A": ""}},
	{`A="foo" bar`, "spec B.3 backtrack", map[string]string{"A": `"foo" bar`}},
	{`A='a'b'`, "spec B.3 backtrack", map[string]string{"A": `a'b`}},
	{"A=\"x\nB=2", "spec B.3 unterminated", map[string]string{"A": `"x`, "B": "2"}},
	{`A="a\"b"`, "spec B.3 escapes", map[string]string{"A": `a\"b`}},
	{`A="a\tb"`, "spec B.3 escapes", map[string]string{"A": `a\tb`}},
	{`A="x\\ny"`, "spec B.3 escapes", map[string]string{"A": "x\\\ny"}},
	{`A='\n'`, "spec B.3 escapes", map[string]string{"A": `\n`}},
	{`A='it\'s'`, "spec B.3 escapes", map[string]string{"A": `it\'s`}},
	{"DUP=one\nDUP=two", "upstream last wins", map[string]string{"DUP": "two"}},
	{"SERVER=localhost\rPASSWORD=password\rDB=tests\r", "upstream \\r", map[string]string{"SERVER": "localhost", "PASSWORD": "password", "DB": "tests"}},
	{"SERVER=localhost\r\nPASSWORD=password\r\nDB=tests\r\n", "upstream \\r\\n", map[string]string{"SERVER": "localhost", "PASSWORD": "password", "DB": "tests"}},
	{"    SPACED_KEY = parsed", "upstream", map[string]string{"SPACED_KEY": "parsed"}},
	{"export   EXPORT_IS_DECLARED_WITH_SOME_VALUE_AND_SPACING  =some_value", "upstream", map[string]string{"EXPORT_IS_DECLARED_WITH_SOME_VALUE_AND_SPACING": "some_value"}},
	{"INLINE_COMMENTS=inline comments # work #very #well", "upstream", map[string]string{"INLINE_COMMENTS": "inline comments"}},
	{"S='inline comments outside of #singlequotes' # work", "upstream", map[string]string{"S": "inline comments outside of #singlequotes"}},
	{"T=    some spaced out string", "upstream", map[string]string{"T": "some spaced out string"}},
	{`E="expand\nnew\nlines"`, "upstream", map[string]string{"E": "expand\nnew\nlines"}},
	{`D=dontexpand\nnewlines`, "upstream", map[string]string{"D": `dontexpand\nnewlines`}},
	{"M='THIS\nIS\nA\nMULTILINE\nSTRING'", "upstream multiline", map[string]string{"M": "THIS\nIS\nA\nMULTILINE\nSTRING"}},
	{"BUFFER=true", "upstream", map[string]string{"BUFFER": "true"}},
	{`A='a\' # b' c`, "real", map[string]string{"A": `a\`}},
	{"A=1\u2028B=2", "real: A is \"1\\u2028B=2\"", map[string]string{"A": unknown}},
	{"A=x#c\u2028B=2", "real", map[string]string{"A": "x", "B": "2"}},
	{"K='a'\u2028Z=1", "real", map[string]string{"K": "a", "Z": "1"}},
	{"export export=1", "real", map[string]string{"export": "1"}},
	{"export\nexport A=1", "real", map[string]string{"A": "1"}},
	{"A: \nB", "real", map[string]string{"A": ""}},
	{"export A\nB=1", "real", map[string]string{"B": "1"}},
	{`A='a\'b`, "real", map[string]string{"A": `'a\'b`}},
	{"A='a\\' x\nB=2", "real", map[string]string{"A": `'a\' x`, "B": "2"}},
	{"A=\"a\\\" #c\" d\n", "real", map[string]string{"A": `a\`}},
	{"K=\n'x\nB=1\n", "real", map[string]string{"K": "", "B": "1"}},
	{"K=  'x' y", "real", map[string]string{"K": "'x' y"}},
	{"A=\u00a0'x'\u00a0", "real", map[string]string{"A": "x"}},
	{`A="\\n"`, "real", map[string]string{"A": "\\\n"}},
	{"K=\u2028'a'", "real", map[string]string{"K": "a"}},
	{"K='a\u2028b'", "real", map[string]string{"K": "a\u2028b"}},
	{"K=`a\\`", "real", map[string]string{"K": `a\`}},
	{"A:\n\nB=c", "real", map[string]string{"A": "", "B": "c"}},
	{`K="a""`, "real", map[string]string{"K": `a"`}},
	{"K= \u2028 x", "real", map[string]string{"K": "x"}},
	{"A=\"x\ny\" z\nB=\"w\"\n", "real", map[string]string{"A": `"x`, "B": "w"}},
	{"\u2028A=1", "real", map[string]string{"A": "1"}},
	{"A=1\u2029#\u2028B=2", "real", map[string]string{"A": "1", "B": "2"}},
}

func TestTable(t *testing.T) {
	for _, c := range table {
		want := outcome(c.want)
		if got := run(c.src); !got.Equal(want) {
			t.Errorf("%q (%s): machine %+v, want %+v", c.src, c.from, got, want)
		}
		ref := Reference([]byte(c.src))
		if ok, _ := agree(want, ref); !ok {
			t.Errorf("%q (%s): reference %+v, want %+v", c.src, c.from, ref, want)
		}
	}
}

// The demo.env lines (corpus.FactLines), each alone, then demo.env, as in
// the real readings of family F (testdata/real/F-0000000-0000006.jsonl.gz).
func TestFacts(t *testing.T) {
	facts := map[string]map[string]string{
		"PASSWORD=p@ss#word$1\n":          {"PASSWORD": "p@ss"},
		"PRIVATE_KEY=\"line1\\nline2\"\n": {"PRIVATE_KEY": "line1\nline2"},
		"QUOTED=\"abc\"\n":                {"QUOTED": "abc"},
		"CMD=$(whoami)\n":                 {"CMD": "$(whoami)"},
		"NOTE=hello # comment\n":          {"NOTE": "hello"},
	}
	all := map[string]string{}
	for src, want := range facts {
		if got := run(src); !got.Equal(outcome(want)) {
			t.Errorf("%q: got %+v, want %v", src, got, want)
		}
		for k, v := range want {
			all[k] = v
		}
	}
	demo, err := os.ReadFile(filepath.Join("..", "..", "demo.env"))
	if err != nil {
		t.Fatal(err)
	}
	if got := run(string(demo)); !got.Equal(outcome(all)) {
		t.Errorf("demo.env: got %+v, want %v", got, all)
	}
}

// The upstream fixtures, with the assertions of test-parse.js and
// test-parse-multiline.js that the files cover, and the real key counts.
func TestUpstreamFixtures(t *testing.T) {
	for _, f := range []struct {
		file  string
		keys  int
		check map[string]string
	}{
		{"upstream.env", 40, map[string]string{
			"EMPTY_BACKTICKS": "", "SINGLE_QUOTES_SPACED": "    single quotes    ",
			"DOUBLE_QUOTES_WITH_NO_SPACE_BRACKET":       "{ port: $MONGOLAB_PORT}",
			"DOUBLE_AND_SINGLE_QUOTES_INSIDE_BACKTICKS": "double \"quotes\" and single 'quotes' work inside backticks",
			"DONT_EXPAND_SQUOTED":                       `dontexpand\nnewlines`,
			"INLINE_COMMENTS_BACKTICKS":                 "inline comments outside of #backticks",
			"INLINE_COMMENTS_SPACE":                     "inline comments start with a",
			"EQUAL_SIGNS":                               "equals==", "RETAIN_INNER_QUOTES": `{"foo": "bar"}`,
			"RETAIN_INNER_QUOTES_AS_BACKTICKS": `{"foo": "bar's"}`,
			"USERNAME":                         "therealnerdybeast@example.tld",
			"EXPORT_IS_DECLARED_WITH_SPACING":  "parsed",
		}},
		{"upstream-multiline.env", 20, map[string]string{
			"MULTI_DOUBLE_QUOTED": "THIS\nIS\nA\nMULTILINE\nSTRING",
			"MULTI_BACKTICKED":    "THIS\nIS\nA\n\"MULTILINE'S\"\nSTRING",
			"MULTI_PEM_DOUBLE_QUOTED": "-----BEGIN PUBLIC KEY-----\nMIIBIjANBgkqhkiG9w0BAQEFAAOCAQ8AMIIBCgKCAQEAnNl1tL3QjKp3DZWM0T3u\n" +
				"LgGJQwu9WqyzHKZ6WIA5T+7zPjO1L8l3S8k8YzBrfH4mqWOD1GBI8Yjq2L1ac3Y/\nbTdfHN8CmQr2iDJC0C6zY8YV93oZB3x0zC/LPbRYpF8f6OqX1lZj5vo2zJZy4fI/\n" +
				"kKcI5jHYc8VJq+KCuRZrvn+3V+KuL9tF9v8ZgjF2PZbU+LsCy5Yqg1M8f5Jp5f6V\nu4QuUoobAgMBAAE=\n-----END PUBLIC KEY-----",
		}},
	} {
		src, err := os.ReadFile(filepath.Join("testdata", f.file))
		if err != nil {
			t.Fatal(err)
		}
		got := reader.Run(Machine{}, src)
		if len(got.Vars) != f.keys {
			t.Errorf("%s: %d keys, want %d", f.file, len(got.Vars), f.keys)
		}
		vals := map[string]string{}
		for _, v := range got.Vars {
			vals[v.Key] = v.Val
		}
		for k, want := range f.check {
			if vals[k] != want {
				t.Errorf("%s: %s = %q, want %q", f.file, k, vals[k], want)
			}
		}
		if ref := Reference(src); !got.Equal(ref) {
			t.Errorf("%s: machine and reference differ", f.file)
		}
	}
}

// "K=<v>\nZ=end\n": the sentinel must survive, or be swallowed exactly as upstream does.
func TestSentinel(t *testing.T) {
	for v, want := range map[string]map[string]string{
		`'a`:      {"K": "'a", "Z": "end"},
		`"a\`:     {"K": `"a\`, "Z": "end"},
		`"`:       {"K": `"`, "Z": "end"},
		`''`:      {"K": "", "Z": "end"},
		"'a\n'":   {"K": "a\n", "Z": "end"}, // the quote spans two lines
		"\"\n":    {"K": `"`, "Z": "end"},
		"`a\\`":   {"K": `a\`, "Z": "end"}, // no unescaped close: backtracks to the escaped one
		"#":       {"K": "", "Z": "end"},
		"\\":      {"K": `\`, "Z": "end"},
		"\"a\"\"": {"K": `a"`, "Z": "end"},
		" ":       {"K": "", "Z": "end"},
		"\n":      {"K": "", "Z": "end"},
		"\r":      {"K": "", "Z": "end"},
		"a\rb":    {"K": "a", "Z": "end"},
		"'\nZ":    {"K": "'", "Z": "end"},
	} {
		src := "K=" + v + "\n" + corpus.Sentinel
		got := run(src)
		if ok, _ := agree(got, Reference([]byte(src))); !ok {
			t.Errorf("%q: machine %+v, reference %+v", src, got, Reference([]byte(src)))
		}
		if want != nil && !got.Equal(outcome(want)) {
			t.Errorf("%q: got %+v, want %v", src, got, want)
		}
	}
}

func TestEdgeBytes(t *testing.T) {
	for _, c := range []struct {
		src  string
		want map[string]string
	}{
		{"", map[string]string{}},
		{"A=1\r\nB='x\r\ny'\r\n", map[string]string{"A": "1", "B": "x\ny"}},   // CRLF inside quotes too
		{"\xef\xbb\xbfA=1\n", map[string]string{"A": "1"}},                    // BOM
		{"A=a\x00b\nB=\x00\n", map[string]string{"A": "a\x00b", "B": "\x00"}}, // NUL is kept
		{"A=\xff\xe2\x82b\xf0\x80\n", map[string]string{"A": "\ufffd\ufffdb\ufffd\ufffd"}},
		{"A=\xe2\x82", map[string]string{"A": "\ufffd"}}, // cut short by end of input
		{"\x80A=1\n\xc3\xa9=2\n", map[string]string{}},
	} {
		if got := run(c.src); !got.Equal(outcome(c.want)) {
			t.Errorf("%q: got %+v, want %v", c.src, got, c.want)
		}
	}
}

// Vectors from Node 24.19 Buffer.from(bytes).toString().
func TestDecodeWHATWG(t *testing.T) {
	for in, want := range map[string]string{
		"\xe2\x82A":         "\ufffdA",
		"\xf0\x80A":         "\ufffd\ufffdA",
		"\xed\xa0\x80":      "\ufffd\ufffd\ufffd",
		"\xe0\x80":          "\ufffd\ufffd",
		"\xf4\x90\x80\x80":  "\ufffd\ufffd\ufffd\ufffd",
		"\xc0\xaf":          "\ufffd\ufffd",
		"\xf0\x9f\x98":      "\ufffd",
		"\xff\xfe":          "\ufffd\ufffd",
		"\xf0\x9f\x98\x80x": "\U0001F600x",
	} {
		if got := decodeJS([]byte(in)); got != want {
			t.Errorf("%q: got %q, want %q", in, got, want)
		}
	}
}

// randomCases are seeded files over the constructs where the regex and a naive
// stepper part ways: escaped quotes, quotes across lines, ':' separators, export,
// JS-only whitespace, invalid UTF-8 and CRLF.
func randomCases(n int) [][]byte {
	toks := []string{"K", "Z", "=", ":", " ", "\t", "\n", "\r", "\r\n", "#", "'", "\"", "`", `\`, `\'`, `\"`, "a", "n", "r",
		"export ", "$", "\u00a0", "\u2028", "\u2029", "\ufeff", "\u0085", "\u3000", "\x00", "\xff", "\xe2\x82", "=end\n"}
	r := rand.New(rand.NewPCG(0x6e706d, 1))
	var out [][]byte
	for i := 0; i < n; i++ {
		var b strings.Builder
		if r.IntN(2) == 0 {
			b.WriteString("K=")
		}
		for k := 1 + r.IntN(24); k > 0; k-- {
			b.WriteString(toks[r.IntN(len(toks))])
		}
		b.WriteString("\n" + corpus.Sentinel)
		out = append(out, []byte(b.String()))
	}
	return out
}

// The machine and the regex transcription agree on every value of length 0 to 4
// over corpus.AlphaA (family A shape) and on seeded random files; the machine may
// only abstain (Unknown) where it says so.
func TestDifferential(t *testing.T) {
	var cases [][]byte
	for i := 0; i < 1+20+400+8000+160000; i++ {
		cases = append(cases, []byte("K="+corpus.ValueA(i)+"\n"+corpus.Sentinel))
	}
	cases = append(cases, randomCases(600)...)
	bad, abst := 0, 0
	for _, c := range cases {
		ok, a := agree(reader.Run(Machine{}, c), Reference(c))
		if a {
			abst++
		}
		if !ok {
			if bad++; bad <= 5 {
				t.Errorf("%q: machine %+v, reference %+v", c, reader.Run(Machine{}, c), Reference(c))
			}
		}
	}
	t.Logf("%d cases, %d mismatches, %d with an Unknown key", len(cases), bad, abst)
}

func TestStatesAreComparable(t *testing.T) {
	seen := map[reader.State]bool{}
	m := Machine{}
	for _, src := range []string{"export K='a\\'b\n", "K: \"x\ny\" #c\n", "K=a  \xe2\x82", "A\n=b\r\n"} {
		st := m.Start()
		for i := 0; i < len(src); i++ {
			st, _ = m.Step(st, src[i], nil)
			seen[st] = true
		}
	}
	if len(seen) < 10 {
		t.Fatalf("only %d distinct states", len(seen))
	}
}

func TestCanon(t *testing.T) {
	m := Machine{}
	feed := func(src string) reader.State {
		st := m.Start()
		for i := 0; i < len(src); i++ {
			st, _ = m.Step(st, src[i], nil)
		}
		return st
	}
	// Trailing whitespace is capped at room+1, and both spellings still read the same.
	long, short := feed("K=a"+strings.Repeat(" ", 50)), feed("K=a"+strings.Repeat(" ", 3))
	if c := m.Canon(long, 2); c != m.Canon(short, 2) || len(c.(state).ws.s) != 3 {
		t.Fatalf("whitespace not capped at room+1: %+v", c)
	}
	// A quote-first value longer than 2*room+5 bytes is cut and still reads too long.
	// (`"a" \` fails the quoted alternative, so the value is unquoted but starts with a quote.)
	q := m.Canon(feed(`K="a" `+strings.Repeat(`\n`, 40)), 3).(state)
	if q.mode != mUnquoted || len(q.raw.s) != 12 {
		t.Fatalf("quote-first buffer is %d bytes, want 12", len(q.raw.s))
	}
	if v := reader.Run(m, []byte("K="+q.raw.s)); len(v.Vars[0].Val) <= 3 {
		t.Fatalf("capped value fits in room: %q", v.Vars[0].Val)
	}
	// An open quote keeps room+1 plain characters; two spellings that differ
	// only beyond them meet, and both still read too long.
	if a, b := m.Canon(feed("K='abcdef"), 2), m.Canon(feed("K='abcxyz"), 2); a != b || a.(state).raw.s != "abc" {
		t.Fatalf("open quote not capped: %+v %+v", a, b)
	}
	// Not cut: a '\\' (an escaped quote may end it early), a space or line end
	// in the kept part, "KEY=\n" before the quote, or the key __proto__.
	for _, src := range []string{`K='a\bcdef`, "K='a bcdef", "K='a\nbcdef", "K=\n'abcdef", "__proto__='abcdef"} {
		if s := feed(src); m.Canon(s, 2).(state).raw != s.(state).raw.plain() {
			t.Errorf("%q: open quote cut", src)
		}
	}
	// After the closing quote, the blanks keep room+1 characters.
	if c := m.Canon(feed("K='a'"+strings.Repeat("\u3000", 9)), 2).(state); c.raw.s != "a'"+strings.Repeat("\u3000", 3) {
		t.Fatalf("blanks after the closing quote: %q", c.raw.s)
	}
}

// OpByte is emitted as soon as a byte is certain; undecided bytes wait in the state.
func TestStreaming(t *testing.T) {
	m := Machine{}
	st := m.Start()
	var evs []reader.Event
	for _, b := range []byte("K=ab ") {
		st, evs = m.Step(st, b, evs[:0])
	}
	if len(evs) != 0 { // the space may still be trimmed
		t.Fatalf("space emitted early: %+v", evs)
	}
	st, evs = m.Step(st, 'c', evs[:0])
	if evs = modeltest.Expand(evs); len(evs) != 2 || evs[0].B != ' ' || evs[1].B != 'c' {
		t.Fatalf("pending space not flushed: %+v", evs)
	}
}

func TestEveryRuleIsDocumented(t *testing.T) {
	srcs := []string{"K=a\n", "K='a'\n", `K='a\' # b' c`, `K="\n"`, "K=\n", "__proto__=1\n", "K=a\u2028b\n",
		"export K=a #c\n", "K=`a`\n"}
	for _, f := range randomCases(200) {
		srcs = append(srcs, string(f))
	}
	used := map[reader.RuleID]bool{}
	for _, s := range srcs {
		_, evs := reader.Trace(Machine{}, []byte(s))
		for _, e := range evs {
			r, ok := reader.RuleFor(e.Rule)
			if !ok || r.Text == "" || !strings.HasPrefix(r.Source, "https://github.com/motdotla/dotenv/blob/v18.0.10/") {
				t.Fatalf("event %+v has an undocumented rule", e)
			}
			used[e.Rule] = true
		}
	}
	if len(used) != 13 {
		t.Errorf("%d of 13 rules fired: %v", len(used), used)
	}
}

func TestRegistered(t *testing.T) {
	if m, ok := reader.Get(Name); !ok || m.Name() != "npm-dotenv" {
		t.Fatal("npm-dotenv is not registered")
	}
}
