// Tests for the python-dotenv 1.2.4 model. Cases come from upstream
// tests/test_parser.py (test_parse_stream) and tests/test_main.py
// (test_dotenv_values_string_io) at v1.2.4, from the parser itself,
// src/dotenv/parser.py and main.py, whose lines rules.go links per rule, from
// the demo.env lines (family F), and from the real-program known answers in
// oracle/kat/python-dotenv.jsonl.
package pydotenv

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"sort"
	"strings"
	"testing"

	"github.com/Nikhils-G/rashomon/reader"
)

var m = Machine{}

func v(k, val string) reader.Var { return reader.Var{Key: k, Kind: reader.Value, Val: val} }
func n(k string) reader.Var      { return reader.Var{Key: k, Kind: reader.NoValue} }
func e(k string) reader.Var      { return reader.Var{Key: k, Kind: reader.Env} }
func u(k string) reader.Var      { return reader.Var{Key: k, Kind: reader.Unknown} }

func ok(vs ...reader.Var) reader.Outcome {
	reader.SortVars(vs)
	if vs == nil {
		vs = []reader.Var{}
	}
	return reader.Outcome{OK: true, Vars: vs}
}

var refused = reader.Outcome{OK: false}

func check(t *testing.T, name, src string, want reader.Outcome) {
	t.Helper()
	got, trace := reader.Trace(m, []byte(src))
	if !got.Equal(want) {
		t.Errorf("%s: %q\n got %+v\nwant %+v", name, src, got, want)
	}
	for _, ev := range trace {
		if _, found := reader.RuleFor(ev.Rule); !found {
			t.Errorf("%s: event %+v has an undocumented rule", name, ev)
		}
	}
}

func TestCases(t *testing.T) {
	cases := []struct {
		name, src string
		want      reader.Outcome
	}{
		// upstream tests/test_parser.py test_parse_stream
		{"tp-empty", "", ok()},
		{"tp-simple", "a=b", ok(v("a", "b"))},
		{"tp-sq-key", "'a'=b", ok(v("a", "b"))},
		{"tp-bracket-key", "[=b", ok(v("[", "b"))},
		{"tp-spaces", " a = b ", ok(v("a", "b"))},
		{"tp-export", "export a=b", ok(v("a", "b"))},
		{"tp-export-sq", " export 'a'=b", ok(v("a", "b"))},
		{"tp-comment-line", "# a=b", ok()},
		{"tp-hash-no-space", "a=b#c", ok(v("a", "b#c"))},
		{"tp-hash-space", "a=b #c", ok(v("a", "b"))},
		{"tp-hash-tab", "a=b\t#c", ok(v("a", "b"))},
		{"tp-inner-space", "a=b c", ok(v("a", "b c"))},
		{"tp-inner-tab", "a=b\tc", ok(v("a", "b\tc"))},
		{"tp-inner-nbsp", "a=b\u00a0 c", ok(v("a", "b\u00a0 c"))},
		{"tp-trailing", "a=b c ", ok(v("a", "b c"))},
		{"tp-sq-trailing", "a='b c '", ok(v("a", "b c "))},
		{"tp-dq-trailing", "a=\"b c \"", ok(v("a", "b c "))},
		{"tp-export-export", "export export_a=1", ok(v("export_a", "1"))},
		{"tp-export-port", "export port=8000", ok(v("port", "8000"))},
		{"tp-dq-multiline", "a=\"b\nc\"", ok(v("a", "b\nc"))},
		{"tp-sq-multiline", "a='b\nc'", ok(v("a", "b\nc"))},
		{"tp-dq-escape-n", `a="b\nc"`, ok(v("a", "b\nc"))},
		{"tp-sq-escape-n", `a='b\nc'`, ok(v("a", `b\nc`))},
		{"tp-dq-escaped-quote", `a="b\"c"`, ok(v("a", `b"c`))},
		{"tp-sq-escaped-quote", `a='b\'c'`, ok(v("a", "b'c"))},
		{"tp-sq-backslash", "a='b\\\\'\nc='d'", ok(v("a", `b\`), v("c", "d"))},
		{"tp-utf8", "a=à", ok(v("a", "à"))},
		{"tp-dq-utf8", "a=\"à\"", ok(v("a", "à"))},
		{"tp-no-value", "no_value_var", ok(n("no_value_var"))},
		{"tp-colon-space", "a: b", ok()},
		{"tp-eq-space-hash", "a= #b", ok(v("a", ""))},
		{"tp-eq-2space-hash", "a=  # b", ok(v("a", ""))},
		{"tp-eq-hash", "a=#b", ok(v("a", "#b"))},
		{"tp-eq-hash-comment", "a=# # comment", ok(v("a", "#"))},
		{"tp-two-lines", "a=b\nc=d", ok(v("a", "b"), v("c", "d"))},
		{"tp-cr", "a=b\rc=d", ok(v("a", "b"), v("c", "d"))},
		{"tp-crlf", "a=b\r\nc=d", ok(v("a", "b"), v("c", "d"))},
		{"tp-blank-lines", "\n\n", ok()},
		{"tp-blank-between", "a=b\n\nc=d", ok(v("a", "b"), v("c", "d"))},
		{"tp-unterminated-dq", "a=\"\nb=c", ok(v("b", "c"))},
		{"tp-bom", "\ufeffa=b", ok(v("a", "b"))},
		{"tp-ugly-key", "uglyKey[%$=\"S3cr3t_P4ssw#rD\" #\na=b", ok(v("uglyKey[%$", "S3cr3t_P4ssw#rD"), v("a", "b"))},
		{"tp-lines", "# comment\na=\"b\nc\"\nd=e\n", ok(v("a", "b\nc"), v("d", "e"))},

		// upstream tests/test_main.py test_dotenv_values_string_io (env0 here)
		{"tm-dollar", "a=$b", ok(v("a", "$b"))},
		{"tm-brace-unset", "a=${b}", ok(e("a"))},
		{"tm-default", "a=${b:-d}", ok(e("a"))},
		{"tm-earlier", "b=c\na=${b}", ok(v("a", "c"), v("b", "c"))},
		{"tm-earlier-default", "b=c\na=${b:-d}", ok(v("a", "c"), v("b", "c"))},
		{"tm-earlier-dq", "b=c\na=\"${b}\"", ok(v("a", "c"), v("b", "c"))},
		{"tm-earlier-sq", "b=c\na='${b}'", ok(v("a", "c"), v("b", "c"))},
		{"tm-earlier-mid", "b=c\na=x${b}y", ok(v("a", "xcy"), v("b", "c"))},
		{"tm-self", "a=${a}", ok(e("a"))},
		{"tm-dup-ref", "a=b\na=c\nd=${a}", ok(v("a", "c"), v("d", "c"))},

		// parser.py (rules.go) and the reasons in oracle/kat/python-dotenv.jsonl
		{"export-alone", "export\n", ok(n("export"))},
		{"export-space-alone", "export \nZ=end\n", ok(v("Z", "end"))},
		{"export-eq", "export =1\nZ=end\n", ok(v("Z", "end"))},
		{"export-hash", "export #x\nZ=end\n", ok(v("Z", "end"))},
		{"colon-no-space", "A:b\n", ok(n("A:b"))},
		{"bare-comment", "A # c\n", ok(n("A"))},
		{"bare-hash", "A#c\n", ok(n("A"))},
		{"dq-key", "\"my key\"=v\nZ=end\n", ok(v("Z", "end"))},
		{"text-after-quote", "A=\"foo\" bar\nZ=end\n", ok(v("Z", "end"))},
		{"quote-comment", "A=\"x\"#c\n", ok(v("A", "x"))},
		{"unterminated-swallow", "A=\"x\nB=2\nC=\"z\"\nZ=end\n", ok(v("Z", "end"))},
		{"escaped-close", "A=\"a\\\"\nZ=end\n", ok(v("Z", "end"))},
		{"empty-eq-eol", "A=\n", ok(v("A", ""))},
		{"eq-key", "=x\nZ=end\n", ok(v("Z", "end"))},
		{"empty-sq-key", "''=x\nZ=end\n", ok(v("Z", "end"))},
		{"dq-hex", `A="\x41"`, ok(v("A", `\x41`))},
		{"dq-all-escapes", `A="\a\b\f\n\r\t\v\\\'\"\$"`, ok(v("A", "\a\b\f\n\r\t\v\\'\"\\$"))},
		{"backtick", "A=`x`", ok(v("A", "`x`"))},
		{"nul", "A=a\x00b\n", ok(v("A", "a\x00b"))},
		{"nul-key", "a\x00=1\n", ok(v("a\x00", "1"))},
		{"no-nesting", "A=${B:-${C}}\n", ok(e("A"))},
		{"no-nesting-nonident", "A=${-:-${C}}\n", ok(v("A", "${C}"))},
		{"dash-name", "A=${K-x}\n", ok(v("A", ""))},
		{"colon-x-literal", "A=${K:x}\n", ok(v("A", "${K:x}"))},
		{"colon-then-ref", "B=1\nA=${K:${B}\n", ok(v("A", "${K:1"), v("B", "1"))},
		{"unclosed-literal", "B=1\nA=${a${B\n", ok(v("A", "${a${B"), v("B", "1"))},
		{"name-with-dollar", "A=${a${B}\n", ok(v("A", ""))},
		{"empty-name", "A=${}\n", ok(v("A", ""))},
		{"bare-key-ref", "A\nB=${A:-d}\n", ok(n("A"), v("B", ""))},
		{"lc-all", "A=${LC_ALL}\n", ok(e("A"))},
		{"default-v1-equal", "A=${x:-v1_x}\n", ok(v("A", "v1_x"))},
		{"forward-ref", "A=${B}\nB=1\n", ok(e("A"), v("B", "1"))},
		{"env-chain", "A=${HOME}\nB=${A}\n", ok(e("A"), e("B"))},
		{"comment-in-unquoted-ref", "A=${a #b}\n", ok(v("A", "${a"))},
		{"unicode-space-key-end", "A\u3000=1\n", ok(v("A", "1"))},
		{"unicode-space-rstrip", "A=x\u2028\n", ok(v("A", "x"))},
		{"fs-is-space", "A=x\x1c#c\n", ok(v("A", "x"))},
		{"feff-midfile", "A=1\n\ufeffB=2\n", ok(v("A", "1"), v("\ufeffB", "2"))},
		{"sq-key-multiline", "'a\nb'=1\nZ=end\n", ok(v("a\nb", "1"), v("Z", "end"))},
		{"sq-key-unterminated", "'a\nZ=end\n", ok(v("Z", "end"))},
		{"nested-fallback", "K=\"\n'a\nZ=end\n", ok(v("Z", "end"))},
		{"dup-error-keeps-first", "A=1\nA=\"x\" y\n", ok(v("A", "1"))},
		{"dup-last-wins", "A=1\nB=2\nA=3\n", ok(v("A", "3"), v("B", "2"))},

		// decoding
		{"crlf-in-quotes", "A=\"l1\r\nl2\"\r\n", ok(v("A", "l1\nl2"))},
		{"lone-cr-quotes", "A=\"l1\rl2\"", ok(v("A", "l1\nl2"))},
		{"bom-only", "\ufeff", ok()},
		{"invalid-utf8", "A=\xff\n", refused},
		{"invalid-utf8-late", "A=1\nB=\xc3\n", refused},
		{"truncated-utf8-eof", "A=\xe2\x80", refused},
		{"surrogate", "A=\xed\xa0\x80\n", refused},
		{"overlong", "A=\xc0\xaf\n", refused},
	}
	for _, c := range cases {
		check(t, c.name, c.src, c.want)
	}
	if len(cases) < 30 {
		t.Fatal("too few cases")
	}
}

// The five demo.env lines (corpus.FactLines), each alone and the whole demo.env,
// as in the real readings of family F (testdata/real/F-0000000-0000006.jsonl.gz).
func TestFacts(t *testing.T) {
	facts := []struct {
		line string
		want reader.Var
	}{
		{"PASSWORD=p@ss#word$1", v("PASSWORD", "p@ss#word$1")},
		{`PRIVATE_KEY="line1\nline2"`, v("PRIVATE_KEY", "line1\nline2")},
		{`QUOTED="abc"`, v("QUOTED", "abc")},
		{"CMD=$(whoami)", v("CMD", "$(whoami)")},
		{"NOTE=hello # comment", v("NOTE", "hello")},
	}
	var all []reader.Var
	for _, f := range facts {
		check(t, "fact", f.line+"\n", ok(f.want))
		check(t, "fact+sentinel", f.line+"\nZ=end\n", ok(f.want, v("Z", "end")))
		all = append(all, f.want)
	}
	demo, err := os.ReadFile("../../demo.env")
	if err != nil {
		t.Fatal(err)
	}
	check(t, "demo.env", string(demo), ok(all...))
}

// Tricky values in the generated shape K=<v>\nZ=end\n.
func TestSentinelShape(t *testing.T) {
	cases := map[string]reader.Outcome{
		`"`:        ok(v("Z", "end")),
		`'`:        ok(v("Z", "end")),
		`"a\`:      ok(v("Z", "end")),
		`"\n"`:     ok(v("K", "\n"), v("Z", "end")),
		`\`:        ok(v("K", `\`), v("Z", "end")),
		"a\r":      ok(v("K", "a"), v("Z", "end")),
		"\"\r\"":   ok(v("K", "\n"), v("Z", "end")),
		"\"\n":     ok(v("Z", "end")),
		"\"\nZ\"":  ok(v("K", "\nZ"), v("Z", "end")),
		"'\n'x":    ok(v("Z", "end")),
		" #":       ok(v("K", ""), v("Z", "end")),
		"a #b":     ok(v("K", "a"), v("Z", "end")),
		"${Z}":     ok(e("K"), v("Z", "end")),
		"${a:-}":   ok(e("K"), v("Z", "end")),
		"$":        ok(v("K", "$"), v("Z", "end")),
		"${":       ok(v("K", "${"), v("Z", "end")),
		"\"${K}\"": ok(e("K"), v("Z", "end")),
		"\t \t":    ok(v("K", ""), v("Z", "end")),
		"'a'#":     ok(v("K", "a"), v("Z", "end")),
		"'a' b":    ok(v("Z", "end")),
		"\"\n'\n":  ok(v("Z", "end")),
	}
	for val, want := range cases {
		check(t, "sentinel", "K="+val+"\nZ=end\n", want)
	}
}

// Fallbacks nest two levels; a quote that closes voids the deeper ones.
func TestFallbacks(t *testing.T) {
	check(t, "two-open", "A=\"\nB='\nE=1\n", ok(v("E", "1")))
	check(t, "inner-close", "A=\"\nB='\nx'\nC=1\n", ok(v("B", "\nx"), v("C", "1")))
	check(t, "outer-close", "A=\"\nB='\n\"\nC=1\n", ok(v("A", "\nB='\n"), v("C", "1")))
	check(t, "sq-key-in-dq", "A=\"\n'k\nZ=1\n", ok(v("Z", "1")))
	check(t, "earlier-kept", "X=1\nA=\"\nB=${X}\n", ok(v("X", "1"), v("B", "1")))
	// a multi-line key's quote closed; the value's own quote still forks (rt-sqkey-ml-* known answers)
	check(t, "sq-key-then-open-value", "'a\nb'=\"x\nZ=1\n", ok(v("Z", "1")))
	check(t, "sq-key-then-open-value-nested", "K=\"\n'a\nb'='x\nZ=1\n", ok(v("Z", "1")))
}

func TestStatesComparable(t *testing.T) {
	seen := map[reader.State]int{}
	for _, src := range []string{"A=\"x\ny\"\n", "A=${b:-c}\n", "'k\n'=v #c\n", "A=1\nA=1\n"} {
		st := m.Start()
		var out []reader.Event
		for i := 0; i < len(src); i++ {
			st, out = m.Step(st, src[i], out[:0])
			seen[st]++
		}
	}
	// the end of "A=1\n" twice: same table, same mode, so the same state.
	s1, s2 := m.Start(), m.Start()
	for _, b := range []byte("A=1\nB=") {
		s1, _ = m.Step(s1, b, nil)
	}
	for _, b := range []byte("A=1\nB=") {
		s2, _ = m.Step(s2, b, nil)
	}
	seen[s1]++
	if seen[s2] != 1 || len(seen) < 10 {
		t.Errorf("states do not behave as map keys: %d, %d", seen[s2], len(seen))
	}
}

func TestCanon(t *testing.T) {
	st := m.Start()
	for _, b := range []byte("K=a     ") {
		st, _ = m.Step(st, b, nil)
	}
	c := m.Canon(st, 2).(State)
	if got := c.th[0].ws.s; got != "   " {
		t.Errorf("Canon(room=2) ws = %q, want 3 blanks", got)
	}
	// a capped run that is then dropped reads the same
	a, b := m.Start(), m.Canon(st, 2)
	for _, x := range []byte("K=a     ") {
		a, _ = m.Step(a, x, nil)
	}
	var ea, eb []reader.Event
	a, ea = m.Step(a, '\n', nil)
	b, eb = m.Step(b, '\n', nil)
	if len(ea) != len(eb) {
		t.Errorf("capped blanks changed the reading: %v vs %v", ea, eb)
	}
	// Canon drops whole-value copies; a later ${K} then abstains
	st = m.Start()
	for _, x := range []byte("K=abc") {
		st, _ = m.Step(st, x, nil)
	}
	st = m.Canon(st, 10)
	var out, evs []reader.Event
	for _, x := range []byte("\nB=${K}\n") {
		st, evs = m.Step(st, x, nil)
		out = append(out, evs...)
	}
	last := out[len(out)-2]
	if last.Op != reader.OpCommit || last.Kind != reader.Unknown {
		t.Errorf("ref to a lost value: %+v", out)
	}
}

// oracle/kat/python-dotenv.jsonl holds real-program readings (one env each).
// Value and NoValue keys must match byte for byte; Env and Unknown keys are listed.
func TestKAT(t *testing.T) {
	raw, err := os.ReadFile("../../oracle/kat/python-dotenv.jsonl")
	if err != nil {
		t.Skip("no KAT file:", err)
	}
	wantEnv := map[string]bool{"interp-env0-unset": true, "interp-env1": true, "single-quote-interp": true,
		"default-env0": true, "default-env1": true, "default-empty-present": true, "self-ref-env": true,
		"no-nesting": true, "backslash-dollar": true, "forward-ref": true,
		"rt-name-1024-env-e0": true, "rt-name-1024-env-e1": true}
	wantUnknown, gotUnknown := map[string]bool{}, map[string]bool{} // no known answer reads a key as Unknown today
	var gotEnv []string
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		var k struct {
			Name string
			File string
			Want struct {
				OK   bool
				Vars map[string]*string
			}
		}
		if err := json.Unmarshal([]byte(line), &k); err != nil {
			t.Fatal(err)
		}
		file, _ := base64.StdEncoding.DecodeString(k.File)
		got := reader.Run(m, file)
		if got.OK != k.Want.OK || len(got.Vars) != len(k.Want.Vars) {
			t.Errorf("%s: got %+v want %+v", k.Name, got, k.Want)
			continue
		}
		for _, gv := range got.Vars {
			w, found := k.Want.Vars[base64.StdEncoding.EncodeToString([]byte(gv.Key))]
			switch {
			case !found:
				t.Errorf("%s: extra key %q", k.Name, gv.Key)
			case gv.Kind == reader.Env:
				gotEnv = append(gotEnv, k.Name)
			case gv.Kind == reader.Unknown && !wantUnknown[k.Name]:
				t.Errorf("%s: key %q reads as Unknown", k.Name, gv.Key)
			case gv.Kind == reader.Unknown:
				gotUnknown[k.Name] = true
			case gv.Kind == reader.NoValue && w != nil, gv.Kind == reader.Value && (w == nil || b64(gv.Val) != *w):
				t.Errorf("%s: key %q got %+v want %v", k.Name, gv.Key, gv, w)
			}
		}
	}
	sort.Strings(gotEnv)
	for _, name := range gotEnv {
		if !wantEnv[name] {
			t.Errorf("%s: unexpected Env", name)
		}
		delete(wantEnv, name)
	}
	if len(wantEnv) > 0 {
		t.Errorf("expected Env, got Value: %v", wantEnv)
	}
	for name := range wantUnknown {
		if !gotUnknown[name] {
			t.Errorf("%s: expected an Unknown key, got none", name)
		}
	}
}

func b64(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }
