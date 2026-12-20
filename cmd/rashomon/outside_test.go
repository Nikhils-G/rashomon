// TestOutsideRecordedEnvironments pins a Not handled row of the README: a
// variable name or user that neither recorded environment holds reads as a
// fixed value. env1 sets only identifier words of the file, and the bash image
// has no user "runner", so these read as fixed although a real host holding
// such a variable or user gives the real program another value.
package main

import (
	"strings"
	"testing"
)

func TestOutsideRecordedEnvironments(t *testing.T) {
	realModels(t)
	for _, c := range []struct{ file, readers, want string }{
		{"DB_PASS=${db.pass}\n", "python-dotenv", `value ""  python-dotenv`}, // python-dotenv looks up db.pass in os.environ
		{"PORT=1\nserver.port\n", "docker-run", "1 key: 1 match"},            // kvfile looks up the bare server.port
		{"CACHE=~runner/cache\n", "bash", `value "~runner/cache"  bash`},     // bash expands ~runner where that user exists
	} {
		out, _, code := runCLI("check", writeEnv(t, c.file), "--readers", c.readers, "--show-values")
		if code != exitAgree || !strings.Contains(out, c.want) {
			t.Errorf("%q, %s: exit %d\n%s", c.file, c.readers, code, out)
		}
	}
}
