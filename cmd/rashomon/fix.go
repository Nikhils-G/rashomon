// rashomon fix: rewrite FILE so that every selected reader reads every key
// with the value --as reads (package fix), optionally split over the fewest
// files (package split), read back by the models and, with --real, by the real
// programs (package realrun) before anything is written.
package main

import (
	"bytes"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/Nikhils-G/rashomon/fix"
	"github.com/Nikhils-G/rashomon/internal/mask"
	"github.com/Nikhils-G/rashomon/prove"
	"github.com/Nikhils-G/rashomon/reader"
	"github.com/Nikhils-G/rashomon/realrun"
	"github.com/Nikhils-G/rashomon/report"
	"github.com/Nikhils-G/rashomon/split"
)

const fixUsage = `usage: rashomon fix FILE --as READER [--for a,b,...] [--split] [--write|--stdout|--dry-run] [--force] [--real] [--harness DIR|--harness-dir DIR] [--show-values] [--timeout D] [--max-bytes N] [--lf]
exit: 0 every key fixed (NO_INTENT ones left alone) and read back, 1 not fixable (an IMPOSSIBLE key
without --split, a failed read-back, or a --real mismatch), 2 unreadable
input or a file not written, 3 over --max-bytes, 4 usage error, 5 some key
UNDECIDED (or the layout maybe not the minimum, or --real could not verify).
`

// fixLimits bounds every prover search of fix and split; a variable for tests.
// --timeout sets its Deadline, one for the whole command.
var fixLimits = prove.Limits{MaxStates: 100_000}

// fixPlan is fix.Fix; a variable so tests can inject a failing certificate check.
var fixPlan = fix.Fix

// realCheck is realrun.Check; a variable so tests can fake the real programs.
var realCheck = realrun.Check

// fixInput is what fix and split share: the file, the truth reader and the plan.
type fixInput struct {
	path    string
	src     []byte
	as      reader.Machine
	ms      []reader.Machine
	res     fix.Result
	timeout time.Duration
	// keyName prints a key name as check does: masked like a value when it
	// may be bytes of a secret and values are hidden (see keyNamer); fpKey is
	// the one fingerprint key of this run's output.
	keyName func(string) string
	fpKey   []byte
	// orig is FILE as read; src is what fix plans from: orig, or with --lf
	// orig with every CR LF turned into LF (lf is then true).
	orig []byte
	lf   bool
}

// keyNamer returns fixInput.keyName. Which names may be bytes of a secret
// (report.Row.InValue) is decided over every registered reader, whatever
// --for says, so leaving a reader out cannot unmask one.
func keyNamer(src []byte, show bool, fpKey []byte) func(string) string {
	hidden := mask.Names(src)
	o := &report.Options{ShowValues: show, FPKey: fpKey}
	return func(k string) string { return o.KeyLabel(k, hidden[k]) }
}

// loadFix parses FILE --as --for --timeout --max-bytes (plus the flags already defined
// on fl) and plans the fix. It returns -1 when the caller should go on.
func loadFix(name, use string, fl *flag.FlagSet, args []string, splitFiles *bool, stderr io.Writer) (fixInput, int) {
	as := fl.String("as", "", "the reader whose reading is the intended value (required)")
	forList := fl.String("for", "", "comma-separated readers the file must work for (default: every registered model)")
	timeout := fl.Duration("timeout", 60*time.Second, "stop the searches of the whole command after this long; keys not decided by then are UNDECIDED")
	lf := fl.Bool("lf", false, "read and write the file with LF line endings: every CR LF becomes LF (bash keeps the CR of a CR LF line in the value)")
	maxBytes := fl.Int64("max-bytes", defaultMaxBytes, "refuse files larger than this many bytes")
	var in fixInput
	fail := func(code int, format string, a ...any) (fixInput, int) {
		fmt.Fprintf(stderr, "rashomon "+name+": "+format+"\n", a...)
		return in, code
	}
	files, code := parseFlags(fl, args, use, stderr)
	if code >= 0 {
		return in, code
	}
	switch {
	case len(files) != 1:
		return fail(exitUsage, "want exactly one FILE, got %d\n%s", len(files), use)
	case *as == "":
		return fail(exitUsage, "--as is required: rashomon never guesses which reading you meant\n%s", use)
	case *maxBytes <= 0:
		return fail(exitUsage, "--max-bytes must be positive")
	case *timeout <= 0:
		return fail(exitUsage, "--timeout must be positive")
	}
	asM, err := selectReaders(*as)
	if err != nil || len(asM) != 1 {
		return fail(exitUsage, "--as: want one reader: %v", err)
	}
	in.as = asM[0]
	if in.ms, err = selectReaders(*forList); err != nil {
		return fail(exitUsage, "--for: %v", err)
	}
	if len(in.ms) == 0 {
		return fail(exitUsage, "no reader model is registered in this build")
	}
	if emptyList(fl, "for") {
		return fail(exitUsage, "--for is empty: name at least one reader (or leave it out for all)")
	}
	in.path = files[0]
	if in.src, code, err = readInput(in.path, *maxBytes); err != nil {
		return fail(code, "%s: %v", report.Escape(in.path), err)
	}
	in.orig = in.src
	if *lf && bytes.Contains(in.src, []byte("\r\n")) {
		in.src, in.lf = bytes.ReplaceAll(in.src, []byte("\r\n"), []byte("\n")), true
	}
	show := false // split has no --show-values: its names are always masked
	if f := fl.Lookup("show-values"); f != nil {
		show = f.Value.String() == "true"
	}
	in.fpKey = newFPKey()
	in.keyName = keyNamer(in.src, show, in.fpKey)
	lim := fixLimits
	lim.Deadline, in.timeout = time.Now().Add(*timeout), *timeout
	stop := progress(stderr, name, *timeout)
	in.res, err = fixPlan(in.src, fix.Options{Truth: in.as, Readers: in.ms, Split: *splitFiles, Limits: lim, KeyName: in.keyName})
	stop()
	if err != nil {
		return fail(exitInput, "%s: %v", report.Escape(in.path), err)
	}
	return in, -1
}

func runFix(args []string, stdout, stderr io.Writer) int {
	fl := flag.NewFlagSet("fix", flag.ContinueOnError)
	splitFiles := fl.Bool("split", false, "give the readers the fewest files instead of failing on an IMPOSSIBLE key")
	write := fl.Bool("write", false, "write the files (replaces FILE; refuses to replace any other file that exists)")
	force := fl.Bool("force", false, "with --write, also replace the other files (FILE.READER) when they exist, and FILE when it has other hard links")
	toStdout := fl.Bool("stdout", false, "print the fixed file on stdout; the report goes to stderr")
	dry := fl.Bool("dry-run", false, "only report what would be written (the default)")
	real := fl.Bool("real", false, "also read every file back with the real programs available here")
	harness := fl.String("harness", "", "absolute path of the harness scripts for --real, not writable by other users (default: oracle/harness of the checkout this binary was built from)")
	fl.StringVar(harness, "harness-dir", "", "the same as --harness, the name spot uses")
	show := fl.Bool("show-values", false, "print the new lines, escaped (default: length and fingerprint only)")
	in, code := loadFix("fix", fixUsage, fl, args, splitFiles, stderr)
	if code >= 0 {
		return code
	}
	if *real {
		dir, err := realrun.HarnessDir(*harness, "")
		if err != nil {
			fmt.Fprintf(stderr, "rashomon fix: --real: %s\n", report.Escape(err.Error()))
			return exitInput
		}
		*harness = dir
	}
	modes := 0
	for _, b := range []bool{*write, *toStdout, *dry} {
		if b {
			modes++
		}
	}
	if modes > 1 || (*toStdout && *splitFiles) {
		fmt.Fprintf(stderr, "rashomon fix: choose one of --write, --stdout, --dry-run (--stdout prints one file, so not with --split)\n%s", fixUsage)
		return exitUsage
	}
	if fi, err := os.Lstat(in.path); *write && err == nil && fi.Mode()&os.ModeSymlink != 0 {
		fmt.Fprintf(stderr, "rashomon fix: %s is a symlink; refusing to replace it (fix the file it points to)\n", report.Escape(in.path))
		return exitInput
	}
	rep := stdout
	if *toStdout {
		rep = stderr
	}
	var b strings.Builder
	exit := writeFixReport(&b, in, *splitFiles, *show, in.fpKey)
	unverified := false // --real could not run some selected reader's real program
	if *real && (exit == exitAgree || exit == exitUndecided) {
		switch realReadBack(&b, in, *harness, *show) {
		case realrun.Mismatch:
			exit = exitDiffer
		case realrun.ModelOK:
			exit, unverified = exitUndecided, true
			b.WriteString("--real: a selected reader's real program is not available here, so the fix is not verified (choose readers with --for)\n")
		}
	}
	if exit == exitDiffer || unverified {
		b.WriteString("nothing written\n")
	}
	if exit == exitDiffer || unverified || (!*write && !*toStdout) {
		if exit != exitDiffer && !unverified {
			b.WriteString("dry run: nothing written (--write writes " + strings.Join(targetNames(in), " and "))
			for _, p := range existing(in) {
				b.WriteString("; replaces existing " + report.Escape(p) + " only with --force")
			}
			b.WriteString(")\n")
		}
		io.WriteString(rep, b.String())
		return exit
	}
	if *toStdout {
		io.WriteString(rep, b.String())
		if _, err := stdout.Write(in.res.Files[0].Bytes); err != nil {
			fmt.Fprintf(stderr, "rashomon fix: writing output: %v\n", err)
			return exitInput
		}
		return exit
	}
	if ex := existing(in); len(ex) > 0 && !*force {
		io.WriteString(rep, b.String()+"nothing written\n")
		fmt.Fprintf(stderr, "rashomon fix: %s exists and is not FILE; refusing to replace it (--force replaces it)\n", report.Escape(ex[0]))
		return exitInput
	}
	ts := targets(in, *force)
	if err := fix.WriteFiles(ts); err != nil {
		io.WriteString(rep, b.String())
		fmt.Fprintf(stderr, "rashomon fix: %v\n", err)
		return exitInput
	}
	if len(ts) == 0 {
		b.WriteString("nothing to write: the file is already fixed\n")
	} else {
		var ns []string
		for _, t := range ts {
			ns = append(ns, report.Escape(t.Path))
		}
		b.WriteString("written: " + strings.Join(ns, " and ") + "\n")
	}
	io.WriteString(rep, b.String())
	return exit
}

func filePath(in fixInput, f fix.File) string { return in.path + f.Suffix }

func targetNames(in fixInput) []string {
	var out []string
	for _, f := range in.res.Files {
		out = append(out, report.Escape(filePath(in, f)))
	}
	return out
}

// existing lists the files other than FILE that the plan would write and that
// exist already: the user did not name them, so --write needs --force.
func existing(in fixInput) []string {
	var out []string
	for _, f := range in.res.Files[1:] {
		if _, err := os.Lstat(filePath(in, f)); err == nil {
			out = append(out, filePath(in, f))
		}
	}
	return out
}

// targets: the first file replaces FILE (only if it changed, and only if FILE
// still holds what was read); every file takes FILE's permissions, owner and
// group, and the others, without force, must not exist when they are placed.
func targets(in fixInput, force bool) []fix.Target {
	perm := os.FileMode(0o600)
	if fi, err := os.Stat(in.path); err == nil {
		perm = fi.Mode().Perm()
	}
	var ts []fix.Target
	for i, f := range in.res.Files {
		if i == 0 && string(f.Bytes) == string(in.orig) {
			continue
		}
		t := fix.Target{Path: filePath(in, f), Data: f.Bytes, Perm: perm, Like: in.path, Force: force}
		if i == 0 {
			t.Old = in.orig
		} else {
			t.Fresh = !force
		}
		ts = append(ts, t)
	}
	return ts
}

// writeFixReport prints the plan and returns the exit code it calls for.
func writeFixReport(b *strings.Builder, in fixInput, splitFiles, show bool, fpKey []byte) int {
	exit := exitAgree
	fmt.Fprintf(b, "fix: %s\nas: %s (its reading is the intended value)\nreaders: %s\n", report.Escape(in.path), in.as.Name(), strings.Join(names(in.ms), " "))
	if show {
		b.WriteString("values: shown\n")
	} else {
		b.WriteString("values: hidden (--show-values prints the new lines)\n")
	}
	if in.lf {
		b.WriteString("line endings: every CR LF read and written as LF (--lf)\n")
	}
	failed := false
	for _, f := range in.res.Files {
		failed = failed || len(f.Problems) > 0
	}
	if writeTrouble(b, in) && exit == exitAgree {
		exit = exitUndecided
	}
	if splitFiles {
		l := in.res.Layout
		fmt.Fprintf(b, "layout: %d file(s)", len(l.Groups))
		if failed {
			b.WriteString(", but no layout works: a file below fails the model read-back\n")
		} else if l.Minimal {
			b.WriteString(", the minimum\n")
		} else {
			b.WriteString(", maybe not the minimum: some searches were undecided\n")
			exit = exitUndecided
		}
	}
	width := 0
	for _, k := range in.res.Files[0].Keys {
		width = max(width, len(in.keyName(k.Key)))
	}
	for _, f := range in.res.Files {
		fmt.Fprintf(b, "\nfile %s: %s\n", report.Escape(filePath(in, f)), strings.Join(names(f.Readers), " "))
		impossible := false
		for _, k := range f.Keys {
			line := fmt.Sprintf("  %-*s  %-10s  %s", width, in.keyName(k.Key), k.Status, keyDetail(k, show, fpKey))
			b.WriteString(strings.TrimRight(line, " ") + "\n")
			switch k.Status {
			case fix.Impossible:
				exit, impossible = exitDiffer, true
			case fix.Undecided:
				if exit == exitAgree {
					exit = exitUndecided
				}
			}
		}
		if impossible {
			b.WriteString("  not fixable as one file: an IMPOSSIBLE key stays as it is\n")
			continue
		}
		if len(f.Problems) > 0 {
			exit = exitDiffer
			b.WriteString("  model read-back FAILED:\n")
			for _, p := range f.Problems {
				b.WriteString("    " + p + "\n")
			}
			continue
		}
		b.WriteString("  " + readBackLine(f, in.keyName) + "\n  wire it in:\n")
		for _, m := range f.Readers {
			fmt.Fprintf(b, "    %-13s  %s\n", m.Name(), wiring(m.Name(), filePath(in, f)))
		}
	}
	if splitFiles && !failed && len(in.res.Layout.Groups) > 1 && in.res.Layout.Minimal {
		writeBlocks(b, in, in.res.Layout)
	}
	return exit
}

var reference = regexp.MustCompile(`\$\{[^}\n]*\}`)

// expanded names every ${NAME} of the old line that the new one no longer
// holds: the value is now a literal, so a later change to NAME does not reach it.
func expanded(k fix.Key) string {
	var gone []string
	for _, r := range reference.FindAll(k.Old, -1) {
		if !bytes.Contains(k.Entry, r) && !slices.Contains(gone, report.Escape(string(r))) {
			gone = append(gone, report.Escape(string(r)))
		}
	}
	if len(gone) == 0 {
		return ""
	}
	return "; expanded " + strings.Join(gone, " ") + ": the reference is gone"
}

// readBackLine says exactly what the model read-back checked (fix.readBack):
// every kept, rewritten or omitted key. A key left untouched (UNDECIDED,
// NO_INTENT) is not checked, so it is named rather than claimed.
func readBackLine(f fix.File, keyName func(string) string) string {
	var open []string
	for _, k := range f.Keys {
		if k.Status != fix.Kept && k.Status != fix.Rewritten && k.Status != fix.Omitted {
			open = append(open, keyName(k.Key))
		}
	}
	if len(open) == 0 {
		return "model read-back: every reader reads every key as intended"
	}
	return fmt.Sprintf("model read-back: every reader reads the %d fixed key(s) as intended; %d key(s) not fixed, so not checked: %s",
		len(f.Keys)-len(open), len(open), strings.Join(open, " "))
}

func keyDetail(k fix.Key, show bool, fpKey []byte) string {
	switch k.Status {
	case fix.Rewritten:
		line := fmt.Sprintf("line len=%d fp=%s", len(k.Entry), report.Fingerprint(fpKey, string(k.Entry)))
		if show {
			line = `line "` + report.Escape(string(k.Entry)) + `"`
		}
		return line + expanded(k)
	case fix.Omitted:
		return k.Reason + "; pass it another way (docker run -e, or base64)"
	case fix.Impossible:
		return conflictText(k.Conflicts...) + " (--split gives them separate files)"
	}
	return k.Reason
}

// writeTrouble prints, as prove does, every certificate check that failed (an
// internal error: the prover and certcheck disagree), and whether --timeout
// cut searches short. It reports whether there was a failed check.
func writeTrouble(b *strings.Builder, in fixInput) bool {
	failed, timed := false, false
	for _, k := range in.res.Facts.Keys {
		timed = timed || slices.Contains(k.C.Stops, prove.TimeLimit)
		for i, set := range k.Unproved {
			fmt.Fprintf(b, "internal error: %s {%s}: certificate check failed: %s\n", in.keyName(k.Key), strings.Join(names(pick(in.res.Facts.Readers, set)), " "), report.Escape(k.Errs[i].Error()))
			failed = true
		}
	}
	for _, f := range in.res.Files {
		for _, k := range f.Keys {
			timed = timed || k.Stop == prove.TimeLimit
		}
	}
	if timed {
		fmt.Fprintf(b, "time limit %s reached (--timeout): the searches it cut short count as undecided\n", in.timeout)
	}
	return failed
}

// writeBlocks prints the minimality certificate: every layout with fewer
// files puts one of these inside one file.
func writeBlocks(b *strings.Builder, in fixInput, l split.Layout) {
	f := in.res.Facts
	pick := func(set []int) string {
		var out []string
		for _, i := range set {
			out = append(out, f.Readers[i].Name())
		}
		return strings.Join(out, " ")
	}
	fmt.Fprintf(b, "\nwhy not fewer files: every layout with fewer than %d puts one of these in one file\n", len(l.Groups))
	for _, bl := range l.Blocks {
		var group []int
		for i := range f.Readers {
			if bl.Group&(1<<i) != 0 {
				group = append(group, i)
			}
		}
		switch {
		case bl.Group != 0:
			fmt.Fprintf(b, "  {%s}: their one file fails the model read-back: %s\n", pick(group), strings.Join(bl.Problems, "; "))
		case bl.Set != nil:
			fmt.Fprintf(b, "  %s: %s (certificate checked)\n", in.keyName(bl.Key), conflictText(strings.Fields(pick(bl.Set))))
		default:
			fmt.Fprintf(b, "  %s: {%s} can never hold the value (certificate checked), {%s} can\n", in.keyName(bl.Key), pick(bl.Cannot), pick(bl.Can))
		}
	}
}

// realReadBack reads every file back with the real programs. It returns the
// worst status: Mismatch on any MISMATCH, else ModelOK when some reader's real
// program is unavailable, else RealOK.
func realReadBack(b *strings.Builder, in fixInput, dir string, show bool) realrun.Status {
	worst := realrun.RealOK
	for _, f := range in.res.Files {
		fmt.Fprintf(b, "\nreal read-back of %s:\n", report.Escape(filePath(in, f)))
		for _, r := range realCheck(dir, f.Bytes, f.Readers) {
			b.WriteString(strings.TrimRight(fmt.Sprintf("  %-13s  %-8s  %s", r.Reader, r.Status, report.Escape(r.Detail)), " ") + "\n")
			worst = max(worst, r.Status)
			if r.Status != realrun.Mismatch {
				continue
			}
			if !show && len(r.Diff) > 0 {
				fmt.Fprintf(b, "    %d difference(s) (--show-values prints them)\n", len(r.Diff))
			}
			for _, d := range r.Diff {
				if show {
					b.WriteString("    " + report.Escape(d) + "\n")
				}
			}
		}
	}
	return worst
}

var plainWord = regexp.MustCompile(`^[A-Za-z0-9_./+:@%=,-]+$`)

func shellWord(s string) string {
	e := report.Escape(s)
	if plainWord.MatchString(e) {
		return e
	}
	return "'" + strings.ReplaceAll(e, "'", `'\''`) + "'"
}

// yamlWord quotes s for a YAML line: plain when shellWord would leave it
// plain, else a single-quoted scalar, where a quote is doubled.
func yamlWord(s string) string {
	e := report.Escape(s)
	if plainWord.MatchString(e) {
		return e
	}
	return "'" + strings.ReplaceAll(e, "'", "''") + "'"
}

// wiring is how one reader is pointed at path.
func wiring(name, path string) string {
	switch name {
	case "python-dotenv":
		// The model is dotenv_values(path), which resolves ${NAME} with
		// override=True (earlier file keys win over os.environ). load_dotenv
		// defaults to override=False (os.environ wins, and keys already set are
		// kept); override=True gives the modelled values, except that a bare KEY
		// ("no value") is not set at all:
		// https://github.com/theskumar/python-dotenv/blob/v1.2.4/src/dotenv/main.py#L97-L110
		// https://github.com/theskumar/python-dotenv/blob/v1.2.4/src/dotenv/main.py#L294-L316
		// https://github.com/theskumar/python-dotenv/blob/v1.2.4/src/dotenv/main.py#L388-L472
		return `dotenv.load_dotenv("` + report.Escape(path) + `", override=True)`
	case "npm-dotenv":
		// config() also keeps a variable the environment already has unless
		// override is true; override gives the modelled parse() values:
		// https://github.com/motdotla/dotenv/blob/v18.0.10/lib/main.js
		return `require("dotenv").config({ path: "` + report.Escape(path) + `", override: true })`
	case "node-env-file":
		return "node --env-file=" + shellWord(path) + " app.js"
	case "compose":
		return "env_file: " + yamlWord(path)
	case "docker-run":
		return "docker run --env-file " + shellWord(path) + " IMAGE"
	case "bash":
		if !strings.Contains(path, "/") {
			path = "./" + path // '.' searches PATH for a bare name
		}
		return "set -a; . " + shellWord(path) + "; set +a"
	case "systemd":
		if abs, err := filepath.Abs(path); err == nil {
			path = abs // EnvironmentFile= wants an absolute path
		}
		return "EnvironmentFile=" + report.Escape(path)
	}
	return report.Escape(path)
}
