// Command mutate is mutation testing for the trusted core. For each package
// (reader, prove and certcheck by default) it finds the mutation sites of the
// non-test Go files with go/parser and go/types, makes one change at a time
// and runs that package's own tests on it:
//
//	GOMAXPROCS=2 nice -n 15 go test -short -count=1 -failfast -p 2 -overlay=<mutant>.json ./<pkg>/
//
// The changed file is a full copy in a temporary directory, applied with
// -overlay: the tree is never edited. One change per mutant: == and != swapped,
// < and <=, > and >= swapped each way, && and ||, + and - (and += and -=) in
// integer arithmetic, ++ and --, true and false, an integer literal n written
// n+1, and the condition of an if or for statement negated.
//
// A mutant is killed (a test fails), timed out (counted as killed, and listed),
// survived (every test passes) or invalid (it does not build: counted, not
// scored). Mutants run in (file, offset) order. Each package gets one
// fragment, OUT/<pkg>.json, with the counts and every survivor; a survivor's
// why is merged in from OUT/survivors.json (keyed file:line:col:from:to),
// where each survivor kept is explained by hand.
//
//	go run ./tools/mutate                           # every mutant of reader, prove, certcheck
//	go run ./tools/mutate -pkgs prove -every 2 -workers 2
//	go run ./tools/mutate -pkgs prove -rerun        # after new tests: only OUT/prove.json's survivors
//	go run ./tools/mutate -list                     # the mutants, none run
//
// Run it from the module root. Before each package it runs the tests once
// unchanged (they must pass) and waits while the 1-minute load is above 8. It
// runs no real program and never touches the real-program run lock.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/Nikhils-G/rashomon/internal/claims"
)

// Site is one mutant as a fragment lists it.
type Site struct {
	File string `json:"file"` // path below the module root
	Line int    `json:"line"`
	Col  int    `json:"col"`
	Op   string `json:"op"` // compare, logic, arith, incdec, bool, int or cond
	From string `json:"from"`
	To   string `json:"to"`
	Why  string `json:"why"` // from survivors.json; empty when none is written
}

// Key names a mutant in survivors.json and in timed_out.
func (s Site) Key() string { return fmt.Sprintf("%s:%d:%d:%s:%s", s.File, s.Line, s.Col, s.From, s.To) }

type mutant struct {
	Site
	off, end int    // the bytes of the file replaced
	text     string // what replaces them
}

// Fragment is one package's ledger entry. Killed includes Timeouts, and
// Killed + Survived + Invalid = Mutants.
type Fragment struct {
	Package   string   `json:"package"`
	Files     []string `json:"files"`
	Every     int      `json:"every"` // every Nth mutant was run (1: all)
	Mutants   int      `json:"mutants"`
	Killed    int      `json:"killed"`
	Timeouts  int      `json:"timeouts"`
	Survived  int      `json:"survived"`
	Invalid   int      `json:"invalid"`
	Seconds   int      `json:"seconds"`
	GoVersion string   `json:"go_version"`
	Command   string   `json:"command"`
	TimeoutS  int      `json:"timeout_seconds"`
	Finished  string   `json:"finished_utc"`
	TimedOut  []string `json:"timed_out"`
	Survivors []Site   `json:"survivors"`
	// SourceSHA256 is claims.SourceHash of the code mutated, tests included
	// (a -rerun after adding tests records the new one).
	SourceSHA256 string `json:"source_sha256,omitempty"`
}

func main() {
	pkgs := flag.String("pkgs", "reader,prove,certcheck", "comma-separated package directories below the module root")
	out := flag.String("out", "ledger/mutation", "directory of the fragments and of survivors.json")
	every := flag.Int("every", 1, "run only every Nth mutant, in (file, offset) order")
	only := flag.String("only", "", "regexp: mutate only the files whose path matches")
	workers := flag.Int("workers", 1, "mutants run at once, 1 or 2")
	timeout := flag.Duration("timeout", 2*time.Minute, "time limit of one mutant, build included (past it: killed)")
	list := flag.Bool("list", false, "print the mutants and exit")
	rerun := flag.Bool("rerun", false, "run only the survivors of OUT/<pkg>.json and update it (after new tests)")
	flag.Parse()
	filter, err := regexp.Compile(*only)
	check(err)
	if *workers < 1 || *workers > 2 || *every < 1 {
		check(fmt.Errorf("-workers must be 1 or 2 and -every at least 1"))
	}
	gover, err := goCmd("env", "GOVERSION").Output()
	check(err)
	tmp, err := os.MkdirTemp("", "mutate-")
	check(err)
	defer os.RemoveAll(tmp)
	for _, pkg := range strings.Split(*pkgs, ",") {
		importPath, ms := load(pkg)
		fragPath := filepath.Join(*out, strings.ReplaceAll(pkg, "/", ".")+".json")
		var f Fragment
		if *rerun {
			f = readFragment(fragPath)
			ms = survivorsOf(f, ms)
		} else {
			ms = slices.DeleteFunc(ms, func(m mutant) bool { return !filter.MatchString(m.File) })
			ms = sample(ms, *every)
			f = Fragment{Package: pkg, Every: *every, Mutants: len(ms), TimedOut: []string{}, Survivors: []Site{}}
			for _, m := range ms {
				if !slices.Contains(f.Files, m.File) {
					f.Files = append(f.Files, m.File)
				}
			}
		}
		if *list {
			for _, m := range ms {
				fmt.Printf("%s\t%s\n", m.Key(), m.Op)
			}
			fmt.Printf("%s: %d mutants\n", pkg, len(ms))
			continue
		}
		waitLoad()
		start := time.Now()
		if o, b := runOne(pkg, importPath, "", *timeout); o != "survived" {
			os.Stderr.Write(b)
			check(fmt.Errorf("%s: the tests do not pass unchanged", pkg))
		}
		results := runAll(pkg, importPath, ms, tmp, *workers, *timeout)
		f.GoVersion = strings.TrimSpace(string(gover))
		f.Command = "GOMAXPROCS=2 nice " + strings.Join(testArgs(pkg, "<mutant>.json"), " ")
		f.TimeoutS = int(timeout.Seconds())
		f.Seconds += int(time.Since(start).Seconds())
		f.Finished = time.Now().UTC().Format(time.RFC3339)
		if h, err := claims.SourceHash("."); err == nil {
			f.SourceSHA256 = h
		}
		tally(&f, ms, results, *rerun)
		mergeWhys(&f, filepath.Join(*out, "survivors.json"))
		check(os.MkdirAll(*out, 0o755))
		var b bytes.Buffer
		enc := json.NewEncoder(&b)
		enc.SetEscapeHTML(false) // keep < > & readable in from and to
		enc.SetIndent("", "  ")
		check(enc.Encode(f))
		check(os.WriteFile(fragPath, b.Bytes(), 0o644))
		fmt.Printf("%s: %d mutants, %d killed (%d timeouts), %d survived, %d invalid, %d s\n",
			pkg, f.Mutants, f.Killed, f.Timeouts, f.Survived, f.Invalid, f.Seconds)
	}
}

// load type-checks the non-test files of pkg and returns its import path and
// every mutant, in (file, offset) order.
func load(pkg string) (string, []mutant) {
	out, err := goCmd("list", "-deps", "-export", "-json", "./"+pkg).Output()
	check(err)
	type listed struct {
		ImportPath, Export string
		GoFiles            []string
		DepOnly            bool
	}
	exports := map[string]string{}
	var target listed
	for dec := json.NewDecoder(bytes.NewReader(out)); dec.More(); {
		var p listed
		check(dec.Decode(&p))
		exports[p.ImportPath] = p.Export
		if !p.DepOnly {
			target = p
		}
	}
	fset := token.NewFileSet()
	var files []*ast.File
	var srcs [][]byte
	for _, name := range target.GoFiles { // GoFiles holds no _test.go file
		rel := pkg + "/" + name
		src, err := os.ReadFile(rel)
		check(err)
		f, err := parser.ParseFile(fset, rel, src, 0)
		check(err)
		files, srcs = append(files, f), append(srcs, src)
	}
	info := &types.Info{Types: map[ast.Expr]types.TypeAndValue{}, Uses: map[*ast.Ident]types.Object{}}
	conf := types.Config{Importer: importer.ForCompiler(fset, "gc", func(path string) (io.ReadCloser, error) {
		return os.Open(exports[path])
	})}
	_, err = conf.Check(target.ImportPath, fset, files, info)
	check(err)
	var ms []mutant
	for i, f := range files {
		ms = append(ms, sites(fset, f, srcs[i], info)...)
	}
	seen := map[string]bool{}
	for _, m := range ms {
		if seen[m.Key()] {
			check(fmt.Errorf("two mutants share the key %s", m.Key()))
		}
		seen[m.Key()] = true
	}
	return target.ImportPath, ms
}

// swap is the operator each operator becomes.
var swap = map[token.Token]token.Token{
	token.EQL: token.NEQ, token.NEQ: token.EQL,
	token.LSS: token.LEQ, token.LEQ: token.LSS, token.GTR: token.GEQ, token.GEQ: token.GTR,
	token.LAND: token.LOR, token.LOR: token.LAND,
	token.ADD: token.SUB, token.SUB: token.ADD, token.ADD_ASSIGN: token.SUB_ASSIGN, token.SUB_ASSIGN: token.ADD_ASSIGN,
	token.INC: token.DEC, token.DEC: token.INC,
}

func class(t token.Token) string {
	switch t {
	case token.LAND, token.LOR:
		return "logic"
	case token.ADD, token.SUB, token.ADD_ASSIGN, token.SUB_ASSIGN:
		return "arith"
	case token.INC, token.DEC:
		return "incdec"
	}
	return "compare"
}

// sites lists every mutant of one type-checked file, in offset order.
func sites(fset *token.FileSet, f *ast.File, src []byte, info *types.Info) []mutant {
	var ms []mutant
	add := func(from, to token.Pos, op, text string) {
		p := fset.Position(from)
		end := fset.Position(to).Offset
		ms = append(ms, mutant{Site{File: p.Filename, Line: p.Line, Col: p.Column, Op: op,
			From: oneLine(string(src[p.Offset:end])), To: oneLine(text)}, p.Offset, end, text})
	}
	op := func(pos token.Pos, t token.Token) {
		add(pos, pos+token.Pos(len(t.String())), class(t), swap[t].String())
	}
	isInt := func(e ast.Expr) bool { // + on strings must stay +
		t := info.TypeOf(e)
		if t == nil {
			return false
		}
		b, ok := t.Underlying().(*types.Basic)
		return ok && b.Info()&types.IsInteger != 0
	}
	cond := func(e ast.Expr) {
		add(e.Pos(), e.End(), "cond", "!("+string(src[fset.Position(e.Pos()).Offset:fset.Position(e.End()).Offset])+")")
	}
	ast.Inspect(f, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.BinaryExpr:
			if _, ok := swap[n.Op]; ok && (class(n.Op) != "arith" || isInt(n)) {
				op(n.OpPos, n.Op)
			}
		case *ast.AssignStmt:
			if (n.Tok == token.ADD_ASSIGN || n.Tok == token.SUB_ASSIGN) && isInt(n.Lhs[0]) {
				op(n.TokPos, n.Tok)
			}
		case *ast.IncDecStmt:
			op(n.TokPos, n.Tok)
		case *ast.Ident:
			if obj := info.Uses[n]; obj != nil && (obj == types.Universe.Lookup("true") || obj == types.Universe.Lookup("false")) {
				add(n.Pos(), n.End(), "bool", map[string]string{"true": "false", "false": "true"}[n.Name])
			}
		case *ast.BasicLit:
			if v, err := strconv.ParseUint(n.Value, 0, 64); n.Kind == token.INT && err == nil {
				add(n.Pos(), n.End(), "int", strconv.FormatUint(v+1, 10))
			}
		case *ast.IfStmt:
			cond(n.Cond)
		case *ast.ForStmt:
			if n.Cond != nil {
				cond(n.Cond)
			}
		}
		return true
	})
	slices.SortStableFunc(ms, func(a, b mutant) int { return a.off - b.off })
	return ms
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

// sample keeps every nth mutant, starting with the first.
func sample(ms []mutant, n int) []mutant {
	var out []mutant
	for i := 0; i < len(ms); i += n {
		out = append(out, ms[i])
	}
	return out
}

// survivorsOf returns the mutants f lists as survivors; each must still exist.
func survivorsOf(f Fragment, ms []mutant) []mutant {
	byKey := map[string]mutant{}
	for _, m := range ms {
		byKey[m.Key()] = m
	}
	var out []mutant
	for _, s := range f.Survivors {
		m, ok := byKey[s.Key()]
		if !ok {
			check(fmt.Errorf("survivor %s is no longer a mutant: run the package in full", s.Key()))
		}
		out = append(out, m)
	}
	return out
}

func readFragment(path string) Fragment {
	b, err := os.ReadFile(path)
	check(err)
	var f Fragment
	check(json.Unmarshal(b, &f))
	return f
}

// runAll runs every mutant on workers goroutines and returns their outcomes.
func runAll(pkg, importPath string, ms []mutant, tmp string, workers int, timeout time.Duration) []string {
	results := make([]string, len(ms))
	jobs := make(chan int)
	var mu sync.Mutex
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range jobs {
				start := time.Now()
				o := runMutant(pkg, importPath, ms[i], tmp, timeout)
				mu.Lock()
				results[i] = o
				fmt.Printf("%d/%d %s %s %s\n", i+1, len(ms), ms[i].Key(), o, time.Since(start).Round(100*time.Millisecond))
				mu.Unlock()
			}
		}()
	}
	for i := range ms {
		jobs <- i
	}
	close(jobs)
	wg.Wait()
	return results
}

// runMutant writes the mutated copy and its overlay, and runs the tests.
func runMutant(pkg, importPath string, m mutant, tmp string, timeout time.Duration) string {
	dir, err := os.MkdirTemp(tmp, "m")
	check(err)
	defer os.RemoveAll(dir)
	src, err := os.ReadFile(m.File)
	check(err)
	copyPath := filepath.Join(dir, filepath.Base(m.File))
	check(os.WriteFile(copyPath, []byte(string(src[:m.off])+m.text+string(src[m.end:])), 0o644))
	abs, err := filepath.Abs(m.File)
	check(err)
	ov, err := json.Marshal(map[string]map[string]string{"Replace": {abs: copyPath}})
	check(err)
	ovPath := filepath.Join(dir, "overlay.json")
	check(os.WriteFile(ovPath, ov, 0o644))
	o, out := runOne(pkg, importPath, ovPath, timeout)
	if o == "" {
		os.Stderr.Write(out)
		check(fmt.Errorf("%s: go test failed without a failing test", m.Key()))
	}
	return o
}

func testArgs(pkg, overlay string) []string {
	args := []string{"-n", "15", "go", "test", "-short", "-count=1", "-failfast", "-p", "2"}
	if overlay != "" {
		args = append(args, "-overlay="+overlay)
	}
	return append(args, "./"+pkg+"/")
}

// runOne runs the package's tests (with an overlay unless it is "") and
// returns the outcome, "" when go test failed in another way, and the output.
func runOne(pkg, importPath, overlay string, timeout time.Duration) (string, []byte) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "nice", testArgs(pkg, overlay)...)
	cmd.Env = append(os.Environ(), "GOMAXPROCS=2")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	// kill the whole group: go, the compiler and the test binary
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = 10 * time.Second
	out, err := cmd.CombinedOutput()
	return outcome(out, err, ctx.Err() != nil, importPath), out
}

// outcome classifies one go test run: survived, timeout, invalid, killed, or
// "" when it failed without a build error or a failing test.
func outcome(out []byte, err error, timedOut bool, importPath string) string {
	switch {
	case err == nil:
		return "survived"
	case timedOut:
		return "timeout"
	case bytes.Contains(out, []byte("FAIL\t"+importPath+" [build failed]")), bytes.Contains(out, []byte("FAIL\t"+importPath+" [setup failed]")):
		return "invalid"
	case bytes.Contains(out, []byte("FAIL\t"+importPath+"\t")):
		return "killed"
	}
	return ""
}

// tally adds the outcomes to f. In a rerun f already counts ms as survivors.
func tally(f *Fragment, ms []mutant, results []string, rerun bool) {
	if rerun {
		f.Survived, f.Survivors = 0, []Site{}
	}
	for i, o := range results {
		switch o {
		case "killed", "timeout":
			f.Killed++
			if o == "timeout" {
				f.Timeouts++
				f.TimedOut = append(f.TimedOut, ms[i].Key())
			}
		case "survived":
			f.Survived++
			f.Survivors = append(f.Survivors, ms[i].Site)
		case "invalid":
			if rerun {
				check(fmt.Errorf("%s no longer builds: run the package in full", ms[i].Key()))
			}
			f.Invalid++
		}
	}
}

// mergeWhys fills each survivor's why from path (a JSON object keyed by Site.Key).
func mergeWhys(f *Fragment, path string) {
	whys := map[string]string{}
	b, err := os.ReadFile(path)
	if err == nil {
		check(json.Unmarshal(b, &whys))
	} else if !os.IsNotExist(err) {
		check(err)
	}
	for i := range f.Survivors {
		f.Survivors[i].Why = whys[f.Survivors[i].Key()]
	}
}

// waitLoad sleeps while the 1-minute load average is above 8 (laptop heat budget).
func waitLoad() {
	for {
		b, err := os.ReadFile("/proc/loadavg")
		if err != nil {
			return
		}
		if l, err := strconv.ParseFloat(strings.Fields(string(b))[0], 64); err != nil || l <= 8 {
			return
		}
		time.Sleep(30 * time.Second)
	}
}

func goCmd(args ...string) *exec.Cmd {
	c := exec.Command("go", args...)
	c.Env = append(os.Environ(), "GOMAXPROCS=2")
	return c
}

func check(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, "mutate:", err)
		os.Exit(2)
	}
}
