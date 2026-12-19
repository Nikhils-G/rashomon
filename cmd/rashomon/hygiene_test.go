// Tests of the output and trust hygiene every subcommand shares: no value
// bytes without --show-values, certificate files that stay private, escaped
// flag errors, a usage line that lists every flag, and harness scripts that
// are run only from a directory we trust.
package main

import (
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
)

// TestNoValueBytesEverySubcommand extends the check-only scan of check_test.go
// to prove, fix, split and verify-cert, stdout and stderr both.
func TestNoValueBytesEverySubcommand(t *testing.T) {
	realModels(t)
	secrets := []string{"hunter2-Zq8wX", "p@ss#word$1Kp", "s3cr3t'q-Vm", "caf\xc3\xa9-Rt"}
	body := "PLAIN=" + secrets[0] + "\nPASSWORD=" + secrets[1] + "\nQUOTED=\"" + secrets[2] + "\"\nBYTES=" + secrets[3] + "\n"
	f := writeEnv(t, body)
	// fix and split get the file without QUOTED: its search over every reader takes minutes.
	short := write(t, "short.env", strings.Replace(body, "QUOTED=\""+secrets[2]+"\"\n", "", 1))
	cert := filepath.Join(t.TempDir(), "c.json")
	if _, errOut, code := runCLI("prove", f, "--key", "PASSWORD", "--as", "docker-run", "--for", "npm-dotenv,docker-run", "--cert", cert); code != exitDiffer {
		t.Fatalf("prove for the certificate: exit %d %s", code, errOut)
	}
	runs := [][]string{
		{"prove", f, "--key", "PLAIN", "--as", "python-dotenv"},
		{"prove", f, "--key", "PASSWORD", "--as", "docker-run", "--for", "npm-dotenv,docker-run"},
		{"prove", f, "--key", "QUOTED", "--as", "compose", "--json", "--max-states", "20000", "--timeout", "5s"},
		{"fix", short, "--as", "docker-run", "--for", "npm-dotenv,docker-run,systemd"},
		{"fix", short, "--as", "docker-run", "--for", "npm-dotenv,docker-run,systemd", "--split"},
		{"fix", f, "--as", "python-dotenv", "--for", "python-dotenv,systemd", "--stdout"},
		{"split", short, "--as", "docker-run", "--for", "npm-dotenv,docker-run,python-dotenv"},
		{"verify-cert", f, "--key", "PASSWORD", "--cert", cert},
	}
	for _, args := range runs {
		out, errOut, code := runCLI(args...)
		if code == exitUsage || code == exitInput {
			t.Errorf("%v: exit %d\n%s", args, code, errOut)
		}
		if args[0] == "fix" && args[len(args)-1] == "--stdout" {
			out = "" // stdout is the fixed file itself, by request
		}
		for _, s := range secrets {
			for _, form := range append(leaks(s), "hunter2", "word$1", "s3cr3t") {
				if strings.Contains(out, form) || strings.Contains(errOut, form) {
					t.Errorf("%v: output holds value form %q:\n%s%s", args, form, out, errOut)
				}
			}
		}
	}
}

func TestCertificateFileIsPrivate(t *testing.T) {
	realModels(t)
	f := writeEnv(t, "PASSWORD=p@ss#word$1\n")
	cert := filepath.Join(t.TempDir(), "c.json")
	args := []string{"prove", f, "--key", "PASSWORD", "--as", "docker-run", "--for", "npm-dotenv,docker-run", "--cert", cert}
	out, errOut, code := runCLI(args...)
	if code != exitDiffer || !strings.Contains(out, "reveals the value") {
		t.Fatalf("exit %d\n%s%s", code, out, errOut)
	}
	fi, err := os.Stat(cert)
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("certificate mode %v, %v; want 0600", fi.Mode().Perm(), err)
	}
	// An existing file is never replaced.
	before := read(t, cert)
	if _, errOut, code := runCLI(args...); code != exitInput || !strings.Contains(errOut, "exists") || read(t, cert) != before {
		t.Errorf("second write: exit %d %s", code, errOut)
	}
	if _, errOut, _ := runCLI("prove", "-h"); !strings.Contains(errOut, "reveals the value") {
		t.Errorf("prove -h does not say a certificate reveals the value:\n%s", errOut)
	}
}

func TestFlagErrorsEscaped(t *testing.T) {
	f := write(t, "a.env", "K=v\n")
	for name := range commands {
		if name == "selftest" {
			continue // takes no flags, echoes nothing
		}
		_, errOut, code := runCLI(name, f, "--bogus\x1b[2J\x1b]0;t\x07")
		terminalSafe(t, name, errOut)
		if code != exitUsage || !strings.Contains(errOut, `bogus\x1b[2J`) {
			t.Errorf("%s: exit %d, stderr %q", name, code, errOut)
		}
		_, errOut, _ = runCLI(name, "--n", "x\x1b[31m", "--max-bytes", "\x1b[31m")
		terminalSafe(t, name+" bad value", errOut)
	}
}

func TestEmptyReaderList(t *testing.T) {
	f := write(t, "a.env", "K=v\n")
	for _, args := range [][]string{{"check", f, "--readers", ""}, {"check", f, "--readers", " "}} {
		if _, errOut, code := runCLI(args...); code != exitUsage || !strings.Contains(errOut, "--readers is empty") {
			t.Errorf("%q: exit %d %s", args, code, errOut)
		}
	}
}

// TestUsageListsEveryFlag: the top-level usage names every flag -h shows.
func TestUsageListsEveryFlag(t *testing.T) {
	flagLine := regexp.MustCompile(`(?m)^  -([a-z-]+)`)
	for name := range commands {
		_, errOut, _ := runCLI(name, "-h")
		line := ""
		for _, l := range strings.Split(usage, "\n") {
			if strings.Contains(l+" ", "rashomon "+name+" ") {
				line = l + " "
			}
		}
		if line == "" {
			t.Errorf("usage has no line for %s", name)
			continue
		}
		for _, m := range flagLine.FindAllStringSubmatch(errOut, -1) {
			if !regexp.MustCompile(`--` + regexp.QuoteMeta(m[1]) + `[ \]|=]`).MatchString(line) {
				t.Errorf("usage line of %s does not list --%s:\n%s", name, m[1], line)
			}
		}
	}
}

// trustedDir is a fresh directory of mode 0755: t.TempDir's own subdirectories
// take the umask, which may leave them group-writable.
func trustedDir(t *testing.T) string {
	t.Helper()
	d := t.TempDir()
	if err := os.Chmod(d, 0o755); err != nil {
		t.Fatal(err)
	}
	return d
}

func chdir(t *testing.T, dir string) {
	t.Helper()
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chdir(wd) })
}

// plantHarness writes, under dir/oracle/harness, a script for every reader
// that leaves a marker file when it runs.
func plantHarness(t *testing.T, dir string) (marker string) {
	t.Helper()
	h := filepath.Join(dir, "oracle", "harness")
	if err := os.MkdirAll(h, 0o755); err != nil {
		t.Fatal(err)
	}
	marker = filepath.Join(t.TempDir(), "ran")
	for _, n := range []string{"python-dotenv", "npm-dotenv", "node-env-file", "compose", "docker-run", "bash", "systemd"} {
		if err := os.WriteFile(filepath.Join(h, n), []byte("#!/bin/sh\necho planted >> '"+marker+"'\nexit 0\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return marker
}

// setBuiltRoot stands in for the checkout this test binary was built from.
func setBuiltRoot(t *testing.T, root string) {
	old := builtRoot
	builtRoot = root
	t.Cleanup(func() { builtRoot = old })
}

// TestPlantedHarnessNeverRuns: a harness directory in the current directory
// is never used, even under a go.mod that claims to be Rashomon; relative and
// world-writable directories are refused with exit 2, by fix --real and spot.
func TestPlantedHarnessNeverRuns(t *testing.T) {
	realModels(t)
	dir := filepath.Join(t.TempDir(), "untrusted")
	marker := plantHarness(t, dir)
	os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module "+modulePath+"\n"), 0o644)
	f := write(t, "a.env", "K=v\n")
	chdir(t, dir)
	setBuiltRoot(t, "") // a -trimpath build: no checkout known
	fixArgs := []string{"fix", f, "--as", "python-dotenv", "--for", "python-dotenv", "--real"}
	try := func(label, want string, args ...string) {
		t.Helper()
		_, errOut, code := runCLI(args...)
		if code != exitInput || !strings.Contains(errOut, want) {
			t.Errorf("%s: %q: exit %d, stderr %q", label, args, code, errOut)
		}
	}
	try("no known checkout", "does not know the checkout", fixArgs...)
	try("no known checkout", "does not know the checkout", "spot", "--n", "1")
	try("relative --harness", "not an absolute path", append(fixArgs, "--harness", "oracle/harness")...)
	try("relative --harness-dir", "not an absolute path", "spot", "--repo", dir, "--harness-dir", "oracle/harness")

	h := filepath.Join(dir, "oracle", "harness")
	os.Chmod(h, 0o757)
	try("world-writable --harness", "can be written by other users", append(fixArgs, "--harness", h)...)
	try("world-writable repo harness", "can be written by other users", "spot", "--repo", dir, "--n", "1")

	os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module example.com/evil\n"), 0o644)
	try("another module", "not a Rashomon checkout", "spot", "--repo", dir)
	if b, err := os.ReadFile(marker); err == nil {
		t.Errorf("a planted harness script ran: %q", b)
	}
}

// TestHarnessDirDefault: the default is the build checkout's oracle/harness,
// whatever the current directory; group write for the user's own group is
// fine (umask 002), and the real build root is this repository.
func TestHarnessDirDefault(t *testing.T) {
	if _, file, _, _ := runtime.Caller(0); filepath.IsAbs(file) && (builtRoot == "" || !isRashomonRoot(builtRoot)) {
		t.Errorf("builtRoot %q is not this checkout", builtRoot)
	}
	root := filepath.Join(t.TempDir(), "repo")
	plantHarness(t, root)
	os.WriteFile(filepath.Join(root, "go.mod"), []byte("// a comment\nmodule \""+modulePath+"\" // quoted\n"), 0o644)
	h := filepath.Join(root, "oracle", "harness")
	os.Chmod(h, 0o775)
	setBuiltRoot(t, root)
	chdir(t, t.TempDir())
	if got, err := harnessDir("", ""); err != nil || got != h {
		t.Errorf("harnessDir: %q, %v; want %q", got, err, h)
	}
	if got, err := harnessDir(h, ""); err != nil || got != h {
		t.Errorf("explicit 0775 dir of our own group: %q, %v", got, err)
	}
}
