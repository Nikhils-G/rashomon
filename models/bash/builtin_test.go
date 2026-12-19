// Tests for the builtins the model reads (export, declare, typeset, readonly,
// unset, : true false) and for the $(...) syntax classes it reads exactly.
// Every "want" here was recorded through oracle/harness/bash-v2 (the cases of
// oracle/kat/bash-v2-extra.jsonl named in the comments, env0 and env1 merged).
package bash

import (
	"testing"

	"github.com/Nikhils-G/rashomon/corpus"
	"github.com/Nikhils-G/rashomon/reader"
)

func TestBuiltins(t *testing.T) {
	for _, c := range []struct {
		name, src string
		want      reader.Outcome
	}{
		{"bi-export", "export A=1\nZ=end\n", out(false, "A", "v", "1", "Z", "v", "end")},
		{"bi-export-name", "export A\nZ=end\n", out(false, "Z", "v", "end")},
		{"bi-export-name-set", "A=1\nexport A\nZ=end\n", out(false, "A", "v", "1", "Z", "v", "end")},
		{"bi-export-several", "export A=1 B=2 C\nZ=end\n", out(false, "A", "v", "1", "B", "v", "2", "Z", "v", "end")},
		{"bi-readonly", "readonly A=1\nZ=end\n", out(false, "A", "v", "1", "Z", "v", "end")},
		{"bi-readonly-later", "readonly A=1\nA=2\nB=3\n", out(false, "A", "v", "1", "B", "v", "3")},
		{"bi-readonly-name", "readonly A\nA=1\nZ=end\n", out(false, "Z", "v", "end")},
		{"bi-declare", "declare A=1\nZ=end\n", out(false, "A", "v", "1", "Z", "v", "end")},
		{"bi-typeset", "typeset A=1 B\nZ=end\n", out(false, "A", "v", "1", "Z", "v", "end")},
		{"bi-unset", "unset A\nK=x$A\nZ=end\n", out(false, "K", "v", "x", "Z", "v", "end")},
		{"bi-unset-same-line", "unset A; K=x$A\nZ=end\n", out(false, "K", "v", "x", "Z", "v", "end")},
		{"bi-colon", ": a b\nZ=end\n", out(false, "Z", "v", "end")},
		{"bi-true-false", "true x\nfalse y\nZ=end\n", out(false, "Z", "v", "end")},
		{"bi-alone", "export\nreadonly\ndeclare\ntypeset\nunset\n:\ntrue\nfalse\nZ=end\n", out(false, "Z", "v", "end")},
		{"bi-export-subst", "export A=$(echo hi) B=`echo x y`\nZ=end\n", out(false, "A", "v", "hi", "B", "v", "x y", "Z", "v", "end")},
		{"bi-export-cmd", "export A=$(id)\nZ=end\n", out(true, "A", "v", "", "Z", "v", "end")},
		{"bi-export-quotes", "export A=\"x y\" B='z'\nZ=end\n", out(false, "A", "v", "x y", "B", "v", "z", "Z", "v", "end")},
		{"bi-export-comment", "export A=1 # note\nZ=end\n", out(false, "A", "v", "1", "Z", "v", "end")},
		{"bi-export-crlf", "export A=1\r\nZ=end\r\n", out(false, "A", "v", "1\r", "Z", "v", "end\r")},
		{"pol-echo", "echo hi\nZ=end\n", out(false, "Z", "v", "end")},
		{"pol-kill", "kill -TERM 1\nZ=end\n", out(true, "Z", "v", "end")},
		{"pol-enable", "enable kill\nZ=end\n", out(true, "Z", "v", "end")},
		{"p-comment-then", "K=$(# c\n)\nZ=end\n", out(false, "K", "v", "", "Z", "v", "end")},
		{"p-comment-close", "K=$(# )\nZ=end\n", out(false)},
		{"p-dollar-alone", "K=$($)\nZ=end\n", out(true, "K", "v", "", "Z", "v", "end")},
		{"p-cont-start", "K=$(\\\na)\nZ=end\n", out(true, "K", "v", "", "Z", "v", "end")},
		{"p-group-empty-top", "A=1\n{ }\nZ=end\n", out(false, "A", "v", "1")},
		{"p-subshell-semi-top", "A=1\n( ;)\nZ=end\n", out(false, "A", "v", "1")},
		{"echo-two", "K=$(echo a  b)\nZ=end\n", out(false, "K", "v", "a b", "Z", "v", "end")},
		{"echo-dq", "K=\"$(echo a)\"x\nZ=end\n", out(false, "K", "v", "ax", "Z", "v", "end")},
		{"echo-empty", "K=$(echo)\nZ=end\n", out(false, "K", "v", "", "Z", "v", "end")},
		{"echo-arg", ": $(echo x)\nZ=end\n", out(false, "Z", "v", "end")},
		// a syntax error after a builtin inside $(...) still makes bash exit
		{"echo-then-error", "K=$(echo; ;;)\nZ=end\n", refused},
		// length-5 records of family A that the model read wrongly before
		{"A/1524652", "K=${}((\nZ=end\n", out(false)},
		{"A/1536654", "K=$(a('\nZ=end\n", out(false)},
		{"A/1537851", "K=$( (}\nZ=end\n", refused},
		{"A/1537859", "K=$( (;\nZ=end\n", refused},
		{"A/1539331", "K=$(#\n}\nZ=end\n", refused},
		{"A/1539731", "K=$($\n}\nZ=end\n", refused},
		{"A/1539999", "K=$($;;\nZ=end\n", refused},
		{"A/1540091", "K=$({ }\nZ=end\n", refused},
		{"A/1540251", "K=$({(}\nZ=end\n", refused},
		{"A/1542931", "K=$(\\\n}\nZ=end\n", refused},
	} {
		if got := reader.Run(Machine{}, []byte(c.src)); !same(got, c.want) {
			t.Errorf("%s %q:\n got  %+v\n want %+v", c.name, c.src, got, c.want)
		}
	}
	// Outside the fragment: the whole reading abstains.
	for _, src := range []string{
		"export A={a,b}\n",       // brace expansion: real A=b
		"A=0\nexport A=1 B=$A\n", // all words expand first: real B=0
		"X=1 export A=2\n",       // an assignment before a builtin
		"export -p\n", "export -n A\n", "declare -x A=1\n", "export A+=1\n", "export \"A=1\"\n",
		"unset command_not_found_handle\nfoo\n", "A=1\nunset A\n", "unset -f A\n",
		"readonly A=1\nexport A=2\n", "readonly A=1\nunset A\n",
		"X=port\nex$X A=1\n", "export$X A=1\n", "\\export A=1\n", "\"true\"\n",
		"export UID\n", "export PATH\n", "export PWD\n", "readonly A=(1)\n",
		"local A=1\n", "set -e\n", "shopt -s extglob\n", "eval A=1\n", "source /dev/null\n",
		"printf -v A x\n", "read A\n", "mapfile A\n", "let A=1\n", "cd /\n",
		"K=$(echo -n x)\n", "K=$(export)\n", "K=$(echo a; echo b)\n", "K=$(export A=1)\n",
		"trap 'A=1' DEBUG\n", "exit\n", "return\n", "$(echo true)\n",
		"export() { :; }\n", "true() { :; }\n",
		"readonly A=1\nK=$(B=1)\n", "unset A\nK=$($A)\n",
	} {
		if got := reader.Run(Machine{}, []byte(src)); !corpus.Abstains(got) {
			t.Errorf("%q: got %+v, want an abstention", src, got)
		}
	}
}
