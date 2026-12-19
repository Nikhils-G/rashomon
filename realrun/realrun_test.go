package realrun

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Nikhils-G/rashomon/models/bash"
	"github.com/Nikhils-G/rashomon/models/compose"
	"github.com/Nikhils-G/rashomon/models/dockerrun"
	"github.com/Nikhils-G/rashomon/models/pydotenv"
	"github.com/Nikhils-G/rashomon/models/systemd"
	"github.com/Nikhils-G/rashomon/oracle/run/wire"
	"github.com/Nikhils-G/rashomon/reader"
)

// A fake harness: checks the shard as a real one would see it, then prints
// one wire-format line. Base64: "K" = Sw==, "v" = dg==, "w" = dw==.
func fake(t *testing.T, dir, name, version, line string) {
	t.Helper()
	body := `#!/bin/sh
if [ "$1" = --version ]; then ` + version + `; fi
[ "$(stat -c %a "$1")" = 755 ] || { echo "shard not 0755" >&2; exit 9; }
[ -f "$1/manifest.tsv" ] && [ -f "$1/cases/0.env" ] && [ -f "$1/env1/0.env1" ] || exit 9
case "$2" in env0|env1) ;; *) exit 9;; esac
` + line + "\n"
	if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
}

func TestCheck(t *testing.T) {
	dir := t.TempDir()
	ok := "echo fake; exit 0"
	fake(t, dir, "python-dotenv", ok, `echo '{"n":0,"ok":true,"x":false,"vars":{"Sw==":"dg=="}}'`)
	fake(t, dir, "compose", ok, `echo '{"n":0,"ok":true,"x":false,"vars":{"Sw==":"dw=="}}'`)
	fake(t, dir, "systemd", "exit 1", `exit 9`)
	fake(t, dir, "bash", ok, `exit 3`)
	// docker-run has no harness at all.
	ms := []reader.Machine{pydotenv.Machine{}, compose.Machine{}, dockerrun.Machine{}, bash.Machine{}, systemd.Machine{}}
	got := Check(dir, []byte("K=v\n"), ms)
	want := []Status{RealOK, Mismatch, ModelOK, Mismatch, ModelOK}
	for i, r := range got {
		if r.Reader != ms[i].Name() || r.Status != want[i] {
			t.Errorf("%s: %v (%s), want %v", r.Reader, r.Status, r.Detail, want[i])
		}
	}
	// The diff names the values; Detail never does.
	if len(got[1].Diff) == 0 || got[1].Detail != "the real program reads the file differently from the model" {
		t.Errorf("compose: diff %q, detail %q", got[1].Diff, got[1].Detail)
	}
	if !strings.Contains(got[3].Detail, "harness failed") {
		t.Errorf("bash: %s", got[3].Detail)
	}
}

func TestShardIsRemoved(t *testing.T) {
	shard, cleanup, err := makeShard("fix", [][]byte{[]byte("K=v\n")})
	if err != nil {
		t.Fatal(err)
	}
	parent := filepath.Dir(shard)
	if fi, err := os.Stat(parent); err != nil || fi.Mode().Perm() != 0o700 {
		t.Errorf("parent: %v %v", fi.Mode(), err)
	}
	cleanup()
	if _, err := os.Stat(parent); !os.IsNotExist(err) {
		t.Errorf("shard left behind: %v", err)
	}
}

func wireResult(vars map[string]*string) wire.Result { return wire.Result{OK: true, Vars: vars} }

func TestMerge(t *testing.T) {
	v, w := "v", "w"
	o := merge(wireResult(map[string]*string{"A": &v, "B": &v, "C": nil}), wireResult(map[string]*string{"A": &v, "B": &w, "C": nil}))
	if len(o.Vars) != 3 || o.Vars[0].Kind != reader.Value || o.Vars[1].Kind != reader.Env || o.Vars[2].Kind != reader.NoValue {
		t.Errorf("%+v", o)
	}
}

// A fake batch harness: one line per case of the manifest. Case 1 reads
// differently in env1, so it merges to Env; the others read K=v.
func TestBatch(t *testing.T) {
	dir := t.TempDir()
	h := filepath.Join(dir, "compose")
	body := `#!/bin/sh
[ "$(stat -c %a "$1")" = 755 ] || exit 9
n=$(wc -l < "$1/manifest.tsv")
[ "$n" = 3 ] && [ -f "$1/cases/2.env" ] && [ -f "$1/env1/2.env1" ] || exit 9
grep -q "^1	batch/1$" "$1/manifest.tsv" || exit 9
for i in 0 1 2; do
  v=dg==
  [ "$i" = 1 ] && [ "$2" = env1 ] && v=dw==
  echo "{\"n\":$i,\"ok\":true,\"x\":false,\"vars\":{\"Sw==\":\"$v\"}}"
done
`
	if err := os.WriteFile(h, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	files := [][]byte{[]byte("K=v\n"), []byte("K=$x\n"), []byte("K=v\n")}
	got, err := Batch(h, files, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 {
		t.Fatalf("%d outcomes", len(got))
	}
	want := []reader.Kind{reader.Value, reader.Env, reader.Value}
	for i, o := range got {
		if !o.OK || len(o.Vars) != 1 || o.Vars[0].Key != "K" || o.Vars[0].Kind != want[i] {
			t.Errorf("case %d: %+v", i, o)
		}
	}
	// env0 alone: case 1 reads its env0 value, not Env.
	if got, err := BatchEnv0(h, files, false); err != nil || len(got) != 3 || got[1].Vars[0].Kind != reader.Value || got[1].Vars[0].Val != "v" {
		t.Errorf("BatchEnv0: %+v %v", got, err)
	}
	if _, err := Batch(h, files[:2], false); err == nil {
		t.Error("a harness that fails the shard must be an error")
	}
	if _, err := Batch(filepath.Join(dir, "missing"), files, false); err == nil {
		t.Error("a missing harness must be an error")
	}
}
