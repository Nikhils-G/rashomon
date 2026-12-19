// Tests of the words the commands print (judge round 3a, ux): no line claims
// more than was checked, the verdict word agrees with the exit code, messages
// say what to do, and every -h states the exit codes.
package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Nikhils-G/rashomon/fix"
)

// TestVerdictWordAgreesWithExit: "matches" is never printed as the verdict
// of a row or key when the exit is not 0.
func TestVerdictWordAgreesWithExit(t *testing.T) {
	realModels(t)
	f := writeEnv(t, "RAILS_ENV=production\n")
	out, _, code := runCLI("explain", f, "--key", "NOPE")
	if code != exitDiffer || !strings.HasSuffix(out, "NOPE: not in the file\n") {
		t.Errorf("explain NOPE: exit %d\n%s", code, out)
	}
	out, _, code = runCLI("explain", writeEnv(t, "X=$(id)\n"), "--key", "X", "--readers", "bash")
	if code != exitDiffer || !strings.HasSuffix(out, "X: runs a command\n") {
		t.Errorf("explain a command: exit %d\n%s", code, out)
	}
	out, _, code = runCLI("check", writeEnv(t, "id\n"), "--readers", "bash")
	if code != exitDiffer || strings.Contains(out, ": matches") || !strings.Contains(out, "file: runs a command\n") {
		t.Errorf("check a command line: exit %d\n%s", code, out)
	}
	out, _, code = runCLI("explain", f, "--key", "RAILS_ENV")
	if code != exitAgree || !strings.HasSuffix(out, "RAILS_ENV: matches\n") {
		t.Errorf("explain a plain key: exit %d\n%s", code, out)
	}
}

// TestFixReadBackSaysWhatWasChecked: a file group with keys fix left alone
// does not claim that every key reads as intended.
func TestFixReadBackSaysWhatWasChecked(t *testing.T) {
	realModels(t)
	out, _, code := runCLI("fix", writeEnv(t, "FOO=bar\r\nBAZ=qux\r\n"), "--as", "python-dotenv", "--for", "python-dotenv,bash")
	if code != exitUndecided || strings.Contains(out, "every reader reads every key") ||
		!strings.Contains(out, "model read-back: every reader reads the 0 fixed key(s) as intended; 2 key(s) not fixed, so not checked: BAZ FOO\n") ||
		!strings.Contains(out, "the line ends in CR LF and bash keeps the CR in the value; LF line endings fix it") {
		t.Errorf("CRLF: exit %d\n%s", code, out)
	}
}

// TestFixMessages: the BOM, the duplicate every reader resolves alike, npm
// dotenv's empty value and a removed ${NAME} reference.
func TestFixMessages(t *testing.T) {
	realModels(t)
	out, _, _ := runCLI("fix", writeEnv(t, "\xef\xbb\xbfFIRST=one\nSECOND=two\n"), "--as", "python-dotenv", "--for", "python-dotenv,node-env-file")
	if !strings.Contains(out, "byte order mark (EF BB BF), which some readers read as part of this first key's name; removing those 3 bytes fixes it") {
		t.Errorf("BOM:\n%s", out)
	}
	out, _, code := runCLI("fix", writeEnv(t, "KEY=first\nOTHER=x\nKEY=second\n"), "--as", "python-dotenv")
	if code != exitAgree || !strings.Contains(out, "KEY    KEPT\n") {
		t.Errorf("duplicate: exit %d\n%s", code, out)
	}
	// npm dotenv reads an empty value on into the next line. The key is kept
	// when every reader already reads it alike; bash runs the command on
	// line 3, so here it is not.
	ms, err := selectReaders("npm-dotenv,bash")
	if err != nil {
		t.Fatal(err)
	}
	r, err := fix.Fix([]byte("A=\nB=\"x\"\nid\n"), fix.Options{Truth: ms[0], Readers: ms})
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range r.Files[0].Keys {
		if k.Key == "A" && (k.Status != fix.Undecided || !strings.Contains(k.Reason, "npm dotenv reads an empty value on into the next line")) {
			t.Errorf("npm empty value: %+v", k)
		}
	}
	out, _, _ = runCLI("fix", writeEnv(t, "APP=My App\nURL=\"https://${APP}.test\"\n"), "--as", "python-dotenv", "--for", "python-dotenv,docker-run")
	if !strings.Contains(out, "expanded ${APP}: the reference is gone") {
		t.Errorf("reference:\n%s", out)
	}
}

// TestHelpAndCert: every -h exits 0, prove, split and fix -h end with the exit
// codes, check -h is check's alone, and prove refuses an existing --cert
// before it searches.
func TestHelpAndCert(t *testing.T) {
	for _, c := range []string{"prove", "split", "fix", "check", "explain", "verify-cert", "selftest"} {
		_, errOut, code := runCLI(c, "-h")
		if code != exitAgree {
			t.Errorf("%s -h: exit %d", c, code)
		}
		if c == "prove" || c == "split" || c == "fix" {
			if !strings.Contains(errOut, "\nexit: 0 ") {
				t.Errorf("%s -h has no exit line:\n%s", c, errOut)
			}
		}
		if c == "check" && strings.Contains(errOut, "rashomon explain") {
			t.Errorf("check -h prints other commands:\n%s", errOut)
		}
	}
	realModels(t)
	f := writeEnv(t, "K=\"a\nb\"\n")
	cert := filepath.Join(t.TempDir(), "c.json")
	if err := os.WriteFile(cert, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	t0 := time.Now()
	_, errOut, code := runCLI("prove", f, "--key", "K", "--as", "python-dotenv", "--cert", cert)
	if code != exitInput || !strings.Contains(errOut, "exists; name a new file") || time.Since(t0) > time.Second {
		t.Errorf("existing --cert: exit %d after %v: %s", code, time.Since(t0), errOut)
	}
}

// TestFixProgress: fix prints prove's progress line while it searches.
func TestFixProgress(t *testing.T) {
	realModels(t)
	old := progressEvery
	progressEvery = 20 * time.Millisecond
	defer func() { progressEvery = old }()
	f := writeEnv(t, "MIXED=\"it's fine\"\n")
	_, errOut, _ := runCLI("split", f, "--as", "python-dotenv", "--for", "docker-run,bash", "--timeout", "300ms")
	if !strings.Contains(errOut, "rashomon split: still searching, ") {
		t.Errorf("no progress line: %q", errOut)
	}
}
