// rashomon spot: re-read a seeded random sample of the committed cases with
// the REAL programs, through the harness scripts (docs/PROTOCOL.md "Harness
// wire format"), and compare with the committed records. It checks that the
// records still describe the programs installed here. The harnesses only
// parse; bash runs in its sandbox container. Nothing is executed on the host.
package main

import (
	"bufio"
	"compress/gzip"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/Nikhils-G/rashomon/corpus"
	"github.com/Nikhils-G/rashomon/oracle/run/wire"
	"github.com/Nikhils-G/rashomon/reader"
	"github.com/Nikhils-G/rashomon/realrun"
	"github.com/Nikhils-G/rashomon/report"
)

const spotUsage = `usage: rashomon spot [--n 300] [--seed S] [--harness-dir DIR] [--repo DIR]
exit: 0 every sampled case read as recorded, 1 one differs, 2 the checkout, a harness or Docker is missing, 4 usage
`

// spotTimeout bounds one harness call over the whole sample (a container start included).
var spotTimeout = 5 * time.Minute

func runSpot(args []string, stdout, stderr io.Writer) int {
	fl := flag.NewFlagSet("spot", flag.ContinueOnError)
	n := fl.Int("n", 300, "how many committed cases to re-read")
	seed := fl.Int64("seed", 0, "seed of the sample (default: from the clock, printed)")
	repo := fl.String("repo", "", "repository root: testdata/real, testdata/hostile and demo.env (default: the checkout this binary was built from)")
	harness := fl.String("harness-dir", "", "absolute path of the harness scripts, not writable by other users (default: REPO/oracle/harness)")
	rest, code := parseFlags(fl, args, spotUsage, stderr)
	if code >= 0 {
		return code
	}
	if len(rest) != 0 || *n <= 0 {
		fmt.Fprintf(stderr, "rashomon spot: --n must be positive and no other argument is taken\n%s", spotUsage)
		return exitUsage
	}
	if *seed == 0 {
		*seed = time.Now().UnixNano()
	}
	// Messages carry paths and harness output: escaped once, here.
	fail := func(format string, a ...any) int {
		fmt.Fprintln(stderr, "rashomon spot: "+report.Escape(fmt.Sprintf(format, a...)))
		return exitInput
	}
	root, err := realrun.Checkout(*repo)
	if err != nil {
		return fail("%v", err)
	}
	*repo = root
	dir, err := realrun.HarnessDir(*harness, root)
	if err != nil {
		return fail("%v", err)
	}
	*harness = dir

	// The harnesses first: a missing Docker should not cost a pass over the records.
	for _, name := range reader.Names {
		if err := harnessReady(filepath.Join(*harness, name)); err != nil {
			hint := ""
			if _, lerr := exec.LookPath("docker"); lerr != nil {
				hint = "; docker is not on PATH, and most harnesses run in containers"
			}
			return fail("the harness for %s is unavailable: %v%s", name, err, hint)
		}
	}
	records := filepath.Join(*repo, "testdata", "real")
	sample, total, err := sampleRecords(records, *n, *seed)
	if err != nil {
		return fail("%v", err)
	}
	src, err := spotSource(*repo, sample)
	if err != nil {
		return fail("%v", err)
	}
	cases := make([]wire.Case, len(sample))
	for i, r := range sample {
		fam, idx, err := corpus.ParseCaseID(r.Case)
		if err != nil {
			return fail("%v", err)
		}
		file, err := src.File(fam, idx)
		if err != nil {
			return fail("%v", err)
		}
		cases[i] = wire.Case{ID: r.Case, File: file, Env1: wire.Env1(file)}
	}
	fmt.Fprintf(stdout, "spot: %d of %d committed cases, seed %d (again: rashomon spot --n %d --seed %d)\n", len(sample), total, *seed, *n, *seed)

	t0 := time.Now()
	got, err := readReal(*harness, cases)
	if err != nil {
		return fail("%v", err)
	}
	return compareSpot(stdout, sample, cases, got, time.Since(t0))
}

// harnessReady runs `harness --version`, as the driver does.
func harnessReady(h string) error {
	fi, err := os.Stat(h)
	if err != nil {
		return plainErr(err)
	}
	if fi.Mode()&0o111 == 0 {
		return errors.New(h + " is not executable")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, h, "--version").CombinedOutput()
	if err != nil {
		return fmt.Errorf("%s --version: %v: %s", h, err, strings.TrimSpace(string(out)))
	}
	return nil
}

// sampleRecords draws n records uniformly from every record file in dir
// (reservoir sampling, one streaming pass, deterministic for a seed and a set
// of files), sorted by case. It returns the sample and the number of records.
func sampleRecords(dir string, n int, seed int64) ([]corpus.Record, int, error) {
	all, err := filepath.Glob(filepath.Join(dir, "*-*.jsonl.gz"))
	if err != nil {
		return nil, 0, err
	}
	// Sparse files (corpus.SparseName) hold only some readers per case: spot
	// re-reads whole records.
	var files []string
	for _, f := range all {
		if !strings.HasPrefix(filepath.Base(f), "sparse-") {
			files = append(files, f)
		}
	}
	if len(files) == 0 {
		return nil, 0, fmt.Errorf("no record files (*.jsonl.gz) in %s", dir)
	}
	sort.Strings(files)
	rng := rand.New(rand.NewSource(seed))
	var keep [][]byte
	total := 0
	for _, path := range files {
		err := eachLine(path, func(line []byte) {
			switch {
			case total < n:
				keep = append(keep, append([]byte(nil), line...))
			default:
				if j := rng.Int63n(int64(total + 1)); j < int64(n) {
					keep[j] = append(keep[j][:0], line...)
				}
			}
			total++
		})
		if err != nil {
			return nil, 0, fmt.Errorf("%s: %v", path, err)
		}
	}
	recs := make([]corpus.Record, len(keep))
	for i, l := range keep {
		if recs[i], err = corpus.ParseRecord(l); err != nil {
			return nil, 0, err
		}
	}
	sort.Slice(recs, func(i, j int) bool { return recs[i].Case < recs[j].Case })
	return recs, total, nil
}

func eachLine(path string, fn func([]byte)) error {
	f, err := os.Open(path)
	if err != nil {
		return plainErr(err)
	}
	defer f.Close()
	z, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	br := bufio.NewReaderSize(z, 1<<20)
	for {
		line, err := br.ReadSlice('\n')
		if errors.Is(err, bufio.ErrBufferFull) {
			// A line longer than the buffer: collect it whole.
			rest, err2 := br.ReadBytes('\n')
			line, err = append(append([]byte(nil), line...), rest...), err2
		}
		if len(line) > 0 && line[len(line)-1] == '\n' {
			fn(line[:len(line)-1])
		} else if len(line) > 0 {
			return errors.New("the last line has no newline")
		}
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

// spotSource builds D and F (from the repository) only when the sample needs them.
func spotSource(repo string, sample []corpus.Record) (corpus.Sources, error) {
	need := map[string]bool{}
	for _, r := range sample {
		need[strings.SplitN(r.Case, "/", 2)[0]] = true
	}
	var src corpus.Sources
	if need["D"] {
		d, _, err := corpus.FamilyD(filepath.Join(repo, "testdata", "hostile"))
		if err != nil {
			return nil, fmt.Errorf("family D: %v", plainErr(err))
		}
		src = append(src, d)
	}
	if need["F"] {
		f, err := corpus.FamilyF(filepath.Join(repo, "demo.env"))
		if err != nil {
			return nil, fmt.Errorf("family F: %v", plainErr(err))
		}
		src = append(src, f)
	}
	return src, nil
}

// readReal writes one shard holding every case and has each reader's harness
// read it in env0 and env1, two harness calls at a time (the machine budget).
func readReal(dir string, cases []wire.Case) (map[string][2][]wire.Result, error) {
	base := "/dev/shm"
	if fi, err := os.Stat(base); err != nil || !fi.IsDir() {
		base = os.TempDir()
	}
	// The parent is 0700, so only this user reaches the case bytes; the shard is
	// 0755 so harness containers running as another user can read their bind mount.
	parent, err := os.MkdirTemp(base, "rashomon-spot-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(parent)
	shard := filepath.Join(parent, "shard")
	if err := os.Mkdir(shard, 0o755); err != nil {
		return nil, err
	}
	if err := wire.WriteShard(shard, cases); err != nil {
		return nil, err
	}
	type job struct {
		name string
		env  int
	}
	var (
		mu    sync.Mutex
		wg    sync.WaitGroup
		first error
		got   = map[string][2][]wire.Result{}
		jobs  = make(chan job)
	)
	for w := 0; w < 2; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := range jobs {
				ctx, cancel := context.WithTimeout(context.Background(), spotTimeout)
				rs, err := wire.Run(ctx, filepath.Join(dir, j.name), shard, [...]string{"env0", "env1"}[j.env], len(cases), j.name == "bash")
				cancel()
				mu.Lock()
				if err != nil && first == nil {
					first = fmt.Errorf("the harness for %s failed: %v", j.name, err)
				}
				pair := got[j.name]
				pair[j.env] = rs
				got[j.name] = pair
				mu.Unlock()
			}
		}()
	}
	for _, name := range reader.Names {
		for env := 0; env < 2; env++ {
			jobs <- job{name, env}
		}
	}
	close(jobs)
	wg.Wait()
	return got, first
}

// compareSpot merges env0 and env1 as the driver does and compares each
// reading with the record. Case bytes are generated corpus data, never a
// user's file, so differences are printed (Go-quoted, so escaped).
func compareSpot(w io.Writer, sample []corpus.Record, cases []wire.Case, got map[string][2][]wire.Result, took time.Duration) int {
	fmt.Fprintf(w, "%-14s %8s %8s %13s\n", "reader", "matched", "differ", "not-recorded")
	var firsts []string
	bad := 0
	for _, name := range reader.Names {
		matched, differ, missing := 0, 0, 0
		for i, rec := range sample {
			want, ok := rec.Out[name]
			if !ok {
				missing++ // quarantined by the driver: there is nothing to compare with
				continue
			}
			real := spotMerge(got[name][0][i], got[name][1][i])
			if real.Equal(want) {
				matched++
				continue
			}
			differ++
			if differ <= 3 {
				firsts = append(firsts, fmt.Sprintf("--- %s %s, case bytes %q (real = the record, model = the program now)", rec.Case, name, cases[i].File))
				for _, d := range corpus.DiffOutcomes(want, real) {
					firsts = append(firsts, "    "+d)
				}
			}
		}
		bad += differ
		fmt.Fprintf(w, "%-14s %8d %8d %13d\n", name, matched, differ, missing)
	}
	for _, l := range firsts {
		fmt.Fprintln(w, l)
	}
	if bad > 0 {
		fmt.Fprintf(w, "FAIL: %d readings differ from the records (%.1f s)\n", bad, took.Seconds())
		return exitDiffer
	}
	fmt.Fprintf(w, "PASS: every real program read every sampled case as recorded (%.1f s)\n", took.Seconds())
	return exitAgree
}

// spotMerge is oracle/run's merge of env0 and env1 (docs/PROTOCOL.md): a key
// with the same reading in both is a value or no-value, any difference is Env,
// and a file refused in one environment only makes every key Env.
func spotMerge(e0, e1 wire.Result) reader.Outcome {
	o := reader.Outcome{OK: e0.OK || e1.OK, Exec: e0.X || e1.X}
	keys := map[string]bool{}
	for k := range e0.Vars {
		keys[k] = true
	}
	for k := range e1.Vars {
		keys[k] = true
	}
	for k := range keys {
		v0, in0 := e0.Vars[k]
		v1, in1 := e1.Vars[k]
		v := reader.Var{Key: k, Kind: reader.Env}
		switch {
		case e0.OK != e1.OK: // stays Env
		case in0 && in1 && v0 == nil && v1 == nil:
			v.Kind = reader.NoValue
		case in0 && in1 && v0 != nil && v1 != nil && *v0 == *v1:
			v.Kind, v.Val = reader.Value, *v0
		}
		o.Vars = append(o.Vars, v)
	}
	reader.SortVars(o.Vars)
	return o
}
