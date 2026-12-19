// The driver proper: shards, the worker pool, the env0+env1 merge and the
// run-twice merge (PROTOCOL "The driver merges": same effect in both = v or n,
// any difference = e; refused in one env only = ok, every key e; a key that
// differs between the two runs = e; ok or x differing between runs = quarantine)
// and the output files.
package main

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/Nikhils-G/rashomon/corpus"
	"github.com/Nikhils-G/rashomon/oracle/run/wire"
	"github.com/Nikhils-G/rashomon/reader"
)

// Quarantined is a case (or one reader of it) that has no trustworthy record.
type Quarantined struct {
	Case   string   `json:"case"`
	Reader string   `json:"reader,omitempty"`
	Reason string   `json:"reason"`
	Detail []string `json:"detail,omitempty"`
}

// ReaderStats are the ledger counts for one reader.
type ReaderStats struct {
	Version string         `json:"version"`
	Refused int            `json:"refused"` // ok:false in both envs
	Exec    int            `json:"exec"`
	Kinds   map[string]int `json:"kinds"` // var counts by kind letter
	// Seconds is the wall time of this reader's harness calls, summed over
	// shards, envs and runs (they overlap with other readers' calls).
	Seconds float64 `json:"harness_seconds"`
	// Models is the record-time comparison with this reader's model
	// (-compare-models), nil when it was off.
	Models *ModelStats `json:"models,omitempty"`
}

// ModelStats compare a reader's model with its recorded readings, by the
// rule of corpus.CompareOutcome: a case where the model reads any key as
// Unknown is abstained, every other case must match exactly. Quarantined
// readings are not counted.
type ModelStats struct {
	Matched    int      `json:"matched"`
	Mismatched int      `json:"mismatched"`
	Abstained  int      `json:"abstained"`
	First      []string `json:"first_mismatches"` // the first maxFirst mismatching case ids, case order
}

const maxFirst = 50

func (m *ModelStats) add(o *ModelStats) {
	m.Matched += o.Matched
	m.Mismatched += o.Mismatched
	m.Abstained += o.Abstained
	for _, id := range o.First {
		if len(m.First) < maxFirst {
			m.First = append(m.First, id)
		}
	}
}

// Ledger is one ledger fragment: the last run of one family.
type Ledger struct {
	Family      string                  `json:"family"`
	From        int                     `json:"from"`
	To          int                     `json:"to"`
	Cases       int                     `json:"cases"`
	Twice       bool                    `json:"twice"`
	TwiceEvery  int                     `json:"twice_every,omitempty"` // -twice-every: every Nth shard ran twice
	TwiceCases  int                     `json:"twice_cases"`           // cases that ran twice
	Quarantined int                     `json:"quarantined"`
	Records     string                  `json:"records"`
	Readers     map[string]*ReaderStats `json:"readers"`
	ImagesLock  []string                `json:"images_lock"`        // lines of oracle/images.lock, or nil if absent
	LockSHA256  string                  `json:"images_lock_sha256"` // SHA-256 of oracle/images.lock, "" if absent
	Files       []string                `json:"files,omitempty"`
	Started     string                  `json:"started"`
	Seconds     float64                 `json:"seconds"`
}

func run(c config) error {
	fam, paths, err := family(c)
	if err != nil {
		return err
	}
	return drive(c, fam, paths)
}

func drive(c config, fam corpus.Family, paths []string) error {
	if c.to < 0 {
		c.to = fam.Count
	}
	if c.from < 0 || c.from > c.to || c.to > fam.Count {
		return fmt.Errorf("range [%d,%d) is outside family %s (%d cases)", c.from, c.to, fam.Name, fam.Count)
	}
	if c.from%corpus.ChunkSize != 0 {
		return fmt.Errorf("-from must be a multiple of %d so digest chunks stay whole", corpus.ChunkSize)
	}
	if c.workers < 1 || c.shardSize < 1 {
		return fmt.Errorf("-workers and -shard must be at least 1")
	}
	for _, r := range c.readers {
		if !isName(r) {
			return fmt.Errorf("unknown reader %q", r)
		}
		if fi, err := os.Stat(filepath.Join(c.harnessDir, r)); err != nil || fi.Mode()&0o111 == 0 {
			return fmt.Errorf("no executable harness %s", filepath.Join(c.harnessDir, r))
		}
	}
	if c.twiceEvery < 0 || c.twice && c.twiceEvery > 0 {
		return fmt.Errorf("-twice-every must be at least 0, and not combined with -twice")
	}
	if c.compareModels {
		for _, r := range c.readers {
			if _, ok := reader.Get(r); !ok {
				return fmt.Errorf("-compare-models: no model registered for %s", r)
			}
		}
	}
	unlock, err := lock(c.lockFile)
	if err != nil {
		return err
	}
	defer unlock()

	start := time.Now()
	led := &Ledger{Family: fam.Name, From: c.from, To: c.to, Cases: c.to - c.from, Twice: c.twice, TwiceEvery: c.twiceEvery,
		Readers: map[string]*ReaderStats{}, Files: paths, Started: start.UTC().Format(time.RFC3339)}
	for _, r := range c.readers {
		led.Readers[r] = &ReaderStats{Version: version(filepath.Join(c.harnessDir, r)), Kinds: map[string]int{}}
		if c.compareModels {
			led.Readers[r].Models = &ModelStats{First: []string{}}
		}
	}
	if b, err := os.ReadFile(c.imagesLock); err == nil {
		led.ImagesLock = strings.Split(strings.TrimRight(string(b), "\n"), "\n")
		led.LockSHA256 = fmt.Sprintf("%x", sha256.Sum256(b))
	}

	if err := os.MkdirAll(c.outDir, 0o755); err != nil {
		return err
	}
	recDir := c.outDir
	if c.recordsDir != "" {
		recDir = c.recordsDir
		if err := os.MkdirAll(recDir, 0o755); err != nil {
			return err
		}
	}
	recName := fmt.Sprintf("%s-%07d-%07d.jsonl.gz", fam.Name, c.from, c.to)
	led.Records = filepath.Join(recDir, recName)
	tmp, err := os.CreateTemp(recDir, ".rec-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	gz := gzip.NewWriter(tmp) // zero header: same lines give the same bytes
	bw := bufio.NewWriter(gz)

	var (
		quar    []Quarantined
		digests []corpus.Digest
		chunk   []corpus.Record
		chunks  int
	)
	flush := func() {
		if len(chunk) > 0 {
			digests = append(digests, corpus.ChunkDigests(fam.Name, c.from/corpus.ChunkSize+chunks, c.readers, chunk)...)
			chunks++
			chunk = nil
		}
	}
	err = shards(c, fam, func(sr shardResult) {
		quar = append(quar, sr.quar...)
		led.TwiceCases += sr.twiceCases
		for _, rec := range sr.recs {
			bw.Write(rec.Canonical())
			bw.WriteByte('\n')
			chunk = append(chunk, rec)
			if len(chunk) == corpus.ChunkSize {
				flush()
			}
		}
		for r, s := range sr.stats {
			led.Readers[r].Refused += s.Refused
			led.Readers[r].Exec += s.Exec
			led.Readers[r].Seconds += s.Seconds
			for k, n := range s.Kinds {
				led.Readers[r].Kinds[k] += n
			}
			if s.Models != nil {
				led.Readers[r].Models.add(s.Models)
			}
		}
	})
	if err != nil {
		tmp.Close()
		return err
	}
	flush()
	if err := bw.Flush(); err != nil {
		return err
	}
	if err := gz.Close(); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	// CreateTemp makes 0600; records are shared testdata like the digests.
	if err := os.Chmod(tmp.Name(), 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp.Name(), led.Records); err != nil {
		return err
	}
	if err := mergeDigests(filepath.Join(c.outDir, "digests-"+fam.Name+".json"), digests); err != nil {
		return err
	}
	if err := mergeQuarantine(filepath.Join(c.outDir, "quarantine-"+fam.Name+".json"), c.from, c.to, quar); err != nil {
		return err
	}
	led.Quarantined = len(quar)
	led.Seconds = time.Since(start).Seconds()
	if err := os.MkdirAll(c.ledgerDir, 0o755); err != nil {
		return err
	}
	if err := writeJSON(filepath.Join(c.ledgerDir, fam.Name+".json"), led); err != nil {
		return err
	}
	if len(quar) > 0 {
		return fmt.Errorf("%w: %d entries in %s", errQuarantine, len(quar), filepath.Join(c.outDir, "quarantine-"+fam.Name+".json"))
	}
	return nil
}

func isName(r string) bool {
	for _, n := range reader.Names {
		if n == r {
			return true
		}
	}
	return false
}

type shardResult struct {
	recs       []corpus.Record // case order
	quar       []Quarantined
	stats      map[string]*ReaderStats
	twiceCases int
	err        error
}

// shards runs the shards of [c.from, c.to) with at most two shards on disk at
// once (so a slow reader on one shard does not leave workers idle) and hands
// the results to emit in case order.
func shards(c config, fam corpus.Family, emit func(shardResult)) error {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var starts []int
	for s := c.from; s < c.to; s += c.shardSize {
		starts = append(starts, s)
	}
	results := make([]chan shardResult, len(starts))
	for i := range results {
		results[i] = make(chan shardResult, 1)
	}
	inflight := make(chan struct{}, 2)
	jobs := make(chan struct{}, c.workers)
	go func() {
		for i, s := range starts {
			select {
			case inflight <- struct{}{}:
			case <-ctx.Done():
				return
			}
			go func(i, s int) { results[i] <- doShard(ctx, c, fam, s, min(s+c.shardSize, c.to), jobs) }(i, s)
		}
	}()
	for i := range starts {
		sr := <-results[i]
		<-inflight
		if sr.err != nil {
			return sr.err
		}
		emit(sr)
	}
	return nil
}

func doShard(ctx context.Context, c config, fam corpus.Family, from, to int, jobs chan struct{}) shardResult {
	dir, err := os.MkdirTemp(c.shmDir, "rashomon-"+fam.Name+"-")
	if err != nil {
		return shardResult{err: err}
	}
	defer os.RemoveAll(dir)
	cases := make([]wire.Case, to-from)
	for i := range cases {
		f := fam.File(from + i)
		cases[i] = wire.Case{ID: corpus.CaseID(fam.Name, from+i), File: f, Env1: wire.Env1(f)}
	}
	if err := wire.WriteShard(dir, cases); err != nil {
		return shardResult{err: err}
	}

	passes := 1
	if c.twice || c.twiceEvery > 0 && (from-c.from)/c.shardSize%c.twiceEvery == 0 {
		passes = 2
	}
	envs := []string{"env0", "env1"}
	// out[pass][reader][env]
	out := make([][][2][]wire.Result, passes)
	secs := make([][][2]float64, passes)
	errs := make(chan error, passes*len(c.readers)*2)
	for p := range out {
		out[p] = make([][2][]wire.Result, len(c.readers))
		secs[p] = make([][2]float64, len(c.readers))
		for ri, r := range c.readers {
			for ei, env := range envs {
				go func(p, ri, ei int, r, env string) {
					jobs <- struct{}{}
					defer func() { <-jobs }()
					t0 := time.Now()
					rs, err := wire.Run(ctx, filepath.Join(c.harnessDir, r), dir, env, len(cases), r == "bash")
					out[p][ri][ei] = rs
					secs[p][ri][ei] = time.Since(t0).Seconds()
					errs <- err
				}(p, ri, ei, r, env)
			}
		}
	}
	var first error
	for i := 0; i < cap(errs); i++ {
		if err := <-errs; err != nil && first == nil {
			first = fmt.Errorf("shard %s: %w", cases[0].ID, err)
		}
	}
	if first != nil {
		return shardResult{err: first}
	}

	sr := shardResult{stats: map[string]*ReaderStats{}}
	if passes == 2 {
		sr.twiceCases = len(cases)
	}
	for ri, r := range c.readers {
		sr.stats[r] = &ReaderStats{Kinds: map[string]int{}}
		if c.compareModels {
			sr.stats[r].Models = &ModelStats{}
		}
		for p := range secs {
			sr.stats[r].Seconds += secs[p][ri][0] + secs[p][ri][1]
		}
	}
	for i, cs := range cases {
		rec := corpus.Record{Case: cs.ID, Out: map[string]reader.Outcome{}}
		for ri, r := range c.readers {
			o := merge(out[0][ri][0][i], out[0][ri][1][i])
			if passes == 2 {
				o2 := merge(out[1][ri][0][i], out[1][ri][1][i])
				var ok bool
				if o, ok = mergeRuns(o, o2); !ok {
					sr.quar = append(sr.quar, Quarantined{Case: cs.ID, Reader: r, Reason: "the two runs differ in ok or x",
						Detail: []string{fmt.Sprintf("run 1 ok=%v x=%v", o.OK, o.Exec), fmt.Sprintf("run 2 ok=%v x=%v", o2.OK, o2.Exec)}})
					continue // no record for this reader: it has no single answer
				}
			}
			rec.Out[r] = o
			count(sr.stats[r], o)
			if ms := sr.stats[r].Models; ms != nil {
				m, _ := reader.Get(r) // drive checked every reader has one
				switch match, abstain := corpus.CompareOutcome(o, reader.Run(m, cs.File)); {
				case !match:
					ms.Mismatched++
					if len(ms.First) < maxFirst {
						ms.First = append(ms.First, cs.ID)
					}
				case abstain:
					ms.Abstained++
				default:
					ms.Matched++
				}
			}
		}
		sr.recs = append(sr.recs, rec)
	}
	return sr
}

// merge folds the env0 and env1 readings of one reader into one Outcome
// (PROTOCOL "The driver merges"). Refused in one env only: ok, and every key
// of the accepting env is Env. Exec in either env counts.
func merge(e0, e1 wire.Result) reader.Outcome {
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

// mergeRuns folds the merged outcomes of run 1 and run 2 (-twice): a key whose
// reading (kind, value or presence) differs is nondeterministic and becomes
// Env, like bash $$. It returns false when ok or x differ: that stays quarantined.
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

func count(s *ReaderStats, o reader.Outcome) {
	if !o.OK {
		s.Refused++
	}
	if o.Exec {
		s.Exec++
	}
	for _, v := range o.Vars {
		s.Kinds[string(v.Kind.Letter())]++
	}
}

// version asks a harness for its reader version with --version. The wire
// format does not define this flag yet, so a failure is recorded, not fatal.
func version(harness string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	var errb bytes.Buffer
	cmd := exec.CommandContext(ctx, harness, "--version")
	cmd.Stderr = &errb
	b, err := cmd.Output()
	if err != nil {
		return fmt.Sprintf("unknown (--version: %v %s)", err, strings.TrimSpace(errb.String()))
	}
	return strings.TrimSpace(string(b))
}

// lock takes an exclusive flock so two driver runs never share the cores.
func lock(path string) (func(), error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		fmt.Fprintf(os.Stderr, "run: waiting for %s (another driver run holds it)\n", path)
		if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
			f.Close()
			return nil, err
		}
	}
	return func() { f.Close() }, nil
}

// mergeDigests replaces the (chunk, reader) digests this run produced in the
// family's digest file and keeps the others, so a family can be run in
// several ranges and with some readers only. Entries are sorted by chunk,
// then reader in reader.Names order.
func mergeDigests(path string, fresh []corpus.Digest) error {
	var all []corpus.Digest
	if b, err := os.ReadFile(path); err == nil {
		if err := json.Unmarshal(b, &all); err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	type key struct {
		chunk  int
		reader string
	}
	done := map[key]bool{}
	for _, d := range fresh {
		done[key{d.Chunk, d.Reader}] = true
	}
	kept := fresh
	for _, d := range all {
		if !done[key{d.Chunk, d.Reader}] {
			kept = append(kept, d)
		}
	}
	rank := map[string]int{}
	for i, n := range reader.Names {
		rank[n] = i
	}
	sort.Slice(kept, func(i, j int) bool {
		if kept[i].Chunk != kept[j].Chunk {
			return kept[i].Chunk < kept[j].Chunk
		}
		return rank[kept[i].Reader] < rank[kept[j].Reader]
	})
	if kept == nil {
		kept = []corpus.Digest{}
	}
	return writeJSON(path, kept)
}

// mergeQuarantine writes this run's entries and keeps the file's entries for
// cases outside [from, to), like mergeDigests: an earlier range's quarantine
// is still needed to rebuild its digests.
func mergeQuarantine(path string, from, to int, fresh []Quarantined) error {
	var all []Quarantined
	if b, err := os.ReadFile(path); err == nil {
		if err := json.Unmarshal(b, &all); err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	kept := []Quarantined{}
	for _, q := range all {
		_, i, err := corpus.ParseCaseID(q.Case)
		if err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
		if i < from || i >= to {
			kept = append(kept, q)
		}
	}
	kept = append(kept, fresh...)
	sort.SliceStable(kept, func(i, j int) bool { return kept[i].Case < kept[j].Case })
	return writeJSON(path, kept)
}

func writeJSON(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(b, '\n'), 0o644)
}
