// Command provereal measures prover answers against the real programs (claim
// prover-vs-real). For a fixed list of values (every family A value up to
// length 3, the values of demo.env as python-dotenv reads them, 20
// secret-shaped values) and 13 reader sets, it runs prove.Solve, keeps every
// SAT witness file "K=" + spelling + "\n" + corpus.Sentinel, and has every
// reader of the set read that file with its real program, through the harness
// scripts in env0 and env1 (realrun.Batch, many files per harness call). A
// witness passes when every reader reads exactly K=value and Z=end, refuses
// nothing and runs nothing. The counts go to ledger/provereal/<name>.json,
// with case ids and lengths only, never value bytes.
//
//	nice -n 15 go run ./tools/provereal [-dry] [-probe] [-every K] [-name all]
//	nice -n 15 go run ./tools/provereal -sample realistic [-n 300]
//
// -sample realistic: realistic.go's values and sets, certificates checked too.
//
// -dry reads the witnesses back with the models only. A real run takes the
// driver lock (/dev/shm/rashomon-driver.lock, waiting for it) unless -probe,
// which reads at most 300 witnesses. Real runs refuse to start below nice 15
// and set RASHOMON_CPUS=0.5 for the harness containers. The file is never
// executed on the host: bash runs only in its sandbox container.
package main

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/Nikhils-G/rashomon/certcheck"
	"github.com/Nikhils-G/rashomon/corpus"
	"github.com/Nikhils-G/rashomon/internal/claims"
	_ "github.com/Nikhils-G/rashomon/models/all"
	"github.com/Nikhils-G/rashomon/prove"
	"github.com/Nikhils-G/rashomon/reader"
	"github.com/Nikhils-G/rashomon/realrun"
)

// key is the key every witness file assigns.
const key = "K"

// probeMax caps the witnesses a -probe run reads with the real programs.
const probeMax = 300

func main() { os.Exit(run(os.Args[1:], os.Stderr)) }

func run(args []string, stderr io.Writer) int {
	fl := flag.NewFlagSet("provereal", flag.ContinueOnError)
	fl.SetOutput(stderr)
	root := fl.String("root", ".", "repo root: demo.env, oracle/images.lock, and ledger/provereal/ for the fragment")
	name := fl.String("name", "all", "fragment name: ledger/provereal/<name>.json")
	dry := fl.Bool("dry", false, "models only: no real program runs")
	probe := fl.Bool("probe", false, "a probe: at most 300 witnesses (spread evenly), no driver lock")
	every := fl.Int("every", 1, "take every k-th family A value only")
	sample := fl.String("sample", "", "realistic: -n seeded realistic secrets, 6 reader sets, certificates checked, -name realistic (default: family A, demo.env, 20 secrets, 13 sets)")
	n := fl.Int("n", 300, "values of -sample realistic")
	harness := fl.String("harness", "", "absolute harness directory (default: oracle/harness of the checkout this tool was built from)")
	shard := fl.Int("shard", 2000, "files per harness call")
	workers := fl.Int("workers", 4, "harness processes at once")
	solvers := fl.Int("solvers", 2, "prover workers")
	states := fl.Int("max-states", 500_000, "prove.Limits.MaxStates per search (rashomon prove's default)")
	timeout := fl.Duration("timeout", 20*time.Second, "time limit per Solve (rashomon prove's default)")
	cache := fl.String("answers", "", "answers file: reused when it matches, else written (0600; it holds witness bytes, keep it in work/)")
	if err := fl.Parse(args); err != nil {
		return 2
	}
	fail := func(err error) int { fmt.Fprintln(stderr, "provereal:", err); return 1 }
	if *every < 1 || *n < 1 || *shard < 1 || *workers < 1 || *solvers < 1 || *states < 1 || *timeout <= 0 {
		return fail(errors.New("-every, -n, -shard, -workers, -solvers, -max-states and -timeout must be positive"))
	}
	if *sample != "" && *sample != claims.SampleRealistic {
		return fail(fmt.Errorf("bad -sample %q (realistic, or none)", *sample))
	}
	if *sample != "" && *name == "all" {
		*name = *sample // never overwrite all.json with another sample
	}
	if *dry && *probe {
		return fail(errors.New("-dry and -probe exclude each other"))
	}
	if strings.ContainsAny(*name, `/\`) || *name == "" || strings.HasPrefix(*name, ".") {
		return fail(fmt.Errorf("bad -name %q", *name))
	}

	var dir string
	if !*dry {
		var err error
		if dir, err = realrun.HarnessDir(*harness, ""); err != nil {
			return fail(err)
		}
		if p, err := syscall.Getpriority(syscall.PRIO_PROCESS, 0); err != nil || 20-p < 15 {
			return fail(errors.New("run real read-backs under nice -n 15 (nice -n 15 go run ./tools/provereal ...)"))
		}
		os.Setenv("RASHOMON_CPUS", "0.5")
		if !*probe {
			unlock, err := lock("/dev/shm/rashomon-driver.lock", stderr)
			if err != nil {
				return fail(err)
			}
			defer unlock()
		}
	}

	t0 := time.Now()
	vals, err := values(*root, *every)
	sets := readerSets()
	if *sample != "" {
		vals, sets, err = realisticValues(*n), realisticSets(), nil
	}
	if err != nil {
		return fail(err)
	}
	frag := claims.ProveRealFragment{Name: *name, Sample: *sample, Probe: *probe, Dry: *dry, Start: t0.UTC().Format(time.RFC3339),
		MaxStates: *states, TimeoutSeconds: timeout.Seconds(), Values: len(vals)}
	if b, err := os.ReadFile(filepath.Join(*root, "oracle", "images.lock")); err == nil {
		frag.ImagesLockSHA256 = fmt.Sprintf("%x", sha256.Sum256(b))
	}
	if h, err := claims.SourceHash(*root); err == nil {
		frag.SourceSHA256 = h
	}
	counts, ws, err := solve(*cache, vals, sets, prove.Limits{MaxStates: *states}, *timeout, *solvers, *sample != "", stderr)
	if err != nil {
		return fail(err)
	}
	fmt.Fprintf(stderr, "provereal: %d values x %d sets solved in %s, %d witnesses\n", len(vals), len(sets), time.Since(t0).Round(time.Second), len(ws))
	slowest(stderr, counts, vals, sets)
	if *probe {
		ws = spread(ws, probeMax)
	}
	if !*dry {
		if frag.Unavailable, err = readReal(dir, ws, vals, sets, *shard, *workers, stderr); err != nil {
			return fail(err)
		}
	}
	tally(&frag, counts, ws, vals, sets)
	frag.Seconds = time.Since(t0).Round(time.Millisecond).Seconds()

	if err := writeFragment(*root, frag); err != nil {
		return fail(err)
	}
	for _, s := range frag.Sets {
		fmt.Fprintf(stderr, "%-50s sat %5d  impossible %5d (certified %d, invalid %d)  undecided %5d (timed out %d)  witnesses %5d  model ok %5d  real %5d ok %5d mismatch %d\n",
			s.Set, s.SAT, s.Impossible, s.Certified, s.CertInvalid, s.Undecided, s.TimedOut, s.Witnesses, s.ModelOK, s.RealChecked, s.RealOK, s.RealMismatch)
	}
	fmt.Fprintf(stderr, "provereal: wrote ledger/provereal/%s.json in %.1f s\n", frag.Name, frag.Seconds)
	return 0
}

// writeFragment writes ledger/provereal/<name>.json under root.
func writeFragment(root string, frag claims.ProveRealFragment) error {
	out := filepath.Join(root, "ledger", "provereal", frag.Name+".json")
	b, err := json.MarshalIndent(frag, "", "  ")
	if err == nil {
		err = os.MkdirAll(filepath.Dir(out), 0o755)
	}
	if err == nil {
		err = os.WriteFile(out, append(b, '\n'), 0o644)
	}
	return err
}

// value is one target value with an id that names it without its bytes.
type value struct {
	id string
	v  []byte
}

// values: every family A value up to length 3 (every k-th one), the values of
// demo.env as python-dotenv reads them, and the secret-shaped values. A value
// already in the list is not repeated.
func values(root string, every int) ([]value, error) {
	var out []value
	seen := map[string]bool{}
	add := func(id, v string) {
		if !seen[v] {
			seen[v] = true
			out = append(out, value{id, []byte(v)})
		}
	}
	n := 1 + len(corpus.AlphaA) + len(corpus.AlphaA)*len(corpus.AlphaA) + len(corpus.AlphaA)*len(corpus.AlphaA)*len(corpus.AlphaA)
	for i := 0; i < n; i += every {
		add(corpus.CaseID("A", i), corpus.ValueA(i))
	}
	demo, err := os.ReadFile(filepath.Join(root, "demo.env"))
	if err != nil {
		return nil, err
	}
	py, ok := reader.Get("python-dotenv")
	if !ok {
		return nil, errors.New("no python-dotenv model")
	}
	for _, v := range reader.Run(py, demo).Vars {
		if v.Kind == reader.Value {
			add("demo/"+v.Key, v.Val)
		}
	}
	for i, s := range secrets {
		add(fmt.Sprintf("secret/%02d", i), s)
	}
	return out, nil
}

// secrets are 20 secret-shaped values with quotes of both kinds, # $ \ spaces
// = ~ ` and braces. Token-shaped ones are joined at run time so that no
// secret scanner sees a whole token in the source.
var secrets = []string{
	"AKIA" + "IOSFODNN7EXAMPLE", "gh" + "p_" + "16C7e42F292c6912E7710c838347Ae178B4a",
	"sk" + "_live_" + "4eC39HqLyjWDarjtT1zdp7dc", "xo" + "xb-" + "1234-abcd#ef",
	"eyJhbGciOiJIUzI1NiJ9" + ".e30.a=b", `it's "quoted"`, `pa$$w0rd!`, `C:\Users\admin`,
	"two words here", "~/.ssh/id_" + "rsa", "back`tick`cmd", "${HOME}/x", "{braces}=1",
	"#hash first", "trailing space ", "a=b=c", `\n not a newline`, `mix'd"q$#`,
	"cost $5 # off", "\ttab~tilde",
}

// readerSets: all seven, the six without docker-run, each reader alone, and
// four pairs.
func readerSets() [][]reader.Machine {
	all := reader.All()
	sets := [][]reader.Machine{all, nil}
	for _, m := range all {
		if m.Name() != "docker-run" {
			sets[1] = append(sets[1], m)
		}
	}
	for _, m := range all {
		sets = append(sets, []reader.Machine{m})
	}
	return append(sets, machines("npm-dotenv", "compose"), machines("python-dotenv", "node-env-file"),
		machines("bash", "systemd"), machines("compose", "systemd"))
}

// machines returns the models of the named readers.
func machines(names ...string) (ms []reader.Machine) {
	for _, n := range names {
		m, _ := reader.Get(n)
		ms = append(ms, m)
	}
	return ms
}

func setName(ms []reader.Machine) string {
	var ns []string
	for _, m := range ms {
		ns = append(ns, m.Name())
	}
	return strings.Join(ns, "+")
}

// witness is one SAT answer: its file, and after readReal whether every
// reader of the set read it back exactly with the real program (checked) and
// did (ok).
type witness struct {
	Set, Value  int
	File        []byte
	modelOK     bool
	checked, ok bool
}

// answer is the prover's answer for one (set, value).
type answer struct {
	Status                 prove.Status
	TimedOut               bool
	Took                   time.Duration
	Certified, CertInvalid bool `json:",omitempty"` // with certify, of an IMPOSSIBLE answer (see certified)
}

// generate runs prove.Solve (and with certify, certified) for every (set,
// value) with workers goroutines. Witnesses come out in set order, then value
// order, one per distinct (set, file); each is also read back by the models.
func generate(vals []value, sets [][]reader.Machine, lim prove.Limits, timeout time.Duration, workers int, certify bool, log io.Writer) ([][]answer, []witness) {
	counts := make([][]answer, len(sets))
	spell := make([][][]byte, len(sets))
	for s := range sets {
		counts[s] = make([]answer, len(vals))
		spell[s] = make([][]byte, len(vals))
	}
	jobs := make(chan [2]int)
	var wg sync.WaitGroup
	var mu sync.Mutex
	done, timedOut, start, last := 0, 0, time.Now(), time.Now()
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := range jobs {
				s, v := j[0], j[1]
				l := lim
				t0 := time.Now()
				l.Deadline = t0.Add(timeout)
				r := prove.Solve(key, vals[v].v, sets[s], l)
				counts[s][v] = answer{Status: r.Status, TimedOut: strings.Contains(r.Reason, "time limit"), Took: time.Since(t0)}
				if r.Status == prove.SAT {
					spell[s][v] = r.Spelling
				}
				if certify && r.Status == prove.Impossible {
					l.Deadline = time.Now().Add(timeout)
					counts[s][v].Certified, counts[s][v].CertInvalid = certified(vals[v].v, sets[s], l)
				}
				mu.Lock()
				done++
				if counts[s][v].TimedOut {
					timedOut++
				}
				if time.Since(last) > 30*time.Second {
					last = time.Now()
					fmt.Fprintf(log, "provereal: %d/%d solves, %d timed out, %s, set %s\n", done, len(sets)*len(vals), timedOut, time.Since(start).Round(time.Second), setName(sets[s]))
				}
				mu.Unlock()
			}
		}()
	}
	for s := range sets {
		for v := range vals {
			jobs <- [2]int{s, v}
		}
	}
	close(jobs)
	wg.Wait()

	var ws []witness
	for s := range sets {
		seen := map[string]bool{}
		for v := range vals {
			if counts[s][v].Status != prove.SAT {
				continue
			}
			file := witnessFile(spell[s][v])
			if seen[string(file)] {
				continue
			}
			seen[string(file)] = true
			ws = append(ws, witness{Set: s, Value: v, File: file, modelOK: modelsReadBack(file, vals[v].v, sets[s])})
		}
	}
	return counts, ws
}

// slowest prints the solve time spent per value group (A, demo, secret) and
// the 10 slowest answers, by id (no value bytes).
func slowest(w io.Writer, counts [][]answer, vals []value, sets [][]reader.Machine) {
	type one struct {
		s, v int
		d    time.Duration
	}
	var all []one
	group := map[string]time.Duration{}
	for s := range counts {
		for v, a := range counts[s] {
			all = append(all, one{s, v, a.Took})
			group[strings.SplitN(vals[v].id, "/", 2)[0]] += a.Took
		}
	}
	sort.Slice(all, func(i, j int) bool { return all[i].d > all[j].d })
	fmt.Fprintf(w, "provereal: solve time by group: A %s, demo %s, secret %s, realistic %s\n", group["A"].Round(time.Second), group["demo"].Round(time.Second), group["secret"].Round(time.Second), group["realistic"].Round(time.Second))
	for _, o := range all[:min(10, len(all))] {
		fmt.Fprintf(w, "  %6.1f s  %-12s %s  %v\n", o.d.Seconds(), vals[o.v].id, setName(sets[o.s]), counts[o.s][o.v].Status)
	}
}

// modelsReadBack: every model of the set reads the file as expected(v), as
// prove.ReadsBack checks a spelling.
func modelsReadBack(file, v []byte, set []reader.Machine) bool {
	for _, m := range set {
		if !reader.Run(m, file).Equal(expected(v)) {
			return false
		}
	}
	return true
}

// certified checks an IMPOSSIBLE answer as rashomon prove does (the minimal
// sets, a certificate each, certcheck on each): certified, all accepted;
// invalid, one missing or rejected; neither, no minimal set within limits.
func certified(v []byte, set []reader.Machine, lim prove.Limits) (certified, invalid bool) {
	c := prove.MinimalConflicts(key, v, set, lim)
	for i, idx := range c.Minimal {
		var sub []reader.Machine
		for _, k := range idx {
			sub = append(sub, set[k])
		}
		if cert, ok := prove.Certificate(key, v, sub, c.Proofs[i]); !ok || certcheck.Check(cert, v) != nil {
			return false, true
		}
	}
	return len(c.Minimal) > 0, false
}

// answers is the -answers file: every answer and witness of one generation,
// so that a real run reuses the solves of a dry run. Key binds it to the
// values, the sets, the limits and the model sources (certcheck digests). It
// holds witness bytes, so it is written 0600 and belongs in work/.
type answers struct {
	Key       string     `json:"key"`
	Answers   [][]answer `json:"answers"`
	Witnesses []witness  `json:"witnesses"`
}

func answersKey(vals []value, sets [][]reader.Machine, lim prove.Limits, timeout time.Duration) string {
	h := sha256.New()
	fmt.Fprintf(h, "states %d timeout %s\n", lim.MaxStates, timeout)
	for _, n := range reader.Names {
		d, _ := certcheck.Digest(n)
		fmt.Fprintf(h, "model %s %s\n", n, d)
	}
	for _, s := range sets {
		fmt.Fprintf(h, "set %s\n", setName(s))
	}
	for _, v := range vals {
		fmt.Fprintf(h, "value %s %q\n", v.id, v.v)
	}
	return fmt.Sprintf("%x", h.Sum(nil))
}

// solve loads the answers from path when it exists and matches, else runs
// generate and, with a path, saves them there.
func solve(path string, vals []value, sets [][]reader.Machine, lim prove.Limits, timeout time.Duration, workers int, certify bool, log io.Writer) ([][]answer, []witness, error) {
	k := answersKey(vals, sets, lim, timeout) // certify comes with the realistic values
	if path != "" {
		b, err := os.ReadFile(path)
		switch {
		case err == nil:
			var a answers
			if err := json.Unmarshal(b, &a); err != nil {
				return nil, nil, fmt.Errorf("%s: %v", path, err)
			}
			if a.Key != k || len(a.Answers) != len(sets) {
				return nil, nil, fmt.Errorf("%s was made with other values, sets, limits or models; delete it to solve again", path)
			}
			for i := range a.Witnesses {
				w := &a.Witnesses[i]
				w.modelOK = modelsReadBack(w.File, vals[w.Value].v, sets[w.Set])
			}
			fmt.Fprintf(log, "provereal: answers loaded from %s\n", path)
			return a.Answers, a.Witnesses, nil
		case !os.IsNotExist(err):
			return nil, nil, err
		}
	}
	counts, ws := generate(vals, sets, lim, timeout, workers, certify, log)
	if path == "" {
		return counts, ws, nil
	}
	b, err := json.Marshal(answers{k, counts, ws})
	if err == nil {
		err = os.MkdirAll(filepath.Dir(path), 0o700)
	}
	if err == nil {
		err = os.WriteFile(path, b, 0o600)
	}
	return counts, ws, err
}

// witnessFile is the file prove checks: key=spelling, a line end, the sentinel.
func witnessFile(spelling []byte) []byte {
	return append(append([]byte(key+"="), spelling...), "\n"+corpus.Sentinel...)
}

// spread keeps at most n witnesses, evenly spaced over the list.
func spread(ws []witness, n int) []witness {
	if len(ws) <= n {
		return ws
	}
	out := make([]witness, n)
	for i := range out {
		out[i] = ws[i*len(ws)/n]
	}
	return out
}

// readReal reads every distinct witness file once per reader that must read
// it, shard by shard, at most workers harness processes at once, and marks
// each witness. It returns the readers whose harness is unavailable; their
// witnesses stay unchecked. A failing harness call stops the run.
func readReal(dir string, ws []witness, vals []value, sets [][]reader.Machine, shard, workers int, stderr io.Writer) ([]string, error) {
	type job struct {
		name  string
		files [][]byte
		at    int
	}
	files := map[string][][]byte{}
	index := map[string]map[string]int{}
	for _, w := range ws {
		for _, m := range sets[w.Set] {
			n := m.Name()
			if index[n] == nil {
				index[n] = map[string]int{}
			}
			if _, ok := index[n][string(w.File)]; !ok {
				index[n][string(w.File)] = len(files[n])
				files[n] = append(files[n], w.File)
			}
		}
	}
	var unavailable []string
	var jobs []job
	outs := map[string][]reader.Outcome{}
	for _, n := range reader.Names {
		if len(files[n]) == 0 {
			continue
		}
		if !realrun.Available(filepath.Join(dir, n)) {
			unavailable = append(unavailable, n)
			continue
		}
		outs[n] = make([]reader.Outcome, len(files[n]))
		for a := 0; a < len(files[n]); a += shard {
			jobs = append(jobs, job{n, files[n][a:min(a+shard, len(files[n]))], a})
		}
	}
	fmt.Fprintf(stderr, "provereal: %d harness calls (x2 environments), unavailable: %v\n", len(jobs), unavailable)

	var wg sync.WaitGroup
	var mu sync.Mutex
	var first error
	done := 0
	next := make(chan job)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := range next {
				got, err := realrun.Batch(filepath.Join(dir, j.name), j.files, j.name == "bash")
				mu.Lock()
				if err != nil && first == nil {
					first = fmt.Errorf("%s, files %d to %d: %v", j.name, j.at, j.at+len(j.files), err)
				}
				copy(outs[j.name][j.at:], got)
				done++
				fmt.Fprintf(stderr, "provereal: %d/%d harness calls done\n", done, len(jobs))
				mu.Unlock()
			}
		}()
	}
	for _, j := range jobs {
		next <- j
	}
	close(next)
	wg.Wait()
	if first != nil {
		return nil, first
	}

	for i := range ws {
		w := &ws[i]
		want := expected(vals[w.Value].v)
		w.checked, w.ok = true, true
		for _, m := range sets[w.Set] {
			o, ok := outs[m.Name()]
			if !ok {
				w.checked, w.ok = false, false
				break
			}
			w.ok = w.ok && o[index[m.Name()][string(w.File)]].Equal(want)
		}
	}
	return unavailable, nil
}

// expected is the reading a witness file must get: K = exactly the value,
// Z=end, nothing else, no refusal, no command run (what prove.ReadsBack asks
// of the models).
func expected(v []byte) reader.Outcome {
	o := reader.Outcome{OK: true, Vars: []reader.Var{
		{Key: key, Kind: reader.Value, Val: string(v)},
		{Key: "Z", Kind: reader.Value, Val: "end"},
	}}
	reader.SortVars(o.Vars)
	return o
}

// tally fills the fragment's per-set counts and the first 20 mismatches.
func tally(frag *claims.ProveRealFragment, counts [][]answer, ws []witness, vals []value, sets [][]reader.Machine) {
	frag.Sets = make([]claims.ProveRealSet, len(sets))
	for s, ms := range sets {
		c := &frag.Sets[s]
		c.Set, c.Values = setName(ms), len(vals)
		for _, m := range ms {
			c.Readers = append(c.Readers, m.Name())
		}
		for _, a := range counts[s] {
			switch a.Status {
			case prove.SAT:
				c.SAT++
			case prove.Impossible:
				c.Impossible++
			default:
				c.Undecided++
			}
			if a.TimedOut {
				c.TimedOut++
			}
			if a.Certified {
				c.Certified++
			}
			if a.CertInvalid {
				c.CertInvalid++
			}
		}
	}
	for _, w := range ws {
		c := &frag.Sets[w.Set]
		c.Witnesses++
		if w.modelOK {
			c.ModelOK++
		}
		if !w.checked {
			continue
		}
		c.RealChecked++
		if w.ok {
			c.RealOK++
			continue
		}
		c.RealMismatch++
		if len(frag.FirstMismatches) < 20 {
			frag.FirstMismatches = append(frag.FirstMismatches, claims.ProveRealCase{Set: c.Set, Case: vals[w.Value].id, Len: len(vals[w.Value].v)})
		}
	}
}

// lock takes the driver's exclusive flock, waiting for it, as oracle/run does,
// so a bulk read-back never shares the cores with a recording.
func lock(path string, stderr io.Writer) (func(), error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		fmt.Fprintf(stderr, "provereal: waiting for %s (another driver run holds it)\n", path)
		if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
			f.Close()
			return nil, err
		}
	}
	return func() { f.Close() }, nil
}
