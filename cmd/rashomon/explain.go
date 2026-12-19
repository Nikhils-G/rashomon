// rashomon explain: for one key, what each selected reader model reads and
// why, with each rule's text and upstream permalink. The core lives in package
// explain (shared with the browser playground); this file is the flags,
// input checks and exit codes.
package main

import (
	"flag"
	"fmt"
	"io"

	"github.com/Nikhils-G/rashomon/explain"
	"github.com/Nikhils-G/rashomon/report"
)

const explainUsage = `usage: rashomon explain FILE --key K [--readers a,b,...] [--show-values] [--json] [--max-bytes N]
exit 0 only when every selected reader reads K as the same fixed value (the
same bytes, or all "no value"); otherwise exit 1. 2: unreadable input,
3: over --max-bytes, 4: usage error.
`

// explainKey is explain.Key; the CLI tests call it by this name.
var explainKey = explain.Key

func runExplain(args []string, stdout, stderr io.Writer) int {
	fl := flag.NewFlagSet("explain", flag.ContinueOnError)
	key := fl.String("key", "", "the key to explain (required; a key name, never its value)")
	readers := fl.String("readers", "", "comma-separated readers (default: every registered model)")
	show := fl.Bool("show-values", false, "print values, escaped (default: length and fingerprint only)")
	asJSON := fl.Bool("json", false, "print a JSON document")
	maxBytes := fl.Int64("max-bytes", defaultMaxBytes, "refuse files larger than this many bytes")
	files, code := parseFlags(fl, args, explainUsage, stderr)
	if code >= 0 {
		return code
	}
	fail := func(code int, format string, a ...any) int {
		fmt.Fprintf(stderr, "rashomon explain: "+format+"\n", a...)
		return code
	}
	switch {
	case len(files) != 1:
		return fail(exitUsage, "want exactly one FILE, got %d\n%s", len(files), explainUsage)
	case *key == "":
		return fail(exitUsage, "--key is required\n%s", explainUsage)
	case *maxBytes <= 0:
		return fail(exitUsage, "--max-bytes must be positive")
	case emptyList(fl, "readers"):
		return fail(exitUsage, "--readers is empty: name at least one reader (or leave it out for all)")
	}
	ms, err := selectReaders(*readers)
	if err != nil {
		return fail(exitUsage, "%v", err)
	}
	src, code, err := readInput(files[0], *maxBytes)
	if err != nil {
		return fail(code, "%s: %v", report.Escape(files[0]), err)
	}
	var ex []explain.Explained
	for _, m := range ms {
		ex = append(ex, explainKey(m, src, *key))
	}
	verdict, safe := explain.Verdict(ex)
	fpKey := newFPKey()
	if *asJSON {
		err = explain.WriteJSON(stdout, files[0], *key, verdict, ex, *show, fpKey)
	} else {
		err = explain.WriteText(stdout, files[0], *key, explain.Word(verdict, safe, ex), ex, *show, fpKey)
	}
	if err != nil {
		return fail(exitInput, "writing output: %v", err)
	}
	if safe {
		return exitAgree
	}
	return exitDiffer
}
