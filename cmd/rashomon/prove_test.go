// Tests of rashomon prove. The SAT and UNDECIDED cases use the toy readers
// this test binary registers (check_test.go); the IMPOSSIBLE case swaps the
// real docker-run and npm-dotenv models in for its duration, because a toy
// holds whole lines and so never lets a search finish.
package main

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Nikhils-G/rashomon/certcheck"
	"github.com/Nikhils-G/rashomon/models/bash"
	"github.com/Nikhils-G/rashomon/models/compose"
	"github.com/Nikhils-G/rashomon/models/dockerrun"
	"github.com/Nikhils-G/rashomon/models/npmdotenv"
	"github.com/Nikhils-G/rashomon/models/pydotenv"
	"github.com/Nikhils-G/rashomon/prove"
	"github.com/Nikhils-G/rashomon/reader"
	"github.com/Nikhils-G/rashomon/report/reporttest"
)

func writeEnv(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "case.env")
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestProveSAT(t *testing.T) {
	f := writeEnv(t, "K=qz\n")
	out, errOut, code := runCLI("prove", f, "--key", "K", "--as", "compose", "--for", "python-dotenv,compose")
	if code != exitAgree || !strings.Contains(out, "SAT: ") || !strings.Contains(out, "shortest within the fragment") {
		t.Fatalf("code %d\n%s%s", code, out, errOut)
	}
	if strings.Contains(out, "qz") {
		t.Errorf("value bytes printed without --show-values:\n%s", out)
	}
	out, _, code = runCLI("prove", f, "--key", "K", "--as", "compose", "--for", "python-dotenv,compose", "--show-values")
	if code != exitAgree || !strings.Contains(out, `line "K=qz"`) {
		t.Errorf("show-values: code %d\n%s", code, out)
	}
	out, _, code = runCLI("prove", "--json", "--show-values", "--key", "K", "--as", "compose", "--for", "compose", f)
	var doc proveDoc
	if err := json.Unmarshal([]byte(out), &doc); err != nil || code != exitAgree {
		t.Fatalf("json: code %d, %v\n%s", code, err, out)
	}
	if doc.Status != "sat" || doc.LineB64 == nil || *doc.LineB64 != base64.StdEncoding.EncodeToString([]byte("K=qz")) || !doc.Shortest {
		t.Errorf("json doc: %+v", doc)
	}
}

// TestProveSecret: an ordinary secret that the bare value spells is SAT at once
// and proven shortest (it was UNDECIDED after 500,000 states, 47 s).
func TestProveSecret(t *testing.T) {
	reader.Register(pydotenv.Machine{})
	reader.Register(npmdotenv.Machine{})
	reader.Register(compose.Machine{})
	defer reporttest.RegisterSeven()
	f := writeEnv(t, "S1=hunter2-zz9\n")
	t0 := time.Now()
	out, errOut, code := runCLI("prove", f, "--key", "S1", "--as", "compose", "--for", "python-dotenv,npm-dotenv,compose", "--show-values")
	// "written plain": decided with no search at all, the deterministic guard.
	if code != exitAgree || !strings.Contains(out, `line "S1=hunter2-zz9"`) || !strings.Contains(out, "shortest within the fragment: the value written plain") {
		t.Fatalf("code %d\n%s%s", code, out, errOut)
	}
	if d := time.Since(t0); d > time.Second && os.Getenv("RASHOMON_PERF") == "1" {
		t.Errorf("took %v", d)
	}
}

func TestProveUndecided(t *testing.T) {
	old := proveLimits
	proveLimits = prove.Limits{MaxStates: 300}
	defer func() { proveLimits = old }()
	// The npm-dotenv toy cuts every value at '#', so no line works; the toy's
	// state is the whole line, so the search can only stop at the limit.
	f := writeEnv(t, "K=a#b\n")
	out, errOut, code := runCLI("prove", f, "--key", "K", "--as", "compose", "--for", "npm-dotenv")
	if code != exitUndecided || !strings.Contains(out, "UNDECIDED: state limit 300 reached") || !strings.Contains(out, "then, over the restricted alphabet: state limit 300") {
		t.Errorf("code %d\n%s%s", code, out, errOut)
	}
}

func TestProveImpossible(t *testing.T) {
	reader.Register(dockerrun.Machine{})
	reader.Register(npmdotenv.Machine{})
	defer reporttest.RegisterSeven()
	const value = "p@ss#word$1"
	f := writeEnv(t, "PASSWORD="+value+"\n")
	cert := filepath.Join(t.TempDir(), "c.json")
	out, errOut, code := runCLI("prove", f, "--key", "PASSWORD", "--as", "docker-run", "--for", "npm-dotenv,docker-run", "--cert", cert)
	if code != exitDiffer || !strings.Contains(out, "IMPOSSIBLE") || !strings.Contains(out, "    no single line works for {npm-dotenv docker-run}\n") {
		t.Fatalf("code %d\n%s%s", code, out, errOut)
	}
	body, err := os.ReadFile(cert)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(body), value) || strings.Contains(string(body), base64.StdEncoding.EncodeToString([]byte(value))) {
		t.Error("the certificate holds the value")
	}
	var certs []certcheck.Cert
	if err := json.Unmarshal(body, &certs); err != nil || len(certs) != 1 {
		t.Fatalf("certificates: %v, %d", err, len(certs))
	}
	if err := certcheck.Check(certs[0], []byte(value)); err != nil {
		t.Errorf("certcheck: %v", err)
	}
	if strings.Contains(string(body), "value_len") || strings.Contains(string(body), "value_sha256") || len(certs[0].Salt) != 32 {
		t.Errorf("the certificate is not salted: %s", body[:min(len(body), 200)])
	}

	// verify-cert re-checks it from the file: valid, then a changed value, then garbage.
	out, errOut, code = runCLI("verify-cert", f, "--key", "PASSWORD", "--cert", cert)
	if code != exitAgree || !strings.Contains(out, "{npm-dotenv docker-run}: valid (the value as") || strings.Contains(out, value) {
		t.Errorf("verify-cert: code %d\n%s%s", code, out, errOut)
	}
	other := writeEnv(t, "PASSWORD=p@ss#word$2\n")
	if out, _, code := runCLI("verify-cert", other, "--key", "PASSWORD", "--cert", cert); code != exitDiffer || !strings.Contains(out, "INVALID: the value in the file does not match") {
		t.Errorf("verify-cert, other value: code %d\n%s", code, out)
	}
	if out, _, code := runCLI("verify-cert", f, "--key", "OTHER", "--cert", cert); code != exitInput {
		t.Errorf("verify-cert, key not in the file: code %d\n%s", code, out)
	}
	if _, _, code := runCLI("verify-cert", f, "--key", "PASSWORD", "--cert", f); code != exitInput {
		t.Errorf("verify-cert, not a certificate: code %d", code)
	}
	if _, _, code := runCLI("verify-cert", f, "--key", "PASSWORD"); code != exitUsage {
		t.Errorf("verify-cert without --cert: code %d", code)
	}

	// No --cert: nothing is written, not even into the current directory.
	before, _ := os.ReadDir(".")
	out, _, code = runCLI("prove", f, "--key", "PASSWORD", "--as", "docker-run", "--for", "npm-dotenv,docker-run")
	if after, _ := os.ReadDir("."); code != exitDiffer || len(after) != len(before) || !strings.Contains(out, "not written (--cert PATH writes them)") {
		t.Errorf("without --cert: code %d, %d entries before, %d after\n%s", code, len(before), len(after), out)
	}
	// A symlink is never followed, and an I/O error is exit 2, not a proof outcome.
	dir := t.TempDir()
	victim, link := filepath.Join(dir, "victim"), filepath.Join(dir, "link.json")
	os.WriteFile(victim, []byte("keep"), 0o644)
	if err := os.Symlink(victim, link); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{link, filepath.Join(dir, "no", "such", "c.json")} {
		if _, errOut, code := runCLI("prove", f, "--key", "PASSWORD", "--as", "docker-run", "--for", "npm-dotenv,docker-run", "--cert", p); code != exitInput {
			t.Errorf("--cert %s: code %d %s", p, code, errOut)
		}
	}
	if b, _ := os.ReadFile(victim); string(b) != "keep" {
		t.Errorf("the symlink was followed: %q", b)
	}
}

// TestProveExecAndUnknown: the --as reader must give a plain value read
// without a command and with the model following the whole file.
func TestProveExecAndUnknown(t *testing.T) {
	reader.Register(bash.Machine{})
	defer reporttest.RegisterSeven()
	f := writeEnv(t, "CMD=$(echo ran-a-command)\nA=1\n")
	if out, errOut, code := runCLI("prove", f, "--key", "CMD", "--as", "bash"); code != exitInput || !strings.Contains(errOut, "runs a command") {
		t.Errorf("exec: code %d\n%s%s", code, out, errOut)
	}
	// A key read plainly, in a file whose reading runs a command, is refused too.
	if _, errOut, code := runCLI("prove", f, "--key", "A", "--as", "bash"); code != exitInput || !strings.Contains(errOut, "runs a command") {
		t.Errorf("exec elsewhere: code %d %s", code, errOut)
	}
	bm, _ := reader.Get("bash")
	reader.Register(lostAtPipe{bm})
	g := writeEnv(t, "A=1\necho x | sh\n")
	if _, errOut, code := runCLI("prove", g, "--key", "A", "--as", "bash"); code != exitInput || !strings.Contains(errOut, "cannot follow the whole file") {
		t.Errorf("unknown: code %d %s", code, errOut)
	}
}

// lostAtPipe is a model that loses track of the file at every '|' (OpUnknown).
type lostAtPipe struct{ reader.Machine }

func (m lostAtPipe) Step(s reader.State, b byte, out []reader.Event) (reader.State, []reader.Event) {
	s, out = m.Machine.Step(s, b, out)
	if b == '|' {
		out = append(out, reader.Event{Op: reader.OpUnknown})
	}
	return s, out
}

// TestProveTimeout: --timeout stops the whole proof with an honest UNDECIDED,
// and a long search prints progress on stderr.
func TestProveTimeout(t *testing.T) {
	old := progressEvery
	progressEvery = 20 * time.Millisecond
	defer func() { progressEvery = old }()
	f := writeEnv(t, "K=a#b\n") // the npm-dotenv toy never finishes this search (TestProveUndecided)
	out, errOut, code := runCLI("prove", f, "--key", "K", "--as", "compose", "--for", "npm-dotenv", "--max-states", "1000000000", "--timeout", "200ms")
	if code != exitUndecided || !strings.Contains(out, "UNDECIDED: time limit reached (--timeout 200ms)") || !strings.Contains(errOut, "rashomon prove: still searching") {
		t.Errorf("code %d\n%s%s", code, out, errOut)
	}
}

func TestProveErrors(t *testing.T) {
	f := writeEnv(t, "K=v\nN\n")
	for _, c := range []struct {
		args []string
		code int
	}{
		{[]string{f, "--as", "compose"}, exitUsage},
		{[]string{f, "--key", "K"}, exitUsage},
		{[]string{f, "--key", "K", "--as", "zsh"}, exitUsage},
		{[]string{f, "--key", "K", "--as", "compose,bash"}, exitUsage},
		{[]string{f, "--key", "K", "--as", "compose", "--for", "zsh"}, exitUsage},
		{[]string{"--key", "K", "--as", "compose"}, exitUsage},
		{[]string{f, "--key", "MISSING", "--as", "compose"}, exitInput},
		{[]string{f, "--key", "N", "--as", "compose"}, exitInput}, // no value
		{[]string{f + ".nope", "--key", "K", "--as", "compose"}, exitInput},
		{[]string{f, "--key", "K", "--as", "compose", "--max-bytes", "2"}, exitLimit},
		{[]string{f, "--key", "K", "--as", "compose", "--for", ""}, exitUsage},
		{[]string{f, "--key", "K", "--as", "compose", "--for", " "}, exitUsage},
		{[]string{f, "--key", "K", "--as", "compose", "--max-states", "0"}, exitUsage},
		{[]string{f, "--key", "K", "--as", "compose", "--timeout", "0s"}, exitUsage},
	} {
		if _, errOut, code := runCLI(append([]string{"prove"}, c.args...)...); code != c.code {
			t.Errorf("%q: code %d, want %d (%s)", c.args, code, c.code, errOut)
		}
	}
}
