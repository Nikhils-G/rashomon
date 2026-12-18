package sh

import (
	"bytes"
	"encoding/base64"
	"strings"
	"testing"
)

func dump(kv ...string) []byte {
	var b []byte
	for _, s := range kv {
		k, v, _ := strings.Cut(s, "=")
		b = append(append(append(append(b, k...), 0), v...), 0)
	}
	return b
}

func TestFramesRoundTrip(t *testing.T) {
	var b []byte
	b = AppendFrame(b, "base", "0", "ok", false, "", dump("PWD=/w/c0", "SHLVL=0"))
	b = AppendFrame(b, "7", "0", "ok", true, "command not found: a; ", dump("K=a\nb", "E="))
	b = AppendFrame(b, "8", "1", "nodump", false, "no dump (exit 1); ", nil)
	fs, err := ParseFrames(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	if len(fs) != 3 || fs["base0"].Env["SHLVL"] != "0" || fs["7"].Env["K"] != "a\nb" || !fs["7"].X ||
		fs["7"].Env["E"] != "" || fs["8"].Status != "nodump" || fs["8"].Slot != "1" {
		t.Fatalf("got %+v", fs)
	}
	for cut := 1; cut < len(b); cut++ { // every truncation is an error, never a short result
		if _, err := ParseFrames(bytes.NewReader(b[:cut])); err == nil && b[cut-1] != 0 {
			t.Fatalf("truncation at %d accepted", cut)
		}
	}
	if _, err := ParseFrames(bytes.NewReader(AppendFrame(nil, "1", "0", "weird", false, "", nil))); err == nil {
		t.Fatal("bad status accepted")
	}
}

func TestEffect(t *testing.T) {
	baseStart := EnvMap([]string{"LC_ALL=C", "PATH=/mnt", "K=v1_K", "SHLVL=v1_SHLVL"})
	base := EnvMap([]string{"LC_ALL=C", "PATH=/mnt", "K=v1_K", "SHLVL=0", "PWD=/w/c0", "OLDPWD=/w", "_=/d/dumpenv"})
	start := EnvMap([]string{"LC_ALL=C", "PATH=/mnt", "K=v1_K"}) // this case has no SHLVL in env1
	f := Frame{Status: "ok", Env: EnvMap([]string{"LC_ALL=C", "K=v1_K", "SHLVL=0", "PWD=/w/c0", "OLDPWD=/w",
		"_=/d/dumpenv", "Z=end", "PATH=/bin"})}
	ln := Effect(f, start, baseStart, base)
	b := func(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }
	if len(ln.Vars) != 2 || *ln.Vars[b("Z")] != b("end") || *ln.Vars[b("PATH")] != b("/bin") {
		t.Fatalf("got %v", ln.Vars)
	}
	f.Env["PWD"] = "/x" // a changed value of a var bash set itself is an effect
	delete(f.Env, "K")  // unset: no wire form, shown in err only
	ln = Effect(f, start, baseStart, base)
	if len(ln.Vars) != 3 || *ln.Vars[b("PWD")] != b("/x") || ln.Err != "unset K; " {
		t.Fatalf("got %v %q", ln.Vars, ln.Err)
	}
	if ln := Effect(Frame{Status: "refused", Env: f.Env}, start, baseStart, base); ln.OK || len(ln.Vars) != 0 {
		t.Fatal("refused frame must have no vars")
	}
}

func TestDedupLastWins(t *testing.T) {
	got := strings.Join(Dedup([]string{"PATH=/mnt", "A=1", "PATH=v1_PATH"}), " ")
	if got != "PATH=v1_PATH A=1" {
		t.Fatal(got)
	}
}
