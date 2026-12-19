// Package report builds the check table: for every key of a file, the selected
// readers grouped by identical reading, plus one row for the file as a whole.
// It writes the table as text or JSON (text.go, json.go). Values are hidden
// behind a per-run HMAC fingerprint unless the caller asks to show them.
//
// It mirrors no upstream code: it only folds the models' readings into groups.
// It reads each file with readAll, a copy of reader.Run's fold that keeps every
// commit in order (TestReadAllIsRun holds the two together).
package report

import (
	"runtime"
	"slices"
	"strings"

	"github.com/Nikhils-G/rashomon/reader"
)

// Status is what one reader did with one key, or with the whole file.
type Status uint8

const (
	Value      Status = iota // the key is set to exactly Reading.Val
	NoValue                  // present without a value (python-dotenv's bare KEY)
	Env                      // value or presence depends on the environment
	Exec                     // reading this key's line runs a command (bash)
	Refused                  // the reader refused the whole file
	Unknown                  // the model abstains: outside its fragment
	NotSet                   // the reader does not set this key
	Read                     // file row only: the reader reads the file
	EnvRefused               // file row only: the reader refuses the file in some environments (OpEnvRefuse)
)

// words are the plain-text names; codes the stable JSON names.
var (
	words = [...]string{"value", "no value", "depends on the environment", "runs a command", "refused", "unknown", "not set", "reads it", "refused in some environments"}
	codes = [...]string{"value", "no-value", "env", "exec", "refused", "unknown", "not-set", "read", "env-refused"}
)

func (s Status) String() string { return words[s] }

// Code is the stable JSON name of a status.
func (s Status) Code() string { return codes[s] }

// Reading is one reader's reading of a key. Val is set only when Status == Value.
type Reading struct {
	Status Status
	Val    string
}

// Group is a set of readers with an identical reading, in reader.Names order.
type Group struct {
	Reading
	Readers []string
}

// Verdict says whether the readers of a row agree.
type Verdict uint8

const (
	Match     Verdict = iota // one reading, and it is not Unknown
	Differ                   // at least two different known readings
	Undecided                // the known readings agree, but some model abstained
)

func (v Verdict) String() string { return [...]string{"matches", "differs", "unknown"}[v] }

// Fixed reports whether a reading lets check exit 0: a value, "no value",
// or, on the file row, the file read.
func (r Reading) Fixed() bool { return r.Status == Value || r.Status == NoValue || r.Status == Read }

// Word is the verdict as the text output prints it. A row whose readers all
// agree on something that is not fixed (every reader runs a command, say)
// prints that reading instead of "matches": "matches" is printed only on a
// row that keeps check's exit at 0.
func (r Row) Word() string {
	if r.Verdict == Match && len(r.Groups) == 1 && !r.Groups[0].Fixed() {
		return r.Groups[0].Status.String()
	}
	return r.Verdict.String()
}

// Row is the grouped readings of one key (or of the file, where Key is empty).
type Row struct {
	Key     string
	Verdict Verdict
	Groups  []Group
	// InValue: some reader that read the file does not have this key, and its
	// name occurs inside another key's value. Such a name may be bytes of a
	// secret (the continuation lines of a multi-line value, which docker run
	// reads as keys), so the outputs mask it like a value.
	InValue bool
}

// Report is the whole check result. Path is for display only; Build leaves it empty.
type Report struct {
	Path    string
	Readers []string
	File    Row
	Keys    []Row // sorted by key bytes
}

// Agree reports whether every reader reads the file and every key the same way.
// An abstention (Unknown) is not agreement.
func (r Report) Agree() bool {
	if r.File.Verdict != Match {
		return false
	}
	for _, k := range r.Keys {
		if k.Verdict != Match {
			return false
		}
	}
	return true
}

// Safe is the check exit rule: every reader reads the file in every
// environment, runs no command, and reads every key as the same fixed value
// (the same bytes, or python-dotenv's bare KEY as "no value", which no
// environment changes). Agreement alone is not enough: readers that all run a
// command, refuse the file or abstain agree, and a key every reader reads as
// "depends on the environment" has no fixed value.
func (r Report) Safe() bool {
	if !r.Agree() {
		return false
	}
	for _, g := range r.File.Groups {
		if g.Status != Read {
			return false
		}
	}
	for _, k := range r.Keys {
		if st := k.Groups[0].Status; st != Value && st != NoValue {
			return false
		}
	}
	return true
}

// Build runs every machine over src and groups the readings. The machines run
// side by side, at most GOMAXPROCS at a time (models keep no shared state),
// and each reading joins the key table as soon as it is done.
func Build(src []byte, ms []reader.Machine) Report {
	rep := Report{Readers: make([]string, len(ms)), Keys: []Row{}}
	rs := make([]readout, len(ms))
	execs := make([]map[string]bool, len(ms))
	sem := make(chan struct{}, runtime.GOMAXPROCS(0))
	done := make(chan int, len(ms))
	for i, m := range ms {
		rep.Readers[i] = m.Name()
		go func() {
			sem <- struct{}{}
			rs[i] = readAll(m, src)
			if rs[i].exec {
				execs[i] = execKeys(m, src)
			}
			<-sem
			done <- i
		}()
	}

	// One table of every key for all readers: last[i][id] is 1 + the index of
	// reader i's last commit of key id (0: not set), so a later commit wins as
	// in reader.Run; isExec[i][id] marks the keys of execKeys.
	ids := map[string]int32{}
	var keys []string
	id := func(k string) int32 {
		n, ok := ids[k]
		if !ok {
			n = int32(len(keys))
			ids[k] = n
			keys = append(keys, k)
		}
		return n
	}
	last := make([][]int32, len(ms))
	isExec := make([]map[int32]bool, len(ms))
	var prev []reader.Var
	var prevID, cur []int32
	for range ms {
		i := <-done
		r := rs[i]
		cur = make([]int32, len(r.commits))
		for j, v := range r.commits {
			// Readers mostly commit the same keys in the same order: comparing
			// with the previous reader's j-th commit saves most map lookups.
			var n int32
			if j < len(prev) && prev[j].Key == v.Key {
				n = prevID[j]
			} else {
				n = id(v.Key)
			}
			cur[j] = n
			for int(n) >= len(last[i]) {
				last[i] = append(last[i], 0)
			}
			last[i][n] = int32(j + 1)
		}
		if len(r.commits) > 0 {
			prev, prevID = r.commits, cur
		}
		if execs[i] != nil {
			isExec[i] = map[int32]bool{}
			for k := range execs[i] {
				isExec[i][id(k)] = true
			}
		}
	}

	file := make([]Reading, len(ms))
	for i, r := range rs {
		switch {
		case r.exec:
			file[i] = Reading{Status: Exec}
		case r.unknown: // whether a command ran is not known, even if the file was refused
			file[i] = Reading{Status: Unknown}
		case !r.ok:
			file[i] = Reading{Status: Refused}
		case r.envRef:
			file[i] = Reading{Status: EnvRefused}
		default:
			file[i] = Reading{Status: Read}
		}
	}
	rep.File = group("", rep.Readers, file)

	order := make([]int32, len(keys))
	for n := range order {
		order[n] = int32(n)
	}
	// byte order, as reader.SortVars and sort.Strings
	slices.SortFunc(order, func(a, b int32) int { return strings.Compare(keys[a], keys[b]) })
	rep.Keys = make([]Row, 0, len(keys))
	per := make([]Reading, len(ms))
	for _, n := range order {
		for i, r := range rs {
			var v *reader.Var
			if int(n) < len(last[i]) && last[i][n] > 0 {
				v = &r.commits[last[i][n]-1]
			}
			per[i] = keyReading(r, v, isExec[i][n])
		}
		rep.Keys = append(rep.Keys, group(keys[n], rep.Readers, per))
	}
	markInValue(rep.Keys)
	return rep
}

// markInValue sets Row.InValue. Only keys some reader does not have are
// looked at, so an ordinary file costs nothing.
func markInValue(rows []Row) {
	var cand []int
	for i, r := range rows {
		for _, g := range r.Groups {
			if g.Status == NotSet {
				cand = append(cand, i)
				break
			}
		}
	}
	if len(cand) == 0 {
		return
	}
	type val struct {
		row int
		v   string
	}
	var vals []val
	total := 0
	for i, r := range rows {
		for _, g := range r.Groups {
			if g.Status == Value && g.Val != "" {
				vals = append(vals, val{i, g.Val})
				total += len(g.Val)
			}
		}
	}
	// shortcut: past about 64 MB of comparisons every candidate is masked (the
	// safe side) instead of searched.
	if len(cand)*total > 64<<20 {
		for _, i := range cand {
			rows[i].InValue = true
		}
		return
	}
	for _, i := range cand {
		for _, v := range vals {
			if v.row != i && rows[i].Key != "" && strings.Contains(v.v, rows[i].Key) {
				rows[i].InValue = true
				break
			}
		}
	}
}

// InValueKeys returns the names Build marked InValue (fix and split mask them
// in their key lists too).
func (r Report) InValueKeys() map[string]bool {
	m := map[string]bool{}
	for _, k := range r.Keys {
		if k.InValue {
			m[k.Key] = true
		}
	}
	return m
}

// keyReading ranks a command run first: it is the most important fact about a
// key, and a refused file still may have run one.
func keyReading(r readout, v *reader.Var, exec bool) Reading {
	if exec {
		return Reading{Status: Exec}
	}
	if !r.ok {
		return Reading{Status: Refused}
	}
	if r.unknown { // the model lost track: a later line may set or change any key
		return Reading{Status: Unknown}
	}
	if v == nil {
		return Reading{Status: NotSet}
	}
	if r.envRef && v.Kind != reader.Unknown { // an abstention stays visible
		return Reading{Status: Env}
	}
	switch v.Kind {
	case reader.Value:
		return Reading{Status: Value, Val: v.Val}
	case reader.NoValue:
		return Reading{Status: NoValue}
	case reader.Env:
		return Reading{Status: Env}
	}
	return Reading{Status: Unknown}
}

// group puts readers with identical readings together, groups in order of
// their first reader. Readings compare by the value bytes, never by fingerprint.
func group(key string, names []string, rs []Reading) Row {
	row := Row{Key: key}
	var at [8]int
	gi := at[:0] // the group of each reader; a scan beats a map per row
	for _, r := range rs {
		g := 0
		for g < len(row.Groups) && row.Groups[g].Reading != r {
			g++
		}
		if g == len(row.Groups) {
			row.Groups = append(row.Groups, Group{Reading: r})
		}
		gi = append(gi, g)
	}
	// One backing array for every group's Readers: a million rows made
	// millions of small appends.
	all, n := make([]string, len(rs)), 0
	for g := range row.Groups {
		from := n
		for i, gr := range gi {
			if gr == g {
				all[n] = names[i]
				n++
			}
		}
		row.Groups[g].Readers = all[from:n:n]
	}
	known := 0
	for _, g := range row.Groups {
		if g.Status != Unknown {
			known++
		}
	}
	switch {
	case known > 1:
		row.Verdict = Differ
	case known == len(row.Groups):
		row.Verdict = Match
	default:
		row.Verdict = Undecided
	}
	return row
}

// readout is reader.Run's Outcome before its map and sort: every commit in
// order (a later one of a key wins), nothing for a refused file.
type readout struct {
	ok, exec, envRef, unknown bool
	commits                   []reader.Var
}

// readAll folds m's events over src exactly as reader.Run does
// (TestReadAllIsRun holds it to that), but leaves deduplication and sorting to
// Build, which does them once for all readers: on a file of a million keys the
// per-reader map and sort were most of the time of check.
func readAll(m reader.Machine, src []byte) readout {
	var (
		r       readout
		curKey  string
		curVal  []byte
		inAssgn bool
		stopped bool
	)
	apply := func(evs []reader.Event) bool {
		for _, e := range evs {
			if stopped {
				return true
			}
			switch e.Op {
			case reader.OpBegin:
				curKey, curVal, inAssgn = e.Key, curVal[:0], true
			case reader.OpByte:
				if inAssgn {
					curVal = append(curVal, e.B)
				}
			case reader.OpBytes:
				if inAssgn {
					curVal = append(curVal, e.Key...)
				}
			case reader.OpCommit:
				if inAssgn {
					v := reader.Var{Key: curKey, Kind: e.Kind}
					if e.Kind == reader.Value {
						v.Val = string(curVal)
					}
					r.commits = append(r.commits, v)
				}
				inAssgn = false
			case reader.OpDrop:
				inAssgn = false
			case reader.OpExec:
				r.exec = true
			case reader.OpStop:
				stopped = true
			case reader.OpReject:
				return false
			case reader.OpEnvRefuse:
				r.envRef = true
			case reader.OpUnknown:
				r.unknown = true
			}
		}
		return true
	}
	st := m.Start()
	var buf []reader.Event
	if bm, ok := m.(reader.Batcher); ok {
		const chunk = 64 << 10 // as reader.Run: a small event buffer, an early stop on refusal
		for len(src) > 0 {
			n := min(chunk, len(src))
			st, buf = bm.StepAll(st, src[:n], buf[:0])
			src = src[n:]
			if !apply(buf) {
				return readout{exec: r.exec, unknown: r.unknown}
			}
		}
	} else {
		for _, b := range src {
			st, buf = m.Step(st, b, buf[:0])
			if !apply(buf) {
				return readout{exec: r.exec, unknown: r.unknown}
			}
		}
	}
	if !apply(m.End(st, buf[:0])) {
		return readout{exec: r.exec, unknown: r.unknown}
	}
	r.ok = true
	return r
}

// execKeys replays m over src and returns the keys a command run belongs to:
// the assignment open at OpExec, and every key begun in the same Step batch
// (bash emits a command line's OpExec right after flushing its assignments).
// It folds events as reader.run does (Stop and Reject end the reading) but
// keeps no values or trace, so memory stays flat on large files.
func execKeys(m reader.Machine, src []byte) map[string]bool {
	got := map[string]bool{}
	cur, open := "", false
	var batch []string
	fold := func(evs []reader.Event) bool {
		batch = batch[:0]
		for _, e := range evs {
			switch e.Op {
			case reader.OpBegin:
				cur, open = e.Key, true
				batch = append(batch, e.Key)
			case reader.OpCommit, reader.OpDrop:
				open = false
			case reader.OpExec:
				if open {
					got[cur] = true
				}
				for _, k := range batch {
					got[k] = true
				}
			case reader.OpStop, reader.OpReject:
				return false
			}
		}
		return true
	}
	st := m.Start()
	var buf []reader.Event
	for _, b := range src {
		st, buf = m.Step(st, b, buf[:0])
		if !fold(buf) {
			return got
		}
	}
	fold(m.End(st, buf[:0]))
	return got
}
