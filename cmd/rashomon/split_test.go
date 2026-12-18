package main

import (
	"strings"
	"testing"
)

func TestSplitGolden(t *testing.T) {
	realModels(t)
	out, errOut, code := runCLI("split", demoEnv, "--as", "python-dotenv")
	if code != exitAgree || errOut != "" {
		t.Fatalf("exit %d %q\n%s", code, errOut, out)
	}
	golden(t, "split.txt", out)
	// With the six readers other than docker-run, one file is enough.
	out, _, code = runCLI("split", demoEnv, "--as", "python-dotenv", "--for", "python-dotenv,npm-dotenv,node-env-file,compose,bash,systemd")
	if code != exitAgree || !strings.Contains(out, "minimum: 1 file(s)") {
		t.Errorf("six readers: exit %d\n%s", code, out)
	}
}
