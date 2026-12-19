// Tests of rashomon fix. They swap the seven real models in (the toys of
// check_test.go hold whole lines, so a search over them never finishes) and
// put the toys back afterwards.
package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Nikhils-G/rashomon/models/bash"
	"github.com/Nikhils-G/rashomon/models/compose"
	"github.com/Nikhils-G/rashomon/models/dockerrun"
	"github.com/Nikhils-G/rashomon/models/nodeenv"
	"github.com/Nikhils-G/rashomon/models/npmdotenv"
	"github.com/Nikhils-G/rashomon/models/pydotenv"
	"github.com/Nikhils-G/rashomon/models/systemd"
	"github.com/Nikhils-G/rashomon/reader"
	"github.com/Nikhils-G/rashomon/realrun"
	"github.com/Nikhils-G/rashomon/report"
	"github.com/Nikhils-G/rashomon/report/reporttest"
)

// demoEnv is the repository's demo.env (the README's five lines).
const demoEnv = "../../demo.env"

func realModels(t *testing.T) {
	t.Helper()
	for _, m := range []reader.Machine{pydotenv.Machine{}, npmdotenv.Machine{}, nodeenv.Machine{}, compose.Machine{},
		dockerrun.Machine{}, bash.Machine{}, systemd.Machine{}} {
		reader.Register(m)
	}
	newFPKey = func() []byte { return []byte("fixed key for the golden test") }
	t.Cleanup(func() { reporttest.RegisterSeven(); newFPKey = report.NewFPKey })
}

// golden compares out with testdata/name; the repository root (it shows in
// EnvironmentFile=, which wants an absolute path) is written as $REPO.
func golden(t *testing.T, name, out string) {
	t.Helper()
	wd, _ := os.Getwd()
	out = strings.ReplaceAll(out, filepath.Dir(filepath.Dir(wd)), "$REPO")
	p := filepath.Join("testdata", name)
	if *update {
		if err := os.WriteFile(p, []byte(out), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if out != string(want) {
		t.Errorf("%s differs (go test ./cmd/rashomon -run Golden -update):\n%s", name, out)
	}
}

func TestFixGolden(t *testing.T) {
	realModels(t)
	before, _ := os.ReadFile(demoEnv)
	out, errOut, code := runCLI("fix", demoEnv, "--as", "python-dotenv", "--split", "--dry-run")
	if code != exitAgree || errOut != "" {
		t.Fatalf("exit %d, stderr %q\n%s", code, errOut, out)
	}
	golden(t, "fix-split-dry.txt", out)
	after, _ := os.ReadFile(demoEnv)
	if string(after) != string(before) {
		t.Fatal("a dry run changed the file")
	}
	for _, v := range []string{"p@ss#word$1", "word", "line1", "ran-a-command", "abc", "hello"} {
		if strings.Contains(out, v) {
			t.Errorf("value bytes %q printed without --show-values", v)
		}
	}
}

func copyDemo(t *testing.T) string {
	t.Helper()
	src, err := os.ReadFile(demoEnv)
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(t.TempDir(), ".env")
	if err := os.WriteFile(p, src, 0o640); err != nil {
		t.Fatal(err)
	}
	return p
}

func read(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestFixWriteSplit(t *testing.T) {
	realModels(t)
	p := copyDemo(t)
	out, errOut, code := runCLI("fix", p, "--as", "python-dotenv", "--split", "--write")
	if code != exitAgree || !strings.Contains(out, "written: ") {
		t.Fatalf("exit %d %s\n%s", code, errOut, out)
	}
	main, dock := read(t, p), read(t, p+".docker-run")
	if !strings.Contains(main, "PASSWORD='p@ss#word$1'\n") || !strings.Contains(dock, "PASSWORD=p@ss#word$1\n") || strings.Contains(dock, "PRIVATE_KEY") {
		t.Errorf("files:\n%s\n--\n%s", main, dock)
	}
	if fi, _ := os.Stat(p + ".docker-run"); fi.Mode().Perm() != 0o640 {
		t.Errorf("the new file has mode %v, want the input's 0640", fi.Mode())
	}
	// Idempotent: fixing the fixed files again changes nothing.
	six := "python-dotenv,npm-dotenv,node-env-file,compose,bash,systemd"
	out, _, code = runCLI("fix", p, "--as", "python-dotenv", "--for", six, "--write")
	if code != exitAgree || read(t, p) != main || strings.Contains(out, "REWRITTEN") {
		t.Errorf("second fix: exit %d\n%s", code, out)
	}
	out, _, code = runCLI("fix", p+".docker-run", "--as", "docker-run", "--for", "docker-run", "--write")
	if code != exitAgree || read(t, p+".docker-run") != dock || strings.Contains(out, "REWRITTEN") {
		t.Errorf("second fix of the docker-run file: exit %d\n%s", code, out)
	}
}

func TestFixModes(t *testing.T) {
	realModels(t)
	p := copyDemo(t)
	orig := read(t, p)
	// IMPOSSIBLE for one file: exit 1 and nothing written, even with --write.
	out, _, code := runCLI("fix", p, "--as", "python-dotenv", "--write")
	if code != exitDiffer || read(t, p) != orig || !strings.Contains(out, "nothing written") {
		t.Errorf("impossible: exit %d\n%s", code, out)
	}
	// No mode: a dry run.
	two := []string{"fix", p, "--as", "python-dotenv", "--for", "python-dotenv,systemd"}
	if _, _, code = runCLI(two...); code != exitAgree || read(t, p) != orig {
		t.Errorf("default mode wrote: exit %d", code)
	}
	// --stdout: the file on stdout, the report on stderr, the file untouched.
	out, errOut, code := runCLI(append(two, "--stdout")...)
	if code != exitAgree || !strings.Contains(out, "# comment\nNOTE=hello\n") || !strings.Contains(errOut, "fix: ") || read(t, p) != orig {
		t.Errorf("stdout: exit %d\n%s\n--\n%s", code, out, errOut)
	}
	// A symlink is never replaced.
	link := filepath.Join(filepath.Dir(p), "link.env")
	if err := os.Symlink(p, link); err != nil {
		t.Fatal(err)
	}
	if _, errOut, code = runCLI("fix", link, "--as", "python-dotenv", "--for", "python-dotenv,systemd", "--write"); code != exitInput || !strings.Contains(errOut, "symlink") || read(t, p) != orig {
		t.Errorf("symlink: exit %d %s", code, errOut)
	}
	// CRLF survives a rewrite.
	crlf := filepath.Join(filepath.Dir(p), "crlf.env")
	os.WriteFile(crlf, []byte("A=1\r\nNOTE=hello # c\r\n"), 0o600)
	if _, _, code = runCLI("fix", crlf, "--as", "python-dotenv", "--for", "python-dotenv,systemd", "--write"); code != exitAgree || read(t, crlf) != "A=1\r\n# c\r\nNOTE=hello\r\n" {
		t.Errorf("crlf: exit %d %q", code, read(t, crlf))
	}
}

func TestFixReal(t *testing.T) {
	realModels(t)
	defer func() { realCheck = realrun.Check }()
	p := copyDemo(t)
	orig := read(t, p)
	args := []string{"fix", p, "--as", "python-dotenv", "--for", "python-dotenv,systemd", "--real", "--write", "--harness", trustedDir(t)}
	realCheck = func(dir string, file []byte, ms []reader.Machine) []realrun.Result {
		return []realrun.Result{{Reader: "python-dotenv", Status: realrun.RealOK}, {Reader: "systemd", Status: realrun.Mismatch, Detail: "differs", Diff: []string{"secret"}}}
	}
	out, errOut, code := runCLI(args...)
	if code != exitDiffer || read(t, p) != orig || !strings.Contains(out, "MISMATCH") || strings.Contains(out, "secret") {
		t.Errorf("mismatch: exit %d\n%s%s", code, out, errOut)
	}
	realCheck = func(dir string, file []byte, ms []reader.Machine) []realrun.Result {
		return []realrun.Result{{Reader: "python-dotenv", Status: realrun.RealOK}, {Reader: "systemd", Status: realrun.ModelOK, Detail: "not available"}}
	}
	// Fail closed: a reader with no real program here is not verified.
	out, _, code = runCLI(args...)
	if code != exitUndecided || read(t, p) != orig || !strings.Contains(out, "MODEL_OK") || !strings.Contains(out, "nothing written") {
		t.Errorf("model ok: exit %d\n%s", code, out)
	}
	realCheck = func(dir string, file []byte, ms []reader.Machine) []realrun.Result {
		return []realrun.Result{{Reader: "python-dotenv", Status: realrun.RealOK}, {Reader: "systemd", Status: realrun.RealOK}}
	}
	out, _, code = runCLI(args...)
	if code != exitAgree || read(t, p) == orig || !strings.Contains(out, "written: ") {
		t.Errorf("real ok: exit %d\n%s", code, out)
	}
}

func TestFixExitCodes(t *testing.T) {
	realModels(t)
	p := copyDemo(t)
	dup := writeEnv(t, "A=1\nA='2 3'\nB=x\n") // a duplicate the readers resolve differently
	bad := writeEnv(t, "K=\xff\n")
	for _, c := range []struct {
		args []string
		code int
	}{
		{[]string{"fix", p}, exitUsage},
		{[]string{"fix", p, "--as", "zsh"}, exitUsage},
		{[]string{"fix", p, "--as", "bash", "--for", "zsh"}, exitUsage},
		{[]string{"fix", p, "--as", "bash", "--stdout", "--split"}, exitUsage},
		{[]string{"fix", p, "--as", "bash", "--write", "--dry-run"}, exitUsage},
		{[]string{"fix", p + ".nope", "--as", "bash"}, exitInput},
		{[]string{"fix", bad, "--as", "docker-run"}, exitInput},
		{[]string{"fix", p, "--as", "bash", "--max-bytes", "3"}, exitLimit},
		{[]string{"fix", dup, "--as", "python-dotenv", "--for", "python-dotenv,docker-run"}, exitUndecided},
		{[]string{"split", p}, exitUsage},
		{[]string{"split", dup, "--as", "python-dotenv"}, exitUndecided},
		{[]string{"fix", "--help"}, exitAgree},
	} {
		if out, errOut, code := runCLI(c.args...); code != c.code {
			t.Errorf("%q: exit %d, want %d\n%s%s", c.args, code, c.code, out, errOut)
		}
	}
}
