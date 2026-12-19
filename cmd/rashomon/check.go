// rashomon check: read one file with every selected reader model and print,
// per key, the readers grouped by identical reading (package report). Values
// are only ever read from the file, never from the command line, where they
// would leak into ps and shell history.
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"math"
	"os"
	"slices"
	"strings"

	"github.com/Nikhils-G/rashomon/reader"
	"github.com/Nikhils-G/rashomon/report"
)

// newFPKey is a variable so the golden test can fix the fingerprint key.
var newFPKey = report.NewFPKey

// checkUsage is check's line of usage.
var checkUsage = usage[:strings.IndexByte(usage, '\n')+1]

// checkExits is the exit rule of check (report.Safe), printed by check -h.
const checkExits = `exit 0 only when every selected reader reads every key as the same fixed value
(the same bytes, or all "no value"), and no selected reader runs a command,
refuses the file (in any environment) or is unknown (its model abstains);
otherwise exit 1. 2: unreadable input, 3: over --max-bytes, 4: usage error.
`

func runCheck(args []string, stdout, stderr io.Writer) int {
	fl := flag.NewFlagSet("check", flag.ContinueOnError)
	readers := fl.String("readers", "", "comma-separated readers (default: every registered model)")
	show := fl.Bool("show-values", false, "print values, escaped (default: length and fingerprint only)")
	asJSON := fl.Bool("json", false, "print a JSON document")
	maxBytes := fl.Int64("max-bytes", defaultMaxBytes, "refuse files larger than this many bytes")

	files, code := parseFlags(fl, args, checkUsage+checkExits, stderr)
	if code >= 0 {
		return code
	}
	if len(files) != 1 {
		fmt.Fprintf(stderr, "rashomon check: want exactly one FILE, got %d\n%s", len(files), checkUsage)
		return exitUsage
	}
	if *maxBytes <= 0 {
		fmt.Fprintln(stderr, "rashomon check: --max-bytes must be positive")
		return exitUsage
	}
	if emptyList(fl, "readers") {
		fmt.Fprintln(stderr, "rashomon check: --readers is empty: name at least one reader (or leave it out for all)")
		return exitUsage
	}
	ms, err := selectReaders(*readers)
	if err != nil {
		fmt.Fprintf(stderr, "rashomon check: %v\n", err)
		return exitUsage
	}
	path := files[0]
	src, code, err := readInput(path, *maxBytes)
	if err != nil {
		fmt.Fprintf(stderr, "rashomon check: %s: %v\n", report.Escape(path), err)
		return code
	}

	rep := report.Build(src, ms)
	if len(ms) < len(reader.All()) {
		// Which names may be bytes of a secret is decided over every reader, as
		// for fix and split: leaving a reader out may not unmask one.
		hidden := report.Build(src, reader.All()).InValueKeys()
		for i := range rep.Keys {
			rep.Keys[i].InValue = rep.Keys[i].InValue || hidden[rep.Keys[i].Key]
		}
	}
	rep.Path = path
	opts := report.Options{ShowValues: *show, FPKey: newFPKey()}
	if *asJSON {
		err = report.WriteJSON(stdout, rep, opts)
	} else {
		err = report.WriteText(stdout, rep, opts)
	}
	if err != nil {
		fmt.Fprintf(stderr, "rashomon check: writing output: %v\n", err)
		return exitInput
	}
	if rep.Safe() {
		return exitAgree
	}
	return exitDiffer
}

// parseFlags parses args, with flags before or after FILE as the usage line
// shows (the flag package alone stops at the first non-flag argument). The
// flag package echoes a bad flag's raw name, so its own output is discarded
// and the error is printed escaped. -h prints use and the flag defaults on
// stderr, the flags between use's first line and the rest. code is -1 when the caller should go on.
func parseFlags(fl *flag.FlagSet, args []string, use string, stderr io.Writer) (pos []string, code int) {
	fl.SetOutput(io.Discard)
	fl.Usage = func() {}
	for {
		err := fl.Parse(args)
		switch {
		case errors.Is(err, flag.ErrHelp):
			// The usage line, the flags, then the rest of use (its exit codes), so -h ends with them.
			first, rest, _ := strings.Cut(use, "\n")
			fmt.Fprintln(stderr, first)
			fl.SetOutput(stderr)
			fl.PrintDefaults()
			fl.SetOutput(io.Discard)
			fmt.Fprint(stderr, rest)
			return nil, exitAgree
		case err != nil:
			fmt.Fprintf(stderr, "rashomon %s: %s\n%s", fl.Name(), report.Escape(err.Error()), use)
			return nil, exitUsage
		}
		rest := fl.Args()
		if len(rest) == 0 {
			return pos, -1
		}
		pos = append(pos, rest[0])
		args = rest[1:]
	}
}

// selectReaders returns the named readers in reader.Names order, or every
// registered model when list is empty (possibly none).
func selectReaders(list string) ([]reader.Machine, error) {
	if list == "" {
		return reader.All(), nil
	}
	want := map[string]bool{}
	for _, n := range strings.Split(list, ",") {
		n = strings.TrimSpace(n)
		known := false
		for _, k := range reader.Names {
			known = known || k == n
		}
		if !known {
			return nil, fmt.Errorf("unknown reader %q (readers: %s)", n, strings.Join(reader.Names, ","))
		}
		if _, ok := reader.Get(n); !ok {
			return nil, fmt.Errorf("no model for reader %s in this build", n)
		}
		want[n] = true
	}
	var ms []reader.Machine
	for _, n := range reader.Names {
		if want[n] {
			m, _ := reader.Get(n)
			ms = append(ms, m)
		}
	}
	return ms, nil
}

// readInput reads a regular file (a symlink to one is fine) of at most max
// bytes. It returns the exit code to use on error.
func readInput(path string, max int64) ([]byte, int, error) {
	fi, err := os.Stat(path)
	if err != nil {
		return nil, exitInput, plainErr(err)
	}
	if err := regular(fi); err != nil {
		return nil, exitInput, err
	}
	if fi.Size() > max {
		return nil, exitLimit, fmt.Errorf("%d bytes, over --max-bytes %d", fi.Size(), max)
	}
	// shortcut: the path can be swapped for a FIFO between Stat and Open, and
	// Open then blocks until a writer appears; O_NONBLOCK would close this but
	// is unix-only. The fstat below still refuses anything that is not the file we checked.
	f, err := os.Open(path)
	if err != nil {
		return nil, exitInput, plainErr(err)
	}
	defer f.Close()
	fi2, err := f.Stat()
	if err != nil {
		return nil, exitInput, plainErr(err)
	}
	if err := regular(fi2); err != nil {
		return nil, exitInput, err
	}
	if !os.SameFile(fi, fi2) {
		return nil, exitInput, errors.New("the file changed while it was being opened")
	}
	limit := max
	if limit < math.MaxInt64 {
		limit++ // one byte more than allowed tells "exactly max" from "over max"
	}
	// Sized from fstat: io.ReadAll's doubling held up to twice the file.
	src := make([]byte, 0, min(fi2.Size(), max)+1)
	lr := io.LimitReader(f, limit)
	for {
		if len(src) == cap(src) {
			src = slices.Grow(src, 64<<10) // the file grew since fstat
		}
		n, err := lr.Read(src[len(src):cap(src)])
		src = src[:len(src)+n]
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, exitInput, plainErr(err)
		}
	}
	if int64(len(src)) > max {
		return nil, exitLimit, fmt.Errorf("over --max-bytes %d", max)
	}
	return src, 0, nil
}

func regular(fi fs.FileInfo) error {
	switch m := fi.Mode(); {
	case m.IsRegular():
		return nil
	case m.IsDir():
		return errors.New("is a directory, not a regular file")
	case m&fs.ModeNamedPipe != 0:
		return errors.New("is a FIFO, not a regular file")
	}
	return errors.New("is not a regular file")
}

// plainErr drops the path from an *fs.PathError, because the caller prints the
// path escaped and the error would print it raw.
func plainErr(err error) error {
	var pe *fs.PathError
	if errors.As(err, &pe) {
		return pe.Err
	}
	return err
}
