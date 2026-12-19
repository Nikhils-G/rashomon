// Command dollar5 re-reads, with bash sandbox v2, every family A case of the
// given length-5 record files whose value holds "$$", and writes corrected
// copies of the records and digests. In the old sandbox the env0 and env1
// shells could get the same process id, so a "$$" value could be recorded
// as a fixed value; v2 gives every env1 shell a new process id. Each case is
// read in env0 and env1 twice (two passes), merged per pass as the driver
// merges, and the passes are folded with the driver's run-twice rule.
//
//	go run ./tools/dollar5 -workers 4 -out DIR work/len5/A-*.jsonl.gz   (bulk: waits for the driver lock)
//	go run ./tools/dollar5 -probe 200 work/len5/A-*.jsonl.gz            (reads 200 cases, no lock, writes nothing)
//
// The harness is the checkout's oracle/harness/bash (or -harness-dir), found
// and trusted the way fix --real finds it, and it must report sandbox v2.
//
// Bulk writes, into DIR (never testdata/real): each record file with bash's
// reading of those cases replaced, digests-A.json (the -digests file with the
// digests of the touched chunks recomputed), and quarantine-A.json (the
// -quarantine file plus cases whose two passes differ in ok or x, whose bash
// reading is then left out of the record, as the driver does). The input
// records are first checked against the -digests file, so a stale record
// file is an error, not a silent rewrite. Case bytes are only read by the
// harness, inside its sandbox container.
package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"syscall"

	"github.com/Nikhils-G/rashomon/corpus"
	_ "github.com/Nikhils-G/rashomon/models/all"
	"github.com/Nikhils-G/rashomon/reader"
	"github.com/Nikhils-G/rashomon/realrun"
)

func main() { os.Exit(run(os.Args[1:], os.Stdout, os.Stderr)) }

type config struct {
	harnessDir, harness, out, digests, quarantine, lock string
	probe, batch, workers                               int
	inputs                                              []string
}

// quarantined is oracle/run's quarantine entry (package main there).
type quarantined struct {
	Case   string   `json:"case"`
	Reader string   `json:"reader,omitempty"`
	Reason string   `json:"reason"`
	Detail []string `json:"detail,omitempty"`
}

// dollarCase is one case to re-read, with its recorded bash reading.
type dollarCase struct {
	id   string
	file []byte
	old  reader.Outcome
}

func run(args []string, stdout, stderr io.Writer) int {
	fl := flag.NewFlagSet("dollar5", flag.ContinueOnError)
	fl.SetOutput(stderr)
	var c config
	fl.StringVar(&c.harnessDir, "harness-dir", "", "absolute path of the harness scripts, not writable by other users (default: oracle/harness of the checkout this tool was built from); its bash must be sandbox v2")
	fl.StringVar(&c.out, "out", "", "output directory (bulk; must not be testdata/real)")
	fl.StringVar(&c.digests, "digests", "testdata/real/digests-A.json", "the committed digests of the records")
	fl.StringVar(&c.quarantine, "quarantine", "testdata/real/quarantine-A.json", "the committed quarantine list")
	fl.StringVar(&c.lock, "lock", "/dev/shm/rashomon-driver.lock", "the driver's run lock, taken in bulk mode")
	fl.IntVar(&c.probe, "probe", 0, "read at most N cases, spread over the list, without the lock, and write nothing")
	fl.IntVar(&c.workers, "workers", 1, "harness calls at once (each container is capped by RASHOMON_CPUS)")
	fl.IntVar(&c.batch, "batch", 500, "cases per harness call (v2 reads about 7 cases a second per call; realrun allows 2 min plus 100 ms a case)")
	if err := fl.Parse(args); err != nil {
		return 2
	}
	c.inputs = fl.Args()
	if len(c.inputs) == 0 || c.batch <= 0 || c.workers <= 0 || c.probe < 0 || (c.probe == 0) == (c.out == "") {
		fmt.Fprintln(stderr, "usage: dollar5 (-out DIR | -probe N) RECORDS.jsonl.gz ...")
		return 2
	}
	if os.Getenv("RASHOMON_CPUS") == "" {
		os.Setenv("RASHOMON_CPUS", "0.5") // bulk machine budget for the harness container
	}
	dir, err := realrun.HarnessDir(c.harnessDir, "")
	if err != nil {
		fmt.Fprintf(stderr, "dollar5: %v\n", err)
		return 2
	}
	c.harness = filepath.Join(dir, "bash")
	if !realrun.Available(c.harness) {
		fmt.Fprintf(stderr, "dollar5: harness %s is not available\n", c.harness)
		return 2
	}
	// The point of dollar5 is sandbox v2's new process id per env1 shell:
	// re-reading with the old sandbox would record the same collisions again.
	if v, err := exec.Command(c.harness, "--version").Output(); err != nil || !strings.Contains(string(v), "sandbox v2") {
		fmt.Fprintf(stderr, "dollar5: %s is not sandbox v2 (its --version: %q, %v)\n", c.harness, strings.TrimSpace(string(v)), err)
		return 2
	}
	if c.probe > 0 {
		err = probe(c, stdout)
	} else {
		err = bulk(c, stdout, stderr)
	}
	if err != nil {
		fmt.Fprintln(stderr, "dollar5:", err)
		return 1
	}
	return 0
}

// collect lists the family A cases of the record files whose bytes hold "$$".
func collect(inputs []string) ([]dollarCase, error) {
	var out []dollarCase
	for _, in := range inputs {
		err := corpus.ReadRecords(in, func(_ int, rec corpus.Record) error {
			fam, i, _ := corpus.ParseCaseID(rec.Case)
			if fam != "A" {
				return fmt.Errorf("case %s: only family A is handled", rec.Case)
			}
			file, err := corpus.Sources{}.File(fam, i)
			if err != nil {
				return err
			}
			if !bytes.Contains(file, []byte("$$")) {
				return nil
			}
			old, ok := rec.Out["bash"]
			if !ok {
				return fmt.Errorf("case %s has no bash reading (quarantined): not handled", rec.Case)
			}
			out = append(out, dollarCase{rec.Case, file, old})
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}

// read reads cases with the harness in two passes and folds them. A case
// whose passes differ in ok or x gets no outcome, only a quarantine entry.
// Batches run on c.workers goroutines; the result does not depend on their
// order.
func read(c config, cases []dollarCase, progress io.Writer) (map[string]reader.Outcome, []quarantined, error) {
	type result struct {
		got  map[string]reader.Outcome
		quar []quarantined
		err  error
	}
	nb := (len(cases) + c.batch - 1) / c.batch
	results := make([]result, nb)
	next := make(chan int)
	var mu sync.Mutex
	done := 0
	var wg sync.WaitGroup
	for w := 0; w < max(c.workers, 1); w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for b := range next {
				part := cases[b*c.batch : min((b+1)*c.batch, len(cases))]
				results[b] = readBatch(c, part)
				mu.Lock()
				done += len(part)
				fmt.Fprintf(progress, "dollar5: read %d of %d cases\n", done, len(cases))
				mu.Unlock()
			}
		}()
	}
	for b := 0; b < nb; b++ {
		next <- b
	}
	close(next)
	wg.Wait()
	got := map[string]reader.Outcome{}
	var quar []quarantined
	for _, r := range results {
		if r.err != nil {
			return nil, nil, r.err
		}
		for id, o := range r.got {
			got[id] = o
		}
		quar = append(quar, r.quar...)
	}
	return got, quar, nil
}

// readBatch reads one batch twice with the harness and folds the two runs.
func readBatch(c config, part []dollarCase) (r struct {
	got  map[string]reader.Outcome
	quar []quarantined
	err  error
}) {
	files := make([][]byte, len(part))
	for i, dc := range part {
		files[i] = dc.file
	}
	var passes [2][]reader.Outcome
	for p := range passes {
		o, err := realrun.Batch(c.harness, files, true)
		if err != nil {
			r.err = fmt.Errorf("cases %s..: %w", part[0].id, err)
			return r
		}
		passes[p] = o
	}
	r.got = map[string]reader.Outcome{}
	for i, dc := range part {
		o, ok := mergeRuns(passes[0][i], passes[1][i])
		if !ok {
			r.quar = append(r.quar, quarantined{Case: dc.id, Reader: "bash", Reason: "the two runs differ in ok or x",
				Detail: []string{fmt.Sprintf("run 1 ok=%v x=%v", passes[0][i].OK, passes[0][i].Exec), fmt.Sprintf("run 2 ok=%v x=%v", passes[1][i].OK, passes[1][i].Exec)}})
			continue
		}
		r.got[dc.id] = o
	}
	return r
}

// probe reads at most c.probe cases and prints how v2 reads them next to
// the recorded reading and today's bash model. The cases whose recorded
// reading mismatches the model come first (they are what bulk mode fixes),
// then cases spread evenly over the rest of the list.
func probe(c config, stdout io.Writer) error {
	all, err := collect(c.inputs)
	if err != nil {
		return err
	}
	model, _ := reader.Get("bash")
	var picked, rest []dollarCase
	for _, dc := range all {
		if match, _ := corpus.CompareOutcome(dc.old, reader.Run(model, dc.file)); !match && len(picked) < c.probe {
			picked = append(picked, dc)
		} else {
			rest = append(rest, dc)
		}
	}
	oldMismatch := len(picked)
	for k, n := 0, min(c.probe-len(picked), len(rest)); k < n; k++ {
		picked = append(picked, rest[k*len(rest)/n])
	}
	got, quar, err := read(c, picked, io.Discard)
	if err != nil {
		return err
	}
	var env, changed, match, abstain, nowMatch int
	var lines []string
	for k, dc := range picked {
		o, ok := got[dc.id]
		if !ok {
			continue
		}
		if kindOf(o, "K") == reader.Env.String() {
			env++
		}
		if !o.Equal(dc.old) {
			changed++
		}
		m := reader.Run(model, dc.file)
		switch ok, abst := corpus.CompareOutcome(o, m); {
		case !ok:
			lines = append(lines, fmt.Sprintf("  MISMATCH %s %q: %s", dc.id, dc.file, strings.Join(corpus.DiffOutcomes(o, m), "; ")))
		case abst:
			abstain++
		default:
			match++
			if k < oldMismatch {
				nowMatch++
			}
		}
	}
	fmt.Fprintf(stdout, "dollar5 probe: %d cases hold $$ in %d record files; probed %d (%d whose recorded reading mismatches the bash model, %d spread over the rest), quarantined %d\n",
		len(all), len(c.inputs), len(picked), oldMismatch, len(picked)-oldMismatch, len(quar))
	fmt.Fprintf(stdout, "  v2 matches today's bash model: %d; model abstains: %d; mismatches: %d\n", match, abstain, len(lines))
	fmt.Fprintf(stdout, "  of the %d recorded mismatches, v2 matches the model in %d\n", oldMismatch, nowMatch)
	fmt.Fprintf(stdout, "  K reads as env (depends on the environment) in v2: %d of %d; v2 differs from the recorded reading: %d\n", env, len(got), changed)
	for _, l := range lines {
		fmt.Fprintln(stdout, l)
	}
	return nil
}

func kindOf(o reader.Outcome, key string) string {
	for _, v := range o.Vars {
		if v.Key == key {
			return v.Kind.String()
		}
	}
	return "absent"
}

func bulk(c config, stdout, stderr io.Writer) error {
	if abs, _ := filepath.Abs(c.out); abs == mustAbs("testdata/real") {
		return fmt.Errorf("-out must not be testdata/real: the lead commits the files after review")
	}
	if err := os.MkdirAll(c.out, 0o755); err != nil {
		return err
	}
	unlock, err := lock(c.lock, stderr)
	if err != nil {
		return err
	}
	defer unlock()

	committed, err := readDigests(c.digests)
	if err != nil {
		return err
	}
	cases, err := collect(c.inputs)
	if err != nil {
		return err
	}
	got, quar, err := read(c, cases, stderr)
	if err != nil {
		return err
	}
	inQuar := map[string]bool{}
	for _, q := range quar {
		inQuar[q.Case] = true
	}

	fresh := map[string]corpus.Digest{} // "chunk/reader" -> recomputed digest of a touched chunk
	changed := 0
	for _, in := range c.inputs {
		n, err := rewrite(in, filepath.Join(c.out, filepath.Base(in)), got, inQuar, committed, fresh)
		if err != nil {
			return err
		}
		changed += n
	}
	var ds []corpus.Digest
	if err := readJSON(c.digests, &ds); err != nil {
		return err
	}
	touched := 0
	for i, d := range ds {
		if f, ok := fresh[key(d.Chunk, d.Reader)]; ok && f.SHA256 != d.SHA256 {
			ds[i].SHA256 = f.SHA256
			touched++
		}
	}
	var qs []quarantined
	if err := readJSON(c.quarantine, &qs); err != nil {
		return err
	}
	qs = append(qs, quar...)
	sort.SliceStable(qs, func(i, j int) bool { return qs[i].Case < qs[j].Case })
	if err := writeJSON(filepath.Join(c.out, "digests-A.json"), ds); err != nil {
		return err
	}
	if err := writeJSON(filepath.Join(c.out, "quarantine-A.json"), qs); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "dollar5: %d cases hold $$; %d bash readings changed, %d quarantined, %d reader digests changed; output in %s\n",
		len(cases), changed, len(quar), touched, c.out)
	return nil
}

// rewrite copies one record file with bash's readings replaced. It checks
// every chunk of the input against the committed digests and records the
// new digests of the chunks it touched in fresh.
func rewrite(in, out string, got map[string]reader.Outcome, quar map[string]bool, committed map[string]corpus.Digest, fresh map[string]corpus.Digest) (int, error) {
	w, err := corpus.CreateRecords(out)
	if err != nil {
		return 0, err
	}
	changed := 0
	chunk, touched := -1, false
	var olds, news []corpus.Record
	flush := func() error {
		if chunk < 0 {
			return nil
		}
		for _, d := range corpus.ChunkDigests("A", chunk, reader.Names, olds) {
			if c, ok := committed[key(chunk, d.Reader)]; !ok || c.SHA256 != d.SHA256 || c.Cases != d.Cases {
				return fmt.Errorf("%s: chunk %d of %s does not match %s: the records and digests are out of step", in, chunk, d.Reader, "the committed digests")
			}
		}
		if touched {
			for _, d := range corpus.ChunkDigests("A", chunk, reader.Names, news) {
				fresh[key(chunk, d.Reader)] = d
			}
		}
		olds, news, touched = olds[:0], news[:0], false
		return nil
	}
	err = corpus.ReadRecords(in, func(_ int, rec corpus.Record) error {
		_, i, _ := corpus.ParseCaseID(rec.Case)
		if i/corpus.ChunkSize != chunk {
			if err := flush(); err != nil {
				return err
			}
			chunk = i / corpus.ChunkSize
		}
		olds = append(olds, rec)
		next := corpus.Record{Case: rec.Case, Out: map[string]reader.Outcome{}}
		for n, o := range rec.Out {
			next.Out[n] = o
		}
		if o, ok := got[rec.Case]; ok && !o.Equal(rec.Out["bash"]) {
			next.Out["bash"] = o
			changed++
			touched = true
		} else if quar[rec.Case] {
			delete(next.Out, "bash")
			changed++
			touched = true
		}
		news = append(news, next)
		return w.Write(next)
	})
	if err == nil {
		err = flush()
	}
	if err != nil {
		w.Abort()
		return 0, err
	}
	return changed, w.Close()
}

func key(chunk int, name string) string { return fmt.Sprintf("%d/%s", chunk, name) }

func readDigests(path string) (map[string]corpus.Digest, error) {
	var ds []corpus.Digest
	if err := readJSON(path, &ds); err != nil {
		return nil, err
	}
	out := map[string]corpus.Digest{}
	for _, d := range ds {
		out[key(d.Chunk, d.Reader)] = d
	}
	return out, nil
}

func readJSON(path string, v any) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(b, v); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	return nil
}

// writeJSON writes as oracle/run does, so the files diff cleanly.
func writeJSON(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(b, '\n'), 0o644)
}

func mustAbs(p string) string {
	a, _ := filepath.Abs(p)
	return a
}

// mergeRuns is oracle/run's run-twice fold (package main there, so copied):
// a key whose reading differs between the passes becomes Env; ok or x
// differing returns false, and the case is quarantined.
func mergeRuns(a, b reader.Outcome) (reader.Outcome, bool) {
	if a.OK != b.OK || a.Exec != b.Exec {
		return a, false
	}
	inA, inB := map[string]reader.Var{}, map[string]reader.Var{}
	for _, v := range a.Vars {
		inA[v.Key] = v
	}
	for _, v := range b.Vars {
		inB[v.Key] = v
	}
	vars := map[string]reader.Var{}
	for _, m := range []map[string]reader.Var{inA, inB} {
		for k := range m {
			va, okA := inA[k]
			vb, okB := inB[k]
			if okA && okB && va == vb {
				vars[k] = va
			} else {
				vars[k] = reader.Var{Key: k, Kind: reader.Env}
			}
		}
	}
	o := reader.Outcome{OK: a.OK, Exec: a.Exec}
	for _, v := range vars {
		o.Vars = append(o.Vars, v)
	}
	reader.SortVars(o.Vars)
	return o, true
}

// lock is oracle/run's run lock (package main there, so copied): an
// exclusive flock, waited for with a message, so the re-reading never
// shares the cores with a driver run.
func lock(path string, stderr io.Writer) (func(), error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		fmt.Fprintf(stderr, "dollar5: waiting for %s (a driver run holds it)\n", path)
		if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
			f.Close()
			return nil, err
		}
	}
	return func() { f.Close() }, nil
}
