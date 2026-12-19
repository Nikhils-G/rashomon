// Plain-text output of a Report. Every key, value and path byte goes through
// Escape or KeyText. Mirrors no upstream code.
package report

import (
	"bufio"
	"fmt"
	"io"
	"strconv"
	"strings"
	"unicode/utf8"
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
	loose := 0 // keys every reader reads alike, but not as a fixed value
	for _, k := range r.Keys {
		writeRow(bw, o.KeyLabel(k.Key, k.InValue), k, &o)
		if k.Verdict == Match && !k.Groups[0].Fixed() {
			loose++
			continue
		}
		n[k.Verdict]++
	}
	keys := "keys"
	if len(r.Keys) == 1 {
		keys = "key"
	}
	fmt.Fprintf(bw, "\n%d %s: %d match, %d differ, %d unknown", len(r.Keys), keys, n[Match], n[Differ], n[Undecided])
	if loose > 0 {
		fmt.Fprintf(bw, ", %d read alike by every reader but with no fixed value (see its row)", loose)
	}
	bw.WriteString("\n")
	return bw.Flush()
}

// writeRow writes with WriteString, not fmt: on a million keys fmt was a
// quarter of check's output time. The padding is fmt's %-*s: width is in
// bytes, the padding in runes.
func writeRow(w *bufio.Writer, label string, row Row, o *Options) {
	w.WriteString(label + ": " + row.Word() + "\n")
	texts := make([]string, len(row.Groups))
	width := 0
	for i, g := range row.Groups {
		texts[i] = readingText(g.Reading, o)
		width = max(width, len(texts[i]))
	}
	for i, g := range row.Groups {
		w.WriteString("  ")
		w.WriteString(texts[i])
		for n := utf8.RuneCountInString(texts[i]); n < width; n++ {
			w.WriteByte(' ')
		}
		w.WriteString("  ")
		for j, r := range g.Readers {
			if j > 0 {
				w.WriteByte(' ')
			}
			w.WriteString(r)
		}
		w.WriteByte('\n')
	}
}

func readingText(r Reading, o *Options) string {
	if r.Status != Value {
		return r.Status.String()
	}
	if o.ShowValues {
		return `value "` + Escape(r.Val) + `"`
	}
	return "value len=" + strconv.Itoa(len(r.Val)) + " fp=" + o.fp(r.Val)
}
