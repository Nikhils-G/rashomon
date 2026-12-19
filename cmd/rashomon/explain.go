// rashomon explain: for one key, what each selected reader model reads (the
// same words and masking as check) and why, from the model's own events: the
// rule that began the assignment, which byte ranges of the value came from
// which rule, the rule that ended it; or the rule that skipped the line,
// refused the file, ran a command or made the model abstain. Each rule is
// printed with its text and upstream permalink from the registry the models
// fill (reader.RuleFor). Values come only from the file; their bytes are
// printed only with --show-values, escaped.
package main

import (
	"encoding/base64"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/Nikhils-G/rashomon/reader"
	"github.com/Nikhils-G/rashomon/report"
)

const explainUsage = `usage: rashomon explain FILE --key K [--readers a,b,...] [--show-values] [--json] [--max-bytes N]
exit 0 only when every selected reader reads K as the same fixed value (the
same bytes, or all "no value"); otherwise exit 1. 2: unreadable input,
3: over --max-bytes, 4: usage error.
`

// maxSkips caps the skipped lines listed per reader: a hostile file can repeat a key a million times.
const maxSkips = 5

// cause is one event that shaped a reading. Op is the event's op; for OpByte
// (and OpBytes) From and To are a byte range of the value, To exclusive.
type cause struct {
	Op       reader.Op
	Line     int
	Rule     reader.RuleID
	From, To int
}

// explained is one reader's reading of the key and the events behind it.
type explained struct {
	Reader  string
	Reading report.Reading
	Causes  []cause
	More    int // skipped lines of the key not listed in Causes
}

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
	var ex []explained
	for _, m := range ms {
		ex = append(ex, explainKey(m, src, *key))
	}
	verdict, safe := explainVerdict(ex)
	fpKey := newFPKey()
	if *asJSON {
		err = writeExplainJSON(stdout, files[0], *key, verdict, ex, *show, fpKey)
	} else {
		err = writeExplainText(stdout, files[0], *key, explainWord(verdict, safe, ex), ex, *show, fpKey)
	}
	if err != nil {
		return fail(exitInput, "writing output: %v", err)
	}
	if safe {
		return exitAgree
	}
	return exitDiffer
}

// explainKey folds m's events over src as reader.Run does, keeping the events
// of key's assignments. Its readings follow report.Build's order (Exec >
// Refused > Unknown > NotSet > the commit's kind; TestExplainMatchesCheck holds
// them together), and a command run belongs to key as in report's execKeys:
// key's assignment is open at OpExec, or key was begun in the same Step batch.
// It steps byte by byte, without Batcher, to know the line of every event.
func explainKey(m reader.Machine, src []byte, key string) explained {
	var (
		ok, stopped, inAssgn, isKey bool = true, false, false, false
		set, beganInBatch           bool
		kind                        reader.Kind
		val, curVal                 []byte
		cur, last, skips            []cause
		more                        int
		execAt, rejectAt, unknownAt *cause
		envAt, stopAt               *cause
		line                        = 1
	)
	at := func(e reader.Event) *cause { return &cause{Op: e.Op, Line: line, Rule: e.Rule} }
	apply := func(evs []reader.Event) {
		beganInBatch = false
		for _, e := range evs {
			if stopped || !ok {
				return
			}
			switch e.Op {
			case reader.OpBegin:
				inAssgn, isKey = true, e.Key == key
				curVal = curVal[:0]
				cur = nil
				if isKey {
					beganInBatch = true
					cur = []cause{*at(e)}
				}
			case reader.OpByte, reader.OpBytes:
				if !inAssgn || !isKey {
					continue
				}
				n := 1
				if e.Op == reader.OpBytes {
					n = len(e.Key)
					curVal = append(curVal, e.Key...)
				} else {
					curVal = append(curVal, e.B)
				}
				if l := &cur[len(cur)-1]; l.Op == reader.OpByte && l.Rule == e.Rule {
					l.To += n
				} else {
					cur = append(cur, cause{Op: reader.OpByte, Line: line, Rule: e.Rule, From: len(curVal) - n, To: len(curVal)})
				}
			case reader.OpCommit:
				if inAssgn && isKey {
					set, kind, val = true, e.Kind, append(val[:0], curVal...)
					last = append(cur, *at(e))
					skips, more = nil, 0
				}
				inAssgn = false
			case reader.OpDrop:
				if inAssgn && isKey {
					if len(skips) < maxSkips {
						skips = append(skips, cause{Op: reader.OpDrop, Line: cur[0].Line, Rule: e.Rule})
					} else {
						more++
					}
				}
				inAssgn = false
			case reader.OpExec:
				if execAt == nil && ((inAssgn && isKey) || beganInBatch) {
					execAt = at(e)
				}
			case reader.OpStop:
				stopped, stopAt = true, at(e)
			case reader.OpReject:
				ok, rejectAt = false, at(e)
			case reader.OpEnvRefuse:
				if envAt == nil {
					envAt = at(e)
				}
			case reader.OpUnknown:
				if unknownAt == nil {
					unknownAt = at(e)
				}
			}
		}
	}
	st := m.Start()
	var buf []reader.Event
	for i, b := range src {
		st, buf = m.Step(st, b, buf[:0])
		apply(buf)
		if b == '\n' && i+1 < len(src) {
			line++ // an event at the end of input after a final LF stays on the last line
		}
		if !ok {
			break
		}
	}
	if ok {
		apply(m.End(st, buf[:0]))
	}

	ex := explained{Reader: m.Name()}
	one := func(s report.Status, c *cause) explained {
		ex.Reading.Status = s
		ex.Causes = []cause{*c}
		return ex
	}
	switch {
	case execAt != nil:
		return one(report.Exec, execAt)
	case !ok:
		return one(report.Refused, rejectAt)
	case unknownAt != nil:
		return one(report.Unknown, unknownAt)
	case !set:
		ex.Reading.Status = report.NotSet
		ex.Causes, ex.More = skips, more
		if stopAt != nil {
			ex.Causes = append(ex.Causes, *stopAt)
		}
		return ex
	}
	ex.Causes = last
	switch {
	case envAt != nil && kind != reader.Unknown:
		ex.Reading.Status = report.Env
		ex.Causes = append(ex.Causes, *envAt)
	case kind == reader.Value:
		ex.Reading = report.Reading{Status: report.Value, Val: string(val)}
	case kind == reader.NoValue:
		ex.Reading.Status = report.NoValue
	case kind == reader.Env:
		ex.Reading.Status = report.Env
	default:
		ex.Reading.Status = report.Unknown
	}
	if ex.Reading.Status != report.Value { // byte ranges describe a value only
		kept := ex.Causes[:0]
		for _, c := range ex.Causes {
			if c.Op != reader.OpByte {
				kept = append(kept, c)
			}
		}
		ex.Causes = kept
	}
	ex.Causes = append(ex.Causes, skips...)
	ex.More = more
	return ex
}

// explainVerdict groups the readings as check does: matches (one reading, not
// unknown), differs (two or more known readings) or unknown. safe is check's
// exit rule for one key: it matches and is a value or "no value".
func explainVerdict(ex []explained) (verdict report.Verdict, safe bool) {
	var seen []report.Reading
	known := 0
	for _, e := range ex {
		if !containsReading(seen, e.Reading) {
			seen = append(seen, e.Reading)
			if e.Reading.Status != report.Unknown {
				known++
			}
		}
	}
	switch {
	case known > 1:
		return report.Differ, false
	case known < len(seen):
		return report.Undecided, false
	}
	safe = len(seen) == 1 && (seen[0].Status == report.Value || seen[0].Status == report.NoValue)
	return report.Match, safe
}

// explainWord is the last line's verdict. Like check's (report.Row.Word), it
// says "matches" only when the exit is 0: readers that agree on something
// that is not a fixed value print that reading, and a key no line of the file
// assigns, for any reader, is "not in the file".
func explainWord(verdict report.Verdict, safe bool, ex []explained) string {
	if verdict != report.Match || safe {
		return verdict.String()
	}
	for _, e := range ex {
		if len(e.Causes) > 0 {
			return e.Reading.Status.String()
		}
	}
	return "not in the file"
}

func containsReading(rs []report.Reading, r report.Reading) bool {
	for _, x := range rs {
		if x == r {
			return true
		}
	}
	return false
}

// what names a cause in the text output.
func (c cause) what() string {
	switch c.Op {
	case reader.OpBegin:
		return "starts"
	case reader.OpByte:
		if c.To-c.From == 1 {
			return "byte " + strconv.Itoa(c.From)
		}
		return "bytes " + strconv.Itoa(c.From) + "-" + strconv.Itoa(c.To-1)
	case reader.OpCommit:
		return "ends"
	case reader.OpDrop:
		return "skips line"
	case reader.OpExec:
		return "runs a command"
	case reader.OpReject:
		return "refuses file"
	case reader.OpUnknown:
		return "abstains"
	case reader.OpEnvRefuse:
		return "may refuse file"
	case reader.OpStop:
		return "stops reading"
	}
	return "event"
}

// code names a cause in the JSON output.
func (c cause) code() string {
	return [...]string{"begin", "bytes", "commit", "drop", "exec", "stop", "reject", "warn", "env-refuse", "unknown", "bytes"}[c.Op]
}

func valueText(r report.Reading, show bool, fpKey []byte) string {
	switch {
	case r.Status != report.Value:
		return r.Status.String()
	case show:
		return `value "` + report.Escape(r.Val) + `"`
	}
	return "value len=" + strconv.Itoa(len(r.Val)) + " fp=" + report.Fingerprint(fpKey, r.Val)
}

func writeExplainText(w io.Writer, path, key, verdict string, ex []explained, show bool, fpKey []byte) error {
	var b strings.Builder
	fmt.Fprintf(&b, "explain: %s\nkey: %s\n", report.Escape(path), report.KeyText(key))
	if show {
		b.WriteString("values: shown, escaped; byte ranges count from the start of the value\n")
	} else {
		b.WriteString("values: hidden; len is the length in bytes, fp matches equal values in this output only (--show-values prints them); byte ranges count from the start of the value\n")
	}
	for _, e := range ex {
		fmt.Fprintf(&b, "\n%s: %s\n", e.Reader, valueText(e.Reading, show, fpKey))
		if len(e.Causes) == 0 {
			fmt.Fprintf(&b, "  no line of the file assigns %s\n", report.KeyText(key))
		}
		width := 0
		for _, c := range e.Causes {
			width = max(width, utf8.RuneCountInString(c.label(e.Reading, show)))
		}
		told := map[reader.RuleID]bool{} // a rule's text and link are printed once per reader
		for i, c := range e.Causes {
			l := c.label(e.Reading, show)
			fmt.Fprintf(&b, "  %s%s  %s", l, strings.Repeat(" ", width-utf8.RuneCountInString(l)), c.Rule)
			if i == 0 || c.Line != e.Causes[i-1].Line { // the line is printed when it changes
				fmt.Fprintf(&b, " (line %d)", c.Line)
			}
			b.WriteByte('\n')
			if told[c.Rule] {
				continue
			}
			told[c.Rule] = true
			pad := strings.Repeat(" ", width+4)
			if r, ok := reader.RuleFor(c.Rule); ok {
				fmt.Fprintf(&b, "%s%s\n%s%s\n", pad, r.Text, pad, r.Source)
			} else {
				fmt.Fprintf(&b, "%s(no documentation is registered for this rule)\n", pad)
			}
		}
		if e.More > 0 {
			fmt.Fprintf(&b, "  and %d more skipped lines of %s\n", e.More, report.KeyText(key))
		}
	}
	fmt.Fprintf(&b, "\n%s: %s\n", report.KeyText(key), verdict)
	_, err := io.WriteString(w, b.String())
	return err
}

// label is the first column of a cause: with --show-values a byte range also
// shows its bytes, escaped.
func (c cause) label(r report.Reading, show bool) string {
	if c.Op == reader.OpByte && show {
		return c.what() + ` "` + report.Escape(r.Val[c.From:c.To]) + `"`
	}
	return c.what()
}

type jsonExplain struct {
	Path     string            `json:"path"` // escaped
	Key      string            `json:"key"`  // escaped
	KeyB64   string            `json:"key_b64"`
	Values   string            `json:"values"` // "hidden" or "shown"
	Verdict  string            `json:"verdict"`
	Readings []jsonExplanation `json:"readings"`
}

type jsonExplanation struct {
	Reader   string      `json:"reader"`
	Status   string      `json:"status"`
	Len      *int        `json:"len,omitempty"`
	FP       string      `json:"fp,omitempty"`
	Value    *string     `json:"value,omitempty"`     // escaped
	ValueB64 *string     `json:"value_b64,omitempty"` // exact bytes
	Causes   []jsonCause `json:"causes"`
	More     int         `json:"more_skipped,omitempty"`
}

type jsonCause struct {
	Event  string  `json:"event"`
	Line   int     `json:"line"`
	From   *int    `json:"from,omitempty"`
	To     *int    `json:"to,omitempty"`    // exclusive
	Bytes  *string `json:"bytes,omitempty"` // escaped, only with --show-values
	Rule   string  `json:"rule"`
	Text   string  `json:"text"`
	Source string  `json:"source"`
}

func writeExplainJSON(w io.Writer, path, key string, verdict report.Verdict, ex []explained, show bool, fpKey []byte) error {
	doc := jsonExplain{Path: report.Escape(path), Key: report.Escape(key), KeyB64: base64.StdEncoding.EncodeToString([]byte(key)),
		Values: "hidden", Verdict: verdict.String(), Readings: []jsonExplanation{}}
	if show {
		doc.Values = "shown"
	}
	for _, e := range ex {
		je := jsonExplanation{Reader: e.Reader, Status: e.Reading.Status.Code(), Causes: []jsonCause{}, More: e.More}
		if e.Reading.Status == report.Value {
			n := len(e.Reading.Val)
			je.Len = &n
			if show {
				esc, b64 := report.Escape(e.Reading.Val), base64.StdEncoding.EncodeToString([]byte(e.Reading.Val))
				je.Value, je.ValueB64 = &esc, &b64
			} else {
				je.FP = report.Fingerprint(fpKey, e.Reading.Val)
			}
		}
		for _, c := range e.Causes {
			jc := jsonCause{Event: c.code(), Line: c.Line, Rule: string(c.Rule)}
			if r, ok := reader.RuleFor(c.Rule); ok {
				jc.Text, jc.Source = r.Text, r.Source
			}
			if c.Op == reader.OpByte {
				from, to := c.From, c.To
				jc.From, jc.To = &from, &to
				if show {
					s := report.Escape(e.Reading.Val[from:to])
					jc.Bytes = &s
				}
			}
			je.Causes = append(je.Causes, jc)
		}
		doc.Readings = append(doc.Readings, je)
	}
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(doc)
}
