// Package report builds the check table: for every key of a file, the selected
// readers grouped by identical reading, plus one row for the file as a whole.
// It writes the table as text or JSON (text.go, json.go). Values are hidden
// behind a per-run HMAC fingerprint unless the caller asks to show them.
//
// It mirrors no upstream code: it only folds reader.Outcome values produced by
// the models (reader.Run) into groups.
package report

import (
	"sort"

	"github.com/Nikhils-G/rashomon/reader"
)

// Status is what one reader did with one key, or with the whole file.
type Status uint8

const (
	Value   Status = iota // the key is set to exactly Reading.Val
	NoValue               // present without a value (python-dotenv's bare KEY)
	Env                   // value or presence depends on the environment
	Exec                  // reading this key's line runs a command (bash)
	Refused               // the reader refused the whole file
	Unknown               // the model abstains: outside its fragment
	NotSet                // the reader does not set this key
	Read                  // file row only: the reader reads the file
)

// words are the plain-text names; codes the stable JSON names.
var (
	words = [...]string{"value", "no value", "depends on the environment", "runs a command", "refused", "unknown", "not set", "reads it"}
	codes = [...]string{"value", "no-value", "env", "exec", "refused", "unknown", "not-set", "read"}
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

// Row is the grouped readings of one key (or of the file, where Key is empty).
type Row struct {
	Key     string
	Verdict Verdict
	Groups  []Group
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

// Build runs every machine over src and groups the readings.
func Build(src []byte, ms []reader.Machine) Report {
	rep := Report{Readers: make([]string, len(ms)), Keys: []Row{}}
	outs := make([]reader.Outcome, len(ms))
	vars := make([]map[string]reader.Var, len(ms))
	execs := make([]map[string]bool, len(ms))
	keys := map[string]bool{}
	for i, m := range ms {
		rep.Readers[i] = m.Name()
		outs[i] = reader.Run(m, src)
		vars[i] = make(map[string]reader.Var, len(outs[i].Vars))
		for _, v := range outs[i].Vars {
			vars[i][v.Key] = v
			keys[v.Key] = true
		}
		if outs[i].Exec {
			execs[i] = execKeys(m, src)
			for k := range execs[i] {
				keys[k] = true
			}
		}
	}

	file := make([]Reading, len(ms))
	for i, o := range outs {
		switch {
		case o.Exec:
			file[i] = Reading{Status: Exec}
		case !o.OK:
			file[i] = Reading{Status: Refused}
		default:
			file[i] = Reading{Status: Read}
		}
	}
	rep.File = group("", rep.Readers, file)

	sorted := make([]string, 0, len(keys))
	for k := range keys {
		sorted = append(sorted, k)
	}
	sort.Strings(sorted) // byte order, as reader.SortVars
	per := make([]Reading, len(ms))
	for _, k := range sorted {
		for i, o := range outs {
			per[i] = keyReading(o, vars[i], execs[i], k)
		}
		rep.Keys = append(rep.Keys, group(k, rep.Readers, per))
	}
	return rep
}

// keyReading ranks a command run first: it is the most important fact about a
// key, and a refused file still may have run one.
func keyReading(o reader.Outcome, vars map[string]reader.Var, execs map[string]bool, key string) Reading {
	if execs[key] {
		return Reading{Status: Exec}
	}
	if !o.OK {
		return Reading{Status: Refused}
	}
	v, ok := vars[key]
	if !ok {
		return Reading{Status: NotSet}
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
	idx := map[Reading]int{}
	for i, r := range rs {
		g, ok := idx[r]
		if !ok {
			g = len(row.Groups)
			idx[r] = g
			row.Groups = append(row.Groups, Group{Reading: r})
		}
		row.Groups[g].Readers = append(row.Groups[g].Readers, names[i])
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
