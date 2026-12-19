// rashomon fix: rewrite FILE so that every selected reader reads every key
// with the value --as reads (package fix), optionally split over the fewest
// files (package split), read back by the models and, with --real, by the real
// programs (package realrun) before anything is written.
package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/Nikhils-G/rashomon/fix"
	"github.com/Nikhils-G/rashomon/prove"
	"github.com/Nikhils-G/rashomon/reader"
	"github.com/Nikhils-G/rashomon/realrun"
	"github.com/Nikhils-G/rashomon/report"
	"github.com/Nikhils-G/rashomon/split"
)

const fixUsage = `usage: rashomon fix FILE --as READER [--for a,b,...] [--split] [--write|--stdout|--dry-run] [--real] [--harness DIR] [--show-values] [--max-bytes N]
`

// fixLimits bounds every prover search of fix and split; a variable for tests.
var fixLimits = prove.Limits{MaxStates: 100_000}

// realCheck is realrun.Check; a variable so tests can fake the real programs.
var realCheck = realrun.Check

// fixInput is what fix and split share: the file, the truth reader and the plan.
type fixInput struct {
	path string
	src  []byte
	as   reader.Machine
	ms   []reader.Machine
	res  fix.Result
}

// loadFix parses FILE --as --for --max-bytes (plus the flags already defined
// on fl) and plans the fix. It returns -1 when the caller should go on.
func loadFix(name, use string, fl *flag.FlagSet, args []string, splitFiles *bool, stderr io.Writer) (fixInput, int) {
	as := fl.String("as", "", "the reader whose reading is the intended value (required)")
	forList := fl.String("for", "", "comma-separated readers the file must work for (default: every registered model)")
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
	in.res, err = fix.Fix(in.src, fix.Options{Truth: in.as, Readers: in.ms, Split: *splitFiles, Limits: fixLimits})
	if err != nil {
		return fail(exitInput, "%s: %v", report.Escape(in.path), err)
	}
	return in, -1
}

func runFix(args []string, stdout, stderr io.Writer) int {
	fl := flag.NewFlagSet("fix", flag.ContinueOnError)
	splitFiles := fl.Bool("split", false, "give the readers the fewest files instead of failing on an IMPOSSIBLE key")
	write := fl.Bool("write", false, "write the files (replaces FILE)")
	toStdout := fl.Bool("stdout", false, "print the fixed file on stdout; the report goes to stderr")
	dry := fl.Bool("dry-run", false, "only report what would be written (the default)")
	real := fl.Bool("real", false, "also read every file back with the real programs available here")
	harness := fl.String("harness", "", "absolute path of the harness scripts for --real, not writable by other users (default: oracle/harness of the checkout this binary was built from)")
	show := fl.Bool("show-values", false, "print the new lines, escaped (default: length and fingerprint only)")
	in, code := loadFix("fix", fixUsage, fl, args, splitFiles, stderr)
	if code >= 0 {
		return code
	}
	if *real {
		dir, err := harnessDir(*harness, "")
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
	exit := writeFixReport(&b, in, *splitFiles, *show, newFPKey())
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
			b.WriteString("dry run: nothing written (--write writes " + strings.Join(targetNames(in), " and ") + ")\n")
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
	ts := targets(in)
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

// targets: the first file replaces FILE (only if it changed, and only if FILE
// still holds what was read); the others take FILE's permissions.
func targets(in fixInput) []fix.Target {
	perm := os.FileMode(0o600)
	if fi, err := os.Stat(in.path); err == nil {
		perm = fi.Mode().Perm()
	}
	var ts []fix.Target
	for i, f := range in.res.Files {
		if i == 0 && string(f.Bytes) == string(in.src) {
			continue
		}
		t := fix.Target{Path: filePath(in, f), Data: f.Bytes, Perm: perm}
		if i == 0 {
			t.Old = in.src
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
	failed := false
	for _, f := range in.res.Files {
		failed = failed || len(f.Problems) > 0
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
		width = max(width, len(report.KeyText(k.Key)))
	}
	for _, f := range in.res.Files {
		fmt.Fprintf(b, "\nfile %s: %s\n", report.Escape(filePath(in, f)), strings.Join(names(f.Readers), " "))
		impossible := false
		for _, k := range f.Keys {
			line := fmt.Sprintf("  %-*s  %-10s  %s", width, report.KeyText(k.Key), k.Status, keyDetail(k, show, fpKey))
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
		b.WriteString("  model read-back: every reader reads every key as intended\n  wire it in:\n")
		for _, m := range f.Readers {
			fmt.Fprintf(b, "    %-13s  %s\n", m.Name(), wiring(m.Name(), filePath(in, f)))
		}
	}
	if splitFiles && !failed && len(in.res.Layout.Groups) > 1 && in.res.Layout.Minimal {
		writeBlocks(b, in.res.Facts, in.res.Layout)
	}
	return exit
}

func keyDetail(k fix.Key, show bool, fpKey []byte) string {
	switch k.Status {
	case fix.Rewritten:
		if show {
			return `line "` + report.Escape(string(k.Entry)) + `"`
		}
		return fmt.Sprintf("line len=%d fp=%s", len(k.Entry), report.Fingerprint(fpKey, string(k.Entry)))
	case fix.Omitted:
		return k.Reason + "; pass it another way (docker run -e, or base64)"
	case fix.Impossible:
		var sets []string
		for _, s := range k.Conflicts {
			sets = append(sets, "{"+strings.Join(s, " ")+"}")
		}
		return k.Reason + "; minimal conflicts: " + strings.Join(sets, " ") + " (--split gives them separate files)"
	}
	return k.Reason
}

// writeBlocks prints the minimality certificate: every layout with fewer
// files puts one of these inside one file.
func writeBlocks(b *strings.Builder, f split.Facts, l split.Layout) {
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
			fmt.Fprintf(b, "  %s: {%s} have no common spelling (certificate checked)\n", report.KeyText(bl.Key), pick(bl.Set))
		default:
			fmt.Fprintf(b, "  %s: {%s} can never hold the value (certificate checked), {%s} can\n", report.KeyText(bl.Key), pick(bl.Cannot), pick(bl.Can))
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

// wiring is how one reader is pointed at path.
func wiring(name, path string) string {
	switch name {
	case "python-dotenv":
		return `dotenv.load_dotenv("` + report.Escape(path) + `")`
	case "npm-dotenv":
		return `require("dotenv").config({ path: "` + report.Escape(path) + `" })`
	case "node-env-file":
		return "node --env-file=" + shellWord(path) + " app.js"
	case "compose":
		return "env_file: " + shellWord(path)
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
