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
// exactly, or abstain without a wrong confident key.
func TestKATNoExpansion(t *testing.T) {
	dec := func(s string) string { b, _ := base64.StdEncoding.DecodeString(s); return string(b) }
	for _, name := range []string{"npm-dotenv", "node-env-file"} {
		m, _ := reader.Get(name)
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
		}
		t.Logf("%s: %d known answers, %d of them abstained", name, n, abstain)
		if n < 100 {
			t.Errorf("%s: only %d known answers", name, n)
		}
	}
}
