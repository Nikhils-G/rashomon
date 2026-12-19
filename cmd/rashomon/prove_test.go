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
	if code != exitAgree || !strings.Contains(out, "SAT: ") || !strings.Contains(out, "shortest over all 256 bytes") {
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
	if code != exitAgree || !strings.Contains(out, `line "S1=hunter2-zz9"`) || !strings.Contains(out, "shortest over all 256 bytes") {
		t.Fatalf("code %d\n%s%s", code, out, errOut)
	}
	if d := time.Since(t0); d > time.Second {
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
	if code != exitDiffer || !strings.Contains(out, "IMPOSSIBLE") || !strings.Contains(out, "    npm-dotenv docker-run\n") {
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
	} {
		if _, errOut, code := runCLI(append([]string{"prove"}, c.args...)...); code != c.code {
			t.Errorf("%q: code %d, want %d (%s)", c.args, code, c.code, errOut)
		}
	}
}
