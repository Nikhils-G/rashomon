// Tests that hold README.md, CLAIMS.md, EDGE_CASES.md, ledger.json and
// docs/ to what the records and the code say.
package claims

import (
	"bytes"
	"encoding/json"
	"flag"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/Nikhils-G/rashomon/corpus"
	_ "github.com/Nikhils-G/rashomon/models/all"
	"github.com/Nikhils-G/rashomon/reader"
)

var update = flag.Bool("update", false, "rewrite ledger.json, EDGE_CASES.md and the README headline table")

const root = "../.."

func read(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(root, name))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// current compares a generated file with the committed one, or rewrites it.
func current(t *testing.T, name string, want []byte, how string) {
	t.Helper()
	path := filepath.Join(root, name)
	if *update {
		if err := os.WriteFile(path, want, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Errorf("%s is out of date: run %s", name, how)
	}
}

// claim: real-cases, real-a-cases, real-a-max-len, real-d-cases, real-families, real-families-twice, real-quarantined, models-real-readings, models-real-mismatches, models-real-abstentions, hostile-fixtures, hostile-categories, edge-cases-differ, real-digests-matched, real-digests-undecided, real-digests-differ-bash, real-digests-differ-other, real-a5-ranges, real-a5-cases, real-a5-twice-cases, real-a5-quarantined, a5-python-dotenv-matched, a5-python-dotenv-mismatched, a5-python-dotenv-abstained, a5-npm-dotenv-matched, a5-npm-dotenv-mismatched, a5-npm-dotenv-abstained, a5-node-env-file-matched, a5-node-env-file-mismatched, a5-node-env-file-abstained, a5-compose-matched, a5-compose-mismatched, a5-compose-abstained, a5-docker-run-matched, a5-docker-run-mismatched, a5-docker-run-abstained, a5-bash-matched, a5-bash-mismatched, a5-bash-abstained, a5-systemd-matched, a5-systemd-mismatched, a5-systemd-abstained, len5-python-dotenv-matched, len5-python-dotenv-mismatched, len5-python-dotenv-abstained, len5-npm-dotenv-matched, len5-npm-dotenv-mismatched, len5-npm-dotenv-abstained, len5-node-env-file-matched, len5-node-env-file-mismatched, len5-node-env-file-abstained, len5-compose-matched, len5-compose-mismatched, len5-compose-abstained, len5-docker-run-matched, len5-docker-run-mismatched, len5-docker-run-abstained, len5-bash-matched, len5-bash-mismatched, len5-bash-abstained, len5-systemd-matched, len5-systemd-mismatched, len5-systemd-abstained, fuzz-targets-run, fuzz-execs, fuzz-seconds, fuzz-min-seconds, fuzz-crashers, fullprog-compose-cases, fullprog-compose-same, fullprog-compose-differ, fullprog-docker-run-cases, fullprog-docker-run-same, fullprog-docker-run-differ, fullprog-systemd-cases, fullprog-systemd-same, fullprog-systemd-differ, fullprog-node-env-file-cases, fullprog-node-env-file-same, fullprog-node-env-file-differ, fullprog-env0-node-env-file-cases, fullprog-env0-node-env-file-same, fullprog-env0-node-env-file-differ
func TestLedgerCurrent(t *testing.T) {
	if testing.Short() {
		t.Skip("replays every committed real reading and digest (about a minute)")
	}
	m, err := Measure(root, reader.All())
	if err != nil {
		t.Fatal(err)
	}
	current(t, "ledger.json", LedgerJSON(m), "go run ./cmd/ledger")
}

// claim: edge-cases-file
func TestEdgeCasesCurrent(t *testing.T) {
	b, err := EdgeCases(root)
	if err != nil {
		t.Fatal(err)
	}
	current(t, "EDGE_CASES.md", b, "go run ./cmd/edgecases")
	again, _ := EdgeCases(root)
	if !bytes.Equal(b, again) {
		t.Error("EdgeCases is not deterministic")
	}
}

// claim: a5-only-bash
// TestLen5OnlyBashMismatches: at record time only bash mismatched, and each
// fragment lists its first bash mismatches as cases of its own range. Which
// of them today's bash model still gets wrong is not claimed here: the
// fragments hold the comparison made by the models built into the driver.
func TestLen5OnlyBashMismatches(t *testing.T) {
	frags, err := Len5Fragments(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(frags) == 0 {
		t.Fatal("no ledger/len5/*/A.json")
	}
	for _, f := range frags {
		for _, n := range reader.Names {
			s := f.Readers[n].Models
			if n != "bash" {
				if s.Mismatched != 0 {
					t.Errorf("%s %d..%d: %s has %d mismatches; the claim is that only bash has any", f.Family, f.From, f.To, n, s.Mismatched)
				}
				continue
			}
			if want := min(s.Mismatched, 50); len(s.First) != want {
				t.Errorf("%s %d..%d: bash lists %d mismatches, want %d", f.Family, f.From, f.To, len(s.First), want)
			}
			for _, id := range s.First {
				if fam, i, err := corpus.ParseCaseID(id); err != nil || fam != "A" || i < f.From || i >= f.To {
					t.Errorf("bash mismatch %q is not a case of range %d..%d", id, f.From, f.To)
				}
			}
		}
	}
}

// claim: a5-bash-today
// TestLen5AllChecked: with the sparse records every digest-only chunk is
// checked (no digest undecided or different) and no model disagrees with a
// real reading, so every length-5 case was compared, reader by reader, with
// what the real program read.
func TestLen5AllChecked(t *testing.T) {
	var l Ledger
	if err := json.Unmarshal([]byte(read(t, "ledger.json")), &l); err != nil {
		t.Fatal(err)
	}
	m := l.Claims
	for _, k := range []string{"real-digests-undecided", "real-digests-differ-bash", "real-digests-differ-other", "models-real-mismatches"} {
		if m[k] != 0 {
			t.Errorf("%s = %d, want 0", k, m[k])
		}
	}
	for _, n := range reader.Names {
		got := m["len5-"+n+"-matched"] + m["len5-"+n+"-mismatched"] + m["len5-"+n+"-abstained"]
		if got != m["real-a5-cases"] || m["len5-"+n+"-mismatched"] != 0 {
			t.Errorf("%s: %d length-5 cases compared (want %d), %d mismatched", n, got, m["real-a5-cases"], m["len5-"+n+"-mismatched"])
		}
	}
}

// claim: fuzz-targets
func TestFuzzTargetsExist(t *testing.T) {
	fuzz := regexp.MustCompile(`(?m)^func Fuzz\w+\(f \*testing\.F\) \{`)
	for _, pkg := range []string{"models/pydotenv", "models/npmdotenv", "models/nodeenv", "models/compose", "models/dockerrun", "models/bash", "models/systemd", "prove", "split", "fix"} {
		if b, err := os.ReadFile(filepath.Join(root, pkg, "fuzz_test.go")); err != nil || !fuzz.Match(b) {
			t.Errorf("%s: no fuzz target in fuzz_test.go (%v)", pkg, err)
		}
	}
}

const headBegin, headEnd = "<!-- headline:begin -->\n", "<!-- headline:end -->"

// claim: headline-table
func TestHeadlineTable(t *testing.T) {
	table, err := HeadlineTable(root)
	if err != nil {
		t.Fatal(err)
	}
	readme := read(t, "README.md")
	i, j := strings.Index(readme, headBegin), strings.Index(readme, headEnd)
	if i < 0 || j < i {
		t.Fatalf("README.md has no %q ... %q block", headBegin, headEnd)
	}
	want := readme[:i+len(headBegin)] + table + readme[j:]
	current(t, "README.md", []byte(want), "go test ./internal/claims -run HeadlineTable -update")
}

// row is one claim of CLAIMS.md.
type row struct {
	id, kind string
	tests    []string // "pkg TestName"
}

var testRef = regexp.MustCompile("`([a-z0-9/]+) (Test\\w+)`")

// parseClaims reads the claim table of CLAIMS.md: | id | kind | claim | measured by | checked by |
func parseClaims(md string) (map[string]row, []string) {
	rows, bad := map[string]row{}, []string(nil)
	in := false
	for _, l := range strings.Split(md, "\n") {
		if strings.HasPrefix(l, "| id |") {
			in = true
			continue
		}
		if !in || strings.HasPrefix(l, "|---") {
			continue
		}
		if !strings.HasPrefix(l, "|") {
			in = false
			continue
		}
		f := strings.Split(strings.Trim(l, "|"), " | ")
		if len(f) != 5 {
			bad = append(bad, "CLAIMS.md: a row without 5 cells: "+l)
			continue
		}
		r := row{id: strings.Trim(strings.TrimSpace(f[0]), "`"), kind: strings.TrimSpace(f[1])}
		for _, m := range testRef.FindAllStringSubmatch(f[4], -1) {
			r.tests = append(r.tests, m[1]+" "+m[2])
		}
		if _, dup := rows[r.id]; dup {
			bad = append(bad, "CLAIMS.md: claim "+r.id+" listed twice")
		}
		rows[r.id] = r
	}
	return rows, bad
}

var marker = regexp.MustCompile(`([0-9][0-9,]*)\s*<!-- claim:([a-z0-9-]+) -->`)

// tag is a "// claim: a, b" comment right above a test function.
type tag struct{ ids, test string }

var tagRE = regexp.MustCompile(`(?m)^// claim: ([a-z0-9, -]+)\n(?://.*\n)*func (Test\w+)\(`)

// checkClaims returns every way README.md, CLAIMS.md, ledger.json and the
// tagged tests disagree. exists reports whether "pkg TestName" is a test.
func checkClaims(readme, claimsMD string, ledger map[string]int64, tags map[string][]tag, exists func(string) bool) []string {
	rows, bad := parseClaims(claimsMD)
	if len(rows) == 0 {
		bad = append(bad, "CLAIMS.md: no claim table")
	}
	for id, r := range rows {
		switch r.kind {
		case "number":
			if _, ok := ledger[id]; !ok {
				bad = append(bad, "claim "+id+": a number claim with no value in ledger.json")
			}
		case "fact":
		case "pending":
			if _, ok := ledger[id]; ok {
				bad = append(bad, "claim "+id+": pending but ledger.json has a value")
			}
			continue
		default:
			bad = append(bad, "claim "+id+": kind must be number, fact or pending, not "+r.kind)
			continue
		}
		if len(r.tests) == 0 {
			bad = append(bad, "claim "+id+": no test")
		}
		for _, tst := range r.tests {
			if !exists(tst) {
				bad = append(bad, "claim "+id+": test "+tst+" does not exist")
			}
		}
	}
	for id := range ledger {
		if rows[id].kind != "number" {
			bad = append(bad, "ledger.json: "+id+" has no number row in CLAIMS.md")
		}
	}
	for pkg, ts := range tags {
		for _, tg := range ts {
			for _, id := range strings.Split(tg.ids, ",") {
				id = strings.TrimSpace(id)
				r, ok := rows[id]
				if !ok {
					bad = append(bad, pkg+" "+tg.test+": tagged with claim "+id+", which has no row in CLAIMS.md")
				} else if !contains(r.tests, pkg+" "+tg.test) {
					bad = append(bad, "claim "+id+": the row does not name its tagged test "+pkg+" "+tg.test)
				}
			}
		}
	}
	marks := marker.FindAllStringSubmatch(readme, -1)
	if n := strings.Count(readme, "<!-- claim:"); n != len(marks) {
		bad = append(bad, "README.md: "+strconv.Itoa(n-len(marks))+" claim markers without a number right before them")
	}
	for _, m := range marks {
		id := m[2]
		want, ok := ledger[id]
		if !ok {
			bad = append(bad, "README.md: marker "+id+" is not a measured claim in ledger.json")
			continue
		}
		got, err := strconv.ParseInt(strings.ReplaceAll(m[1], ",", ""), 10, 64)
		if err != nil || got != want {
			bad = append(bad, "README.md: "+id+" says "+m[1]+", ledger.json says "+strconv.FormatInt(want, 10))
		}
	}
	return bad
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// repoTests finds every test function and every claim tag under root.
func repoTests(t *testing.T) (map[string]bool, map[string][]tag) {
	tests, tags := map[string]bool{}, map[string][]tag{}
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && p != root && (strings.HasPrefix(d.Name(), ".") || d.Name() == "prep" || d.Name() == "testdata" || d.Name() == "node_modules") {
			return filepath.SkipDir
		}
		if d.IsDir() || !strings.HasSuffix(p, "_test.go") {
			return nil
		}
		rel, _ := filepath.Rel(root, filepath.Dir(p))
		pkg := filepath.ToSlash(rel)
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		for _, m := range regexp.MustCompile(`(?m)^func (Test\w+)\(`).FindAllSubmatch(b, -1) {
			tests[pkg+" "+string(m[1])] = true
		}
		for _, m := range tagRE.FindAllSubmatch(b, -1) {
			tags[pkg] = append(tags[pkg], tag{string(m[1]), string(m[2])})
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return tests, tags
}

// claim: claims-ledger
func TestClaims(t *testing.T) {
	ledger, err := LoadLedger(filepath.Join(root, "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	tests, tags := repoTests(t)
	for _, p := range checkClaims(read(t, "README.md"), read(t, "CLAIMS.md"), ledger, tags, func(s string) bool { return tests[s] }) {
		t.Error(p)
	}
}

// TestClaimsCatchesDrift checks the checker on small made-up inputs.
func TestClaimsCatchesDrift(t *testing.T) {
	md := "| id | kind | claim | measured by | checked by |\n|---|---|---|---|---|\n" +
		"| `n` | number | a number | `x` | `p TestN` |\n" +
		"| `f` | fact | a fact | `x` | `p TestF` |\n" +
		"| `later` | pending | not measured | `x` | none yet |\n"
	ledger := map[string]int64{"n": 1234}
	tags := map[string][]tag{"p": {{"n", "TestN"}}}
	exists := func(s string) bool { return s == "p TestN" || s == "p TestF" }
	if bad := checkClaims("we read 1,234 <!-- claim:n --> files", md, ledger, tags, exists); len(bad) != 0 {
		t.Fatalf("a consistent set fails: %q", bad)
	}
	cases := []struct {
		name, readme, md string
		ledger           map[string]int64
		tags             map[string][]tag
		want             string
	}{
		{"wrong number", "1,235 <!-- claim:n -->", md, ledger, tags, "says 1,235"},
		{"marker without number", "many <!-- claim:n -->", md, ledger, tags, "without a number"},
		{"pending in README", "3 <!-- claim:later -->", md, ledger, tags, "not a measured claim"},
		{"unknown marker", "3 <!-- claim:nope -->", md, ledger, tags, "not a measured claim"},
		{"number not in ledger", "", md, map[string]int64{}, tags, "no value in ledger.json"},
		{"ledger value without row", "", md, map[string]int64{"n": 1, "extra": 2}, tags, "extra has no number row"},
		{"claim without test", "", strings.Replace(md, "`p TestF`", "none", 1), ledger, tags, "f: no test"},
		{"test does not exist", "", strings.Replace(md, "`p TestF`", "`p TestGone`", 1), ledger, tags, "does not exist"},
		{"tag without row", "", md, ledger, map[string][]tag{"p": {{"n, ghost", "TestN"}}}, "ghost, which has no row"},
		{"row does not name tagged test", "", md, ledger, map[string][]tag{"q": {{"n", "TestOther"}}}, "does not name its tagged test"},
		{"pending with a value", "", md, map[string]int64{"n": 1, "later": 2}, tags, "pending but ledger.json"},
	}
	for _, c := range cases {
		bad := checkClaims(c.readme, c.md, c.ledger, c.tags, exists)
		if !strings.Contains(strings.Join(bad, "\n"), c.want) {
			t.Errorf("%s: want a problem containing %q, got %q", c.name, c.want, bad)
		}
	}
}

// claim: certcheck-independent
func TestCertcheckIndependent(t *testing.T) {
	files, err := filepath.Glob(filepath.Join(root, "certcheck", "*.go"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no certcheck sources: %v", err)
	}
	for _, f := range files {
		ast, err := parser.ParseFile(token.NewFileSet(), f, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatal(err)
		}
		for _, imp := range ast.Imports {
			if p, _ := strconv.Unquote(imp.Path.Value); p == "github.com/Nikhils-G/rashomon/prove" {
				t.Errorf("%s imports the prover", f)
			}
		}
	}
}

// Fingerprints are random per run and selftest prints its wall time, so both
// are masked on both sides before comparing.
var fp, took = regexp.MustCompile(`fp=[0-9a-f]{6}`), regexp.MustCompile(`\([0-9.]+ s\)`)

// readmeDir is the directory the README console blocks are shown run from: fix
// prints absolute paths (systemd needs one), so the test's own directory is
// replaced with it.
const readmeDir = "/srv/app"

// claim: readme-console
func TestReadmeDemo(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the binary and runs the README commands (a few seconds)")
	}
	blocks := regexp.MustCompile("(?s)```console\n(.*?)```").FindAllStringSubmatch(read(t, "README.md"), -1)
	progress := regexp.MustCompile(`(?m)^rashomon [a-z-]+: still searching[^\n]*\n`)
	if len(blocks) == 0 {
		t.Fatal("README.md has no console block")
	}
	dir := t.TempDir()
	bin := filepath.Join(dir, "rashomon")
	if out, err := exec.Command("go", "build", "-buildvcs=false", "-o", bin, "github.com/Nikhils-G/rashomon/cmd/rashomon").CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}
	work := filepath.Join(dir, "work")
	if err := os.Mkdir(work, 0o755); err != nil {
		t.Fatal(err)
	}
	demo := read(t, "demo.env")
	if err := os.WriteFile(filepath.Join(work, "demo.env"), []byte(demo), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, b := range blocks {
		// Each "$ rashomon ..." line is followed by its expected output.
		for _, cmd := range strings.Split("\n"+b[1], "\n$ ")[1:] {
			line, want, _ := strings.Cut(cmd, "\n")
			if want != "" && !strings.HasSuffix(want, "\n") {
				want += "\n" // the split took the newline that ends this output
			}
			args := strings.Fields(line)
			if len(args) == 0 || args[0] != "rashomon" || strings.ContainsAny(line, "'\"|;&<>`$\\") {
				t.Errorf("console line %q: only plain rashomon commands can be re-run", line)
				continue
			}
			c := exec.Command(bin, args[1:]...)
			c.Dir = work
			got, _ := c.CombinedOutput() // the exit status is part of the text, not checked here
			// prove prints a progress line on stderr every 5 s; a loaded machine
			// must not change what the README shows.
			got = progress.ReplaceAll(got, nil)
			mask := func(s string) string { return took.ReplaceAllString(fp.ReplaceAllString(s, "fp=…"), "(… s)") }
			if g, w := mask(strings.ReplaceAll(string(got), work, readmeDir)), mask(want); g != w {
				t.Errorf("README console block drifted for %q:\n--- README\n%s--- now\n%s", line, w, g)
			}
		}
	}
}

// claim: code-lines, code-test-lines, code-trusted-lines
// TestCodeSizeCurrent is the fast part of TestLedgerCurrent: the line counts
// in ledger.json are what CodeSize measures now.
func TestCodeSizeCurrent(t *testing.T) {
	ledger, err := LoadLedger(filepath.Join(root, "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	size, err := CodeSize(root)
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range size {
		if ledger[k] != v {
			t.Errorf("ledger.json says %s = %d, the code now has %d: run go run ./cmd/ledger", k, ledger[k], v)
		}
	}
	if size["code-trusted-lines"] == 0 || size["code-trusted-lines"] >= size["code-lines"] {
		t.Errorf("implausible sizes %v", size)
	}
}

// TestCodeSizeCounts checks what CodeSize counts and skips, on a made-up tree.
func TestCodeSizeCounts(t *testing.T) {
	dir := t.TempDir()
	lines := strings.Repeat("//\n", 1000)
	for _, f := range []string{"reader/a.go", "prove/b.go", "x/c.go", "x/c_test.go", "x/y/d_test.go",
		"oracle/e.go", ".claude/f.go", "x/testdata/g.go", "prep/h.go", "work/i.go", "x/notgo.txt"} {
		p := filepath.Join(dir, filepath.FromSlash(f))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(lines), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	got, err := CodeSize(dir)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]int64{"code-lines": 3000, "code-test-lines": 2000, "code-trusted-lines": 2000}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s = %d, want %d", k, got[k], v)
		}
	}
}

// goPackageDirs lists every directory of the root module that holds a Go
// file, test-only and build-tagged ones included. Directories under a nested
// go.mod are other modules.
func goPackageDirs(t *testing.T) []string {
	t.Helper()
	var dirs []string
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() {
			return nil
		}
		if p != root {
			if n := d.Name(); strings.HasPrefix(n, ".") || n == "testdata" || n == "node_modules" || n == "prep" || n == "work" {
				return filepath.SkipDir
			}
			if _, err := os.Stat(filepath.Join(p, "go.mod")); err == nil {
				return filepath.SkipDir
			}
		}
		if gos, _ := filepath.Glob(filepath.Join(p, "*.go")); len(gos) > 0 && p != root {
			rel, _ := filepath.Rel(root, p)
			dirs = append(dirs, filepath.ToSlash(rel))
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return dirs
}

// TestArchitectureNamesEveryPackage: docs/ARCHITECTURE.md names every Go
// package directory of the root module, so a new package cannot go
// undocumented.
func TestArchitectureNamesEveryPackage(t *testing.T) {
	arch := read(t, "docs/ARCHITECTURE.md")
	dirs := goPackageDirs(t)
	if len(dirs) < 10 {
		t.Fatalf("found only %d package directories: %v", len(dirs), dirs)
	}
	for _, d := range dirs {
		if !regexp.MustCompile("`" + regexp.QuoteMeta(d) + "/?`").MatchString(arch) {
			t.Errorf("docs/ARCHITECTURE.md does not name the package directory `%s`", d)
		}
	}
}

// anchor is a link in docs/WALKTHROUGH.md: [`Name`](../path.go#L12).
var anchor = regexp.MustCompile("\\[`([A-Za-z_][\\w.]*)`\\]\\(\\.\\./([\\w/]+\\.go)#L([0-9]+)\\)")

// TestWalkthroughAnchors: every code anchor of docs/WALKTHROUGH.md points at a
// code line (not a comment) of an existing file that holds the name it shows
// (for Type.Method, the method name), and every test it names (`pkg TestName`) exists, so the
// walkthrough cannot drift from the code unnoticed.
func TestWalkthroughAnchors(t *testing.T) {
	doc := read(t, "docs/WALKTHROUGH.md")
	tests, _ := repoTests(t)
	for _, m := range testRef.FindAllStringSubmatch(doc, -1) {
		if !tests[m[1]+" "+m[2]] {
			t.Errorf("docs/WALKTHROUGH.md names the test %s %s, which does not exist", m[1], m[2])
		}
	}
	ms := anchor.FindAllStringSubmatch(doc, -1)
	if len(ms) < 20 {
		t.Fatalf("only %d code anchors in docs/WALKTHROUGH.md", len(ms))
	}
	// Every link into a Go file must be a checked anchor.
	for _, l := range regexp.MustCompile(`\[[^]]*\]\(\.\./[^)]*\.go#L[0-9]+\)`).FindAllString(doc, -1) {
		if !anchor.MatchString(l) {
			t.Errorf("docs/WALKTHROUGH.md: %s is not of the form [`Name`](../file.go#L1)", l)
		}
	}
	files := map[string][]string{}
	for _, m := range ms {
		name, file := m[1], m[2]
		if i := strings.LastIndexByte(name, '.'); i >= 0 {
			name = name[i+1:]
		}
		lines, ok := files[file]
		if !ok {
			lines = strings.Split(read(t, file), "\n")
			files[file] = lines
		}
		n, _ := strconv.Atoi(m[3])
		word := regexp.MustCompile(`\b` + regexp.QuoteMeta(name) + `\b`)
		if n < 1 || n > len(lines) || !word.MatchString(lines[n-1]) || strings.HasPrefix(strings.TrimSpace(lines[n-1]), "//") {
			var at []string
			for i, l := range lines {
				if word.MatchString(l) && (strings.HasPrefix(l, "func") || strings.HasPrefix(l, "type") || strings.HasPrefix(l, "\t"+name) || strings.HasPrefix(l, "var") || strings.HasPrefix(l, "const")) {
					at = append(at, strconv.Itoa(i+1))
				}
			}
			t.Errorf("docs/WALKTHROUGH.md: %s line %d does not hold %s (declared or used at lines %s)", file, n, name, strings.Join(at, ", "))
		}
	}
}
