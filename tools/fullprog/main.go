// Command fullprog measures whether the in-process readers (oracle/harness:
// compose-go and docker/cli pkg/kvfile called from Go, util.parseEnv, the
// systemd library call) read files as the full programs do (oracle/fullprog:
// docker compose config, docker run --env-file, node --env-file,
// systemd-run -p EnvironmentFile=). Claim inprocess-vs-full.
//
// The sample is deterministic: every family D fixture, the family F cases,
// and -a family A cases spread evenly over the A values up to length 4. Each
// reader reads every case with both harnesses (realrun.Batch: env0 and env1,
// merged as the driver merges them), and the two outcomes must be equal. The
// counts go to <out>/<name>.json with case ids only, never value bytes.
//
//	nice -n 15 go run ./tools/fullprog [-a 2000] [-name all]
//	go run ./tools/fullprog -probe 60 [-show] [-name probe -out DIR]
//
// A bulk run takes the driver lock (/dev/shm/rashomon-driver.lock, waiting
// for it) and refuses to start below nice 15. -probe N reads at most N cases
// without the lock and writes a fragment only when -name is given. -show
// prints every difference with its value bytes. The harnesses only parse:
// nothing here executes a case on the host.
package main

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/Nikhils-G/rashomon/corpus"
	"github.com/Nikhils-G/rashomon/reader"
	"github.com/Nikhils-G/rashomon/realrun"
)

// readers are the four readers with an in-process tier.
var readers = []string{"node-env-file", "compose", "docker-run", "systemd"}

// Fragment is one measurement, shaped like ledger/provereal fragments.
type Fragment struct {
	Name             string   `json:"name"`
	Probe            bool     `json:"probe"`
	Start            string   `json:"start"`
	Seconds          float64  `json:"seconds"`
	ImagesLockSHA256 string   `json:"images_lock_sha256"`
	SampleD          int      `json:"sample_d"`
	SampleF          int      `json:"sample_f"`
	SampleA          int      `json:"sample_a"`
	Cases            int      `json:"cases"`
	Readers          []Counts `json:"readers"`
}

// Counts is one reader's comparison. Same + Differ + Unavailable = Cases.
type Counts struct {
	Reader       string   `json:"reader"`
	InProcess    string   `json:"in_process"` // the in-process harness's --version
	Full         string   `json:"full"`       // the full-program harness's --version
	Cases        int      `json:"cases"`
	Same         int      `json:"same"`
	Differ       int      `json:"differ"`
	Unavailable  int      `json:"unavailable"`
	FirstDiffers []string `json:"first_differs"` // the first 20 case ids
}

type kase struct {
	id   string
	file []byte
}

func main() { os.Exit(run(os.Args[1:], os.Stderr)) }

func run(args []string, stderr io.Writer) int {
	fl := flag.NewFlagSet("fullprog", flag.ContinueOnError)
	fl.SetOutput(stderr)
	root := fl.String("root", ".", "repo root: testdata/hostile, demo.env, oracle/")
	nA := fl.Int("a", 2000, "family A cases, spread over the values up to length 4")
	probe := fl.Int("probe", 0, "read at most N cases (spread over the sample), without the driver lock")
	name := fl.String("name", "all", "fragment name: <out>/<name>.json (a probe writes one only when -name is given)")
	out := fl.String("out", "", "fragment directory (default <root>/ledger/fullprog)")
	inproc := fl.String("inproc", "", "in-process harness directory (default <root>/oracle/harness)")
	full := fl.String("full", "", "full-program harness directory (default <root>/oracle/fullprog)")
	shard := fl.Int("shard", 200, "cases per harness call")
	show := fl.Bool("show", false, "print every difference with its value bytes")
	only := fl.String("only", "", "comma-separated readers (default all four)")
	if err := fl.Parse(args); err != nil {
		return 2
	}
	fail := func(err error) int { fmt.Fprintln(stderr, "fullprog:", err); return 1 }
	named := false
	fl.Visit(func(f *flag.Flag) { named = named || f.Name == "name" })
	if *nA < 0 || *probe < 0 || *shard < 1 || strings.ContainsAny(*name, `/\`) || *name == "" || strings.HasPrefix(*name, ".") {
		return fail(errors.New("-a and -probe must not be negative, -shard positive, -name a plain file name"))
	}
	rs := readers
	if *only != "" {
		rs = strings.Split(*only, ",")
	}
	dirs := [2]string{*inproc, *full}
	for i, def := range []string{"harness", "fullprog"} {
		if dirs[i] == "" {
			dirs[i] = filepath.Join(*root, "oracle", def)
		}
		abs, err := filepath.Abs(dirs[i])
		if err == nil {
			abs, err = realrun.HarnessDir(abs, "")
		}
		if err != nil {
			return fail(err)
		}
		dirs[i] = abs
	}
	if *out == "" {
		*out = filepath.Join(*root, "ledger", "fullprog")
	}
	if *probe == 0 {
		if p, err := syscall.Getpriority(syscall.PRIO_PROCESS, 0); err != nil || 20-p < 15 {
			return fail(errors.New("run a bulk comparison under nice -n 15 (nice -n 15 go run ./tools/fullprog ...)"))
		}
		unlock, err := lock("/dev/shm/rashomon-driver.lock", stderr)
		if err != nil {
			return fail(err)
		}
		defer unlock()
	}
	// Containers of both tiers get half a core; docker run starts one per case.
	os.Setenv("RASHOMON_CPUS", "0.5")
	realrun.Timeout = 2*time.Minute + time.Duration(*shard)*2*time.Second

	t0 := time.Now()
	cases, frag, err := sample(*root, *nA)
	if err != nil {
		return fail(err)
	}
	if *probe > 0 {
		cases = spread(cases, *probe)
	}
	frag.Name, frag.Probe, frag.Start, frag.Cases = *name, *probe > 0, t0.UTC().Format(time.RFC3339), len(cases)
	if b, err := os.ReadFile(filepath.Join(*root, "oracle", "images.lock")); err == nil {
		frag.ImagesLockSHA256 = fmt.Sprintf("%x", sha256.Sum256(b))
	}
	for _, r := range rs {
		c, err := compare(r, dirs[0], dirs[1], cases, *shard, *show, stderr)
		if err != nil {
			return fail(err)
		}
		fmt.Fprintf(stderr, "%-14s cases %5d  same %5d  differ %5d  unavailable %5d  first %v\n", r, c.Cases, c.Same, c.Differ, c.Unavailable, c.FirstDiffers)
		frag.Readers = append(frag.Readers, c)
	}
	frag.Seconds = time.Since(t0).Round(time.Millisecond).Seconds()
	if *probe > 0 && !named {
		fmt.Fprintf(stderr, "fullprog: probe of %d cases in %.1f s, no fragment written (give -name)\n", len(cases), frag.Seconds)
		return 0
	}
	path := filepath.Join(*out, frag.Name+".json")
	b, err := json.MarshalIndent(frag, "", "  ")
	if err == nil {
		err = os.MkdirAll(*out, 0o755)
	}
	if err == nil {
		err = os.WriteFile(path, append(b, '\n'), 0o644)
	}
	if err != nil {
		return fail(err)
	}
	fmt.Fprintf(stderr, "fullprog: wrote %s in %.1f s\n", path, frag.Seconds)
	return 0
}

// sample: every D fixture, every F case, then nA A cases spread evenly over
// the values of length 0 to 4.
func sample(root string, nA int) ([]kase, Fragment, error) {
	var out []kase
	var frag Fragment
	d, _, err := corpus.FamilyD(filepath.Join(root, "testdata", "hostile"))
	if err != nil {
		return nil, frag, err
	}
	f, err := corpus.FamilyF(filepath.Join(root, "demo.env"))
	if err != nil {
		return nil, frag, err
	}
	for _, fam := range []corpus.Family{d, f} {
		for i := 0; i < fam.Count; i++ {
			out = append(out, kase{corpus.CaseID(fam.Name, i), fam.File(i)})
		}
	}
	a, upTo4 := corpus.FamilyA(), 0
	for l, p := 0, 1; l <= 4; l, p = l+1, p*len(corpus.AlphaA) {
		upTo4 += p
	}
	nA = min(nA, upTo4)
	for j := 0; j < nA; j++ {
		i := j * upTo4 / nA
		out = append(out, kase{corpus.CaseID("A", i), a.File(i)})
	}
	frag.SampleD, frag.SampleF, frag.SampleA = d.Count, f.Count, nA
	return out, frag, nil
}

// spread keeps at most n cases, evenly spaced over the list.
func spread(cs []kase, n int) []kase {
	if len(cs) <= n {
		return cs
	}
	out := make([]kase, n)
	for i := range out {
		out[i] = cs[i*len(cs)/n]
	}
	return out
}

// compare reads every case with the in-process and the full-program harness
// of reader r, shard by shard, one harness call at a time. A reader whose
// harness is missing or does not answer --version is unavailable; any other
// harness failure stops the run.
func compare(r, inDir, fullDir string, cases []kase, shard int, show bool, stderr io.Writer) (Counts, error) {
	c := Counts{Reader: r, Cases: len(cases), FirstDiffers: []string{}}
	hs := [2]string{filepath.Join(inDir, r), filepath.Join(fullDir, r)}
	for i, h := range hs {
		v, ok := version(h)
		if !ok {
			c.Unavailable = len(cases)
			fmt.Fprintf(stderr, "fullprog: %s: harness %s is not available\n", r, h)
			return c, nil
		}
		if i == 0 {
			c.InProcess = v
		} else {
			c.Full = v
		}
	}
	for a := 0; a < len(cases); a += shard {
		part := cases[a:min(a+shard, len(cases))]
		files := make([][]byte, len(part))
		for i, k := range part {
			files[i] = k.file
		}
		var got [2][]reader.Outcome
		for i, h := range hs {
			o, err := realrun.Batch(h, files, false)
			if err != nil {
				return c, fmt.Errorf("%s, cases %d to %d: %v", h, a, a+len(part), err)
			}
			got[i] = o
		}
		for i, k := range part {
			if got[0][i].Equal(got[1][i]) {
				c.Same++
				continue
			}
			c.Differ++
			if len(c.FirstDiffers) < 20 {
				c.FirstDiffers = append(c.FirstDiffers, k.id)
			}
			if show {
				fmt.Fprintf(stderr, "%s %s %q\n", r, k.id, k.file)
				for _, d := range corpus.DiffOutcomes(got[1][i], got[0][i]) {
					fmt.Fprintf(stderr, "    %s\n", strings.NewReplacer("real ", "full ", "model ", "in-process ").Replace(d))
				}
			}
		}
		fmt.Fprintf(stderr, "fullprog: %s %d/%d cases\n", r, a+len(part), len(cases))
	}
	return c, nil
}

// version is the harness's --version line, and whether it answered.
func version(h string) (string, bool) {
	b, err := exec.Command(h, "--version").Output()
	return strings.TrimSpace(string(b)), err == nil
}

// lock takes the driver's exclusive flock, waiting for it, as oracle/run does,
// so a bulk run never shares the cores with a recording.
func lock(path string, stderr io.Writer) (func(), error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		fmt.Fprintf(stderr, "fullprog: waiting for %s (another driver run holds it)\n", path)
		if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
			f.Close()
			return nil, err
		}
	}
	return func() { f.Close() }, nil
}
