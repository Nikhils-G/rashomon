// rashomon split: the fewest files that give every selected reader the value
// --as reads for every key, and why no layout with fewer files works
// (package split). It writes nothing; rashomon fix --split writes the files.
package main

import (
	"flag"
	"fmt"
	"io"
	"strings"

	"github.com/Nikhils-G/rashomon/fix"
	"github.com/Nikhils-G/rashomon/report"
)

const splitUsage = `usage: rashomon split FILE --as READER [--for a,b,...] [--timeout D] [--max-bytes N] [--lf]
exit: 0 the minimum layout, 1 no layout works (a file fails the model
read-back), 2 unreadable input, 3 over --max-bytes, 4 usage error,
5 undecided (a key, or whether the layout is the minimum).
`

func runSplit(args []string, stdout, stderr io.Writer) int {
	fl := flag.NewFlagSet("split", flag.ContinueOnError)
	yes := true
	in, code := loadFix("split", splitUsage, fl, args, &yes, stderr)
	if code >= 0 {
		return code
	}
	l := in.res.Layout
	var b strings.Builder
	fmt.Fprintf(&b, "split: %s\nas: %s (its reading is the intended value)\nreaders: %s\n\n", report.Escape(in.path), in.as.Name(), strings.Join(names(in.ms), " "))
	if in.lf {
		b.WriteString("line endings: every CR LF read as LF (--lf)\n\n")
	}
	exit := exitAgree
	if writeTrouble(&b, in) {
		exit = exitUndecided
	}
	failed := false
	for _, f := range in.res.Files {
		failed = failed || len(f.Problems) > 0
	}
	switch {
	case failed:
		// A line no spelling touches (a command, say) makes some reader fail
		// even alone: no layout works, so none is called the minimum.
		fmt.Fprintf(&b, "no layout works: some reader fails the model read-back even in a file of its own\n")
		exit = exitDiffer
	case l.Minimal:
		fmt.Fprintf(&b, "minimum: %d file(s)\n", len(l.Groups))
	default:
		fmt.Fprintf(&b, "%d file(s), maybe not the minimum: some searches were undecided\n", len(l.Groups))
		exit = exitUndecided
	}
	for _, f := range in.res.Files {
		var omitted, undecided []string
		for _, k := range f.Keys {
			switch k.Status {
			case fix.Omitted:
				omitted = append(omitted, in.keyName(k.Key))
			case fix.Undecided:
				undecided = append(undecided, in.keyName(k.Key))
				exit = exitUndecided
			}
		}
		fmt.Fprintf(&b, "  %s: %s\n", report.Escape(filePath(in, f)), strings.Join(names(f.Readers), " "))
		if len(omitted) > 0 {
			fmt.Fprintf(&b, "    omitted (no reader of this file can hold the value): %s\n", strings.Join(omitted, " "))
		}
		if len(undecided) > 0 {
			fmt.Fprintf(&b, "    undecided: %s\n", strings.Join(undecided, " "))
		}
		for _, k := range f.Keys {
			if k.Status == fix.Undecided && strings.Contains(k.Reason, "(--lf)") {
				b.WriteString("    lines end in CR LF and a reader keeps the CR in the value: --lf reads the file with LF line endings\n")
				break
			}
		}
		for _, p := range f.Problems {
			fmt.Fprintf(&b, "    read-back FAILED: %s\n", p)
		}
	}
	if !failed && l.Minimal && len(l.Groups) > 1 {
		writeBlocks(&b, in, l)
	}
	if _, err := io.WriteString(stdout, b.String()); err != nil {
		return exitInput
	}
	return exit
}
