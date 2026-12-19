// Command effect is the host half of the bash harness (oracle/harness/bash).
// It never executes case content: it only reads shard files and the frames that
// oracle/sh2/worker prints from inside the sandbox container.
//
//	effect json <shard> env0|env1              frames on stdin -> harness JSON lines (docs/PROTOCOL.md)
//	effect kat <kat.jsonl> <harness> [repeat]  run a known-answer file through the harness, compare, time it
package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Nikhils-G/rashomon/oracle/sh"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "effect:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	switch {
	case len(args) == 3 && args[0] == "json" && validMode(args[2]):
		return toJSON(args[1], args[2], os.Stdin, os.Stdout)
	case (len(args) == 3 || len(args) == 4) && args[0] == "kat":
		repeat := 1
		if len(args) == 4 {
			var err error
			if repeat, err = strconv.Atoi(args[3]); err != nil || repeat < 1 {
				return fmt.Errorf("bad repeat %q", args[3])
			}
		}
		return kat(args[1], args[2], repeat)
	}
	return fmt.Errorf("usage: effect json <shard> env0|env1 | kat <kat.jsonl> <harness> [repeat]")
}

func validMode(m string) bool { return m == "env0" || m == "env1" }

// toJSON checks that every case has exactly one frame before writing anything,
// so a crashed worker never yields a partial, plausible-looking output.
func toJSON(shard, mode string, in io.Reader, out io.Writer) error {
	ns, err := sh.Manifest(shard)
	if err != nil {
		return err
	}
	frames, err := sh.ParseFrames(in)
	if err != nil {
		return err
	}
	nbase := 0
	for id, f := range frames {
		if strings.HasPrefix(id, "base") {
			nbase++
			if f.Status != "ok" || f.X {
				return fmt.Errorf("baseline run failed: %+v", f)
			}
		}
	}
	if len(frames) != len(ns)+nbase {
		return fmt.Errorf("%d frames for %d cases", len(frames), len(ns))
	}
	bl, err := sh.BaselineEnv(shard, mode, ns)
	if err != nil {
		return err
	}
	baseStart := sh.EnvMap(bl)
	var buf bytes.Buffer
	for _, n := range ns {
		f, ok := frames[n]
		bf, okb := frames["base"+f.Slot]
		if !ok || !okb {
			return fmt.Errorf("no result or no baseline for case %s", n)
		}
		env, err := sh.CaseEnv(shard, mode, n)
		if err != nil {
			return err
		}
		ln := sh.Effect(f, sh.EnvMap(env), baseStart, bf.Env)
		ln.N, _ = strconv.ParseUint(n, 10, 64)
		b, err := json.Marshal(ln)
		if err != nil {
			return err
		}
		buf.Write(append(b, '\n'))
	}
	_, err = out.Write(buf.Bytes())
	return err
}

// katCase is one line of oracle/kat/bash.jsonl.
type katCase struct {
	Name string            `json:"name"`
	File []byte            `json:"file"` // base64 in JSON
	Env  string            `json:"env"`
	Env1 map[string]string `json:"env1"`
	Want struct {
		OK   bool               `json:"ok"`
		X    bool               `json:"x"`
		Vars map[string]*string `json:"vars"`
	} `json:"want"`
	Why string `json:"why"`
}

// kat writes one scratch shard per env (each case repeated), runs the harness on
// it, compares every line with "want" and prints the throughput.
func kat(katFile, harness string, repeat int) error {
	b, err := os.ReadFile(katFile)
	if err != nil {
		return err
	}
	var cases []katCase
	for i, line := range bytes.Split(bytes.TrimSpace(b), []byte("\n")) {
		var c katCase
		if err := json.Unmarshal(line, &c); err != nil || !validMode(c.Env) {
			return fmt.Errorf("%s line %d: bad case (%v)", katFile, i+1, err)
		}
		cases = append(cases, c)
	}
	fails := 0
	for _, mode := range []string{"env0", "env1"} {
		dir, err := os.MkdirTemp("", "rashomon-kat-")
		if err != nil {
			return err
		}
		defer os.RemoveAll(dir)
		var idx []int // shard n -> case index
		var mf strings.Builder
		os.Mkdir(filepath.Join(dir, "cases"), 0o755)
		os.Mkdir(filepath.Join(dir, "env1"), 0o755)
		for r := 0; r < repeat; r++ {
			for i, c := range cases {
				if c.Env != mode {
					continue
				}
				n := len(idx)
				idx = append(idx, i)
				fmt.Fprintf(&mf, "%d\tKAT/%07d\n", n, i)
				os.WriteFile(filepath.Join(dir, "cases", fmt.Sprint(n)+".env"), c.File, 0o644)
				var e1 []string
				for k, v := range c.Env1 {
					e1 = append(e1, k+"="+v+"\x00")
				}
				sort.Strings(e1)
				os.WriteFile(filepath.Join(dir, "env1", fmt.Sprint(n)+".env1"), []byte(strings.Join(e1, "")), 0o644)
			}
		}
		if len(idx) == 0 {
			continue
		}
		if err := os.WriteFile(filepath.Join(dir, "manifest.tsv"), []byte(mf.String()), 0o644); err != nil {
			return err
		}
		os.Chmod(dir, 0o755) // the sandbox user (65534) must read the shard
		t0 := time.Now()
		cmd := exec.Command(harness, dir, mode)
		cmd.Stderr = os.Stderr
		out, err := cmd.Output()
		if err != nil {
			return fmt.Errorf("harness %s: %v", mode, err)
		}
		el := time.Since(t0).Seconds()
		lines := bytes.Split(bytes.TrimSpace(out), []byte("\n"))
		if len(lines) != len(idx) {
			return fmt.Errorf("%s: %d lines for %d cases", mode, len(lines), len(idx))
		}
		for n, raw := range lines {
			var got sh.Line
			if err := json.Unmarshal(raw, &got); err != nil || got.N != uint64(n) {
				return fmt.Errorf("%s: bad line %d: %s", mode, n, raw)
			}
			c := cases[idx[n]]
			if got.OK != c.Want.OK || got.X != c.Want.X || !sameVars(got.Vars, c.Want.Vars) {
				fails++
				if n < len(idx)/repeat { // report each case once, not once per repeat
					fmt.Printf("FAIL %s %s\n  want ok=%v x=%v %s\n  got  ok=%v x=%v %s  err=%q\n", mode, c.Name,
						c.Want.OK, c.Want.X, showVars(c.Want.Vars), got.OK, got.X, showVars(got.Vars), got.Err)
				}
			}
		}
		fmt.Printf("%s: %d cases in %.2fs = %.0f cases/s (one container, including start-up and build)\n",
			mode, len(idx), el, float64(len(idx))/el)
	}
	if fails > 0 {
		return fmt.Errorf("%d known-answer mismatches", fails)
	}
	fmt.Println("all known answers match")
	return nil
}

func sameVars(a, b map[string]*string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, av := range a {
		bv, ok := b[k]
		if !ok || (av == nil) != (bv == nil) || av != nil && *av != *bv {
			return false
		}
	}
	return true
}

// showVars decodes vars for a readable failure message.
func showVars(m map[string]*string) string {
	var parts []string
	for k, v := range m {
		kb, _ := base64.StdEncoding.DecodeString(k)
		if v == nil {
			parts = append(parts, strconv.Quote(string(kb))+"=null")
			continue
		}
		vb, _ := base64.StdEncoding.DecodeString(*v)
		parts = append(parts, strconv.Quote(string(kb))+"="+strconv.Quote(string(vb)))
	}
	sort.Strings(parts)
	return "{" + strings.Join(parts, " ") + "}"
}
