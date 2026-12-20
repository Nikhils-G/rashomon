package all_test

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/Nikhils-G/rashomon/corpus"
	"github.com/Nikhils-G/rashomon/reader"
)

// TestKATNoExpansion: the npm-dotenv and node-env-file models against their
// known answers, the real readings in oracle/kat (recorded through
// oracle/harness). Neither harness reads env1 (oracle/js/harness.js), so a case
// recorded in both envs must read the same in both, and either env is its whole
// reading. The model must match it as the replay does (corpus.CompareOutcome):
// exactly, or abstain without a wrong confident key. It may abstain only on
// the cases wantAbstain lists, and must abstain on each of them.
func TestKATNoExpansion(t *testing.T) {
	dec := func(s string) string { b, _ := base64.StdEncoding.DecodeString(s); return string(b) }
	for _, name := range []string{"npm-dotenv", "node-env-file"} {
		m, _ := reader.Get(name)
		inFile := map[string]bool{}
		raw, err := os.ReadFile(filepath.Join("..", "..", "oracle", "kat", name+".jsonl"))
		if err != nil {
			t.Fatal(err)
		}
		seen := map[string]reader.Outcome{}
		n, abstain := 0, 0
		for _, line := range bytes.Split(bytes.TrimSpace(raw), []byte("\n")) {
			var k struct {
				Name, File, Env string
				Want            struct {
					OK, X bool
					Vars  map[string]*string
				}
			}
			if err := json.Unmarshal(line, &k); err != nil {
				t.Fatal(err)
			}
			real := reader.Outcome{OK: k.Want.OK, Exec: k.Want.X, Vars: []reader.Var{}}
			for key, v := range k.Want.Vars {
				rv := reader.Var{Key: dec(key), Kind: reader.NoValue}
				if v != nil {
					rv.Kind, rv.Val = reader.Value, dec(*v)
				}
				real.Vars = append(real.Vars, rv)
			}
			reader.SortVars(real.Vars)
			if prev, ok := seen[k.Name+"\x00"+k.File]; ok && !prev.Equal(real) {
				t.Errorf("%s %s: env0 and env1 differ: %+v, %+v", name, k.Name, prev, real)
			}
			seen[k.Name+"\x00"+k.File] = real
			src := []byte(dec(k.File))
			got := reader.Run(m, src)
			match, abst := corpus.CompareOutcome(real, got)
			if !match {
				t.Errorf("%s %s %q (%s): model %+v, real %+v", name, k.Name, src, k.Env, got, real)
			}
			n++
			if abst {
				abstain++
			}
			inFile[k.Name] = true
			switch want := wantAbstain[name][k.Name]; {
			case abst && !want:
				t.Errorf("%s %s %q (%s): the model abstains: %+v", name, k.Name, src, k.Env, got)
			case !abst && want:
				t.Errorf("%s %s %q (%s): listed in wantAbstain, but the model reads it with confidence: %+v", name, k.Name, src, k.Env, got)
			}
		}
		for c := range wantAbstain[name] {
			if !inFile[c] {
				t.Errorf("%s: wantAbstain lists %s, which is no known answer", name, c)
			}
		}
		t.Logf("%s: %d known answers, %d of them abstained", name, n, abstain)
		if n < 100 {
			t.Errorf("%s: only %d known answers", name, n)
		}
	}
}

// wantAbstain lists the known answers each model is expected to abstain on.
// node-env-file: NODE_CHANNEL_FD and NODE_OPTIONS in a file node --env-file
// reads make the whole reading Unknown, and node rewrites NODE_V8_COVERAGE
// (models/nodeenv/machine.go). npm-dotenv abstains on none.
var wantAbstain = map[string]map[string]bool{
	"node-env-file": {
		"rt-chanfd-0": true, "rt-chanfd-0-mode": true, "rt-chanfd-1": true, "rt-chanfd-2": true,
		"rt-chanfd-3": true, "rt-chanfd-99": true, "rt-chanfd-dirty-after": true, "rt-chanfd-export": true,
		"rt-chanfd-last-empty": true, "rt-chanfd-neg": true, "rt-chanfd-nul-key": true, "rt-chanfd-space": true,
		"rt-chanfd-x": true, "rt-cov-dirty-after": true, "rt-cov-dots": true, "rt-cov-empty": true,
		"rt-cov-nul": true, "rt-cov-rel": true,
		"rt-opts-dirty-after": true, "rt-opts-dotenv-override": true, "rt-opts-empty": true,
	},
}

// TestKATEnvPairs: the compose and docker-run models against every case of
// oracle/kat recorded in both envs (oracle/goreal TestKAT replays them through
// the real code). The two readings are merged as the driver merges them, and
// the model must match as the replay does (corpus.CompareOutcome).
func TestKATEnvPairs(t *testing.T) {
	dec := func(s string) string { b, _ := base64.StdEncoding.DecodeString(s); return string(b) }
	type res struct {
		ok   bool
		vars map[string]*string
	}
	for _, name := range []string{"compose", "docker-run"} {
		m, _ := reader.Get(name)
		raw, err := os.ReadFile(filepath.Join("..", "..", "oracle", "kat", name+".jsonl"))
		if err != nil {
			t.Fatal(err)
		}
		byFile := map[string]map[string]res{}
		for _, line := range bytes.Split(bytes.TrimSpace(raw), []byte("\n")) {
			var k struct {
				File, Env string
				Want      struct {
					OK   bool
					Vars map[string]*string
				}
			}
			if err := json.Unmarshal(line, &k); err != nil {
				t.Fatal(err)
			}
			if byFile[k.File] == nil {
				byFile[k.File] = map[string]res{}
			}
			byFile[k.File][k.Env] = res{k.Want.OK, k.Want.Vars}
		}
		pairs := 0
		for file, envs := range byFile {
			e0, ok0 := envs["env0"]
			e1, ok1 := envs["env1"]
			if !ok0 || !ok1 {
				continue
			}
			pairs++
			real := reader.Outcome{OK: e0.ok || e1.ok, Vars: []reader.Var{}}
			keys := map[string]bool{}
			for k := range e0.vars {
				keys[k] = true
			}
			for k := range e1.vars {
				keys[k] = true
			}
			for k := range keys {
				a, in0 := e0.vars[k]
				b, in1 := e1.vars[k]
				v := reader.Var{Key: dec(k), Kind: reader.Env}
				switch {
				case e0.ok != e1.ok:
				case in0 && in1 && a == nil && b == nil:
					v.Kind = reader.NoValue
				case in0 && in1 && a != nil && b != nil && *a == *b:
					v.Kind, v.Val = reader.Value, dec(*a)
				}
				real.Vars = append(real.Vars, v)
			}
			reader.SortVars(real.Vars)
			src := []byte(dec(file))
			got := reader.Run(m, src)
			if match, _ := corpus.CompareOutcome(real, got); !match {
				t.Errorf("%s %q: model %+v, real (env0+env1) %+v", name, src, got, real)
			}
		}
		if pairs < 40 {
			t.Errorf("%s: only %d cases recorded in both envs", name, pairs)
		}
	}
}
