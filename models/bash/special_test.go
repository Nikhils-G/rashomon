// Tests for bash's own variables (special.go): files a `check` user writes,
// read through the model, against the readings real bash 5.2.21 gave through
// oracle/harness/bash-v2 (env0 and env1 merged; oracle/kat/bash-v2-extra.jsonl sv-*).
package bash

import (
	"testing"

	"github.com/Nikhils-G/rashomon/corpus"
	"github.com/Nikhils-G/rashomon/reader"
)

func TestSpecialVariables(t *testing.T) {
	for _, c := range []struct {
		name, src string
		want      reader.Outcome
	}{
		// UID is readonly unless imported: env0 refuses it, env1 sets it.
		{"compose-uid", "UID=1000\nGID=1000\n", out(false, "UID", "e", "", "GID", "v", "1000")},
		{"uid-groups-ppid", "UID=1000\nGROUPS=staff\nPPID=1\n", out(false, "UID", "e", "", "GROUPS", "e", "")},
		{"euid", "EUID=0\n", out(false, "EUID", "e", "")},
		{"k-before-uid", "K=v UID=5\nZ=end\n", out(false, "K", "v", "v", "UID", "e", "", "Z", "v", "end")},
		{"ppid-both", "K=v PPID=1\nZ=end\n", out(false, "K", "v", "v", "Z", "v", "end")},
		{"groups-keeps-rest", "GROUPS=1; K=v\nZ=end\n", out(false, "GROUPS", "e", "", "K", "v", "v", "Z", "v", "end")},
		{"bashpid-ignored", "BASHPID=3 K=v\nZ=end\n", out(false, "K", "v", "v", "Z", "v", "end")},
		{"optind-plain", "OPTIND=5\nK=$OPTIND\n", out(false, "OPTIND", "v", "5", "K", "v", "5")},
		{"ifs-ref", "K=$IFS\nZ=end\n", out(false, "K", "v", " \t\n", "Z", "v", "end")},
		{"version-ref", "K=$BASH_VERSION\n", out(false, "K", "v", "5.2.21(1)-release")},
		{"p10", "K=${10}x${12}\n", out(false, "K", "v", "x")},
		{"uid-cmd-word", "K=1 $UID\nZ=end\n", out(true, "Z", "v", "end")},
		{"ifs-cmd-word", "K=1 $IFS\nZ=end\n", out(false, "K", "v", "1", "Z", "v", "end")},
		{"hash-of-file-key", "K=v\nL=${#K}\n", out(false, "K", "v", "v", "L", "u", "")},
	} {
		if got := reader.Run(Machine{}, []byte(c.src)); !same(got, c.want) {
			t.Errorf("%s %q: got %+v, want %+v", c.name, c.src, got, c.want)
		}
	}
	// Exact or unknown, never a guess: these must abstain.
	for _, src := range []string{
		"UID=5 K=v\nZ=end\n",                     // env0 drops K, env1 keeps it
		"POSIXLY_CORRECT=y\nUID=1\nK=v\nZ=end\n", // env0 exits at UID in POSIX mode
		"K=v # POSIXLY_CORRECT\n",                // env1 imports it and starts in POSIX mode
		"K=v\nZ=1 # EPOCHREALTIME",               // env1 exports a clock value
		"BASH_COMPAT=31\nK=v\n",
		"IFS=x\nK=v\n",
		"SHLVL=9\n",   // the dump's exec lowers it
		"K=$RANDOM\n", // and env1 exports RANDOM after the read
		"K=$LINENO\n",
		"K=$BASH\n", // the start-up PATH search, which env1 may change
		"OPTIND=1+1\n",
		"UID=(1 2)\n",
		"K=${UID?}\n",
	} {
		if got := reader.Run(Machine{}, []byte(src)); !corpus.Abstains(got) {
			t.Errorf("%q: got %+v, want an abstention", src, got)
		}
	}
}
