// TestEnvRefuseWithUnknown: ${NAME?w} makes env0 exit even when another key
// of the file is Unknown, so every key the model is sure of reads as Env.
// Before, an Unknown key held the refusal back and later keys read as fixed
// values. The readings were checked with real bash in sandbox v2
// (oracle/harness/bash, env0 and env1 merged): K and Z depend on the
// environment, and so do SHLVL and HOME, which the model reads as unknown.
package bash

import (
	"testing"

	"github.com/Nikhils-G/rashomon/reader"
)

func TestEnvRefuseWithUnknown(t *testing.T) {
	m := Machine{}
	for _, c := range []struct {
		name, src string
		want      reader.Outcome
	}{
		{"shlvl then required", "SHLVL=5\nK=${A?e}\nZ=end\n", out(false, "K", "e", "", "SHLVL", "u", "", "Z", "e", "")},
		{"brace export then required", "export HOME={a,b}\nK=${A?e}\nZ=end\n", out(false, "HOME", "u", "", "K", "e", "", "Z", "e", "")},
	} {
		if got := reader.Run(m, []byte(c.src)); !got.Equal(c.want) {
			t.Errorf("%s:\n got  %+v\n want %+v", c.name, got, c.want)
		}
	}
}
