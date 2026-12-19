// TestWiringQuoting: each wire-in line is quoted for where it is pasted: the
// compose line as YAML (a quote doubled inside single quotes), the command
// lines as shell words.
package main

import "testing"

func TestWiringQuoting(t *testing.T) {
	for _, c := range []struct{ reader, path, want string }{
		{"compose", "demo.env", "env_file: demo.env"},
		{"compose", "it's x.env", "env_file: 'it''s x.env'"},
		{"docker-run", "it's x.env", `docker run --env-file 'it'\''s x.env' IMAGE`},
		{"bash", "it's x.env", `set -a; . './it'\''s x.env'; set +a`},
	} {
		if got := wiring(c.reader, c.path); got != c.want {
			t.Errorf("%s %q: got %s, want %s", c.reader, c.path, got, c.want)
		}
	}
}
