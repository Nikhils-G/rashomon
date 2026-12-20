// Command rashomon shows how seven programs read one .env file. main.go only
// dispatches to a subcommand; each subcommand lives in its own file.
package main

import (
	"fmt"
	"io"
	"os"

	_ "github.com/Nikhils-G/rashomon/models/all"
)

// Exit codes shared by every subcommand.
const (
	exitAgree  = 0 // all readers agree
	exitDiffer = 1 // some readers disagree
	exitInput  = 2 // unreadable input, or not a regular file
	exitLimit  = 3 // a limit was exceeded (--max-bytes)
	exitUsage  = 4 // usage error
)

var commands = map[string]func(args []string, stdout, stderr io.Writer) int{
	"check":       runCheck,
	"explain":     runExplain,
	"fix":         runFix,
	"prove":       runProve,
	"selftest":    runSelftest,
	"split":       runSplit,
	"spot":        runSpot,
	"verify-cert": runVerifyCert,
}

// defaultMaxBytes is the default input limit of every subcommand. Hostile
// inputs (a huge unterminated quote) cost the slowest models hundreds of
// bytes of memory per input byte, so the default stays well inside a laptop;
// --max-bytes raises it explicitly.
const defaultMaxBytes = 8 << 20

const usage = `usage: rashomon check FILE [--readers a,b,...] [--show-values] [--json] [--max-bytes N]
       rashomon explain FILE --key K [--readers a,b,...] [--show-values] [--json] [--max-bytes N]
       rashomon fix FILE --as READER [--for a,b,...] [--split] [--write|--stdout|--dry-run] [--force] [--real] [--harness DIR|--harness-dir DIR] [--show-values] [--timeout D] [--max-bytes N] [--lf]
       rashomon split FILE --as READER [--for a,b,...] [--timeout D] [--max-bytes N] [--lf]
       rashomon prove FILE --key K --as READER [--for a,b,...] [--show-values] [--json] [--cert PATH] [--max-states N] [--timeout D] [--max-bytes N]
       rashomon verify-cert FILE --key K --cert PATH [--max-bytes N]
       rashomon selftest
       rashomon spot [--n 300] [--seed S] [--harness-dir DIR] [--repo DIR]

  check        what each reader reads, key by key
  explain      why, rule by rule, with the upstream lines
  fix          rewrite the file for a set of readers (a dry run unless --write)
  split        the fewest files that the readers all read as one reader does
  prove        one line a set of readers reads as the value, or a certificate that none exists
  verify-cert  check a certificate again
  selftest     replay the real readings embedded in the binary
  spot         read a sample of the committed cases again with the real programs (Docker)
Each command's --help gives its exit codes; values are hidden unless --show-values.
`

func main() { os.Exit(run(os.Args[1:], os.Stdout, os.Stderr)) }

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, usage)
		return exitUsage
	}
	switch args[0] {
	case "help", "-h", "-help", "--help":
		fmt.Fprint(stdout, usage)
		return exitAgree
	}
	cmd, ok := commands[args[0]]
	if !ok {
		fmt.Fprintf(stderr, "rashomon: unknown command %q\n%s", args[0], usage)
		return exitUsage
	}
	return cmd(args[1:], stdout, stderr)
}
