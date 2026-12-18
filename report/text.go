// Plain-text output of a Report. Every key, value and path byte goes through
// Escape or KeyText. Mirrors no upstream code.
package report

import (
	"bufio"
	"fmt"
	"io"
	"strings"
)

// WriteText writes the table: a header, the file row, one block per key and a
// summary line.
func WriteText(w io.Writer, r Report, o Options) error {
	bw := bufio.NewWriter(w)
	fmt.Fprintf(bw, "check: %s\n", Escape(r.Path))
	if len(r.Readers) == 0 {
		fmt.Fprintln(bw, "readers: none (no reader model is registered in this build)")
	} else {
		fmt.Fprintf(bw, "readers: %s\n", strings.Join(r.Readers, " "))
	}
	if o.ShowValues {
		fmt.Fprintln(bw, "values: shown, escaped")
	} else {
		fmt.Fprintln(bw, "values: hidden; len is the length in bytes, fp matches equal values in this output only (--show-values prints them)")
	}
	fmt.Fprintln(bw)
	writeRow(bw, "file", r.File, &o)
	var n [3]int
	for _, k := range r.Keys {
		writeRow(bw, KeyText(k.Key), k, &o)
		n[k.Verdict]++
	}
	fmt.Fprintf(bw, "\n%d keys: %d match, %d differ, %d unknown\n", len(r.Keys), n[Match], n[Differ], n[Undecided])
	return bw.Flush()
}

func writeRow(w io.Writer, label string, row Row, o *Options) {
	fmt.Fprintf(w, "%s: %s\n", label, row.Verdict)
	texts := make([]string, len(row.Groups))
	width := 0
	for i, g := range row.Groups {
		texts[i] = readingText(g.Reading, o)
		width = max(width, len(texts[i]))
	}
	for i, g := range row.Groups {
		fmt.Fprintf(w, "  %-*s  %s\n", width, texts[i], strings.Join(g.Readers, " "))
	}
}

func readingText(r Reading, o *Options) string {
	if r.Status != Value {
		return r.Status.String()
	}
	if o.ShowValues {
		return `value "` + Escape(r.Val) + `"`
	}
	return fmt.Sprintf("value len=%d fp=%s", len(r.Val), Fingerprint(o.key(), r.Val))
}
