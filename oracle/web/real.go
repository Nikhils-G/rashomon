// The REAL compose-go v2.9.1 env_file parser and docker/cli v29.1.3
// pkg/kvfile (plus runc's NUL check), called on bytes in memory (moved here from the wasm spike).
// Upstream code is used verbatim from the module cache; only the file is
// replaced by an in-memory reader. It only parses: input is never executed.
package main

import (
	"bytes"
	"fmt"
	"strings"

	"github.com/Nikhils-G/rashomon/oracle/run/wire"
	"github.com/Nikhils-G/rashomon/reader"
	"github.com/compose-spec/compose-go/v2/dotenv"
	"github.com/docker/cli/pkg/kvfile"
)

type readFunc func(src []byte, env map[string]string) (map[string]string, error)

// readCompose is what types.Project.WithServicesEnvironmentResolved does for
// one service with one env_file and no environment: entries
// (https://github.com/compose-spec/compose-go/blob/v2.9.1/types/project.go#L676-L708):
// dotenv.ParseWithFormat(".env") into an empty map, lookup = project env
// (project.go#L769-L777 opens the file and calls exactly this).
func readCompose(src []byte, env map[string]string) (map[string]string, error) {
	vars := map[string]string{}
	err := dotenv.ParseWithFormat(bytes.NewReader(src), ".env", vars, func(k string) (string, bool) {
		v, ok := env[k]
		return v, ok
	}, "")
	return vars, err
}

// readDockerRun is kvfile.ParseFromReader, the reader half of kvfile.Parse
// (https://github.com/docker/cli/blob/v29.1.3/pkg/kvfile/kvfile.go#L58-L79);
// the last duplicate wins, as in the daemon (see oracle/goreal/main.go).
func readDockerRun(src []byte, env map[string]string) (map[string]string, error) {
	lines, err := kvfile.ParseFromReader(bytes.NewReader(src), func(k string) (string, bool) {
		v, ok := env[k]
		return v, ok
	})
	if err != nil {
		return nil, err
	}
	vars := map[string]string{}
	for _, l := range lines {
		k, v, _ := strings.Cut(l, "=")
		vars[k] = v
	}
	// Then the NUL check of the container runtime, as oracle/goreal does: runc
	// v1.3.4 refuses an entry it keeps (the last per name) holding a NUL,
	// https://github.com/opencontainers/runc/blob/v1.3.4/libcontainer/env.go#L47-L53
	for k, v := range vars {
		if strings.IndexByte(k, 0) >= 0 || strings.IndexByte(v, 0) >= 0 {
			return nil, fmt.Errorf("invalid environment variable %q: contains nul byte (\\x00)", k)
		}
	}
	return vars, nil
}

// realOutcome reads src in env0 (empty) and env1 (docs/PROTOCOL.md) and
// merges the two as the driver does (oracle/run merge): a key with the same
// value in both is a Value, anything else is Env; refused in one env only
// makes every key Env.
func realOutcome(read readFunc, src []byte) reader.Outcome {
	env1 := map[string]string{}
	for _, n := range wire.Env1Names(src) {
		env1[n] = "v1_" + n
	}
	v0, err0 := read(src, map[string]string{})
	v1, err1 := read(src, env1)
	if err0 != nil {
		v0 = nil // a refusing env sets nothing (compose may have filled part of the map)
	}
	if err1 != nil {
		v1 = nil
	}
	o := reader.Outcome{OK: err0 == nil || err1 == nil}
	keys := map[string]bool{}
	for k := range v0 {
		keys[k] = true
	}
	for k := range v1 {
		keys[k] = true
	}
	for k := range keys {
		a, in0 := v0[k]
		b, in1 := v1[k]
		v := reader.Var{Key: k, Kind: reader.Env}
		if err0 == nil && err1 == nil && in0 && in1 && a == b {
			v.Kind, v.Val = reader.Value, a
		}
		o.Vars = append(o.Vars, v)
	}
	reader.SortVars(o.Vars)
	return o
}
