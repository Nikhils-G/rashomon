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

const splitUsage = `usage: rashomon split FILE --as READER [--for a,b,...] [--max-bytes N]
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
	exit := exitAgree
	if l.Minimal {
		fmt.Fprintf(&b, "minimum: %d file(s)\n", len(l.Groups))
	} else {
		fmt.Fprintf(&b, "%d file(s), maybe not the minimum: some searches were undecided\n", len(l.Groups))
		exit = exitUndecided
	}
	for _, f := range in.res.Files {
		var omitted, undecided []string
		for _, k := range f.Keys {
			switch k.Status {
			case fix.Omitted:
				omitted = append(omitted, report.KeyText(k.Key))
			case fix.Undecided:
				undecided = append(undecided, report.KeyText(k.Key))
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
	}
	if l.Minimal && len(l.Groups) > 1 {
		writeBlocks(&b, in.res.Facts, l)
	}
	if _, err := io.WriteString(stdout, b.String()); err != nil {
		return exitInput
	}
	return exit
}
