// The page's prove refuses an --as reading that is not the file's to give,
// exactly like the CLI (both use report.TargetValue).
package main

import (
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"

	_ "github.com/Nikhils-G/rashomon/models/all" // main_js.go registers the models in the page
)

func TestProveRefusesCommandReading(t *testing.T) {
	src := []byte("CMD=$(echo ran-a-command)\nB=x\n")
	opts, _ := json.Marshal(map[string]any{"key_b64": base64.StdEncoding.EncodeToString([]byte("CMD")), "as": "bash"})
	out := proveKey(src, string(opts))
	if !strings.Contains(out, "runs a command") || strings.Contains(out, `"sat"`) {
		t.Fatalf("prove --as bash on a command substitution: %s", out)
	}
	opts, _ = json.Marshal(map[string]any{"key_b64": base64.StdEncoding.EncodeToString([]byte("B")), "as": "python-dotenv"})
	if out := proveKey(src, string(opts)); !strings.Contains(out, `"sat"`) && !strings.Contains(out, `"impossible"`) {
		t.Fatalf("prove --as python-dotenv on B: %s", out)
	}
}
