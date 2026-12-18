// Tests for the strict harness-output parser and env1 construction.
package wire

import (
	"bytes"
	"strings"
	"testing"
)

func TestParseGood(t *testing.T) {
	out := `{"n":0,"ok":true,"x":false,"vars":{"Sw==":"YWJj","Qg==":null},"err":"e"}` + "\n" +
		`{"n":1,"ok":false,"x":true,"vars":{}}` + "\n"
	rs, err := Parse([]byte(out), 2, true)
	if err != nil {
		t.Fatal(err)
	}
	if v := rs[0].Vars["K"]; v == nil || *v != "abc" {
		t.Errorf("K = %v, want abc", v)
	}
	if v, ok := rs[0].Vars["B"]; !ok || v != nil {
		t.Errorf("B = %v %v, want present and null", v, ok)
	}
	if rs[0].Err != "e" || rs[1].OK || !rs[1].X || len(rs[1].Vars) != 0 {
		t.Errorf("got %+v", rs)
	}
	if rs, err := Parse(nil, 0, false); err != nil || rs != nil {
		t.Errorf("empty shard: %v %v", rs, err)
	}
}

func TestParseStrict(t *testing.T) {
	ok := `{"n":0,"ok":true,"x":false,"vars":{}}`
	for name, out := range map[string]string{
		"no final newline": ok,
		"too few lines":    "",
		"too many lines":   ok + "\n" + ok + "\n",
		"blank line":       "\n",
		"wrong n":          `{"n":1,"ok":true,"x":false,"vars":{}}` + "\n",
		"missing ok":       `{"n":0,"x":false,"vars":{}}` + "\n",
		"missing x":        `{"n":0,"ok":true,"vars":{}}` + "\n",
		"missing vars":     `{"n":0,"ok":true,"x":false}` + "\n",
		"null vars":        `{"n":0,"ok":true,"x":false,"vars":null}` + "\n",
		"unknown field":    `{"n":0,"ok":true,"x":false,"vars":{},"y":1}` + "\n",
		"trailing data":    ok + "{}\n",
		"ok false vars":    `{"n":0,"ok":false,"x":false,"vars":{"Sw==":null}}` + "\n",
		"x not bash":       `{"n":0,"ok":true,"x":true,"vars":{}}` + "\n",
		"bad base64 key":   `{"n":0,"ok":true,"x":false,"vars":{"@@":null}}` + "\n",
		"bad base64 value": `{"n":0,"ok":true,"x":false,"vars":{"Sw==":"%%"}}` + "\n",
		"noncanon base64":  `{"n":0,"ok":true,"x":false,"vars":{"Sx==":null}}` + "\n",
		"unpadded base64":  `{"n":0,"ok":true,"x":false,"vars":{"Sw":null}}` + "\n",
		"duplicate key":    `{"n":0,"ok":true,"x":false,"vars":{"Sw==":null,"Sw==":"YQ=="}}` + "\n",
		"number value":     `{"n":0,"ok":true,"x":false,"vars":{"Sw==":1}}` + "\n",
		"object value":     `{"n":0,"ok":true,"x":false,"vars":{"Sw==":{}}}` + "\n",
		"string ok":        `{"n":0,"ok":"true","x":false,"vars":{}}` + "\n",
	} {
		if _, err := Parse([]byte(out), 1, false); err == nil {
			t.Errorf("%s: accepted %q", name, out)
		}
	}
}

func TestEnv1(t *testing.T) {
	if len(baseNames) != 363+8 {
		t.Fatalf("base names: %d, want 371", len(baseNames))
	}
	names := Env1Names([]byte("K=abc\n1foo $BAR_9 ${a}\n"))
	if len(names) != 371+3 { // abc, foo, BAR_9 are new; K and a are base names
		t.Errorf("got %d names, want 374", len(names))
	}
	e := Env1([]byte("zz"))
	if bytes.HasSuffix(e, []byte{0}) || !bytes.Contains(e, []byte("\x00zz=v1_zz")) || !bytes.HasPrefix(e, []byte("A=v1_A\x00")) {
		t.Errorf("env1 file: %q", e[:40])
	}
	if got := strings.Count(string(e), "\x00"); got != 371 {
		t.Errorf("%d separators, want 371", got)
	}
	long := strings.Repeat("w", MaxEnv1Name)
	if n := len(Env1Names([]byte(long + " " + long + "w"))); n != 371+1 {
		t.Errorf("a word of MaxEnv1Name bytes is set and a longer one is not: got %d names, want 372", n)
	}
}
