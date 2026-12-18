//go:build real

// Known-answer test: runs every oracle/harness/<reader> on its hand-written
// oracle/kat/<reader>.jsonl (format in the d-* harness tasks) through the
// same wire code as the driver, and compares the raw harness answer with the
// expected one. A negative control flips one expected byte and requires the
// comparison to fail, so a comparator that accepts everything cannot pass.
//
// Run: go test -tags real -count=1 ./oracle/katrun   (needs docker for bash)
package katrun

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"testing"
	"time"

	"github.com/Nikhils-G/rashomon/oracle/run/wire"
	"github.com/Nikhils-G/rashomon/reader"
)

const root = "../.."

type want struct {
	OK   *bool              `json:"ok"`
	X    *bool              `json:"x"`
	Vars map[string]*string `json:"vars"` // base64 here, decoded by load
}

type katCase struct {
	Name string            `json:"name"`
	File string            `json:"file"`
	Env  string            `json:"env"`
	Env1 map[string]string `json:"env1"`
	Want want              `json:"want"`
	Why  string            `json:"why"`
}

func TestKAT(t *testing.T) {
	for _, r := range reader.Names {
		r := r
		t.Run(r, func(t *testing.T) {
			kat := filepath.Join(root, "oracle", "kat", r+".jsonl")
			harness := filepath.Join(root, "oracle", "harness", r)
			if _, err := os.Stat(kat); err != nil {
				t.Skipf("no %s yet", kat)
			}
			if _, err := os.Stat(harness); err != nil {
				t.Skipf("no %s yet", harness)
			}
			cases := load(t, kat)
			t.Logf("%d known answers", len(cases))
			var checked bool
			for _, env := range []string{"env0", "env1"} {
				var sel []katCase
				for _, c := range cases {
					if c.Env == env {
						sel = append(sel, c)
					}
				}
				if len(sel) == 0 {
					continue
				}
				got := runHarness(t, r, harness, env, sel)
				for i, c := range sel {
					if d := diff(got[i], c.Want); d != "" {
						t.Errorf("%s (%s): %s\n  why: %s", c.Name, env, d, c.Why)
					}
				}
				if !checked {
					checked = true
					bad := flipOneByte(sel[0].Want)
					if diff(got[0], bad) == "" {
						t.Errorf("negative control: %s still matches after one expected byte was flipped", sel[0].Name)
					}
				}
			}
		})
	}
}

// load reads a KAT file strictly and decodes the base64 in want.vars.
func load(t *testing.T, path string) []katCase {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var cases []katCase
	sc := bufio.NewScanner(f)
	sc.Buffer(nil, 1<<24)
	for ln := 1; sc.Scan(); ln++ {
		var c katCase
		dec := json.NewDecoder(bytes.NewReader(sc.Bytes()))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&c); err != nil {
			t.Fatalf("%s:%d: %v", path, ln, err)
		}
		if c.Name == "" || c.Why == "" || c.Want.OK == nil || c.Want.X == nil || c.Want.Vars == nil ||
			(c.Env != "env0" && c.Env != "env1") || (c.Env == "env0" && c.Env1 != nil) {
			t.Fatalf("%s:%d: needs name, why, env0|env1, want.ok/x/vars, and env1 only for env1", path, ln)
		}
		vars := map[string]*string{}
		for k, v := range c.Want.Vars {
			key, err := base64.StdEncoding.DecodeString(k)
			if err != nil {
				t.Fatalf("%s:%d: key %q: %v", path, ln, k, err)
			}
			if v == nil {
				vars[string(key)] = nil
				continue
			}
			val, err := base64.StdEncoding.DecodeString(*v)
			if err != nil {
				t.Fatalf("%s:%d: value of %q: %v", path, ln, key, err)
			}
			s := string(val)
			vars[string(key)] = &s
		}
		c.Want.Vars = vars
		cases = append(cases, c)
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	return cases
}

func runHarness(t *testing.T, r, harness, env string, sel []katCase) []wire.Result {
	t.Helper()
	cs := make([]wire.Case, len(sel))
	for i, c := range sel {
		file, err := base64.StdEncoding.DecodeString(c.File)
		if err != nil {
			t.Fatalf("%s: file: %v", c.Name, err)
		}
		cs[i] = wire.Case{ID: fmt.Sprintf("K/%07d", i), File: file}
		if env == "env1" {
			cs[i].Env1 = wire.EncodeEnv(c.Env1)
		}
	}
	dir := t.TempDir()
	if err := wire.WriteShard(dir, cs); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	got, err := wire.Run(ctx, harness, dir, env, len(cs), r == "bash")
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// diff describes how a harness answer differs from the expected one ("" if equal).
func diff(g wire.Result, w want) string {
	if g.OK != *w.OK || g.X != *w.X {
		return fmt.Sprintf("ok/x = %v/%v, want %v/%v", g.OK, g.X, *w.OK, *w.X)
	}
	if show(g.Vars) != show(w.Vars) {
		return fmt.Sprintf("vars = %s, want %s", show(g.Vars), show(w.Vars))
	}
	return ""
}

// show prints vars in key order with Go quoting, so any byte is visible.
func show(vs map[string]*string) string {
	keys := make([]string, 0, len(vs))
	for k := range vs {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b bytes.Buffer
	for _, k := range keys {
		if vs[k] == nil {
			fmt.Fprintf(&b, "%q:null ", k)
		} else {
			fmt.Fprintf(&b, "%q:%q ", k, *vs[k])
		}
	}
	return b.String()
}

// flipOneByte returns a copy of w with one byte changed: the first byte of the
// first non-empty value, else of the first non-empty key, else ok itself.
func flipOneByte(w want) want {
	keys := make([]string, 0, len(w.Vars))
	for k := range w.Vars {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := want{OK: w.OK, X: w.X, Vars: map[string]*string{}}
	for k, v := range w.Vars {
		out.Vars[k] = v
	}
	for _, k := range keys {
		if v := w.Vars[k]; v != nil && *v != "" {
			s := string([]byte{(*v)[0] ^ 1}) + (*v)[1:]
			out.Vars[k] = &s
			return out
		}
	}
	for _, k := range keys {
		if k != "" {
			out.Vars[string([]byte{k[0] ^ 1})+k[1:]] = w.Vars[k]
			delete(out.Vars, k)
			return out
		}
	}
	notOK := !*w.OK
	out.OK = &notOK
	return out
}
