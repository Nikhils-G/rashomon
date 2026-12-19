// Tests of rashomon explain: the rules it names for demo.env with the real
// models, masking, a key no reader sets, a refused file, a bash command line,
// the JSON shape, and that its readings are check's readings.
package main

import (
	"encoding/json"
	"fmt"
	"math/rand"
	"strings"
	"testing"

	"github.com/Nikhils-G/rashomon/reader"
	"github.com/Nikhils-G/rashomon/report"
)

// block returns the lines of reader name's block in explain's text output.
func block(out, name string) string {
	_, rest, ok := strings.Cut(out, "\n"+name+": ")
	if !ok {
		return ""
	}
	b, _, _ := strings.Cut(rest, "\n\n")
	return b
}

func TestExplainPassword(t *testing.T) {
	realModels(t)
	out, errOut, code := runCLI("explain", demoEnv, "--key", "PASSWORD")
	if code != exitDiffer || errOut != "" {
		t.Fatalf("exit %d, stderr %q", code, errOut)
	}
	npm := block(out, "npm-dotenv")
	for _, want := range []string{"value len=4 ", "bytes 0-3", "starts     npm-dotenv/key (line 2)\n", "\n  ends       npm-dotenv/hash", "[^#\\r\\n]+ cannot take a '#'",
		"https://github.com/motdotla/dotenv/blob/v18.0.10/lib/main.js#L"} {
		if !strings.Contains(npm, want) {
			t.Errorf("npm-dotenv block lacks %q:\n%s", want, npm)
		}
	}
	if node := block(out, "node-env-file"); !strings.Contains(node, "node-env-file/hash") || !strings.Contains(node, "https://github.com/nodejs/node/blob/v24.19.0/") {
		t.Errorf("node-env-file block does not name its '#' rule:\n%s", node)
	}
	py := block(out, "python-dotenv")
	for _, want := range []string{"value len=11 ", "python-dotenv/unquoted", "https://github.com/theskumar/python-dotenv/blob/v1.2.4/"} {
		if !strings.Contains(py, want) {
			t.Errorf("python-dotenv block lacks %q:\n%s", want, py)
		}
	}
	if !strings.HasSuffix(out, "\nPASSWORD: differs\n") {
		t.Errorf("no verdict line:\n%s", out)
	}
}

func TestExplainMasking(t *testing.T) {
	realModels(t)
	secrets := []string{"hunter2-Zq8wX", "p@ss#word$1Kp", "caf\xc3\xa9-\xff-Rt", "\x1b]0;pwn\x07-Vm"}
	var body strings.Builder
	for i, s := range secrets {
		fmt.Fprintf(&body, "K%d=%s\nQ%d=\"%s\"\n", i, s, i, s)
	}
	f := writeEnv(t, body.String())
	for i := range secrets {
		for _, k := range []string{"K", "Q"} {
			for _, extra := range [][]string{nil, {"--json"}} {
				args := append([]string{"explain", f, "--key", fmt.Sprint(k, i)}, extra...)
				out, errOut, _ := runCLI(args...)
				terminalSafe(t, "explain", out+errOut)
				for _, s := range secrets {
					for _, form := range append(leaks(s), "hunter2", "word$1", "pwn") {
						if strings.Contains(out, form) || strings.Contains(errOut, form) {
							t.Errorf("%v: output holds value form %q:\n%s%s", args, form, out, errOut)
						}
					}
				}
			}
		}
	}
	// docker-run refuses the invalid UTF-8 above: this file has only valid UTF-8.
	f = writeEnv(t, "K0="+secrets[0]+"\nK3="+secrets[3]+"\n")
	out, _, _ := runCLI("explain", f, "--key", "K0", "--show-values", "--readers", "docker-run")
	if !strings.Contains(out, `value "hunter2-Zq8wX"`) || !strings.Contains(out, `bytes 0-12 "hunter2-Zq8wX"`) {
		t.Errorf("--show-values does not show the value and its bytes:\n%s", out)
	}
	out, _, _ = runCLI("explain", f, "--key", "K3", "--show-values", "--readers", "docker-run")
	terminalSafe(t, "explain --show-values", out)
	if !strings.Contains(out, `\x1b]0;pwn`) {
		t.Errorf("--show-values does not escape the value:\n%s", out)
	}
}

func TestExplainNotSetRefusedCommand(t *testing.T) {
	realModels(t)
	out, _, code := runCLI("explain", demoEnv, "--key", "NOBODY")
	if code != exitDiffer || strings.Count(out, ": not set\n  no line of the file assigns NOBODY\n") != len(reader.Names) {
		t.Errorf("a key no reader sets: exit %d\n%s", code, out)
	}
	// python-dotenv opens the file as strict UTF-8.
	bad := writeEnv(t, "A=1\nK=caf\xff\n")
	out, _, code = runCLI("explain", bad, "--key", "A", "--readers", "python-dotenv,docker-run")
	if py := block(out, "python-dotenv"); code != exitDiffer || !strings.HasPrefix(py, "refused\n  refuses file") || !strings.Contains(py, "python-dotenv/utf8") {
		t.Errorf("a refused file: exit %d\n%s", code, out)
	}
	out, _, code = runCLI("explain", demoEnv, "--key", "CMD", "--readers", "bash")
	if b := block(out, "bash"); code != exitDiffer || !strings.HasPrefix(b, "runs a command\n  runs a command  bash/cmdsubst (line 5)") {
		t.Errorf("a bash command line: exit %d\n%s", code, out)
	}
	// npm dotenv skips __proto__: its prototype setter swallows the assignment.
	proto := writeEnv(t, "A=1\n__proto__=x\n")
	out, _, _ = runCLI("explain", proto, "--key", "__proto__", "--readers", "npm-dotenv")
	if b := block(out, "npm-dotenv"); !strings.HasPrefix(b, "not set\n  skips line  npm-dotenv/proto (line 2)") {
		t.Errorf("a skipped line is not shown:\n%s", out)
	}
}

func TestExplainExitsAndUsage(t *testing.T) {
	realModels(t)
	plain := writeEnv(t, "K=plain\n")
	for _, c := range []struct {
		args []string
		want int
	}{
		{[]string{"explain", plain, "--key", "K"}, exitAgree},
		{[]string{"explain", "--key", "K", plain, "--json"}, exitAgree},
		{[]string{"explain", plain}, exitUsage},
		{[]string{"explain", plain, "--key", "K", "--readers", "nope"}, exitUsage},
		{[]string{"explain", plain, "--key", "K", "--readers", ""}, exitUsage},
		{[]string{"explain", plain + ".missing", "--key", "K"}, exitInput},
		{[]string{"explain", plain, "--key", "K", "--max-bytes", "3"}, exitLimit},
		{[]string{"explain", plain, "--key", "K", "--max-bytes", "0"}, exitUsage},
		{[]string{"explain", "-h"}, exitAgree},
	} {
		if _, errOut, code := runCLI(c.args...); code != c.want {
			t.Errorf("%q: exit %d, want %d; %s", c.args, code, c.want, errOut)
		}
	}
}

func TestExplainJSON(t *testing.T) {
	realModels(t)
	for _, show := range []bool{false, true} {
		args := []string{"explain", demoEnv, "--key", "PASSWORD", "--json"}
		if show {
			args = append(args, "--show-values")
		}
		out, errOut, code := runCLI(args...)
		if code != exitDiffer {
			t.Fatalf("exit %d %s", code, errOut)
		}
		var doc struct {
			Path, Key       string
			KeyB64          string `json:"key_b64"`
			Values, Verdict string
			Readings        []struct {
				Reader, Status, FP string
				Len                *int
				Value              *string
				ValueB64           *string `json:"value_b64"`
				More               int     `json:"more_skipped"`
				Causes             []struct {
					Event      string
					Line       int
					From, To   *int
					Bytes      *string
					Rule, Text string
					Source     string
				}
			}
		}
		dec := json.NewDecoder(strings.NewReader(out))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&doc); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		if doc.Key != "PASSWORD" || doc.Verdict != "differs" || len(doc.Readings) != len(reader.Names) {
			t.Fatalf("header: %+v", doc)
		}
		for _, r := range doc.Readings {
			if r.Reader != "npm-dotenv" {
				continue
			}
			if r.Status != "value" || *r.Len != 4 || (r.FP == "") == !show || (r.Value != nil) != show {
				t.Errorf("show=%v: npm-dotenv reading %+v", show, r)
			}
			evs := []string{}
			for _, c := range r.Causes {
				evs = append(evs, c.Event)
				if c.Line != 2 || c.Text == "" || !strings.HasPrefix(c.Source, "https://github.com/motdotla/dotenv/blob/v18.0.10/") {
					t.Errorf("cause %+v", c)
				}
				if c.Event == "bytes" && (*c.From != 0 || *c.To != 4 || (c.Bytes != nil) != show) {
					t.Errorf("byte range %+v", c)
				}
			}
			if strings.Join(evs, " ") != "begin bytes commit" {
				t.Errorf("events %v", evs)
			}
		}
	}
}

// TestExplainMatchesCheck: on random files over the bytes that matter, every
// reader's reading of every key (and of a key nobody sets) is check's reading.
func TestExplainMatchesCheck(t *testing.T) {
	realModels(t)
	ms := reader.All()
	rng := rand.New(rand.NewSource(1))
	const alphabet = "AB=\n \t#\"'$(){}\\:x;|-e"
	n := 400
	if testing.Short() {
		n = 60
	}
	for i := 0; i < n; i++ {
		src := make([]byte, 1+rng.Intn(24))
		for j := range src {
			src[j] = alphabet[rng.Intn(len(alphabet))]
		}
		rep := report.Build(src, ms)
		for _, row := range rep.Keys {
			for _, g := range row.Groups {
				for _, name := range g.Readers {
					m, _ := reader.Get(name)
					if got := explainKey(m, src, row.Key).Reading; got != g.Reading {
						t.Errorf("%q key %q %s: explain %v, check %v", src, row.Key, name, got, g.Reading)
					}
				}
			}
		}
		// A key no reader commits has no check row; check's rule for it
		// (report keyReading with no commit) is refused, unknown or not set.
		for _, m := range ms {
			o, want := reader.Run(m, src), report.NotSet
			switch {
			case !o.OK:
				want = report.Refused
			case o.Unknown:
				want = report.Unknown
			}
			if got := explainKey(m, src, "NOBODY").Reading; got.Status != want {
				t.Errorf("%q key NOBODY %s: explain %v, want %v", src, m.Name(), got, want)
			}
		}
	}
}
