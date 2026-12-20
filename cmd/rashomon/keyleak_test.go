// TestKeyNamesInsideValuesMasked: the continuation lines of a multi-line
// value are keys to docker run, so their text is a key name in check's rows
// and in fix's key lists. Those names are bytes of the secret: without
// --show-values they are printed as "key len=N fp=..." like a value.
package main

import (
	"strings"
	"testing"

	"github.com/Nikhils-G/rashomon/report"
)

func TestKeyNamesInsideValuesMasked(t *testing.T) {
	realModels(t)
	newFPKey = report.NewFPKey
	pieces := []string{"ghpSecretPart2xyz", "c3VwZXJzZWNyZXQ"}
	p := write(t, "multi.env", "API_TOKEN=\"ghp_part1\n"+pieces[0]+"\n\"\nDB_PASSWORD=\"hunter2\n"+pieces[1]+"=\n\"\n")
	runs := [][]string{
		{"check", p}, {"check", "--json", p},
		{"check", "--readers", "docker-run", p}, {"check", "--json", "--readers", "docker-run", p},
		{"fix", p, "--as", "docker-run", "--dry-run", "--timeout", "5s"}, {"fix", p, "--as", "python-dotenv", "--split", "--dry-run", "--timeout", "5s"},
		{"split", p, "--as", "docker-run", "--timeout", "5s"},
	}
	for _, args := range runs {
		out, errOut, _ := runCLI(args...)
		for _, s := range pieces {
			for _, form := range leaks(s) {
				if strings.Contains(out+errOut, form) {
					t.Errorf("%v: output holds %q:\n%s%s", args, form, out, errOut)
				}
			}
		}
	}
	out, _, _ := runCLI("check", p)
	if !strings.Contains(out, "key len=17 fp=") || !strings.Contains(out, "key len=15 fp=") {
		t.Errorf("the masked key rows are missing:\n%s", out)
	}
	if out, _, _ := runCLI("check", "--show-values", p); !strings.Contains(out, pieces[0]) || !strings.Contains(out, pieces[1]) {
		t.Errorf("--show-values does not print the key names:\n%s", out)
	}
	// An ordinary key every reader has is never masked, even when another
	// value holds its name.
	q := write(t, "plain.env", "A=foo\nfoo=1\n")
	if out, _, _ := runCLI("check", q); !strings.Contains(out, "\nfoo: ") {
		t.Errorf("an ordinary key was masked:\n%s", out)
	}
}

// TestPEMBodyMasked: the body of an unquoted multi-line PEM key is cut at the
// first line by every reader, so its lines read as key names of their own;
// none is printed without --show-values, including a last line that ends in
// "=" padding, which readers give a value (internal/mask).
func TestPEMBodyMasked(t *testing.T) {
	realModels(t)
	newFPKey = report.NewFPKey
	body := []string{"MIIEvQIBADANBgkqhkiG9w0BAQEFAASCBKcwggSjAgEAAoIBAQC7VJTUt9Us8cKj", "MzEfYyjiWA4R4/M2bS1GB4t7NXp98C3SC6dVMvDuictGeurT8jNbvJZHtCSuYEvu", "Kj8mQzLpX2vN4cR7tWb9"}
	p := write(t, "pem.env", "APP=web\nPRIVATE_KEY=-----BEGIN PRIVATE KEY-----\n"+body[0]+"\n"+body[1]+"\n"+body[2]+"==\n-----END PRIVATE KEY-----\nPORT=8080\n")
	runs := [][]string{
		{"check", p}, {"check", "--json", p}, {"check", "--readers", "python-dotenv", p},
		{"fix", p, "--as", "python-dotenv", "--dry-run", "--timeout", "5s"},
		{"split", p, "--as", "python-dotenv", "--timeout", "5s"},
	}
	for _, args := range runs {
		out, errOut, _ := runCLI(args...)
		for _, s := range body {
			for _, form := range leaks(s) {
				if strings.Contains(out+errOut, form) {
					t.Errorf("%v: output holds %q:\n%s%s", args, form, out, errOut)
				}
			}
		}
	}
	out, _, _ := runCLI("check", p)
	if !strings.Contains(out, "\nAPP: ") || !strings.Contains(out, "\nPORT: ") || !strings.Contains(out, "\nPRIVATE_KEY: ") {
		t.Errorf("an ordinary key was masked:\n%s", out)
	}
	if out, _, _ := runCLI("check", "--show-values", p); !strings.Contains(out, body[0]) || !strings.Contains(out, body[2]) {
		t.Errorf("--show-values does not print the body lines:\n%s", out)
	}
}
