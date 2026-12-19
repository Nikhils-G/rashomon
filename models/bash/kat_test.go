package bash

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"os"
	"testing"

	"github.com/Nikhils-G/rashomon/corpus"
	"github.com/Nikhils-G/rashomon/reader"
)

// TestKATv2Extra: the model against oracle/kat/bash-v2-extra.jsonl, the real
// bash readings under sandbox v2 (every program start refused, so a command
// named by a path is attempted and marked, like a bare name). An env0 known
// answer pins Exec, the keys set, and every value the model reads as exact.
// Only the constructs outside the fragment (pipes, subshells, && and &>, exec,
// process substitution, function definitions, quotes and redirections inside
// $(...)) may abstain.
//
// A case recorded in both envs (the bash special variables, sv-*) is merged
// as the driver merges them and must equal the model's reading exactly.
func TestKATv2Extra(t *testing.T) {
	b, err := os.ReadFile("../../oracle/kat/bash-v2-extra.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	mayAbstain := map[string]bool{"subshell": true, "exec-builtin": true,
		"forged-dump": true, "exec-function": true, "pipeline": true, "process-subst": true,
		"bash-by-path-subst": true, "no-exec-no-mark": true,
		// bash's own variables the model reads as unknown (models/bash/special.go)
		"sv-hash-k": true, "sv-hash-uid": true, "sv-hash-ifs": true, "sv-bash-ref2": true,
		"sv-uid-then": true, "sv-optind-abc": true, "sv-shlvl": true, "sv-lineno": true,
		"sv-ifs-assign": true,
		// builtins and $(...) forms outside the fragment (models/bash/builtin_test.go)
		"bi-readonly-line": true, "bi-export-brace": true, "bi-export-same-cmd": true, "bi-export-func": true,
		"bi-prefix-before": true, "bi-unset-handler": true, "bi-readonly-export": true, "bi-indirect": true,
		"pol-echo-procfd": true, "pol-noclobber": true, "pol-exit": true, "pol-return": true, "pol-cd": true,
		"pol-read": true, "pol-trap": true, "pol-source": true, "pol-eval": true, "pol-set-a-off": true,
		"p-func-quote-closed": true, "p-cont-word": true, "p-subshell-brace-word": true, "echo-cmd": true,
		"backticks-builtins-v2": true, "temp-for-builtin-v2": true, "timeout-v2": true, "builtin-set-v2": true,
		"echo-options": true, "echo-lines": true, "export-alone-subst": true,
		// & and ${NAME-w} forms outside the fragment (&&, &>, & after an error; words with
		// other bytes, two parts that depend on the environment, other operators)
		"amp-badsubst": true, "amp-cont-amp": true, "amp-cont-gt": true, "amp-double": true, "amp-pipe": true,
		"amp-readonly": true, "amp-readonly-then": true, "amp-redir": true, "amp-required": true, "amp-uid": true,
		"def-amp-in": true, "def-array": true, "def-colon-only": true, "def-dollar-word": true, "def-equals-op": true,
		"def-export-same": true, "def-glob": true, "def-hash-name": true, "def-in-cmd": true, "def-in-subst": true,
		"def-nested": true, "def-plus-env-then": true, "def-pos": true, "def-same-twice": true, "def-semi": true,
		"def-set-env": true, "def-space": true, "def-then-ref": true, "def-tilde": true, "def-two": true,
		"def-uid": true, "def-unclosed": true,
		"def-crafted-equal": true, // two such parts give the same text in both envs: Unknown, not Env
		// export forms outside the fragment: options, a word that a glob, brace, tilde or an
		// unquoted split may turn into a NAME (export PATH), declare and readonly of such a
		// word, bash's own variables, ${N?} of a set name, export inside $(...)
		"exp-brace-first": true, "exp-declare-dotted": true, "exp-def-unq-set": true, "exp-echo-subst": true,
		"exp-glob-first": true, "exp-ifs": true, "exp-in-subst": true, "exp-minus-later": true, "exp-n": true,
		"exp-p": true, "exp-path": true, "exp-readonly-dotted": true, "exp-required-set": true,
		"exp-ro-then-bad": true, "exp-tilde-first": true, "exp-uid-then-bad": true, "exp-unq-ps4": true,
		"exp-unq-set-blank": true, "exp-unq-env-val": true, "exp-unq-same-cmd": true, "exp-unq-set-newline": true,
		// a NUL inside a name joins two raw identifiers into one env1 may not set (TestNULInName)
		"nul-brace": true, "nul-brace-ab": true, "nul-brace-an": true, "nul-brace-cminus": true,
		"nul-brace-cplus": true, "nul-brace-minus": true, "nul-brace-plus": true, "nul-cmd-param": true,
		"nul-colon-ps2": true, "nul-dollar": true, "nul-double": true, "nul-dq-dollar": true,
		"nul-export-self": true, "nul-hash": true, "nul-hash-optind": true, "nul-home": true, "nul-k1": true,
		"nul-key-self": true, "nul-optind": true, "nul-path": true, "nul-ps1": true, "nul-set-a": true,
		"nul-set-ab": true, "nul-term": true, "nul-v1": true,
		// PS1 and PS2 forms outside the fragment: a command word that vanishes before another,
		// ${#NAME} of a set name or as a command word, ${NAME?w}
		"ps-cmd2": true, "ps-hash-cmd": true, "ps-hash-set": true, "ps-required": true,
		// brace expansion in a command word ({true,x} runs true, {,} runs nothing)
		"r2-brace-cmd": true, "r2-brace-cmd-true": true, "r2-brace-cmd-true2": true, "r2-brace-cmd-colon": true,
		"r2-brace-cmd-echo": true, "r2-brace-cmd-export": true, "r2-brace-cmd-assign": true, "r2-brace-cmd-pre": true,
		"r2-brace-cmd-after-assign": true, "r2-brace-cmd-amp": true, "r2-brace-cmd-mid": true, "r2-brace-cmd-seq": true,
		"r2-brace-cmd-empty-alts": true, "r2-brace-cmd-dot": true, "r2-brace-cmd-seq-num": true, "r2-brace-cmd-if": true,
		"r2-brace-cmd-two-words": true, "r2-brace-cmd-after-amp": true, "r2-brace-cmd-dollar": true,
		"r2-brace-cmd-subst": true, "r2-brace-cmd-nested": true, "r2-brace-cmd-key": true,
		// a line continuation joins a key env1 may not import (as a NUL does)
		"r2-cont-key-v1": true, "r2-cont-key-export-v1": true, "r2-cont-key-uid": true, "r2-cont-key-base": true,
		"r2-cont-key-self": true}
	type katCase struct {
		Name, File, Env string
		Want            struct {
			OK, X bool
			Vars  map[string]*string
		}
	}
	var cases []katCase
	env1 := map[string]katCase{}
	for _, line := range bytes.Split(bytes.TrimSpace(b), []byte("\n")) {
		var c katCase
		if err := json.Unmarshal(line, &c); err != nil {
			t.Fatal(err)
		}
		if c.Env == "env1" {
			env1[c.Name] = c
		} else {
			cases = append(cases, c)
		}
	}
	known, merged := 0, 0
	for _, c := range cases {
		src, _ := base64.StdEncoding.DecodeString(c.File)
		got := reader.Run(Machine{}, src)
		if corpus.Abstains(got) {
			if !mayAbstain[c.Name] {
				t.Errorf("%s %q: the model abstains", c.Name, src)
			}
			continue
		}
		known++
		if c1, ok := env1[c.Name]; ok {
			merged++
			real := mergeKAT(c.Want.OK, c.Want.X, c.Want.Vars, c1.Want.OK, c1.Want.X, c1.Want.Vars)
			if !real.Equal(got) {
				t.Errorf("%s %q: model %+v, real (env0+env1) %+v", c.Name, src, got, real)
			}
			continue
		}
		// env0 alone: a key the model reads as Env may be absent there.
		set := 0
		for _, v := range got.Vars {
			if _, in := c.Want.Vars[base64.StdEncoding.EncodeToString([]byte(v.Key))]; in || v.Kind != reader.Env {
				set++
			}
		}
		if got.OK != c.Want.OK || got.Exec != c.Want.X || set != len(c.Want.Vars) {
			t.Errorf("%s %q: got %+v, real ok=%v x=%v vars=%d", c.Name, src, got, c.Want.OK, c.Want.X, len(c.Want.Vars))
			continue
		}
		for _, v := range got.Vars {
			w, in := c.Want.Vars[base64.StdEncoding.EncodeToString([]byte(v.Key))]
			val, _ := base64.StdEncoding.DecodeString(deref(w))
			switch {
			case !in && v.Kind == reader.Env:
			case !in:
				t.Errorf("%s: the model sets %q, real bash does not", c.Name, v.Key)
			case v.Kind == reader.Value && (w == nil || string(val) != v.Val):
				t.Errorf("%s: %q = %q, real %q", c.Name, v.Key, v.Val, val)
			case v.Kind == reader.NoValue && w != nil:
				t.Errorf("%s: %q has no value, real %q", c.Name, v.Key, val)
			}
		}
	}
	t.Logf("%d known answers read without abstaining, %d of them merged from env0 and env1", known, merged)
	if known < 120 {
		t.Errorf("only %d known answers read without abstaining", known)
	}
}

// mergeKAT is the driver's env0/env1 merge (oracle/run driver.go merge) over
// KAT wire vars (base64 keys and values).
func mergeKAT(ok0, x0 bool, v0 map[string]*string, ok1, x1 bool, v1 map[string]*string) reader.Outcome {
	dec := func(s string) string { b, _ := base64.StdEncoding.DecodeString(s); return string(b) }
	o := reader.Outcome{OK: ok0 || ok1, Exec: x0 || x1}
	keys := map[string]bool{}
	for k := range v0 {
		keys[k] = true
	}
	for k := range v1 {
		keys[k] = true
	}
	for k := range keys {
		a, in0 := v0[k]
		b, in1 := v1[k]
		v := reader.Var{Key: dec(k), Kind: reader.Env}
		switch {
		case ok0 != ok1:
		case in0 && in1 && a == nil && b == nil:
			v.Kind = reader.NoValue
		case in0 && in1 && a != nil && b != nil && *a == *b:
			v.Kind, v.Val = reader.Value, dec(*a)
		}
		o.Vars = append(o.Vars, v)
	}
	reader.SortVars(o.Vars)
	return o
}

func deref(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}
