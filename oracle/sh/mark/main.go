// Command mark runs INSIDE the bash sandbox container only. The worker's
// command_not_found_handle execs it (`exec /d/mark "$@"`), so an attempted
// command is signalled without any builtin: every builtin except . and exec is
// disabled (docs/PROTOCOL.md "Sandbox (bash only)"). bash runs the handler in a
// subshell, so the exec never replaces the shell that sources the case.
//
// It writes the command name and "\n" to fd 3 (the worker's log) and exits 127,
// bash's "not found" status. If fd 3 is unusable (the case closed it with
// `exec 3>&-`), it leaves a file in the working dir instead, which the worker
// also counts as x.
package main

import "os"

func main() {
	name := ""
	if len(os.Args) > 1 {
		name = os.Args[1]
	}
	if _, err := os.NewFile(3, "log").Write([]byte(name + "\n")); err != nil {
		os.WriteFile(".rashomon-mark", nil, 0o644)
	}
	os.Exit(127)
}
