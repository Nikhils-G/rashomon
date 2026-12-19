// Tests of rashomon verify-cert beyond the round trip in TestProveImpossible:
// a tampered certificate is INVALID (exit 1), never valid.
package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Nikhils-G/rashomon/certcheck"
	"github.com/Nikhils-G/rashomon/models/dockerrun"
	"github.com/Nikhils-G/rashomon/models/npmdotenv"
	"github.com/Nikhils-G/rashomon/reader"
	"github.com/Nikhils-G/rashomon/report/reporttest"
)

func TestVerifyCertTampered(t *testing.T) {
	reader.Register(dockerrun.Machine{})
	reader.Register(npmdotenv.Machine{})
	defer reporttest.RegisterSeven()
	f := writeEnv(t, "PASSWORD=p@ss#word$1\n")
	cert := filepath.Join(t.TempDir(), "c.json")
	if _, errOut, code := runCLI("prove", f, "--key", "PASSWORD", "--as", "docker-run", "--for", "npm-dotenv,docker-run", "--cert", cert); code != exitDiffer {
		t.Fatalf("prove: code %d %s", code, errOut)
	}
	body, err := os.ReadFile(cert)
	if err != nil {
		t.Fatal(err)
	}
	var certs []certcheck.Cert
	if err := json.Unmarshal(body, &certs); err != nil {
		t.Fatal(err)
	}
	last := len(certs[0].Parent) - 1
	certs[0].Parent, certs[0].Byte = certs[0].Parent[:last], certs[0].Byte[:last] // drop a state
	body, _ = json.Marshal(certs)
	if err := os.WriteFile(cert, body, 0o644); err != nil {
		t.Fatal(err)
	}
	out, errOut, code := runCLI("verify-cert", f, "--key", "PASSWORD", "--cert", cert)
	if code != exitDiffer || !strings.Contains(out, "{npm-dotenv docker-run}: INVALID: the certificate's search tree was changed after prove wrote it") {
		t.Errorf("code %d\n%s%s", code, out, errOut)
	}
}
