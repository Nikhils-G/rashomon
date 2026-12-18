// Command dumpenv prints its own environment as NAME\0VALUE\0 pairs on stdout.
//
// The bash harness execs it (statically linked, stdlib only) at the end of a
// sandboxed `set -a; . <case>` run, so its environment is exactly what bash
// exported (docs/PROTOCOL.md, "Sandbox (bash only)": "A static helper prints
// the resulting environment, separated by NUL").
//
//	dumpenv [<status file> <status>]
//
// Every builtin but . and exec is disabled when it runs, so the worker passes
// the source's $? here to be written to <status file>. After the dump it waits
// for every child it inherited from bash (background jobs such as `a&`), which
// replaces the `wait` builtin: their handler lines then land in this case's log.
package main

import (
	"os"
	"strings"
	"syscall"
)

func main() {
	if len(os.Args) == 3 {
		if err := os.WriteFile(os.Args[1], []byte(os.Args[2]), 0o644); err != nil {
			os.Exit(1)
		}
	}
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
	for {
		if _, err := syscall.Wait4(-1, nil, 0, nil); err != nil && err != syscall.EINTR {
			return // ECHILD: no children left
		}
	}
}
