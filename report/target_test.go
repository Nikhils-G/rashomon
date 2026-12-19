// TargetValue with the real models: a plain value is returned; a reading that
// runs a command, refuses the file, abstains or is not a value is refused.
package report_test

import (
	"strings"
	"testing"

	_ "github.com/Nikhils-G/rashomon/models/all"
	"github.com/Nikhils-G/rashomon/reader"
	"github.com/Nikhils-G/rashomon/report"
)

func TestTargetValue(t *testing.T) {
	get := func(name string) reader.Machine {
		m, ok := reader.Get(name)
		if !ok {
			t.Fatalf("no model %s", name)
		}
		return m
	}
	for _, c := range []struct {
		reader, src, key, want, err string
	}{
		{"python-dotenv", "K=v w\n", "K", "v w", ""},
		{"bash", "CMD=$(echo ran-a-command)\nB=x\n", "CMD", "", "runs a command"},
		{"bash", "B=x\nCMD=$(echo ran-a-command)\n", "B", "", "runs a command"},
		{"bash", "A=1 | sh\nK=v\n", "K", "", "abstains"},
		{"compose", "K=${C:?boom}\n", "K", "", "not as a value"},
		{"python-dotenv", "K\n", "K", "", "not as a value"},
		{"python-dotenv", "A=1\n", "K", "", "does not set"},
		{"systemd", "K=a\x00\n", "K", "", "refuses the whole file"},
	} {
		v, err := report.TargetValue(get(c.reader), []byte(c.src), c.key)
		switch {
		case c.err == "" && (err != nil || string(v) != c.want):
			t.Errorf("%s %q: %q, %v; want %q", c.reader, c.src, v, err, c.want)
		case c.err != "" && (err == nil || !strings.Contains(err.Error(), c.err)):
			t.Errorf("%s %q: %q, %v; want an error with %q", c.reader, c.src, v, err, c.err)
		}
	}
}
