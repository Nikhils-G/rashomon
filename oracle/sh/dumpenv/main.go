// Command dumpenv prints its own environment as NAME\0VALUE\0 pairs on stdout.
//
// The bash harness execs it (statically linked, stdlib only) at the end of a
// sandboxed `set -a; . <case>` run, so its environment is exactly what bash
// exported (docs/PROTOCOL.md, "Sandbox (bash only)": "A static helper prints
// the resulting environment, separated by NUL").
package main

import (
	"os"
	"strings"
)

func main() {
	var out []byte
	for _, kv := range os.Environ() {
		k, v, _ := strings.Cut(kv, "=")
		out = append(out, k...)
		out = append(out, 0)
		out = append(out, v...)
		out = append(out, 0)
	}
	// One write, so a half-written dump only happens if the process is killed.
	if _, err := os.Stdout.Write(out); err != nil {
		os.Exit(1)
	}
}
