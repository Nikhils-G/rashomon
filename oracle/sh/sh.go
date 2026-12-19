// Package sh holds the parts of the bash harness shared by the in-container
// worker (oracle/sh2/worker) and the host-side converter (oracle/sh/effect):
// the shard layout and envs of docs/PROTOCOL.md, the NUL-framed record the
// worker prints, and the effect rule. Nothing here executes case content.
//
// Effect rule (task h-bash): the effect is dumpenv's output minus the starting
// environment, judged against a baseline run of an empty file. The baseline
// runs once per call, with the union of every case's starting entries. A key
// is "touched" by bash itself when the baseline's dump differs from its start
// (PWD, OLDPWD, SHLVL, _); for a touched key the expected value is the
// baseline's, for any other key the case's own starting value.
package sh

import (
	"bufio"
	"encoding/base64"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// BaseEnv starts every case. /mnt is an empty, root-owned dir in the read-only
// bash image, so PATH finds no commands (docs/PROTOCOL.md "Environments").
var BaseEnv = []string{"LC_ALL=C", "PATH=/mnt"}

// Manifest returns the case numbers of shard/manifest.tsv in order.
func Manifest(shard string) ([]string, error) {
	b, err := os.ReadFile(filepath.Join(shard, "manifest.tsv"))
	if err != nil {
		return nil, err
	}
	var ns []string
	for _, line := range strings.Split(strings.TrimSuffix(string(b), "\n"), "\n") {
		n, _, ok := strings.Cut(line, "\t")
		if _, err := strconv.ParseUint(n, 10, 64); !ok || err != nil {
			return nil, fmt.Errorf("bad manifest line %q", line)
		}
		ns = append(ns, n)
	}
	return ns, nil
}

// CaseEnv is the exact environment case n starts with: BaseEnv, then for env1
// the entries of env1/<n>.env1 (a later entry overrides an earlier one).
func CaseEnv(shard, mode, n string) ([]string, error) {
	env := append([]string(nil), BaseEnv...)
	if mode == "env0" {
		return env, nil
	}
	b, err := os.ReadFile(filepath.Join(shard, "env1", n+".env1"))
	if err != nil {
		return nil, err
	}
	for _, e := range strings.Split(string(b), "\x00") {
		if e != "" {
			env = append(env, e)
		}
	}
	return Dedup(env), nil
}

// Dedup keeps the last entry per name, in first-seen order, so the process
// gets exactly what EnvMap describes.
func Dedup(env []string) []string {
	m := EnvMap(env)
	var out []string
	for _, e := range env {
		k, _, _ := strings.Cut(e, "=")
		if v, ok := m[k]; ok {
			out = append(out, k+"="+v)
			delete(m, k)
		}
	}
	return out
}

// EnvMap reads an entry list; a later entry overrides an earlier one.
func EnvMap(entries []string) map[string]string {
	m := map[string]string{}
	for _, e := range entries {
		k, v, _ := strings.Cut(e, "=")
		m[k] = v
	}
	return m
}

// BaselineEnv is the union of all cases' starting entries, first value per name.
// shortcut: assumes one value per name across a shard (true for the driver's
// v1_<name> tokens); a name with two values in one shard gets one baseline.
func BaselineEnv(shard, mode string, ns []string) ([]string, error) {
	seen := map[string]bool{}
	var out []string
	for _, n := range ns {
		env, err := CaseEnv(shard, mode, n)
		if err != nil {
			return nil, err
		}
		for _, e := range env {
			k, _, _ := strings.Cut(e, "=")
			if !seen[k] {
				seen[k] = true
				out = append(out, e)
			}
		}
	}
	return out, nil
}

// Frame is one worker record: id\0slot\0status\0x\0err\0 (NAME\0VALUE\0)* \0.
// The id is a case number, or "base" for a slot's baseline run; the worker runs
// several slots (own working dir each) in parallel. Status is ok, refused (bash's
// "cannot execute binary file") or nodump (the shell ended or was killed before
// dumpenv ran); only ok frames carry pairs.
type Frame struct {
	Slot   string
	Status string
	X      bool
	Err    string
	Env    map[string]string
}

// AppendFrame encodes a frame; dump is dumpenv's raw output (ok frames only).
func AppendFrame(b []byte, id, slot, status string, x bool, err string, dump []byte) []byte {
	xs := "0"
	if x {
		xs = "1"
	}
	for _, f := range []string{id, slot, status, xs, err} {
		b = append(append(b, f...), 0)
	}
	if status == "ok" {
		b = append(b, dump...)
	}
	return append(b, 0)
}

// ParseFrames reads frames until EOF, keyed by id ("base<slot>" for baselines).
func ParseFrames(r io.Reader) (map[string]Frame, error) {
	br := bufio.NewReaderSize(r, 1<<20)
	field := func() (string, error) {
		s, err := br.ReadString(0)
		if err != nil {
			return s, err
		}
		return s[:len(s)-1], nil
	}
	frames := map[string]Frame{}
	for {
		id, err := field()
		if err == io.EOF && id == "" {
			return frames, nil
		}
		if err != nil {
			return nil, fmt.Errorf("truncated frame stream: %v", err)
		}
		var hdr [4]string
		for i := range hdr {
			if hdr[i], err = field(); err != nil {
				return nil, fmt.Errorf("frame %s: truncated header", id)
			}
		}
		f := Frame{Slot: hdr[0], Status: hdr[1], X: hdr[2] == "1", Err: hdr[3], Env: map[string]string{}}
		if id == "base" {
			id += f.Slot
		}
		if f.Status != "ok" && f.Status != "refused" && f.Status != "nodump" || hdr[2] != "0" && hdr[2] != "1" {
			return nil, fmt.Errorf("frame %s: bad header %q", id, hdr)
		}
		for {
			k, err := field()
			if err != nil {
				return nil, fmt.Errorf("frame %s: truncated env", id)
			}
			if k == "" {
				break
			}
			if f.Status != "ok" {
				return nil, fmt.Errorf("frame %s: env in a %s frame", id, f.Status)
			}
			v, err := field()
			if err != nil {
				return nil, fmt.Errorf("frame %s: truncated env", id)
			}
			f.Env[k] = v
		}
		if _, dup := frames[id]; dup {
			return nil, fmt.Errorf("frame %s twice", id)
		}
		frames[id] = f
	}
}

// Line is one harness output line (docs/PROTOCOL.md "Harness wire format").
type Line struct {
	N    uint64             `json:"n"`
	OK   bool               `json:"ok"`
	X    bool               `json:"x"`
	Vars map[string]*string `json:"vars"`
	Err  string             `json:"err,omitempty"`
}

// Effect turns a frame into a harness line. start is the case's own starting
// env, baseStart the baseline's starting env and base the baseline's dump.
func Effect(f Frame, start, baseStart, base map[string]string) Line {
	ln := Line{OK: f.Status == "ok", X: f.X, Vars: map[string]*string{}, Err: f.Err}
	if !ln.OK {
		return ln
	}
	expected := func(k string) (string, bool) {
		bv, inB := base[k]
		sv, inS := baseStart[k]
		if inB != inS || bv != sv { // bash itself set or changed k
			return bv, inB
		}
		v, ok := start[k]
		return v, ok
	}
	for k, v := range f.Env {
		if ev, ok := expected(k); !ok || ev != v {
			val := base64.StdEncoding.EncodeToString([]byte(v))
			ln.Vars[base64.StdEncoding.EncodeToString([]byte(k))] = &val
		}
	}
	var unset []string
	for k := range start {
		if _, ok := f.Env[k]; !ok {
			if _, want := expected(k); want {
				unset = append(unset, k)
			}
		}
	}
	if len(unset) > 0 { // the wire format has no "unset", so it only shows in err
		sort.Strings(unset)
		ln.Err += "unset " + strings.Join(unset, " ") + "; "
	}
	return ln
}
