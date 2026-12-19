// Tests of what split and fix do at their edges: the --timeout deadline, a
// user key that is the prover's usual sentinel key, a certificate check that
// fails, and sibling files the user did not name.
package main

import (
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Nikhils-G/rashomon/fix"
)

// TestSplitFixTimeout: the 9-byte line A=$'a\nb' once ran split for minutes;
// with --timeout 2s split and fix both stop on time and say so, exit 5.
func TestSplitFixTimeout(t *testing.T) {
	realModels(t)
	f := "../../testdata/hostile/ambiguous/ansi-c-quote.env"
	for _, cmd := range []string{"split", "fix"} {
		t0 := time.Now()
		out, errOut, code := runCLI(cmd, f, "--as", "python-dotenv", "--timeout", "2s")
		if d := time.Since(t0); d > 15*time.Second {
			t.Errorf("%s took %v with --timeout 2s", cmd, d)
		}
		if code != exitUndecided || !strings.Contains(out, "time limit 2s reached (--timeout)") {
			t.Errorf("%s: exit %d %s\n%s", cmd, code, errOut, out)
		}
		if cmd == "fix" && !strings.Contains(out, "A  UNDECIDED   the time limit was reached") {
			t.Errorf("fix does not say the time limit stopped A:\n%s", out)
		}
	}
	if _, _, code := runCLI("split", f, "--as", "python-dotenv", "--timeout", "0s"); code != exitUsage {
		t.Errorf("--timeout 0s: exit %d", code)
	}
}

// TestMixedQuoteSecret pins the README Not-handled row: a value holding $ and
// a single quote is UNDECIDED for {python-dotenv, bash} (bash keeps a quote
// open across later lines, so the search does not close), and fix --split
// still writes files every reader reads back, but exits 5 because the layout
// is not proven the smallest. If the prover learns to decide it, this test
// fails and the row goes.
func TestMixedQuoteSecret(t *testing.T) {
	realModels(t)
	f := writeEnv(t, "APP_NAME=shop\nJWT_SECRET=\"abc$def'ghi\"\nPORT=8080\n")
	out, errOut, code := runCLI("prove", f, "--key", "JWT_SECRET", "--as", "python-dotenv", "--for", "python-dotenv,bash", "--timeout", "2s")
	if code != exitUndecided || !strings.Contains(out, "UNDECIDED: time limit reached") {
		t.Errorf("prove: exit %d %s\n%s", code, errOut, out)
	}
	out, errOut, code = runCLI("fix", f, "--as", "python-dotenv", "--split", "--timeout", "3s")
	backs := strings.Count(out, "model read-back: ")
	if code != exitUndecided || !strings.Contains(out, "maybe not the minimum") || backs < 2 || strings.Count(out, "model read-back: every reader reads every key as intended") != backs {
		t.Errorf("fix --split: exit %d %s\n%s", code, errOut, out)
	}
}

// TestSentinelKeyZ: a key named Z (the usual sentinel's) is an ordinary key.
func TestSentinelKeyZ(t *testing.T) {
	realModels(t)
	f := writeEnv(t, "Z=1\nNAME=hello\n")
	out, _, code := runCLI("split", f, "--as", "python-dotenv")
	if code != exitAgree || !strings.Contains(out, "minimum: 1 file(s)") {
		t.Errorf("split: exit %d\n%s", code, out)
	}
	out, _, code = runCLI("fix", f, "--as", "python-dotenv")
	if code != exitAgree || !strings.Contains(out, "  Z     KEPT") || !strings.Contains(out, "  NAME  KEPT") {
		t.Errorf("fix: exit %d\n%s", code, out)
	}
	out, _, code = runCLI("fix", writeEnv(t, "Z=a b\n"), "--as", "python-dotenv", "--for", "python-dotenv,bash")
	if code != exitAgree || !strings.Contains(out, "Z  REWRITTEN") {
		t.Errorf("fix Z=a b: exit %d\n%s", code, out)
	}
	cert := t.TempDir() + "/z.cert"
	g := writeEnv(t, "Z=a b#c\n")
	out, _, code = runCLI("prove", g, "--key", "Z", "--as", "python-dotenv", "--cert", cert)
	if code != exitDiffer || !strings.Contains(out, "IMPOSSIBLE") {
		t.Fatalf("prove --key Z: exit %d\n%s", code, out)
	}
	out, _, code = runCLI("verify-cert", g, "--key", "Z", "--cert", cert)
	if code != exitAgree || strings.Contains(out, "INVALID") {
		t.Errorf("verify-cert --key Z: exit %d\n%s", code, out)
	}
}

// TestCertFailureIsReported: a certificate that certcheck rejects is an
// internal error that split and fix print, never a silent "undecided".
func TestCertFailureIsReported(t *testing.T) {
	realModels(t)
	t.Cleanup(func() { fixPlan = fix.Fix })
	fixPlan = func(src []byte, o fix.Options) (fix.Result, error) {
		r, err := fix.Fix(src, o)
		if err == nil && len(r.Facts.Keys) > 0 {
			k := &r.Facts.Keys[0]
			k.Unproved = append(k.Unproved, []int{0, 1})
			k.Errs = append(k.Errs, errors.New("BOOM: prover and checker disagree"))
		}
		return r, err
	}
	for _, cmd := range []string{"split", "fix"} {
		out, _, code := runCLI(cmd, demoEnv, "--as", "python-dotenv")
		want := "internal error: CMD {python-dotenv npm-dotenv}: certificate check failed: BOOM: prover and checker disagree"
		if code == exitAgree || !strings.Contains(out, want) {
			t.Errorf("%s: exit %d\n%s", cmd, code, out)
		}
	}
}

// TestFixNeverReplacesSiblings: fix --split --write refuses to replace a
// FILE.READER file that exists, unless --force; the dry run names it.
func TestFixNeverReplacesSiblings(t *testing.T) {
	realModels(t)
	p := copyDemo(t)
	mine := "MY_OWN=1\n"
	if err := os.WriteFile(p+".docker-run", []byte(mine), 0o600); err != nil {
		t.Fatal(err)
	}
	orig := read(t, p)
	out, _, code := runCLI("fix", p, "--as", "python-dotenv", "--split")
	if code != exitAgree || !strings.Contains(out, "replaces existing "+p+".docker-run only with --force") {
		t.Errorf("dry run: exit %d\n%s", code, out)
	}
	out, errOut, code := runCLI("fix", p, "--as", "python-dotenv", "--split", "--write")
	if code != exitInput || !strings.Contains(errOut, "refusing to replace it (--force replaces it)") || read(t, p) != orig || read(t, p+".docker-run") != mine {
		t.Errorf("--write: exit %d %s\n%s", code, errOut, out)
	}
	_, errOut, code = runCLI("fix", p, "--as", "python-dotenv", "--split", "--write", "--force")
	if code != exitAgree || read(t, p) == orig || read(t, p+".docker-run") == mine {
		t.Errorf("--write --force: exit %d %s", code, errOut)
	}
}
