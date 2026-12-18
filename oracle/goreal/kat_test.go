// Replays oracle/kat/compose.jsonl and oracle/kat/docker-run.jsonl through
// runShard, the same code the harness binary runs, and compares every case.
package main

import (
	"bufio"
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/sirupsen/logrus"
)

type kat struct {
	Name string            `json:"name"`
	File string            `json:"file"`
	Env  string            `json:"env"`
	Env1 map[string]string `json:"env1"`
	Want line              `json:"want"`
	Why  string            `json:"why"`
}

func TestKAT(t *testing.T) {
	logrus.SetOutput(io.Discard) // as main does
	for _, reader := range []string{"compose", "docker-run"} {
		t.Run(reader, func(t *testing.T) {
			f, err := os.Open(filepath.Join("..", "kat", reader+".jsonl"))
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			var kats []kat
			sc := bufio.NewScanner(f)
			for sc.Scan() {
				var k kat
				if err := json.Unmarshal(sc.Bytes(), &k); err != nil {
					t.Fatal(err)
				}
				kats = append(kats, k)
			}
			if len(kats) < 25 {
				t.Fatalf("only %d KAT cases", len(kats))
			}
			for _, env := range []string{"env0", "env1"} {
				// One shard per env, holding just that env's cases, run like the driver does.
				shard := t.TempDir()
				var man strings.Builder
				var idx []int
				for i, k := range kats {
					if k.Env != env {
						continue
					}
					src, err := base64.StdEncoding.DecodeString(k.File)
					if err != nil {
						t.Fatal(err)
					}
					writeFile(t, filepath.Join(shard, "cases", fmt.Sprint(i)+".env"), src)
					var e1 []byte
					for name, v := range k.Env1 {
						e1 = append(append(e1, name+"="+v...), 0)
					}
					writeFile(t, filepath.Join(shard, "env1", fmt.Sprint(i)+".env1"), e1)
					fmt.Fprintf(&man, "%d\tKAT/%07d\n", i, i)
					idx = append(idx, i)
				}
				writeFile(t, filepath.Join(shard, "manifest.tsv"), []byte(man.String()))
				var out bytes.Buffer
				if err := runShard(&out, reader, shard, env); err != nil {
					t.Fatal(err)
				}
				got := strings.Split(strings.TrimSuffix(out.String(), "\n"), "\n")
				if len(idx) > 0 && len(got) != len(idx) {
					t.Fatalf("%s: %d lines for %d cases", env, len(got), len(idx))
				}
				for j, i := range idx {
					var g line
					if err := json.Unmarshal([]byte(got[j]), &g); err != nil {
						t.Fatal(err)
					}
					w := kats[i].Want
					if g.N != i || g.OK != w.OK || g.X != w.X || !reflect.DeepEqual(g.Vars, w.Vars) {
						t.Errorf("%s (%s): got %s, want ok=%v vars=%v (%s)", kats[i].Name, env, got[j], w.OK, show(w.Vars), kats[i].Why)
					}
				}
			}
		})
	}
}

func show(m map[string]*string) string {
	b, _ := json.Marshal(m)
	return string(b)
}

func writeFile(t *testing.T, path string, b []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, b, 0o644); err != nil {
		t.Fatal(err)
	}
}
