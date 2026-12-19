// TestFixLF: on a CR LF file bash keeps each CR in the value, so without --lf
// fix leaves bash's keys UNDECIDED and says --lf fixes it; with --lf it reads
// the file with LF endings, fixes every key, and writes LF.
package main

import (
	"os"
	"strings"
	"testing"
)

func TestFixLF(t *testing.T) {
	realModels(t)
	p := write(t, "w.env", "PASSWORD=p@ss#word\r\nDEBUG=false\r\n")
	q := write(t, "s.env", "PASSWORD=p@ss#word\r\nDEBUG=false\r\n") // split never writes, fix --write rewrites p
	out, errOut, code := runCLI("fix", p, "--as", "python-dotenv", "--split", "--timeout", "20s")
	if code != exitUndecided || !strings.Contains(out, "LF line endings fix it (--lf)") {
		t.Errorf("without --lf: exit %d %s\n%s", code, errOut, out)
	}
	out, errOut, code = runCLI("fix", p, "--as", "python-dotenv", "--split", "--lf", "--write", "--timeout", "20s")
	if code != exitAgree || !strings.Contains(out, "line endings: every CR LF read and written as LF (--lf)") || strings.Contains(out, "UNDECIDED") {
		t.Errorf("with --lf: exit %d %s\n%s", code, errOut, out)
	}
	out, errOut, code = runCLI("split", q, "--as", "python-dotenv", "--timeout", "20s")
	if code != exitUndecided || !strings.Contains(out, "--lf reads the file with LF line endings") {
		t.Errorf("split without --lf: exit %d %s\n%s", code, errOut, out)
	}
	out, errOut, code = runCLI("split", q, "--as", "python-dotenv", "--lf", "--timeout", "20s")
	if code != exitAgree || !strings.Contains(out, "line endings: every CR LF read as LF (--lf)") {
		t.Errorf("split with --lf: exit %d %s\n%s", code, errOut, out)
	}
	b, err := os.ReadFile(p)
	if err != nil || strings.Contains(string(b), "\r") || !strings.Contains(string(b), "DEBUG=false\n") {
		t.Errorf("FILE after --lf --write: %q %v", b, err)
	}
}
