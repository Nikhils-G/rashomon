// Tests for the bash model. Expected outcomes come from the hand-written
// oracle/kat/bash.jsonl cases (checked against the real bash by
// oracle/harness/bash), the five demo.env facts (its fact-* cases), the real
// records in testdata/real (A up to length 3), and sandboxed bash 5.2.21 runs
// made the way docs/PROTOCOL.md describes (every command unavailable).
package bash

import (
	"os"
	"strings"
	"testing"

	"github.com/Nikhils-G/rashomon/corpus"
	"github.com/Nikhils-G/rashomon/reader"
)

// out builds an Outcome from triples key, kind letter, value.
func out(exec bool, kv ...string) reader.Outcome {
	o := reader.Outcome{OK: true, Exec: exec, Vars: []reader.Var{}}
	for i := 0; i < len(kv); i += 3 {
		k, _ := reader.KindFromLetter(kv[i+1][0])
		o.Vars = append(o.Vars, reader.Var{Key: kv[i], Kind: k, Val: kv[i+2]})
	}
	reader.SortVars(o.Vars)
	return o
}

var refused = reader.Outcome{OK: false, Vars: []reader.Var{}}

// lost marks an outcome as a file-level abstention (the model emitted OpUnknown).
func lost(o reader.Outcome) reader.Outcome { o.Unknown = true; return o }

func same(a, b reader.Outcome) bool {
	return a.OK == b.OK && a.Exec == b.Exec && a.Unknown == b.Unknown && (len(a.Vars) == 0 && len(b.Vars) == 0 || a.Equal(b))
}

var cases = []struct {
	name, src string
	want      reader.Outcome
}{
	// line endings
	{"cr stays", "A=x\r\n", out(false, "A", "v", "x\r")},
	{"cr after quote", "A=\"y\"\r\n", out(false, "A", "v", "y\r")},
	{"cr-only line is a command", "\r\n", out(true)},
	{"cr-only file is one line", "A=1\rB=2\r", out(false, "A", "v", "1\rB=2\r")},
	{"bom makes a command", "\xEF\xBB\xBFA=1\nB=2\n", out(true, "B", "v", "2")},
	// blank lines and comments
	{"hash mid word", "B=v#x\n", out(false, "B", "v", "v#x")},
	{"hash after blank", "C=v #c\n", out(false, "C", "v", "v")},
	{"comment after quotes", "A=\"x y\" # c\n", out(false, "A", "v", "x y")},
	{"comment never continues", "# c \\\nA=1\n", out(false, "A", "v", "1")},
	// when a word is an assignment
	{"digit name", "1A=x\n", out(true)},
	{"dash name", "A-B=1\n", out(true)},
	{"spaces around =", "A = 1\n", out(true)},
	{"second word is the command", "A=hello world\n", out(true)},
	{"prefix assignments dropped", "A=1 B=2 c\n", out(true)},
	{"two assignments", "A=1 B=2\n", out(false, "A", "v", "1", "B", "v", "2")},
	{"semicolon", "A=x;B=y\n", out(false, "A", "v", "x", "B", "v", "y")},
	{"export is a builtin", "export A=1\n", out(false, "A", "v", "1")},
	// value forms
	{"backslash outside quotes", "B=\\n\\a\\$x\n", out(false, "B", "v", "na$x")},
	{"continuation", "A=a\\\nb\n", out(false, "A", "v", "ab")},
	{"single quotes keep all", "C='s\\\nt'\n", out(false, "C", "v", "s\\\nt")},
	{"embedded single quote", "A='it'\\''s'\n", out(false, "A", "v", "it's")},
	{"double quote escapes", "A=\"\\n\\$\\`\\\"\\\\\\a\"\n", out(false, "A", "v", "\\n$`\"\\\\a")},
	{"dq continuation", "A=\"p\\\nq\"\n", out(false, "A", "v", "pq")},
	{"ansi-c", "A=$'a\\nb'\n", out(false, "A", "v", "a\nb")},
	{"ansi-c unknown escape kept", "A=$'\\q'\n", out(false, "A", "v", "\\q")},
	{"ansi-c hex is outside", "A=$'\\x41'\n", out(false, "A", "u", "")},
	{"parts join", "A=\"x\"\"y\"'z'w\n", out(false, "A", "v", "xyzw")},
	{"empties", "B=''\nC=\nA=\n", out(false, "A", "v", "", "B", "v", "", "C", "v", "")},
	{"trailing tab", "A=1\t\n", out(false, "A", "v", "1")},
	{"inner spaces kept", "D=\"  sp  \"\n", out(false, "D", "v", "  sp  ")},
	{"multi-line dq", "B=\"multi\nline\"\n", out(false, "B", "v", "multi\nline")},
	{"unterminated quote stops", "A=1\nB=\"x\nC=2\n", out(false, "A", "v", "1")},
	// expansion
	{"param", "A=$X\n", out(false, "A", "e", "")},
	{"braced param", "A=${X}y\n", out(false, "A", "e", "")},
	{"positional", "A=$1\n", out(false, "A", "e", "")},
	{"tilde", "K=~\nZ=end\n", out(false, "K", "e", "", "Z", "v", "end")},
	{"tilde no user", "K=~a\nZ=end\n", out(false, "K", "v", "~a", "Z", "v", "end")},
	{"tilde quoted", "K=~\\a\n", out(false, "K", "v", "~a")},
	{"tilde root is /root", "K=~root\n", out(false, "K", "v", "/root")},
	{"tilde other user is outside", "K=~bin\n", out(false, "K", "u", "")},
	{"not tilde after =", "K=a=~\n", out(false, "K", "v", "a=~")},
	{"cmdsubst runs", "A=$(b)\n", out(true, "A", "v", "")},
	{"empty backquotes", "K=``\nZ=end\n", out(false, "K", "v", "", "Z", "v", "end")},
	{"backquote command", "K=`a`\nZ=end\n", out(true, "K", "v", "", "Z", "v", "end")},
	{"backquote syntax error is the subshell's", "K=`;`\nZ=end\n", out(false, "K", "v", "", "Z", "v", "end")},
	{"comsub syntax error exits bash", "K=$(}\nZ=end\n", refused},
	{"bad substitution", "K=${}\nZ=end\n", out(false, "Z", "v", "end")},
	{"continuation in name joins words", "K=$a\\\nZ=end\n", out(false, "K", "u", "")},
	{"dollar then continuation", "K=$\\\nZ=end\n", out(false, "K", "e", "")},
	{"vanishing command word", "K= $a\nZ=end\n", out(true, "K", "e", "", "Z", "v", "end")},
	// syntax errors (real records, A up to length 3)
	{"double semicolon", "K=a;;\nZ=end\n", out(false)},
	{"close paren", "K=)\nZ=end\n", out(false)},
	{"open array at eof", "K=(\nZ=end\n", out(false)},
	// arrays and ${NAME?w}: sandboxed bash 5.2.21 runs of 19 Dec (task m-envrefuse)
	{"array leaves the environment", "K=(a)\nZ=end\n", out(false, "Z", "v", "end")},
	{"empty array", "K=()\nZ=end\n", out(false, "Z", "v", "end")},
	{"array of quotes, comment, newline", "K=('a' \"b\" $a #c\nd)\nZ=end\n", out(false, "Z", "v", "end")},
	{"array element runs a command", "K=(`a`)\nZ=end\n", out(true, "Z", "v", "end")},
	{"bad substitution in array drops the line", "K=(${}) A=1\nZ=end\n", out(false, "Z", "v", "end")},
	{"array then scalar stays an array", "K=(a)\nK=1\nZ=end\n", out(false, "Z", "v", "end")},
	{"scalar then array in one command", "K=1 K=(a)\nZ=end\n", out(false, "Z", "v", "end")},
	{"array before a command", "K=(a) b\nZ=end\n", out(true, "Z", "v", "end")},
	{"close paren after array", "K=(a))\nZ=end\n", out(false)},
	{"array then word byte abstains", "K=(a)b\nZ=end\n", lost(out(false, "K", "u", "", "Z", "u", ""))},
	{"array over an exported key abstains", "K=1\nK=(a)\nZ=end\n", out(false, "K", "u", "", "Z", "v", "end")},
	{"expanding an array abstains", "K=(a)\nA=$K\nZ=end\n", out(false, "A", "u", "", "Z", "v", "end")},
	{"expanding an earlier key", "A=1\nB=${A}\n", out(false, "A", "v", "1", "B", "v", "1")},
	{"tilde after the file sets HOME", "HOME=/x\nA=~/y\n", out(false, "A", "v", "/x/y", "HOME", "v", "/x")},
	// m-bash2: real records (A up to length 4, D) and sandbox probes of 19 Dec
	{"array error skips the physical line", "K=((a\\\nZ=end\n", out(false, "Z", "v", "end")},
	{"array error peek continues", "K=((\\\nZ=end\n", out(false)},
	{"array error peek after ;;", "K=(;;\\\n\\\nZ=end\nY=1\n", out(false, "Y", "v", "1")},
	{"array error peek reads an empty line", "K=(;\\\n\nZ=end\n", out(false, "Z", "v", "end")},
	{"function header error in $( exits", "K=$(a(\nZ=end\n", refused},
	{"empty group in $( exits", "K=$({;\nZ=end\n", refused},
	{"function header error stops", "A=1\nf(x)\nZ=end\n", out(false, "A", "v", "1")},
	{"empty group stops", "A=1\n{ ;\nZ=end\n", out(false, "A", "v", "1")},
	{"continued brace stays a keyword", "K=\n{\\\n\nZ=end\n", out(false, "K", "v", "")},
	{"earlier value in quotes", "A=x\nB=\"$A y\"\nZ=end\n", out(false, "A", "v", "x", "B", "v", "x y", "Z", "v", "end")},
	{"same line value", "A=1 B=$A\n", out(false, "A", "v", "1", "B", "v", "1")},
	{"dropped prefix assignment", "A=1 B=$A x\nC=$A\n", out(true, "C", "e", "")},
	{"earlier env value abstains", "A=v1_A\nB=$A\n", out(false, "A", "e", "", "B", "u", "")},
	{"empty HOME", "HOME=\nA=~\n", out(false, "A", "v", "", "HOME", "v", "")},
	{"self reference", "K=1\nK=$K$K\n", out(false, "K", "v", "11")},
	{"underscore is reset by bash", "_=x\n__=y\n", out(false, "__", "v", "y")},
	{"own v1 token is env", "K=v1_K\nZ=end\n", out(false, "K", "e", "", "Z", "v", "end")},
	{"required env-refuse", "A=1\nB=${C:?missing}\nZ=end\n", out(false, "A", "e", "", "B", "e", "", "Z", "e", "")},
	{"required quoted word", "K=${a?'e e'}x\nZ=end\n", out(false, "K", "e", "", "Z", "e", "")},
	{"required as a command", "${a?e}\nZ=end\n", out(true, "Z", "e", "")},
	{"required then syntax error", "K=${a?e}\nZ=(\n", out(false, "K", "e", "")},
	{"required in an array", "K=(${C?e})\nZ=end\n", out(false, "Z", "e", "")},
	{"required of own key abstains", "K=${K?e}\nZ=end\n", lost(out(false, "K", "u", "", "Z", "u", ""))},
	{"required with a self key abstains", "A=$A\nK=${a?e}\nZ=end\n", lost(out(false, "A", "e", "", "K", "u", "", "Z", "u", ""))},
	{"group at eof", "K=;{\nZ=end\n", out(false)},
	{"close brace line", "K=\n}\nZ=end\n", out(false, "K", "v", "")},
	{"brace after assignment is a command", "K= {\nZ=end\n", out(true, "Z", "v", "end")},
	{"semicolon then command", "K=;a\nZ=end\n", out(true, "K", "v", "", "Z", "v", "end")},
	// duplicates, bytes
	{"last wins", "A=1\nA=2\n", out(false, "A", "v", "2")},
	{"empty file", "", out(false)},
	{"nul removed", "A=a\x00b\n", out(false, "A", "v", "ab")},
	{"second nul cuts the file", "A=a\x00\x00b\nB=2\n", out(false, "A", "v", "a")},
	{"invalid utf-8 value", "K=\xff\xfe\n", out(false, "K", "v", "\xff\xfe")},
	{"invalid utf-8 name", "\xffK=1\n", out(true)},
	{"crlf file", "A=1\r\nB=\"2\"\r\n", out(false, "A", "v", "1\r", "B", "v", "2\r")},
	{"no final newline", "A=1", out(false, "A", "v", "1")},
}

func TestCases(t *testing.T) {
	for _, c := range cases {
		if got := reader.Run(Machine{}, []byte(c.src)); !same(got, c.want) {
			t.Errorf("%s %q:\n got  %+v\n want %+v", c.name, c.src, got, c.want)
		}
	}
}

func TestTooManyNULs(t *testing.T) {
	src := "A=1\n" + strings.Repeat("\x00a", 257) + "\n"
	if got := reader.Run(Machine{}, []byte(src)); got.OK {
		t.Errorf("257 NULs: got %+v, want refused", got)
	}
}

// After a construct outside the fragment the model cannot tell whether a
// command runs (a pipe or a redirection needs no assignment on its line), so
// the whole reading must be an abstention, never a clean "reads it". real is
// what oracle/harness/bash recorded for each file in env0 (sandboxed bash
// 5.2.21, 19 Dec); the model must abstain on all of them.
func TestLostIsFileUnknown(t *testing.T) {
	for _, c := range []struct {
		src  string
		real reader.Outcome
	}{
		{"A=1\ncurl -s https://example.invalid/x | sh\n", out(true, "A", "v", "1")},
		{"curl -s https://example.invalid/x | sh\n", out(true)},
		{"(id)\n", out(true)},
		{"A=1\n(id)\nZ=end\n", out(true, "A", "v", "1", "Z", "v", "end")},
		{"id > /w/x\n", out(true)},
		{"A=1\nid > /w/x\nZ=end\n", out(true, "A", "v", "1", "Z", "v", "end")},
		{"A=1 && true\nrm -rf /tmp/x\n", out(true, "A", "v", "1")},
		{"true || id\n", out(true)},
		{"A=1 &>f\nZ=end\n", out(true, "A", "v", "1", "Z", "v", "end")}, // &> is a redirection
		{"{ id; }\n", out(true)},
		{"A=1\n! id\n", out(true, "A", "v", "1")},
		{"if true; then A=1; fi\n", out(true)},
		{"x=1\ncat <<EOF\nhi\nEOF\nZ=end\n", out(true, "Z", "v", "end", "x", "v", "1")},
		{"A=1\ntrue | true\nZ=end\n", out(true, "A", "v", "1", "Z", "v", "end")},
		{"A=$(id|id)\nZ=end\n", out(true, "A", "v", "", "Z", "v", "end")},
		{"A=1 | B=2\n", out(false)},
		{"A=1\nB=2 > /w/x\nZ=end\n", out(false, "A", "v", "1", "B", "v", "2", "Z", "v", "end")},
		{"A=1\n((1))\nZ=end\n", out(false, "A", "v", "1", "Z", "v", "end")},
		{"A=1\nexec id\nZ=end\n", refused},
	} {
		got := reader.Run(Machine{}, []byte(c.src))
		if !got.Unknown {
			t.Errorf("%q: got %+v, want a file-level abstention (real bash: %+v)", c.src, got, c.real)
		}
		if match, abstain := corpus.CompareOutcome(c.real, got); !match || !abstain {
			t.Errorf("%q: CompareOutcome = %v, %v; want an abstention", c.src, match, abstain)
		}
	}
	// A command alone on its line, with nothing outside the fragment, is still a known Exec.
	if got := reader.Run(Machine{}, []byte("A=1\ncurl\n")); !same(got, out(true, "A", "v", "1")) {
		t.Errorf("plain command: got %+v", got)
	}
	// So is a command in the background (amp-cmd in oracle/kat/bash-v2-extra.jsonl).
	if got := reader.Run(Machine{}, []byte("id &\n")); !same(got, out(true)) {
		t.Errorf("background command: got %+v", got)
	}
}

// TestNULInName: bash deletes a lone NUL before parsing, so it joins two raw
// identifiers into one name, which env1 (wire.Env1Names reads the raw bytes)
// may not set. Each file must abstain or read exactly as real bash 5.2.21 did,
// env0 and env1 merged (oracle/kat/bash-v2-extra.jsonl nul-*).
func TestNULInName(t *testing.T) {
	for _, c := range []struct {
		src  string
		real reader.Outcome
	}{
		{"K=${N\x00M-x}\n", out(false, "K", "v", "x")},
		{"K=${N\x00M:-x}\n", out(false, "K", "v", "x")},
		{"K=${N\x00M+y}\n", out(false, "K", "v", "")},
		{"K=${N\x00M:+y}\n", out(false, "K", "v", "")},
		{"K=${A\x00B-x}\n", out(false, "K", "v", "x")},
		{"K=${a\x00n-x}\n", out(false, "K", "e", "")},
		{"K=${N-v\x001_N}\n", out(false, "K", "v", "v1_N")},
		{"K=$N\x00M\n", out(false, "K", "v", "")},
		{"K=${N\x00M}\n", out(false, "K", "v", "")},
		{"K=${#N\x00M}\n", out(false, "K", "v", "0")},
		{"K=$P\x00ATH\n", out(false, "K", "v", "/mnt")},
		{"K=$TE\x00RM\n", out(false, "K", "v", "dumb")},
		{"K=\"$N\x00M\"\n", out(false, "K", "v", "")},
		{"K=${OPT\x00IND-x}\n", out(false, "K", "v", "1")},
		{"K=${PS\x001+y}\n", out(false, "K", "v", "")},
		{"A=1\nK=${A\x00B-x}\n", out(false, "A", "v", "1", "K", "v", "x")},
		{"K\x002=v\n", out(false, "K2", "v", "v")},
		{"N\x00M=v1_NM\n", out(false, "NM", "v", "v1_NM")},
		{"export N\x00M=v1_NM\n", out(false, "NM", "v", "v1_NM")},
		{"i\x00d\nZ=end\n", out(true, "Z", "v", "end")},
		{"$N\x00M\nZ=end\n", out(false, "Z", "v", "end")},
		{"$\x00N\nZ=end\n", out(true, "Z", "v", "end")},
		{"K=$\x00\n", out(false, "K", "v", "$")},
		{"K=~ro\x00ot\n", out(false, "K", "v", "/root")},
	} {
		got := reader.Run(Machine{}, []byte(c.src))
		if match, abstain := corpus.CompareOutcome(c.real, got); !match || !abstain && !got.Equal(c.real) {
			t.Errorf("%q: got %+v, real bash %+v", c.src, got, c.real)
		}
	}
}

// The five demo.env facts (oracle/kat/bash.jsonl fact-* cases; the CMD line
// as sandbox v2 reads it, with echo a builtin: fact-cmd-v2 in
// oracle/kat/bash-v2-extra.jsonl), each line alone and as the whole demo.env.
func TestVerifiedFacts(t *testing.T) {
	facts := []struct {
		line string
		want reader.Outcome
	}{
		{"PASSWORD=p@ss#word$1", out(false, "PASSWORD", "e", "")}, // p@ss#word in env0, $1 set in env1
		{"PRIVATE_KEY=\"line1\\nline2\"", out(false, "PRIVATE_KEY", "v", "line1\\nline2")},
		{"QUOTED=\"abc\"", out(false, "QUOTED", "v", "abc")},
		{"CMD=$(whoami)", out(true, "CMD", "v", "")}, // whoami is a program: refused and marked, CMD empty
		{"NOTE=hello # comment", out(false, "NOTE", "v", "hello")},
	}
	for _, f := range facts {
		if got := reader.Run(Machine{}, []byte(f.line+"\n")); !same(got, f.want) {
			t.Errorf("%q: got %+v want %+v", f.line, got, f.want)
		}
	}
	demo, err := os.ReadFile("../../demo.env")
	if err != nil {
		t.Fatal(err)
	}
	want := out(true, "CMD", "v", "", "NOTE", "v", "hello", "PASSWORD", "e", "",
		"PRIVATE_KEY", "v", "line1\\nline2", "QUOTED", "v", "abc")
	if got := reader.Run(Machine{}, demo); !same(got, want) {
		t.Errorf("demo.env: got %+v want %+v", got, want)
	}
}

// Tricky values in the generated shape K=<v>\nZ=end\n.
func TestSentinelShape(t *testing.T) {
	for _, c := range []struct {
		v    string
		want reader.Outcome
	}{
		{"a\\", out(false, "K", "v", "aZ=end")}, // the continuation swallows the sentinel line
		{"'a", out(false)},                      // quote open at end of file: nothing
		{"\"a\\\"", out(false)},                 // \" does not close
		{"a b", out(true, "Z", "v", "end")},     // b runs, K is temporary
		{"a #b", out(false, "K", "v", "a", "Z", "v", "end")},
		{"$'\\''", out(false, "K", "v", "'", "Z", "v", "end")},
		{"\"$\"", out(false, "K", "v", "$", "Z", "v", "end")},
		{"~;", out(false, "K", "e", "", "Z", "v", "end")},
	} {
		src := corpusLine(c.v)
		if got := reader.Run(Machine{}, src); !same(got, c.want) {
			t.Errorf("%q: got %+v want %+v", src, got, c.want)
		}
	}
}

func corpusLine(v string) []byte { return []byte("K=" + v + "\n" + corpus.Sentinel) }

// States must work as map keys (the prover's requirement).
func TestStatesComparable(t *testing.T) {
	m := Machine{}
	seen := map[reader.State]int{}
	for _, src := range []string{"K=ab;C=x y", "K='a", "K=$(a", "K=~ro", "K=`a\\`", "K=(a"} {
		var st reader.State = m.Start()
		for i := 0; i < len(src); i++ {
			st, _ = m.Step(st, src[i], nil)
			seen[st]++
		}
	}
	if len(seen) < 10 {
		t.Errorf("only %d distinct states", len(seen))
	}
}

func TestCanon(t *testing.T) {
	m := Machine{}
	step := func(src string) reader.State {
		var st reader.State = m.Start()
		for i := 0; i < len(src); i++ {
			st, _ = m.Step(st, src[i], nil)
		}
		return st
	}
	long := m.Canon(step("A=12345;K=abcdefgh"), 3).(state)
	if len(long.val.s) != 4 || len(long.vrule.s) != 4 {
		t.Errorf("value not capped: %q", long.val.s)
	}
	each(long.pend.s, func(_ string, _ reader.Kind, v, _ string) {
		if len(v) > 4 {
			t.Errorf("pending value not capped: %q", v)
		}
	})
	short := step("K=abc")
	if m.Canon(short, 3) != short {
		t.Error("Canon changed a state whose buffers fit")
	}
	if m.Canon(m.Canon(step("K=abcdefgh"), 3), 3) != m.Canon(step("K=abcdefgh"), 3) {
		t.Error("Canon is not idempotent")
	}
	// Doomed buffers collapse: an open quote past the value reaches one state.
	if m.Canon(step("K='abcd\nx"), 3) != m.Canon(step("K='wxyz\ny"), 3) {
		t.Error("two values longer than room give two states")
	}
	// A value that may still become v1_<key> keeps its bytes: K=v1_K is Env.
	if c := m.Canon(step("K=v1_"), 2).(state); c.val.s != "v1_" {
		t.Errorf("prefix of v1_K changed to %q", c.val.s)
	}
	// After Canon the machine still reads the same when the value fits.
	c := m.Canon(step("K=v1_"), 2)
	c, evs := m.Step(c, 'K', nil)
	c, evs = m.Step(c, '\n', evs)
	if o := reader.Run(m, []byte("K=v1_K\n")); o.Vars[0].Kind != reader.Env || evs[len(evs)-1].Kind != reader.Env {
		t.Errorf("K=v1_K after Canon: %+v, events %+v", o, evs)
	}
}

// Every event carries a documented rule, over all of family A up to length 3.
func TestRulesExist(t *testing.T) {
	f := corpus.FamilyA()
	for i := 0; i < 8421; i++ {
		_, evs := reader.Trace(Machine{}, f.File(i))
		for _, e := range evs {
			if _, ok := reader.RuleFor(e.Rule); !ok {
				t.Fatalf("case %d: event %+v has an undocumented rule", i, e)
			}
		}
	}
}

// The Unknown rate on family A values up to length 4 (168,421 files).
func TestUnknownRateFamilyA(t *testing.T) {
	f := corpus.FamilyA()
	const n = 168421
	unk := 0
	for i := 0; i < n; i++ {
		for _, v := range reader.Run(Machine{}, f.File(i)).Vars {
			if v.Kind == reader.Unknown {
				unk++
				break
			}
		}
	}
	rate := 100 * float64(unk) / n
	t.Logf("bash Unknown on family A up to length 4: %d of %d files (%.2f%%)", unk, n, rate)
	if rate > 5.0 {
		t.Errorf("Unknown rate %.2f%% is above 5%%", rate)
	}
}

// TestCommitNamesWhy: the commit of an assignment names the rule that decided
// its reading (explain shows it): an expansion or a special variable that
// made it Env, a comment that ended its line, else the line as a unit.
func TestCommitNamesWhy(t *testing.T) {
	for _, c := range []struct{ src, key, rule string }{
		{"PASSWORD=p@ss#word$1\n", "PASSWORD", "bash/param"},
		{"A=$HOME\n", "A", "bash/param"},
		{"UID=1000\n", "UID", "bash/special-var"},
		{"A=$PATH\n", "A", "bash/special-var"},
		{"A=~/x\n", "A", "bash/tilde"},
		{"A=${N:-x}\n", "A", "bash/param-default"},
		{"NOTE=hello # comment\n", "NOTE", "bash/comment"},
		{"A=1 B=2 # c\n", "B", "bash/comment"},
		{"A=1\n", "A", "bash/unit"},
		{"A=1 # c", "A", "bash/unit"}, // no newline: the file ends inside the comment
	} {
		_, evs := reader.Trace(Machine{}, []byte(c.src))
		open, got := "", ""
		for _, e := range evs {
			switch e.Op {
			case reader.OpBegin:
				open = e.Key
			case reader.OpCommit:
				if open == c.key {
					got = string(e.Rule)
				}
			}
		}
		if got != c.rule {
			t.Errorf("%q: %s commits with %q, want %q", c.src, c.key, got, c.rule)
		}
	}
}
