// rashomon prove: find one line that every selected reader reads as the value
// that one reader (--as) reads for --key in FILE, or prove that none exists
// (packages prove and certcheck). The value is only ever read from the file.
package main

import (
	"encoding/base64"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/Nikhils-G/rashomon/certcheck"
	"github.com/Nikhils-G/rashomon/prove"
	"github.com/Nikhils-G/rashomon/reader"
	"github.com/Nikhils-G/rashomon/report"
)

const exitUndecided = 5 // prove: no answer within the limits

const proveUsage = `usage: rashomon prove FILE --key K --as READER [--for a,b,...] [--show-values] [--json] [--cert PATH] [--max-states N] [--timeout D] [--max-bytes N]
A certificate (--cert) holds spellings of the value: it reveals the value, so
keep it as private as the file. It is written with mode 0600, only to a path
that does not exist yet.
`

// proveLimits bounds every search; a variable so tests can shrink it. Its
// MaxStates is the default of --max-states. About 4,000 states per second
// with six readers, and a few hundred MB at the limit.
var proveLimits = prove.Limits{MaxStates: 500_000}

// progressEvery is how often a long search prints a progress line on stderr.
var progressEvery = 5 * time.Second

type proveDoc struct {
	Path        string     `json:"path"` // escaped
	Key         string     `json:"key"`  // escaped
	KeyB64      string     `json:"key_b64"`
	As          string     `json:"as"`
	Readers     []string   `json:"readers"`
	Values      string     `json:"values"` // "hidden" or "shown"
	ValueLen    int        `json:"value_len"`
	ValueFP     string     `json:"value_fp"`
	Status      string     `json:"status"`             // sat, impossible or undecided
	States      int        `json:"states"`             // of the search that decided
	Line        *string    `json:"line,omitempty"`     // sat, shown: KEY=spelling, escaped
	LineB64     *string    `json:"line_b64,omitempty"` // sat, shown: exact bytes
	LineLen     int        `json:"line_len,omitempty"`
	LineFP      string     `json:"line_fp,omitempty"`
	Alphabet    int        `json:"alphabet,omitempty"` // sat over a restricted alphabet: its size
	Shortest    bool       `json:"shortest,omitempty"` // sat: proven shortest within the fragment, over all 256 bytes
	Minimal     [][]string `json:"minimal,omitempty"`
	Undecided   [][]string `json:"undecided_sets,omitempty"`
	Certificate string     `json:"certificate,omitempty"` // escaped path; empty when --cert was not given
	Reason      string     `json:"reason,omitempty"`
	stop        prove.Stop // the limit behind Reason
}

func runProve(args []string, stdout, stderr io.Writer) int {
	fl := flag.NewFlagSet("prove", flag.ContinueOnError)
	key := fl.String("key", "", "the key (required)")
	as := fl.String("as", "", "the reader whose reading of --key is the target value (required)")
	forList := fl.String("for", "", "comma-separated readers the line must work for (default: every registered model)")
	show := fl.Bool("show-values", false, "print the line, escaped (default: length and fingerprint only)")
	asJSON := fl.Bool("json", false, "print a JSON document")
	certPath := fl.String("cert", "", "write an IMPOSSIBLE answer's certificates to this new file, mode 0600; it reveals the value (default: none written)")
	maxStates := fl.Int("max-states", proveLimits.MaxStates, "stop each search after this many states (UNDECIDED)")
	timeout := fl.Duration("timeout", 20*time.Second, "stop the whole proof after this long (UNDECIDED)")
	maxBytes := fl.Int64("max-bytes", defaultMaxBytes, "refuse files larger than this many bytes")

	files, code := parseFlags(fl, args, proveUsage, stderr)
	if code >= 0 {
		return code
	}
	fail := func(code int, format string, a ...any) int {
		fmt.Fprintf(stderr, "rashomon prove: "+format+"\n", a...)
		return code
	}
	switch {
	case len(files) != 1:
		return fail(exitUsage, "want exactly one FILE, got %d\n%s", len(files), proveUsage)
	case *key == "" || *as == "":
		return fail(exitUsage, "--key and --as are required\n%s", proveUsage)
	case *maxBytes <= 0:
		return fail(exitUsage, "--max-bytes must be positive")
	case *maxStates <= 0 || *timeout <= 0:
		return fail(exitUsage, "--max-states and --timeout must be positive")
	case emptyList(fl, "for"):
		return fail(exitUsage, "--for is empty: name at least one reader (or leave it out for all)")
	}
	asM, err := selectReaders(*as)
	if err != nil || len(asM) != 1 {
		return fail(exitUsage, "--as: want one reader: %v", err)
	}
	ms, err := selectReaders(*forList)
	if err != nil {
		return fail(exitUsage, "--for: %v", err)
	}
	path := files[0]
	src, code, err := readInput(path, *maxBytes)
	if err != nil {
		return fail(code, "%s: %v", report.Escape(path), err)
	}
	value, err := targetValue(asM[0], src, *key)
	if err != nil {
		return fail(exitInput, "%s: %v", report.Escape(path), err)
	}

	fpKey := newFPKey()
	doc := proveDoc{Path: report.Escape(path), Key: report.Escape(*key), KeyB64: b64([]byte(*key)),
		As: asM[0].Name(), Readers: names(ms), Values: "hidden", ValueLen: len(value), ValueFP: report.Fingerprint(fpKey, string(value))}
	if *show {
		doc.Values = "shown"
	}
	lim := proveLimits
	lim.MaxStates, lim.Deadline = *maxStates, time.Now().Add(*timeout)
	stop := progress(stderr, *timeout)
	exit, certs := decide(&doc, *key, value, ms, *show, fpKey, lim)
	stop()
	if doc.stop == prove.TimeLimit && doc.Reason != "" {
		doc.Reason += " (--timeout " + timeout.String() + ")"
	}
	if certs != nil && *certPath != "" {
		body, err := json.Marshal(certs)
		if err == nil {
			err = writeSecretFile(*certPath, append(body, '\n'))
		}
		if err != nil {
			return fail(exitInput, "writing the certificate %s: %v", report.Escape(*certPath), err)
		}
		doc.Certificate = report.Escape(*certPath)
	}
	if *asJSON {
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		err = enc.Encode(doc)
	} else {
		err = writeProveText(stdout, doc)
	}
	if err != nil {
		return fail(exitInput, "writing output: %v", err)
	}
	return exit
}

// writeSecretFile creates path with mode 0600 and writes data. O_EXCL makes
// it refuse a path that exists, a symlink included (never followed); a
// partial file is removed.
func writeSecretFile(path string, data []byte) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return plainErr(err)
	}
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(path)
		return plainErr(err)
	}
	return nil
}

// emptyList reports whether the list flag name was given, but empty.
func emptyList(fl *flag.FlagSet, name string) bool {
	empty := false
	fl.Visit(func(f *flag.Flag) { empty = empty || (f.Name == name && strings.TrimSpace(f.Value.String()) == "") })
	return empty
}

// progress prints a line on stderr every progressEvery until stop is called;
// stop returns only after the last line is written.
func progress(w io.Writer, timeout time.Duration) (stop func()) {
	done, quit := make(chan struct{}), make(chan struct{})
	var once sync.Once
	t0 := time.Now()
	go func() {
		defer close(quit)
		tick := time.NewTicker(progressEvery)
		defer tick.Stop()
		for {
			select {
			case <-done:
				return
			case <-tick.C:
				fmt.Fprintf(w, "rashomon prove: still searching, %s of --timeout %s\n", time.Since(t0).Round(time.Second), timeout)
			}
		}
	}()
	return func() { once.Do(func() { close(done); <-quit }) }
}

// targetValue is what m reads for key in src; it must be a plain value, read
// without running a command and with the model following the whole file.
func targetValue(m reader.Machine, src []byte, key string) ([]byte, error) {
	o := reader.Run(m, src)
	switch {
	case !o.OK:
		return nil, fmt.Errorf("%s refuses the whole file", m.Name())
	case o.Exec:
		return nil, fmt.Errorf("%s runs a command while reading the file, so its value of %s is not the file's to give", m.Name(), report.KeyText(key))
	case o.Unknown:
		return nil, fmt.Errorf("the %s model cannot follow the whole file (it abstains)", m.Name())
	}
	for _, v := range o.Vars {
		if v.Key == key {
			if v.Kind != reader.Value {
				return nil, fmt.Errorf("%s reads %s as %s, not as a value", m.Name(), report.KeyText(key), v.Kind)
			}
			return []byte(v.Val), nil
		}
	}
	return nil, fmt.Errorf("%s does not set %s", m.Name(), report.KeyText(key))
}

// decide runs the prover, fills doc and returns the exit code, and for an
// IMPOSSIBLE answer the certificates, each already checked by certcheck.
func decide(doc *proveDoc, key string, value []byte, ms []reader.Machine, show bool, fpKey []byte, lim prove.Limits) (int, []certcheck.Cert) {
	undecided := func(reason string) (int, []certcheck.Cert) {
		doc.Status, doc.Reason = "undecided", reason
		return exitUndecided, nil
	}
	if len(ms) == 0 {
		return undecided("no readers")
	}
	r := prove.Solve(key, value, ms, lim)
	doc.States, doc.stop = len(r.Tree.Parent), r.Stop
	switch r.Status {
	case prove.Undecided:
		return undecided(r.Reason)
	case prove.SAT:
		// Never trust the search's bookkeeping alone: read the line back.
		if !prove.ReadsBack(key, value, r.Spelling, ms) {
			return undecided("internal error: the spelling found does not read back")
		}
		line := key + "=" + string(r.Spelling)
		doc.Status, doc.LineLen, doc.LineFP = "sat", len(line), report.Fingerprint(fpKey, line)
		doc.Alphabet, doc.Shortest, doc.Reason = len(r.Alphabet), r.Shortest, r.Reason
		if show {
			esc, raw := report.Escape(line), b64([]byte(line))
			doc.Line, doc.LineB64 = &esc, &raw
		}
		return exitAgree, nil
	}
	c := prove.MinimalConflicts(key, value, ms, lim)
	var certs []certcheck.Cert
	for i, set := range c.Minimal {
		sub := pick(ms, set)
		cert, ok := prove.Certificate(key, value, sub, c.Proofs[i])
		if !ok {
			return undecided("internal error: a minimal set has no certificate")
		}
		if err := certcheck.Check(cert, value); err != nil {
			return undecided("certificate check failed: " + err.Error())
		}
		certs = append(certs, cert)
		doc.Minimal = append(doc.Minimal, names(sub))
	}
	for i, set := range c.Undecided {
		doc.Undecided = append(doc.Undecided, names(pick(ms, set)))
		if c.Stops[i] == prove.TimeLimit {
			doc.stop = prove.TimeLimit
		}
	}
	switch {
	case len(certs) == 0 && len(c.Undecided) > 0:
		return undecided("IMPOSSIBLE for all these readers, but the search for the minimal conflicting sets hit a limit")
	case len(certs) == 0:
		return undecided("internal error: impossible, but no minimal set was found")
	}
	doc.Status = "impossible"
	return exitDiffer, certs
}

func writeProveText(w io.Writer, d proveDoc) error {
	var b strings.Builder
	key, _ := base64.StdEncoding.DecodeString(d.KeyB64)
	fmt.Fprintf(&b, "prove: %s\nkey: %s, as %s reads it (len=%d fp=%s)\nreaders: %s\n\n",
		d.Path, report.KeyText(string(key)), d.As, d.ValueLen, d.ValueFP, strings.Join(d.Readers, " "))
	switch d.Status {
	case "sat":
		b.WriteString("SAT: every reader reads this line as that value\n")
		if d.Line != nil {
			fmt.Fprintf(&b, "  line \"%s\"\n", *d.Line)
		} else {
			fmt.Fprintf(&b, "  line len=%d fp=%s (--show-values prints it)\n", d.LineLen, d.LineFP)
		}
		switch {
		case d.Shortest && d.States == 0:
			b.WriteString("  shortest within the fragment: the value written plain, which no spelling there can beat\n")
		case d.Shortest:
			fmt.Fprintf(&b, "  shortest within the fragment, over all 256 bytes; %d states searched\n", d.States)
		case d.Reason != "":
			fmt.Fprintf(&b, "  %s; %d states searched\n", report.Escape(d.Reason), d.States)
		default:
			fmt.Fprintf(&b, "  found over a restricted alphabet of %d bytes, so maybe not the shortest; %d states searched\n", d.Alphabet, d.States)
		}
	case "impossible":
		b.WriteString("IMPOSSIBLE: no single line works for all these readers\n  minimal conflicting sets:\n")
		for _, s := range d.Minimal {
			fmt.Fprintf(&b, "    %s\n", strings.Join(s, " "))
		}
		if len(d.Undecided) > 0 {
			b.WriteString("  undecided sets (the list above is exact only up to these):\n")
			for _, s := range d.Undecided {
				fmt.Fprintf(&b, "    %s\n", strings.Join(s, " "))
			}
		}
		if d.Certificate != "" {
			fmt.Fprintf(&b, "  certificate: %s (one per minimal set, each checked by certcheck)\n", d.Certificate)
			b.WriteString("  the certificate reveals the value: keep it private (written with mode 0600)\n")
		} else {
			b.WriteString("  certificates: checked by certcheck, not written (--cert PATH writes them); a certificate reveals the value\n")
		}
	default:
		fmt.Fprintf(&b, "UNDECIDED: %s\n", report.Escape(d.Reason))
	}
	_, err := io.WriteString(w, b.String())
	return err
}

func pick(ms []reader.Machine, idx []int) []reader.Machine {
	out := make([]reader.Machine, len(idx))
	for i, j := range idx {
		out[i] = ms[j]
	}
	return out
}

func names(ms []reader.Machine) []string {
	out := []string{}
	for _, m := range ms {
		out = append(out, m.Name())
	}
	return out
}

func b64(b []byte) string { return base64.StdEncoding.EncodeToString(b) }
