// Command fuzzrun runs every fuzz target of the root module for a fixed time,
// one target at a time (go test -fuzz at -parallel 2, GOMAXPROCS=2, nice 10),
// and writes one ledger fragment per target to OUT/<pkg>.<Target>.json, where
// <pkg> is the package path below the module with "/" written ".":
//
//	go run ./tools/fuzzrun -fuzztime 4m -out ledger/fuzz
//
// A fragment holds the execs and new interesting inputs the fuzzer printed
// last, the crashers it wrote to testdata/fuzz (0 expected), the go version,
// and the corpus sizes (the cache under GOCACHE/fuzz and testdata/fuzz) before
// and after. Before each target it waits while the 1-minute load is above 9.
// It never touches the real-program run lock: fuzz targets run models only.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/Nikhils-G/rashomon/internal/claims"
)

const module = "github.com/Nikhils-G/rashomon"

// Fragment is one target's ledger entry.
type Fragment struct {
	Package        string `json:"package"`
	Target         string `json:"target"`
	Seconds        int    `json:"seconds"` // the fuzzer's own last "elapsed"
	Execs          int64  `json:"execs"`
	NewInteresting int    `json:"new_interesting"`
	Crashers       int    `json:"crashers"`
	Failure        string `json:"failure,omitempty"` // first failure line, when the run failed
	GoVersion      string `json:"go_version"`
	CacheBefore    int    `json:"cache_corpus_before"`
	CacheAfter     int    `json:"cache_corpus_after"`
	SeedsBefore    int    `json:"testdata_corpus_before"`
	SeedsAfter     int    `json:"testdata_corpus_after"`
	Command        string `json:"command"`
	Finished       string `json:"finished_utc"`
	SourceSHA256   string `json:"source_sha256,omitempty"` // claims.SourceHash of the code fuzzed
}

// Target is one fuzz function in one package (import path).
type Target struct{ Pkg, Name string }

func main() {
	fuzztime := flag.Duration("fuzztime", 4*time.Minute, "fuzzing time per target")
	out := flag.String("out", "ledger/fuzz", "directory of the fragments")
	only := flag.String("only", "", "regexp: run only targets whose <pkg>.<Target> matches")
	flag.Parse()
	filter, err := regexp.Compile(*only)
	check(err)
	check(os.MkdirAll(*out, 0o755))
	list, err := goCmd("test", "-list", "^Fuzz", "./...").CombinedOutput()
	check(err)
	gover, err := goCmd("env", "GOVERSION").Output()
	check(err)
	cache, err := goCmd("env", "GOCACHE").Output()
	check(err)
	failed := 0
	for _, t := range parseList(string(list)) {
		if !filter.MatchString(t.file()) {
			continue
		}
		waitLoad()
		f := run(t, *fuzztime, strings.TrimSpace(string(gover)), strings.TrimSpace(string(cache)))
		if f.Crashers > 0 || f.Failure != "" {
			failed++
		}
		b, err := json.MarshalIndent(f, "", "  ")
		check(err)
		check(os.WriteFile(filepath.Join(*out, t.file()+".json"), append(b, '\n'), 0o644))
		fmt.Printf("%s: %ds, %d execs, %d new, %d crashers %s\n", t.file(), f.Seconds, f.Execs, f.NewInteresting, f.Crashers, f.Failure)
	}
	if failed > 0 {
		fmt.Fprintf(os.Stderr, "fuzzrun: %d targets failed\n", failed)
		os.Exit(1)
	}
}

func (t Target) rel() string  { return strings.TrimPrefix(strings.TrimPrefix(t.Pkg, module), "/") }
func (t Target) file() string { return strings.ReplaceAll(t.rel(), "/", ".") + "." + t.Name }

// run fuzzes one target and returns its fragment.
func run(t Target, d time.Duration, gover, cache string) Fragment {
	cacheDir := filepath.Join(cache, "fuzz", t.Pkg, t.Name)
	seedDir := filepath.Join(t.rel(), "testdata", "fuzz", t.Name)
	f := Fragment{Package: t.rel(), Target: t.Name, GoVersion: gover, CacheBefore: count(cacheDir), SeedsBefore: count(seedDir)}
	if h, err := claims.SourceHash("."); err == nil {
		f.SourceSHA256 = h
	}
	args := []string{"-n", "10", "go", "test", "./" + t.rel(), "-run", "^$", "-fuzz", "^" + t.Name + "$", "-fuzztime", d.String(), "-parallel", "2"}
	f.Command = "GOMAXPROCS=2 nice " + strings.Join(args, " ")
	cmd := exec.Command("nice", args...)
	cmd.Env = append(os.Environ(), "GOMAXPROCS=2")
	outb, err := cmd.CombinedOutput()
	f.Finished = time.Now().UTC().Format(time.RFC3339)
	f.Seconds, f.Execs, f.NewInteresting = parseStatus(string(outb))
	f.CacheAfter, f.SeedsAfter = count(cacheDir), count(seedDir)
	f.Crashers = f.SeedsAfter - f.SeedsBefore // the fuzzer writes each failing input there
	if err != nil {
		os.Stderr.Write(outb) // the whole output, to minimise a crasher by hand
		f.Failure = firstFailure(string(outb), err)
		if f.Crashers == 0 {
			f.Crashers = 1 // failed without writing an input (a hang can do that): still not clean
		}
	}
	return f
}

// parseList reads `go test -list` output: target names, then the package's ok line.
func parseList(s string) []Target {
	var ts, pending []Target
	for _, line := range strings.Split(s, "\n") {
		fs := strings.Fields(line)
		switch {
		case len(fs) == 1 && strings.HasPrefix(fs[0], "Fuzz"):
			pending = append(pending, Target{Name: fs[0]})
		case len(fs) >= 2 && fs[0] == "ok":
			for _, t := range pending {
				t.Pkg = fs[1]
				ts = append(ts, t)
			}
			pending = nil
		}
	}
	return ts
}

var statusRE = regexp.MustCompile(`fuzz: elapsed: (\S+), execs: (\d+) .*new interesting: (\d+)`)

// parseStatus returns the last status line's elapsed seconds, execs and new interesting.
func parseStatus(s string) (secs int, execs int64, newIn int) {
	m := statusRE.FindAllStringSubmatch(s, -1)
	if len(m) == 0 {
		return 0, 0, 0
	}
	last := m[len(m)-1]
	if d, err := time.ParseDuration(last[1]); err == nil {
		secs = int(d.Round(time.Second) / time.Second)
	}
	execs, _ = strconv.ParseInt(last[2], 10, 64)
	newIn, _ = strconv.Atoi(last[3])
	return
}

func firstFailure(s string, err error) string {
	for _, line := range strings.Split(s, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "--- FAIL") || strings.Contains(line, "fuzzing process hung") || strings.HasPrefix(line, "panic:") || strings.Contains(line, "Failing input written") {
			return line
		}
	}
	return err.Error()
}

func count(dir string) int {
	es, _ := os.ReadDir(dir) // a missing directory holds 0 inputs
	return len(es)
}

// waitLoad sleeps while the 1-minute load average is above 9 (laptop heat budget).
func waitLoad() {
	for {
		b, err := os.ReadFile("/proc/loadavg")
		if err != nil {
			return
		}
		fs := strings.Fields(string(b))
		if l, err := strconv.ParseFloat(fs[0], 64); err != nil || l <= 9 {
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
		fmt.Fprintln(os.Stderr, "fuzzrun:", err)
		os.Exit(2)
	}
}
