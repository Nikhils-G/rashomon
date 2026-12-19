// Package fix rewrites a .env file so that every selected reader reads every
// key with the value one truth reader reads. Only values that must
// change are rewritten, with a spelling from package prove; every other byte
// (comments, order, blank lines, line endings) is kept. With Split the readers
// get the fewest files (package split). Every file is read back by the models
// before the caller may write it. It mirrors no upstream code.
package fix

import (
	"bytes"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/Nikhils-G/rashomon/prove"
	"github.com/Nikhils-G/rashomon/reader"
	"github.com/Nikhils-G/rashomon/report"
	"github.com/Nikhils-G/rashomon/split"
)

// Status is what fix did with one key in one file.
type Status uint8

const (
	Kept       Status = iota // the line already gives every reader of the file the value
	Rewritten                // the value was respelled; the models read it back
	Omitted                  // no reader of the file can hold the value: the key is left out
	Impossible               // the readers of the file have no common spelling
	Undecided                // the line is left untouched: the prover or the locator could not decide
	NoIntent                 // the truth reader's reading is not a plain value: left untouched
)

func (s Status) String() string {
	return [...]string{"KEPT", "REWRITTEN", "OMITTED", "IMPOSSIBLE", "UNDECIDED", "NO_INTENT"}[s]
}

// Options say whose reading is the intent and which readers the files are for.
type Options struct {
	Truth   reader.Machine
	Readers []reader.Machine // in reader.Names order
	Split   bool
	Limits  prove.Limits
	// KeyName names a key in File.Problems (nil: report.KeyText). The CLI
	// passes check's rule, which masks a name that may be bytes of a secret.
	KeyName func(string) string
}

// Key is the outcome for one key in one file.
type Key struct {
	Key       string
	Status    Status
	Reason    string     // plain words, never value bytes
	Value     []byte     // the intended value; nil for NoIntent
	Entry     []byte     // Rewritten, Omitted: the new bytes of the entry (a moved comment included)
	Old       []byte     // Rewritten, Omitted: the input bytes Entry replaces
	Conflicts [][]string // Impossible: the minimal conflicting reader sets in this file
	Stop      prove.Stop // Undecided: the prover limit that left it undecided, if any
}

// File is one output file.
type File struct {
	Readers  []reader.Machine
	Suffix   string // "" for the first file; "." + reader names joined by "+" for the others
	Bytes    []byte
	Keys     []Key    // sorted by key bytes
	Problems []string // model read-back failures; empty means every reader reads every key as intended
}

// Result is the answer of Fix.
type Result struct {
	Files  []File
	Facts  split.Facts
	Layout split.Layout // Split only
}

// ErrRefused: the truth reader refuses the whole file, so there is no intent.
var ErrRefused = errors.New("refuses the whole file")

// entry is where one key's assignment sits in the file.
type entry struct {
	start, end int    // from the start of its line to before its line ending
	eol        string // the line ending after end: "\n", "\r\n" or "" at EOF
	prefix     int    // bytes of "[blanks][export ]KEY[blanks]=" at start
	comment    int    // offset in the value of an inline comment the truth reader ignores, or -1
	tail       int    // offset of the blanks before that comment
	why        string // not located: why; nothing else is set
}

// keyName is Options.KeyName, or report.KeyText.
func (fx *fixer) keyName(k string) string {
	if fx.o.KeyName != nil {
		return fx.o.KeyName(k)
	}
	return report.KeyText(k)
}

type fixer struct {
	src   []byte
	o     Options
	ents  map[string]entry
	keys  map[string]bool // every key the truth reader sets
	exec  bool            // the truth reader itself runs a command
	facts map[string]split.Key
	read  map[string]map[string]reader.Var // per reader name: its reading of the input, by key
}

// Fix plans the files. It never writes; see WriteFiles.
func Fix(src []byte, o Options) (Result, error) {
	if o.Truth == nil || len(o.Readers) == 0 {
		return Result{}, errors.New("no truth reader or no readers")
	}
	out := reader.Run(o.Truth, src)
	if !out.OK {
		return Result{}, fmt.Errorf("%s %w", o.Truth.Name(), ErrRefused)
	}
	fx := &fixer{src: src, o: o, ents: locate(src, o.Truth), keys: map[string]bool{}, exec: out.Exec, facts: map[string]split.Key{}, read: map[string]map[string]reader.Var{}}
	for _, m := range o.Readers {
		vars := map[string]reader.Var{}
		if ro := reader.Run(m, src); ro.OK && !ro.Exec && !ro.Unknown {
			for _, v := range ro.Vars {
				vars[v.Key] = v
			}
		}
		fx.read[m.Name()] = vars
	}
	rep := report.Build(src, []reader.Machine{o.Truth})
	var wants []split.Want
	for _, row := range rep.Keys {
		fx.keys[row.Key] = true
		e, ok := fx.ents[row.Key]
		if rd := row.Groups[0].Reading; rd.Status == report.Value && ok && e.why == "" {
			fx.findComment(row.Key, []byte(rd.Val))
			wants = append(wants, split.Want{Key: row.Key, Value: []byte(rd.Val)})
		}
	}
	res := Result{Facts: split.Analyze(wants, o.Readers, o.Limits)}
	for _, k := range res.Facts.Keys {
		fx.facts[k.Key] = k
	}
	groups := []uint32{1<<len(o.Readers) - 1}
	built := map[uint32]File{}
	build := func(g uint32) File {
		if f, ok := built[g]; ok {
			return f
		}
		f := fx.file(rep, g)
		built[g] = f
		return f
	}
	if o.Split {
		// A reader whose own file fails too (a line no spelling touches) cannot
		// be helped by sharing: once found, every group holding it fails at
		// once instead of building a file for each of them.
		hopeless := map[int][]string{}
		res.Layout = split.MinimumFits(res.Facts, func(g uint32) []string {
			for i := range o.Readers {
				if p := hopeless[i]; p != nil && g&(1<<i) != 0 {
					return p
				}
			}
			probs := build(g).Problems
			for i := range o.Readers {
				if len(probs) > 0 && g&(1<<i) != 0 {
					if p := build(1 << i).Problems; len(p) > 0 {
						hopeless[i] = p
					}
				}
			}
			return probs
		})
		groups = truthFirst(res.Layout.Groups, o)
	}
	for i, g := range groups {
		f := build(g)
		if i > 0 {
			f.Suffix = "." + strings.Join(names(f.Readers), "+")
		}
		res.Files = append(res.Files, f)
	}
	return res, nil
}

// truthFirst puts the group holding the truth reader (if selected) first.
func truthFirst(gs []uint32, o Options) []uint32 {
	for i, m := range o.Readers {
		if m.Name() != o.Truth.Name() {
			continue
		}
		for j, g := range gs {
			if g&(1<<i) != 0 {
				out := append([]uint32{g}, gs[:j]...)
				return append(out, gs[j+1:]...)
			}
		}
	}
	return gs
}

type edit struct {
	start, end int
	repl       []byte
}

// file builds the file for the readers in group g and reads it back. When
// that fails, it builds again checking every line in the input's context, and
// keeps that file only if it reads back.
func (fx *fixer) file(rep report.Report, g uint32) File {
	f := fx.build(rep, g, false)
	if len(f.Problems) > 0 {
		if again := fx.build(rep, g, true); len(again.Problems) == 0 {
			return again
		}
	}
	return f
}

func (fx *fixer) build(rep report.Report, g uint32, inContext bool) File {
	var f File
	for i, m := range fx.o.Readers {
		if g&(1<<i) != 0 {
			f.Readers = append(f.Readers, m)
		}
	}
	// Keys are independent (fx is only read here): decide them side by side.
	if len(rep.Keys) > 0 {
		f.Keys = make([]Key, len(rep.Keys))
	}
	eds := make([]*edit, len(rep.Keys))
	split.Each(len(rep.Keys), func(i int) { f.Keys[i], eds[i] = fx.key(rep.Keys[i], g, f.Readers, inContext) })
	var edits []edit
	for _, ed := range eds {
		if ed != nil {
			edits = append(edits, *ed)
		}
	}
	sort.Slice(edits, func(i, j int) bool { return edits[i].start < edits[j].start })
	var b bytes.Buffer
	at := 0
	for _, e := range edits {
		b.Write(fx.src[at:e.start])
		b.Write(e.repl)
		at = e.end
	}
	b.Write(fx.src[at:])
	f.Bytes = b.Bytes()
	f.Problems = fx.readBack(f)
	return f
}

// key decides one key for the readers ms (group mask g) and returns its edit.
// With inContext, a kept or rewritten line must also read back inside the
// input (only that line changed), and every candidate spelling is tried: a
// quote a line leaves open can reach a later line, which the sentinel of
// readsAlone does not show (npm dotenv: A='x then B=y' reads A as "x\nB=y").
func (fx *fixer) key(row report.Row, g uint32, ms []reader.Machine, inContext bool) (Key, *edit) {
	rd := row.Groups[0].Reading
	k := Key{Key: row.Key}
	if rd.Status != report.Value {
		k.Status, k.Reason = NoIntent, fx.o.Truth.Name()+" reads it as "+rd.Status.String()
		return k, nil
	}
	k.Value = []byte(rd.Val)
	e := fx.ents[row.Key]
	if e.why != "" {
		// Not located, so not rewritten; but when every reader of this file
		// already reads the input as intended (a duplicate every reader
		// resolves alike, say), the line is kept, and readBack checks it.
		if fx.readsInInput(k.Key, k.Value, ms) {
			k.Status = Kept
			return k, nil
		}
		k.Status, k.Reason = Undecided, "cannot find its line: "+e.why
		if e.why == whyShares && len(k.Value) == 0 && fx.o.Truth.Name() == "npm-dotenv" {
			k.Reason = "cannot rewrite its line alone: npm dotenv reads an empty value on into the next line " +
				"(had that line started with a quote, the quoted text would be this key's value), so the two lines go together"
		}
		return k, nil
	}
	old := fx.src[e.start:e.end]
	alone := func(c []byte) bool { return readsAlone(c, e.eol, k.Key, k.Value, ms) }
	fits := func(c []byte) bool { return alone(c) && (!inContext || fx.readsInPlace(e, c, k.Key, k.Value, ms)) }
	if fits(old) {
		k.Status = Kept
		return k, nil
	}
	fk := fx.facts[row.Key]
	value := fx.src[e.start+e.prefix : e.end]
	if fk.Omitted(g) {
		k.Status, k.Reason = Omitted, "no reader of this file can hold the value (a one-reader proof each, certificate checked)"
		if e.comment >= 0 {
			k.Entry = append(append(k.Entry, value[e.comment:]...), e.eol...)
		}
		k.Old = fx.src[e.start : e.end+len(e.eol)]
		return k, &edit{e.start, e.end + len(e.eol), k.Entry}
	}
	switch fk.Status(g) {
	case prove.Impossible:
		k.Status, k.Reason = Impossible, "no spelling works for every reader of this file"
		for _, s := range fk.C.Minimal {
			var sm uint32
			for _, i := range s {
				sm |= 1 << i
			}
			if g&sm == sm {
				var set []string
				for _, i := range s {
					set = append(set, fx.o.Readers[i].Name())
				}
				k.Conflicts = append(k.Conflicts, set)
			}
		}
		return k, nil
	case prove.Undecided:
		stop, err := fk.Why(g)
		k.Status, k.Stop, k.Reason = Undecided, stop, "the prover reached its limits for these readers"
		switch {
		case err != nil:
			k.Reason = "internal error: certificate check failed: " + report.Escape(err.Error())
		case stop == prove.TimeLimit:
			k.Reason = timeReason
		}
		return k, nil
	}
	s, stop, ok := spell(k.Key, k.Value, ms, fx.o.Limits)
	if !ok {
		k.Status, k.Stop, k.Reason = Undecided, stop, "no spelling found within the limits"
		if stop == prove.TimeLimit {
			k.Reason = timeReason
		}
		return k, nil
	}
	nl := e.eol
	if nl == "" {
		nl = "\n"
	}
	spells := [][]byte{s}
	if inContext {
		for _, c := range prove.Candidates(k.Value) {
			if !bytes.Equal(c, s) && prove.ReadsBack(k.Key, k.Value, c, ms) {
				spells = append(spells, c)
			}
		}
	}
	var cands [][]byte
	for _, s := range spells {
		for _, p := range uniq(fx.src[e.start:e.start+e.prefix], []byte(k.Key+"=")) {
			line := append(append([]byte{}, p...), s...)
			if e.comment < 0 {
				cands = append(cands, line)
				continue
			}
			inline := append(append([]byte{}, line...), value[e.tail:]...)
			moved := append(append(append([]byte{}, value[e.comment:]...), nl...), line...)
			cands = append(cands, inline, moved)
		}
	}
	for _, c := range cands {
		if fits(c) {
			k.Status, k.Entry, k.Old = Rewritten, c, old
			return k, &edit{e.start, e.end, c}
		}
	}
	if inContext { // no line reads back in place: as without context; the whole file decides
		if alone(old) {
			k.Status = Kept
			return k, nil
		}
		for _, c := range cands {
			if alone(c) {
				k.Status, k.Entry, k.Old = Rewritten, c, old
				return k, &edit{e.start, e.end, c}
			}
		}
	}
	k.Status, k.Reason = Undecided, "the spelling does not survive this line's surroundings (line ending or prefix)"
	if e.eol == "\r\n" {
		var cr []string // readers that read the line right with LF, not with CR LF
		for _, m := range ms {
			one := []reader.Machine{m}
			if !readsAlone(cands[0], e.eol, k.Key, k.Value, one) && readsAlone(cands[0], "\n", k.Key, k.Value, one) {
				cr = append(cr, m.Name())
			}
		}
		if len(cr) > 0 {
			k.Reason = "the line ends in CR LF and " + strings.Join(cr, " and ") + " keeps the CR in the value; LF line endings fix it (--lf)"
		}
	}
	return k, nil
}

// readsInPlace: every reader in ms reads the input, with e's bytes replaced by
// c, and sets key to exactly value. shortcut: the other lines are as in the
// input, not as rewritten; the read-back of the whole file still decides.
func (fx *fixer) readsInPlace(e entry, c []byte, key string, value []byte, ms []reader.Machine) bool {
	file := append(append(append([]byte{}, fx.src[:e.start]...), c...), fx.src[e.end:]...)
	for _, m := range ms {
		o := reader.Run(m, file)
		set := false
		for _, v := range o.Vars {
			set = set || (v.Key == key && v.Kind == reader.Value && v.Val == string(value))
		}
		if !o.OK || !set {
			return false
		}
	}
	return true
}

// readsInInput: every reader in ms reads the input file and sets key to exactly value.
func (fx *fixer) readsInInput(key string, value []byte, ms []reader.Machine) bool {
	for _, m := range ms {
		if v, ok := fx.read[m.Name()][key]; !ok || v.Kind != reader.Value || v.Val != string(value) {
			return false
		}
	}
	return true
}

// timeReason is the Reason of a key the deadline (Limits.Deadline) left undecided.
const timeReason = "the time limit was reached before the prover decided these readers"

func uniq(a, b []byte) [][]byte {
	if bytes.Equal(a, b) {
		return [][]byte{a}
	}
	return [][]byte{a, b}
}

// spell finds a spelling every reader reads back: the value bare, or in single
// or double quotes (what people write, and cheap to check), else prove.Solve's
// shortest one. Single quotes come first here, unlike prove.Candidates (which
// follows the search's byte order): of two equally long spellings fix writes
// the one with no escapes or expansions in any reader. Solve alone can take seconds on readers that hold bytes back.
// Not found, it returns the limit that stopped Solve.
func spell(key string, value []byte, ms []reader.Machine, lim prove.Limits) ([]byte, prove.Stop, bool) {
	v := string(value)
	for _, s := range []string{v, "'" + v + "'", `"` + v + `"`} {
		if prove.ReadsBack(key, value, []byte(s), ms) {
			return []byte(s), prove.NoStop, true
		}
	}
	r := prove.Solve(key, value, ms, lim)
	if r.Status == prove.SAT && prove.ReadsBack(key, value, r.Spelling, ms) {
		return r.Spelling, prove.NoStop, true
	}
	return nil, r.Stop, false
}

// readsAlone: every reader reads block + line ending + the sentinel line of
// key as exactly key=value and prove.Sentinel(key).
func readsAlone(block []byte, eol, key string, value []byte, ms []reader.Machine) bool {
	want := reader.Outcome{OK: true, Vars: []reader.Var{{Key: key, Kind: reader.Value, Val: string(value)}, prove.Sentinel(key)}}
	reader.SortVars(want.Vars)
	return readsAs(block, eol, key, want, ms)
}

// readsAs: every reader reads block + line ending + the sentinel line of key as want.
func readsAs(block []byte, eol, key string, want reader.Outcome, ms []reader.Machine) bool {
	if eol == "" {
		eol = "\n"
	}
	s := prove.Sentinel(key)
	file := append(append(append([]byte{}, block...), eol...), s.Key+"="+s.Val+"\n"...)
	for _, m := range ms {
		if !reader.Run(m, file).Equal(want) {
			return false
		}
	}
	return true
}

// readBack runs every reader of f on the whole file: each must accept it, run
// no command (unless the truth reader does too), follow the whole file (no
// Unknown), set no key the truth reader does not, read every kept or rewritten
// key as the intended value, and leave every omitted key unset. Untouched keys
// are not checked, except that none may be Unknown. A problem caused by one
// line (a refusal, a command, a model losing track) names that line.
func (fx *fixer) readBack(f File) []string {
	var probs []string
	for _, m := range f.Readers {
		o := reader.Run(m, f.Bytes)
		if !o.OK {
			probs = append(probs, m.Name()+" refuses the whole file"+lineOf(m, f.Bytes, reader.OpReject))
			continue
		}
		if o.Exec && !fx.exec {
			probs = append(probs, m.Name()+" runs a command"+lineOf(m, f.Bytes, reader.OpExec))
		}
		if o.Unknown {
			probs = append(probs, m.Name()+" cannot follow the file, so the model abstains"+lineOf(m, f.Bytes, reader.OpUnknown))
		}
		got := map[string]reader.Var{}
		for _, v := range o.Vars {
			got[v.Key] = v
			if v.Kind == reader.Unknown {
				probs = append(probs, fmt.Sprintf("%s cannot read %s (the model abstains)", m.Name(), fx.keyName(v.Key)))
			}
			if !fx.keys[v.Key] {
				probs = append(probs, fmt.Sprintf("%s sets %s, which %s does not", m.Name(), fx.keyName(v.Key), fx.o.Truth.Name()))
			}
		}
		for _, k := range f.Keys {
			v, set := got[k.Key]
			switch {
			case (k.Status == Kept || k.Status == Rewritten) && (!set || v.Kind != reader.Value || v.Val != string(k.Value)):
				probs = append(probs, fmt.Sprintf("%s does not read %s as intended", m.Name(), fx.keyName(k.Key)))
			case k.Status == Omitted && set:
				probs = append(probs, fmt.Sprintf("%s still sets the omitted %s", m.Name(), fx.keyName(k.Key)))
			}
		}
	}
	return probs
}

const whyShares = "it shares its lines with another assignment"

// lineKey matches the start of an assignment line; group 1 is the key.
var lineKey = regexp.MustCompile(`^[ \t]*(?:export[ \t]+)?([^ \t=\r\n#]+)[ \t]*=`)

// locate finds every key's entry. The truth reader's events give where its
// one assignment of the key begins and where the value is committed; the line
// must start with a plain "KEY=" (export and blanks allowed). The entry runs to
// the end of the line holding the commit, so a value may span lines. A key
// assigned twice, or sharing its lines with another assignment, is not located.
func locate(src []byte, m reader.Machine) map[string]entry {
	type begin struct {
		key string
		at  int
	}
	var begins []begin
	commit := map[string]int{}
	open, isOpen, stopped := "", false, false
	var evs []reader.Event
	fold := func(at int) {
		for _, e := range evs {
			switch {
			case stopped:
			case e.Op == reader.OpBegin:
				begins = append(begins, begin{e.Key, at})
				open, isOpen = e.Key, true
			case e.Op == reader.OpCommit && isOpen:
				commit[open], isOpen = at, false
			case e.Op == reader.OpDrop:
				isOpen = false
			case e.Op == reader.OpStop:
				stopped = true
			}
		}
	}
	st := m.Start()
	for i, b := range src {
		st, evs = m.Step(st, b, evs[:0])
		fold(i)
	}
	evs = m.End(st, evs[:0])
	fold(len(src))

	// Assignment lines by key: line start and prefix length.
	type line struct{ start, prefix int }
	lines := map[string][]line{}
	for ls := 0; ls < len(src); {
		le := bytes.IndexByte(src[ls:], '\n')
		if le < 0 {
			le = len(src) - ls
		}
		if mt := lineKey.FindSubmatchIndex(src[ls : ls+le]); mt != nil {
			k := string(src[ls+mt[2] : ls+mt[3]])
			lines[k] = append(lines[k], line{ls, mt[1]})
		}
		ls += le + 1
	}

	count := map[string]int{}
	for _, b := range begins {
		count[b.key]++
	}
	bomLine := -1 // the end of the first line, when the file starts with a byte order mark
	if bytes.HasPrefix(src, []byte("\xef\xbb\xbf")) {
		if bomLine = bytes.IndexByte(src, '\n'); bomLine < 0 {
			bomLine = len(src)
		}
	}
	out := map[string]entry{}
	for _, b := range begins {
		if count[b.key] != 1 {
			out[b.key] = entry{why: fmt.Sprintf("%d assignments", count[b.key])}
			continue
		}
		c, ok := commit[b.key]
		var ln line
		found := false
		for _, l := range lines[b.key] {
			if l.start <= b.at {
				ln, found = l, true
			}
		}
		if !ok || !found {
			out[b.key] = entry{why: "no line of the form KEY=... holds it"}
			if b.at <= bomLine {
				out[b.key] = entry{why: "the file starts with a byte order mark (EF BB BF), which some readers read as part of this first key's name; removing those 3 bytes fixes it"}
			}
			continue
		}
		// A commit at EOF after a final newline belongs to the line before it.
		if c == len(src) && c > ln.start && src[c-1] == '\n' {
			c--
		}
		e := entry{start: ln.start, prefix: ln.prefix, comment: -1, end: c}
		for e.end < len(src) && src[e.end] != '\n' {
			e.end++
		}
		hi := len(src) + 1
		if e.end < len(src) {
			e.eol = "\n"
			if e.end > e.start && src[e.end-1] == '\r' {
				e.end--
				e.eol = "\r\n"
			}
			hi = e.end + len(e.eol)
		}
		if c < e.start || e.end < e.start+e.prefix {
			out[b.key] = entry{why: "its value does not follow its KEY="}
			continue
		}
		// begins are in input order: only those from e.start on can fall in [e.start, hi).
		for j := sort.Search(len(begins), func(j int) bool { return begins[j].at >= e.start }); j < len(begins) && begins[j].at < hi; j++ {
			if begins[j] != b {
				e = entry{why: whyShares}
				break
			}
		}
		out[b.key] = e
	}
	unshare(out)
	return out
}

// unshare leaves alone every located entry whose lines overlap another's (a
// reader that commits late). Sorted by start, entry i overlaps an earlier one
// exactly when it starts before the furthest earlier end, and a later one
// exactly when the next entry starts before its own end.
func unshare(out map[string]entry) {
	var located []string
	for k, e := range out {
		if e.why == "" {
			located = append(located, k)
		}
	}
	sort.Slice(located, func(i, j int) bool { return out[located[i]].start < out[located[j]].start })
	stop := func(e entry) int { return e.end + len(e.eol) }
	var shared []string
	far := -1
	for i, k := range located {
		e := out[k]
		if (i > 0 && e.start < far) || (i+1 < len(located) && out[located[i+1]].start < stop(e)) {
			shared = append(shared, k)
		}
		far = max(far, stop(e))
	}
	for _, k := range shared {
		out[k] = entry{why: whyShares}
	}
}

// findComment looks for an inline comment in the key's value: the first '#'
// such that the truth reader reads the line cut before it as the same value
// and the rest of the line, alone, as nothing.
func (fx *fixer) findComment(key string, value []byte) {
	e := fx.ents[key]
	v := fx.src[e.start+e.prefix : e.end]
	ms := []reader.Machine{fx.o.Truth}
	for i := range v {
		if v[i] != '#' || bytes.IndexByte(v[i:], '\n') >= 0 {
			continue
		}
		if readsAlone(fx.src[e.start:e.start+e.prefix+i], e.eol, key, value, ms) &&
			readsAs(v[i:], e.eol, key, reader.Outcome{OK: true, Vars: []reader.Var{prove.Sentinel(key)}}, ms) {
			e.comment, e.tail = i, i
			for e.tail > 0 && (v[e.tail-1] == ' ' || v[e.tail-1] == '\t') {
				e.tail--
			}
			fx.ents[key] = e
			return
		}
	}
}

// lineOf names the line where m first emits op on src, as " (line N)", or ""
// if it never does. An event at the end of input belongs to the last line.
func lineOf(m reader.Machine, src []byte, op reader.Op) string {
	var evs []reader.Event
	st := m.Start()
	for i := 0; i <= len(src); i++ {
		if i < len(src) {
			st, evs = m.Step(st, src[i], evs[:0])
		} else {
			evs = m.End(st, evs[:0])
		}
		for _, e := range evs {
			if e.Op == op {
				at := i
				if at == len(src) && at > 0 && src[at-1] == '\n' {
					at--
				}
				return fmt.Sprintf(" (line %d)", bytes.Count(src[:at], []byte("\n"))+1)
			}
		}
	}
	return ""
}

func names(ms []reader.Machine) []string {
	out := []string{}
	for _, m := range ms {
		out = append(out, m.Name())
	}
	return out
}
