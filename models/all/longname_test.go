// TestLongNames pins the README Not-handled row on names over
// wire.MaxEnv1Name (1024) bytes: env1 never sets one (the bash sandbox could
// not start with a 64 KiB name), so the recorded readings treat such a name as
// unset, while these models read a reference to it as depending on the
// environment, as a real environment allows. At 1024 bytes both agree.
package all

import (
	"strings"
	"testing"

	"github.com/Nikhils-G/rashomon/oracle/run/wire"
	"github.com/Nikhils-G/rashomon/reader"
)

func TestLongNames(t *testing.T) {
	long := strings.Repeat("A", wire.MaxEnv1Name+1)
	for _, c := range []struct{ reader, src, key string }{
		{"python-dotenv", "K=${" + long + "}\n", "K"},
		{"compose", "K=${" + long + "}\n", "K"},
		{"compose", "K=$" + long + "\n", "K"},
		{"bash", "K=${" + long + "}\n", "K"},
		{"bash", "K=$" + long + "\n", "K"},
		{"docker-run", long + "\n", long},
	} {
		m, _ := reader.Get(c.reader)
		got := reader.Run(m, []byte(c.src))
		var kind reader.Kind
		for _, v := range got.Vars {
			if v.Key == c.key {
				kind = v.Kind
			}
		}
		if kind != reader.Env {
			t.Errorf("%s on a %d-byte name: key %q is %v, want Env (the README row says so)", c.reader, len(long), c.key[:min(len(c.key), 8)], kind)
		}
	}
}
