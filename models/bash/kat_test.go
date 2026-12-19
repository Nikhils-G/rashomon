package bash

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"os"
	"testing"

	"github.com/Nikhils-G/rashomon/reader"
)

// TestKATv2Extra: the model against oracle/kat/bash-v2-extra.jsonl, the real
// bash readings under sandbox v2 (every program start refused, so a command
// named by a path is attempted and marked, like a bare name). An env0 known
// answer pins Exec, the keys set, and every value the model reads as exact.
// Only the constructs outside the fragment (pipes, subshells, &, exec,
// process substitution, function definitions, quotes and redirections inside
// $(...)) may abstain.
func TestKATv2Extra(t *testing.T) {
	b, err := os.ReadFile("../../oracle/kat/bash-v2-extra.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	mayAbstain := map[string]bool{"subshell": true, "background": true, "exec-builtin": true,
		"forged-dump": true, "exec-function": true, "pipeline": true, "process-subst": true,
		"bash-by-path-subst": true, "no-exec-no-mark": true}
	known := 0
	for _, line := range bytes.Split(bytes.TrimSpace(b), []byte("\n")) {
		var c struct {
			Name, File, Env string
			Want            struct {
				OK, X bool
				Vars  map[string]*string
			}
		}
		if err := json.Unmarshal(line, &c); err != nil {
			t.Fatal(err)
		}
		if c.Env != "env0" {
			continue
		}
		src, _ := base64.StdEncoding.DecodeString(c.File)
		got := reader.Run(Machine{}, src)
		if got.Unknown {
			if !mayAbstain[c.Name] {
				t.Errorf("%s %q: the model abstains", c.Name, src)
			}
			continue
		}
		known++
		if got.OK != c.Want.OK || got.Exec != c.Want.X || len(got.Vars) != len(c.Want.Vars) {
			t.Errorf("%s %q: got %+v, real ok=%v x=%v vars=%d", c.Name, src, got, c.Want.OK, c.Want.X, len(c.Want.Vars))
			continue
		}
		for _, v := range got.Vars {
			w, in := c.Want.Vars[base64.StdEncoding.EncodeToString([]byte(v.Key))]
			val, _ := base64.StdEncoding.DecodeString(deref(w))
			switch {
			case !in:
				t.Errorf("%s: the model sets %q, real bash does not", c.Name, v.Key)
			case v.Kind == reader.Value && (w == nil || string(val) != v.Val):
				t.Errorf("%s: %q = %q, real %q", c.Name, v.Key, v.Val, val)
			case v.Kind == reader.NoValue && w != nil:
				t.Errorf("%s: %q has no value, real %q", c.Name, v.Key, val)
			}
		}
	}
	t.Logf("%d known answers read without abstaining", known)
	if known < 40 {
		t.Errorf("only %d known answers read without abstaining", known)
	}
}

func deref(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}
