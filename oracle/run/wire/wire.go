// Package wire is the driver side of the harness wire format in
// docs/PROTOCOL.md ("Environments" and "Harness wire format"): it writes shard
// directories, builds env1, runs one harness on one shard and reads its output
// strictly. oracle/run (the driver) and oracle/katrun (the known-answer test)
// both use it, so the two can never disagree about the format.
package wire

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// Case is one file of a shard.
type Case struct {
	ID   string // corpus case id, for example "A/0000421"
	File []byte // exact case bytes
	Env1 []byte // env1 file: NAME=VALUE entries separated by NUL
}

// Result is one harness output line, with keys and values decoded to bytes.
type Result struct {
	N    int
	OK   bool
	X    bool
	Vars map[string]*string // nil value: key present without a value
	Err  string             // free text from the harness, never compared
}

var ident = regexp.MustCompile(`[A-Za-z_][A-Za-z0-9_]*`)

// baseNames are the env1 names every case gets: the 363 identifiers over
// {a,n,r} of length 1 to 5, plus K Z x K1 K2 A B HOME (PROTOCOL "Environments").
var baseNames = func() map[string]bool {
	m := map[string]bool{}
	words := []string{""}
	for l := 1; l <= 5; l++ {
		var next []string
		for _, w := range words {
			for _, c := range "anr" {
				next = append(next, w+string(c))
			}
		}
		for _, w := range next {
			m[w] = true
		}
		words = next
	}
	for _, w := range []string{"K", "Z", "x", "K1", "K2", "A", "B", "HOME"} {
		m[w] = true
	}
	return m
}()

// MaxEnv1Name is the longest word env1 sets. Linux execve refuses any one
// environment string over 128 KiB (MAX_ARG_STRLEN), and "<name>=v1_<name>"
// for a 64 KiB word (testdata/hostile/size/line-65536.env) is over it, so the
// bash sandbox could not start at all. Longer words are simply unset in env1,
// for every reader alike.
const MaxEnv1Name = 1024

// Env1Names is the sorted set of names env1 sets for a case file: every
// identifier-like word in the bytes of at most MaxEnv1Name bytes, plus the
// base names.
func Env1Names(file []byte) []string {
	set := make(map[string]bool, len(baseNames)+8)
	for w := range baseNames {
		set[w] = true
	}
	for _, w := range ident.FindAll(file, -1) {
		if len(w) <= MaxEnv1Name {
			set[string(w)] = true
		}
	}
	names := make([]string, 0, len(set))
	for w := range set {
		names = append(names, w)
	}
	sort.Strings(names)
	return names
}

// Env1 is the env1 file for a case: each name set to the plain token v1_<name>.
func Env1(file []byte) []byte {
	m := map[string]string{}
	for _, n := range Env1Names(file) {
		m[n] = "v1_" + n
	}
	return EncodeEnv(m)
}

// EncodeEnv writes NAME=VALUE entries sorted by name and separated (not
// terminated) by NUL, as PROTOCOL says.
func EncodeEnv(m map[string]string) []byte {
	names := make([]string, 0, len(m))
	for n := range m {
		names = append(names, n)
	}
	sort.Strings(names)
	var b bytes.Buffer
	for i, n := range names {
		if i > 0 {
			b.WriteByte(0)
		}
		b.WriteString(n + "=" + m[n])
	}
	return b.Bytes()
}

// WriteShard writes manifest.tsv, cases/<n>.env and env1/<n>.env1 into dir,
// numbering cases 0..len-1 in the order given.
func WriteShard(dir string, cases []Case) error {
	// Harness containers read the shard as user 65534; os.MkdirTemp makes 0700.
	if err := os.Chmod(dir, 0o755); err != nil {
		return err
	}
	for _, sub := range []string{"cases", "env1"} {
		if err := os.MkdirAll(filepath.Join(dir, sub), 0o755); err != nil {
			return err
		}
	}
	var man bytes.Buffer
	for n, c := range cases {
		fmt.Fprintf(&man, "%d\t%s\n", n, c.ID)
		if err := os.WriteFile(filepath.Join(dir, "cases", strconv.Itoa(n)+".env"), c.File, 0o644); err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(dir, "env1", strconv.Itoa(n)+".env1"), c.Env1, 0o644); err != nil {
			return err
		}
	}
	return os.WriteFile(filepath.Join(dir, "manifest.tsv"), man.Bytes(), 0o644)
}

// Run runs harness on a shard of n cases under nice and parses its output.
// allowX is true only for bash: any other reader saying x:true is an error.
func Run(ctx context.Context, harness, shard, env string, n int, allowX bool) ([]Result, error) {
	cmd := exec.CommandContext(ctx, "nice", "-n", "10", harness, shard, env)
	var out, errb bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errb
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("%s %s: %v; stderr: %s", filepath.Base(harness), env, err, tail(errb.Bytes()))
	}
	rs, err := Parse(out.Bytes(), n, allowX)
	if err != nil {
		return nil, fmt.Errorf("%s %s: %w", filepath.Base(harness), env, err)
	}
	return rs, nil
}

func tail(b []byte) string {
	if len(b) > 2000 {
		b = b[len(b)-2000:]
	}
	return strings.TrimSpace(string(b))
}

type line struct {
	N    *int            `json:"n"`
	OK   *bool           `json:"ok"`
	X    *bool           `json:"x"`
	Vars json.RawMessage `json:"vars"`
	Err  *string         `json:"err"`
}

// Parse reads harness stdout: exactly n lines, each ending in "\n", with n
// counting 0,1,2... A missing field, an unknown field, a duplicate or
// non-canonical base64 key, ok:false with vars, or x:true when !allowX is an error.
func Parse(out []byte, n int, allowX bool) ([]Result, error) {
	if n == 0 && len(out) == 0 {
		return nil, nil
	}
	if len(out) == 0 || out[len(out)-1] != '\n' {
		return nil, errors.New("output does not end with a newline")
	}
	lines := bytes.Split(out[:len(out)-1], []byte("\n"))
	if len(lines) != n {
		return nil, fmt.Errorf("got %d lines, want %d", len(lines), n)
	}
	rs := make([]Result, n)
	for i, l := range lines {
		r, err := parseLine(l, allowX)
		if err != nil {
			return nil, fmt.Errorf("line %d: %w", i+1, err)
		}
		if r.N != i {
			return nil, fmt.Errorf("line %d: n=%d, want %d (manifest order)", i+1, r.N, i)
		}
		rs[i] = r
	}
	return rs, nil
}

func parseLine(l []byte, allowX bool) (Result, error) {
	var w line
	dec := json.NewDecoder(bytes.NewReader(l))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&w); err != nil {
		return Result{}, err
	}
	if _, err := dec.Token(); err != io.EOF {
		return Result{}, errors.New("trailing data after the JSON object")
	}
	if w.N == nil || w.OK == nil || w.X == nil || w.Vars == nil {
		return Result{}, errors.New("missing n, ok, x or vars")
	}
	if *w.X && !allowX {
		return Result{}, errors.New("x:true from a reader that is not bash")
	}
	vars, err := parseVars(w.Vars)
	if err != nil {
		return Result{}, err
	}
	if !*w.OK && len(vars) > 0 {
		return Result{}, errors.New("ok:false with vars")
	}
	r := Result{N: *w.N, OK: *w.OK, X: *w.X, Vars: vars}
	if w.Err != nil {
		r.Err = *w.Err
	}
	return r, nil
}

// parseVars walks the vars object token by token, because encoding/json would
// silently keep the last of two equal keys.
func parseVars(raw json.RawMessage) (map[string]*string, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	if t, err := dec.Token(); err != nil || t != json.Delim('{') {
		return nil, errors.New("vars is not an object")
	}
	vars := map[string]*string{}
	for dec.More() {
		t, err := dec.Token()
		if err != nil {
			return nil, err
		}
		key, err := decodeB64(t.(string)) // object keys are always strings
		if err != nil {
			return nil, fmt.Errorf("key: %w", err)
		}
		if _, dup := vars[key]; dup {
			return nil, fmt.Errorf("duplicate key %q", key)
		}
		t, err = dec.Token()
		if err != nil {
			return nil, err
		}
		switch v := t.(type) {
		case nil:
			vars[key] = nil
		case string:
			val, err := decodeB64(v)
			if err != nil {
				return nil, fmt.Errorf("value of %q: %w", key, err)
			}
			vars[key] = &val
		default:
			return nil, fmt.Errorf("value of %q is neither a base64 string nor null", key)
		}
	}
	return vars, nil
}

// decodeB64 accepts only canonical standard base64 (re-encoding gives the
// same text), so one byte string has exactly one spelling on the wire.
func decodeB64(s string) (string, error) {
	b, err := base64.StdEncoding.DecodeString(s)
	if err != nil {
		return "", err
	}
	if base64.StdEncoding.EncodeToString(b) != s {
		return "", fmt.Errorf("non-canonical base64 %q", s)
	}
	return string(b), nil
}
