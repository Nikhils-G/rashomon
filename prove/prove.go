// Package prove is the prover: it searches for the shortest spelling s such
// that every given reader reads the file "KEY=" + s + "\n" + the sentinel line
// as exactly KEY=value and the sentinel, or shows that no spelling exists. The
// sentinel line is corpus.Sentinel (Z=end), or Z0=end when KEY is Z (Sentinel).
//
// The search is breadth-first over tuples of reader situations ("slots"): one
// machine state per reader plus what that reader has done with the key so far.
// From every tuple all 256 next bytes are tried. It mirrors no upstream code; the
// upstream behaviour lives in the models (reader.Machine) it drives.
//
// Fragment. A tuple dies as soon as any reader leaves the clean path:
//   - it emits a value byte that is not the next byte of the value. So a reading
//     that begins an assignment of the key, emits a wrong byte and later drops
//     that assignment is outside the fragment, although reader.Run would forget it;
//   - it commits the key with another value or kind. So a spelling that assigns
//     the key and then assigns it again is outside the fragment, and with it
//     every spelling that assigns the key and then references it
//     ("aaaa\nK=${K}${K}" reads back as "aaaaaaaa" in python-dotenv and bash):
//     the shortest spelling within the fragment can be longer than such a one;
//   - it commits any other key, or emits Exec, Stop, Reject or EnvRefuse.
//
// So IMPOSSIBLE means: no spelling exists in which every reader reads cleanly in
// this sense, and SAT's "shortest" means shortest within the fragment. An Unknown
// from a model (an Unknown commit, or OpUnknown, the model losing track of the
// whole file) also kills the tuple, but is recorded: the answer can then be SAT
// or UNDECIDED, never IMPOSSIBLE. IMPOSSIBLE also trusts each model's Canon
// (reader.Bounded) and CanonKeys (reader.KeyBounded, which may merge a key
// that can no longer become the key or the sentinel's with others of its
// class); TestCanonDifferential and TestCanonKeysDifferential check them
// exhaustively on short spellings. A SAT spelling is read back with
// reader.Run before it is reported.
//
// Line and file limits. A model may forget a length counter in Canon only for
// a limit it declares (reader.LineLimited: systemd, whose real reading of an
// assignment over 131,071 bytes or a file of 64 MiB or more depends on the
// stack limit of the process). IMPOSSIBLE covers only spellings whose lines and
// file stay within those limits: a longer line elsewhere in a spelling (another
// key that the real program drops) is outside the fragment. When the key and
// value themselves cannot fit (len(key)+1+len(value) over MaxLine, or the
// smallest witness file over MaxFile), every spelling is Unknown for that
// model, so Search, Solve and Certificate answer UNDECIDED (Stop LineLimit)
// before any search, and certcheck rejects.
package prove

import (
	"fmt"
	"strings"
	"time"

	"github.com/Nikhils-G/rashomon/corpus"
	"github.com/Nikhils-G/rashomon/reader"
)

// Status is the answer of a search.
type Status uint8

const (
	Undecided  Status = iota // a limit was hit, or a model answered Unknown
	SAT                      // Result.Spelling works for every reader
	Impossible               // the reachable set was exhausted: no spelling in the fragment
)

func (s Status) String() string { return [...]string{"undecided", "sat", "impossible"}[s] }

// Stop says which limit ended a search early; Result.Reason says it in words.
type Stop uint8

const (
	NoStop            Stop = iota // the search ran to its end, or stopped on bad input
	StateLimit                    // Limits.MaxStates tuples were kept
	TimeLimit                     // Limits.Deadline passed
	LengthBound                   // no spelling shorter than the bound of Solve's shortness check
	AlphabetExhausted             // a restricted alphabet was searched to its end
	ModelUnknown                  // a model answered Unknown, so the answer is not Impossible
	LineLimit                     // the key and value cannot fit a reader's declared limit (reader.LineLimited)
)

// Limits bound a search. Zero fields take the defaults.
type Limits struct {
	MaxStates int // tuples kept, root included; default 2,000,000
	MaxValue  int // value bytes; default 64 KiB
	// Alphabet, when not nil, is the only bytes a spelling may use (see
	// Restricted). An exhausted restricted search is Undecided, never Impossible:
	// a spelling might need a byte outside it.
	Alphabet []byte
	// ShortStates, when positive, limits only Solve's check for a spelling
	// shorter than a quick witness (default shortStates). The browser page sets
	// it low: wasm is slow, and an unfinished check is reported honestly as
	// "maybe not the shortest".
	ShortStates int
	// Deadline, when not zero, stops the search with Undecided ("time limit
	// reached") once it has passed. It is checked every 64 tuples.
	Deadline time.Time
	// maxLen, when positive, limits the search to spellings shorter than maxLen
	// bytes (Solve's shortness check). One that runs out of them is Undecided.
	maxLen int
	// noAlone skips Solve's one-reader check: MinimalConflicts has decided
	// every single reader already, so it could never fire there.
	noAlone bool
}

const (
	DefaultMaxStates = 2_000_000
	DefaultMaxValue  = 64 << 10
	// MaxReaders is the size of a tuple; the seven readers fit.
	MaxReaders = 8
)

// Result is the answer of Search.
type Result struct {
	Status   Status
	Spelling []byte   // SAT: the line is key + "=" + Spelling; Search finds the shortest, ties by byte order
	Shortest bool     // SAT: no shorter spelling exists within the fragment (package comment), over all 256 bytes (Alphabet is then nil)
	Reason   string   // Undecided: why; SAT and not Shortest: why it may not be the shortest
	Stop     Stop     // the limit behind Reason, for code to branch on; NoStop when none
	Unknown  []string // names of the readers that answered Unknown on a tuple that might have lived, in input order
	Alphabet []byte   // the bytes tried, sorted; nil means all 256. A SAT spelling is then shortest at most over these
	Tree     Tree     // the explored tuples, for certificates
}

// Tree is the explored part of the product automaton, kept so that a later
// certificate can be emitted and checked without trusting the search.
//
// Node 0 is the tuple after the prefix key + "="; node i > 0 was first reached
// from node Parent[i] by the byte Byte[i] (Parent[0] = -1). Nodes are numbered
// in breadth-first order with children in byte order, so Spelling(i) is the
// shortest, then smallest, spelling that reaches node i, and node indexes are
// non-decreasing in spelling length. No two nodes hold equal tuples. The tree is
// empty when the prefix itself kills a reader.
//
// When the Status is Impossible: every node was expanded on all 256 bytes, every
// successor is either dead (in the sense of the package comment) or equal to a
// node of the tree, no node accepts, and no reader answered Unknown. A checker
// rebuilds each node's tuple by replaying Spelling(i) through the models and
// checks exactly these facts.
type Tree struct {
	Parent []int32
	Byte   []byte
}

// Spelling returns the bytes that lead from node 0 to node i.
func (t Tree) Spelling(i int) []byte {
	n := 0
	for j := i; j > 0; j = int(t.Parent[j]) {
		n++
	}
	out := make([]byte, n)
	for j := i; j > 0; j = int(t.Parent[j]) {
		n--
		out[n] = t.Byte[j]
	}
	return out
}

// The sentinel line every case file ends with; the tail of an accepting tuple
// must commit exactly this assignment.
var sentKey, sentVal, _ = strings.Cut(strings.TrimSuffix(corpus.Sentinel, "\n"), "=")

// Sentinel is the assignment that ends the witness file of key: the one in
// corpus.Sentinel, or, when key is its key, the same with "0" appended to the
// key, so that a user key never collides with it. certcheck derives it alike.
func Sentinel(key string) reader.Var {
	k := sentKey
	if key == sentKey {
		k += "0"
	}
	return reader.Var{Key: k, Kind: reader.Value, Val: sentVal}
}

// tailOf is what follows the spelling: "\n" + the sentinel line of key.
func tailOf(key string) string {
	s := Sentinel(key)
	return "\n" + s.Key + "=" + s.Val + "\n"
}

// pos says which assignment a reader is inside.
type pos uint8

const (
	outside pos = iota // no assignment open: the driver ignores bytes and commits
	inKey              // an assignment of the key: bytes must spell the value
	inOther            // an assignment of another key: a commit kills, a drop is harmless
	inSent             // tail only: the sentinel assignment, bytes must spell sentVal
)

// slot is one reader's situation. It is comparable because reader states are.
type slot struct {
	st       reader.State
	at       pos
	n        int  // bytes of the current target matched so far
	done     bool // the key was committed as exactly the value (later commits may replace it)
	sentDone bool // tail only: the sentinel was committed as exactly sentVal
}

type verdict uint8

const (
	live verdict = iota
	dead
	unknown
)

// lane is one reader of the search: its machine and its interned slots.
type lane struct {
	m       reader.Machine
	bounded reader.Bounded    // nil when the machine has no buffers to cap
	keyed   reader.KeyBounded // nil when the machine has no CanonKeys; used in place of bounded
	keys    []string          // the keys the search tells apart: key and the sentinel's key
	key     string
	val     string
	sent    string // the sentinel's key
	tail    string // tailOf(key)
	ids     map[slot]int32
	slots   []slot
	buf     []reader.Event
	unknown bool
}

func (l *lane) id(s slot) int32 {
	if i, ok := l.ids[s]; ok {
		return i
	}
	i := int32(len(l.slots))
	l.slots = append(l.slots, s)
	l.ids[s] = i
	return i
}

// feed steps one byte and folds its events. Outside the tail it also canonicalises.
func (l *lane) feed(s slot, b byte, tail bool) (slot, verdict) {
	s.st, l.buf = l.m.Step(s.st, b, l.buf[:0])
	s, v := l.fold(s, l.buf, tail)
	if v != live || tail || l.bounded == nil && l.keyed == nil {
		return s, v
	}
	room := len(l.val)
	if s.at == inKey {
		room -= s.n
	}
	// A buffer might also be emitted as the sentinel's value in the tail; a
	// larger room only loosens the cap, so this is always safe.
	room = max(room, len(sentVal))
	if l.keyed != nil {
		s.st = l.keyed.CanonKeys(s.st, room, l.keys)
	} else {
		s.st = l.bounded.Canon(s.st, room)
	}
	return s, live
}

// fold applies events the way reader.Run does, killing the slot when the reading
// leaves the fragment.
func (l *lane) fold(s slot, evs []reader.Event, tail bool) (slot, verdict) {
	for _, e := range evs {
		switch e.Op {
		case reader.OpBegin:
			s.at, s.n = inOther, 0
			if e.Key == l.key {
				s.at = inKey
			} else if tail && e.Key == l.sent {
				s.at = inSent
			}
		case reader.OpByte:
			if s.at == inKey || s.at == inSent {
				t := l.target(s.at)
				if s.n == len(t) || t[s.n] != e.B {
					return s, dead
				}
				s.n++
			}
		case reader.OpBytes: // exactly a run of OpByte
			if s.at == inKey || s.at == inSent {
				t := l.target(s.at)
				if len(e.Key) > len(t)-s.n || t[s.n:s.n+len(e.Key)] != e.Key {
					return s, dead
				}
				s.n += len(e.Key)
			}
		case reader.OpCommit:
			switch {
			case s.at == outside: // reader.Run ignores a commit with no assignment open
			case e.Kind == reader.Unknown:
				return s, unknown
			case s.at == inOther || e.Kind != reader.Value || s.n != len(l.target(s.at)):
				return s, dead
			case s.at == inKey:
				s.done = true
			default:
				s.sentDone = true
			}
			s.at, s.n = outside, 0
		case reader.OpDrop:
			s.at, s.n = outside, 0
		case reader.OpExec, reader.OpReject, reader.OpStop, reader.OpEnvRefuse:
			// Stop kills too: before the sentinel is read it means Z is never set.
			// EnvRefuse makes every key Env (reader.Run), so the key is never a Value.
			return s, dead
		case reader.OpUnknown:
			// The model lost track of the whole file: like an Unknown commit.
			return s, unknown
		}
	}
	return s, live
}

func (l *lane) target(at pos) string {
	if at == inKey {
		return l.val
	}
	return sentVal
}

func newLane(m reader.Machine, key string, value []byte) *lane {
	sent := Sentinel(key).Key
	l := &lane{m: m, key: key, val: string(value), sent: sent, tail: tailOf(key), keys: []string{key, sent}, ids: map[slot]int32{}}
	l.bounded, _ = m.(reader.Bounded)
	l.keyed, _ = m.(reader.KeyBounded)
	return l
}

// accepts feeds l.tail and End to a copy of the slot.
func (l *lane) accepts(s slot) verdict {
	v := live
	for _, b := range []byte(l.tail) {
		if s, v = l.feed(s, b, true); v != live {
			return v
		}
	}
	if s, v = l.fold(s, l.m.End(s.st, l.buf[:0]), true); v != live {
		return v
	}
	if s.done && s.sentDone {
		return live
	}
	return dead
}

type tuple [MaxReaders]int32

// Search answers: is there a spelling of value that all readers read as exactly
// key=value? See the package comment for the fragment and Tree for the data kept.
func Search(key string, value []byte, readers []reader.Machine, lim Limits) Result {
	if lim.MaxStates <= 0 {
		lim.MaxStates = DefaultMaxStates
	}
	if lim.MaxValue <= 0 {
		lim.MaxValue = DefaultMaxValue
	}
	switch {
	case len(readers) == 0:
		return Result{Reason: "no readers"}
	case len(readers) > MaxReaders:
		return Result{Reason: fmt.Sprintf("more than %d readers", MaxReaders)}
	case len(value) > lim.MaxValue:
		return Result{Reason: fmt.Sprintf("value longer than %d bytes", lim.MaxValue)}
	}
	if r, ok := tooLong(key, value, readers); ok {
		return r
	}

	lanes := make([]*lane, len(readers))
	var root tuple
	rootDead := false
	for i, m := range readers {
		l := newLane(m, key, value)
		lanes[i] = l
		s, v := slot{st: m.Start()}, live
		for _, b := range []byte(key + "=") {
			if s, v = l.feed(s, b, false); v != live {
				break
			}
		}
		// Every lane is still built, so each one's Unknown is recorded.
		l.unknown = v == unknown
		rootDead = rootDead || v != live
		if v == live {
			root[i] = l.id(s)
		}
	}
	if rootDead {
		return finish(lanes, Result{Status: Impossible})
	}

	res := Result{Tree: Tree{Parent: []int32{-1}, Byte: []byte{0}}}
	alpha := make([]byte, 256)
	for b := range alpha {
		alpha[b] = byte(b)
	}
	if lim.Alphabet != nil {
		var in [256]bool
		for _, b := range lim.Alphabet {
			in[b] = true
		}
		alpha = alpha[:0]
		for b, ok := range in {
			if ok {
				alpha = append(alpha, byte(b))
			}
		}
		res.Alphabet = alpha
	}
	if acceptsAll(lanes, root) {
		return finish(lanes, found(key, value, []byte{}, readers, res))
	}
	tuples := []tuple{root}
	seen := map[tuple]int32{root: 0}
	depth := []int32{0} // spelling length of each tuple
	next := make([]slot, len(lanes))
	for q := 0; q < len(tuples); q++ {
		if lim.maxLen > 0 && int(depth[q])+1 >= lim.maxLen {
			break // breadth-first: every later tuple is at least as deep
		}
		if q&63 == 0 && !lim.Deadline.IsZero() && time.Now().After(lim.Deadline) {
			res.Reason, res.Stop = "time limit reached", TimeLimit
			return finish(lanes, res)
		}
		cur := tuples[q]
	bytes:
		for _, b := range alpha {
			unk := false
			for i, l := range lanes {
				s, v := l.feed(l.slots[cur[i]], b, false)
				if v == dead {
					continue bytes // an Unknown elsewhere cannot matter here
				}
				unk = unk || v == unknown
				next[i] = s
			}
			if unk {
				markUnknown(lanes, cur, b)
				continue
			}
			var child tuple
			for i, l := range lanes {
				child[i] = l.id(next[i])
			}
			if _, ok := seen[child]; ok {
				continue
			}
			if len(tuples) >= lim.MaxStates {
				res.Reason, res.Stop = fmt.Sprintf("state limit %d reached", lim.MaxStates), StateLimit
				return finish(lanes, res)
			}
			seen[child] = int32(len(tuples))
			tuples = append(tuples, child)
			depth = append(depth, depth[q]+1)
			res.Tree.Parent = append(res.Tree.Parent, int32(q))
			res.Tree.Byte = append(res.Tree.Byte, b)
			if acceptsAll(lanes, child) {
				return finish(lanes, found(key, value, res.Tree.Spelling(len(tuples)-1), readers, res))
			}
		}
	}
	if lim.maxLen > 0 {
		res.Reason, res.Stop = fmt.Sprintf("no spelling shorter than %d bytes", lim.maxLen), LengthBound
		return finish(lanes, res)
	}
	if res.Alphabet != nil {
		res.Reason, res.Stop = fmt.Sprintf("no spelling found over the %d-byte alphabet %q", len(alpha), alpha), AlphabetExhausted
		return finish(lanes, res)
	}
	res.Status = Impossible
	return finish(lanes, res)
}

// tooLong is the UNDECIDED answer when key and value cannot fit a limit one of
// readers declares (package comment, reader.LineLimited). The assignment read
// is exactly key=value; the file is at least key "=", the shortest spelling
// (the lower bound in quick's comment) and tailOf(key).
func tooLong(key string, value []byte, readers []reader.Machine) (Result, bool) {
	line := len(key) + 1 + len(value)
	file := len(key) + 1 + max(len(value)-2*strings.Count(string(value), "\uFFFD"), 0) + len(tailOf(key))
	for _, m := range readers {
		ll, ok := m.(reader.LineLimited)
		if !ok {
			continue
		}
		r := Result{Stop: LineLimit, Unknown: []string{m.Name()}}
		switch {
		case line > ll.MaxLine():
			r.Reason = fmt.Sprintf("%s reads an assignment longer than %d bytes depending on the process (its stack limit), and this key and value are %d bytes", m.Name(), ll.MaxLine(), line)
		case file > ll.MaxFile():
			r.Reason = fmt.Sprintf("%s reads a file longer than %d bytes depending on the process, and every file for this key and value is at least %d bytes", m.Name(), ll.MaxFile(), file)
		default:
			continue
		}
		return r, true
	}
	return Result{}, false
}

// found makes res the SAT answer s, after reading s back with reader.Run.
// Only an over-approximating Canon (reader.KeyBounded: a line past a model's
// length limit) could make that fail; such a spelling is never reported.
func found(key string, value, s []byte, readers []reader.Machine, res Result) Result {
	if !ReadsBack(key, value, s, readers) {
		res.Stop, res.Reason = ModelUnknown, fmt.Sprintf("the spelling %q found does not read back", s)
		return res
	}
	res.Status, res.Spelling = SAT, s
	return res
}

// markUnknown re-steps byte b and records which lanes answered Unknown.
func markUnknown(lanes []*lane, cur tuple, b byte) {
	for i, l := range lanes {
		if _, v := l.feed(l.slots[cur[i]], b, false); v == unknown {
			l.unknown = true
		}
	}
}

// acceptsAll reports whether every lane accepts. A tuple where every lane
// accepts or answers Unknown might accept, so those Unknowns are recorded.
func acceptsAll(lanes []*lane, t tuple) bool {
	unk := false
	vs := make([]verdict, len(lanes))
	for i, l := range lanes {
		vs[i] = l.accepts(l.slots[t[i]])
		if vs[i] == dead {
			return false
		}
		unk = unk || vs[i] == unknown
	}
	for i, v := range vs {
		if v == unknown {
			lanes[i].unknown = true
		}
	}
	return !unk
}

// onFinish, when set (tests only), sees the lanes of every finished search.
var onFinish func([]*lane)

// finish fills Unknown and turns an Impossible with Unknowns into Undecided.
func finish(lanes []*lane, res Result) Result {
	if onFinish != nil {
		onFinish(lanes)
	}
	res.Shortest = res.Status == SAT && res.Alphabet == nil
	for _, l := range lanes {
		if l.unknown {
			res.Unknown = append(res.Unknown, l.m.Name())
		}
	}
	if res.Status == Impossible && len(res.Unknown) > 0 {
		res.Status, res.Stop = Undecided, ModelUnknown
		res.Reason = "a model answered unknown: " + strings.Join(res.Unknown, ", ")
	}
	return res
}

// Conflicts is the answer of MinimalConflicts. Sets are index lists into the
// readers given, in increasing order; lists are ordered by size, then by bitmask.
type Conflicts struct {
	// Minimal holds every reader set that is Impossible while no proper subset
	// is. When Undecided is not empty this is exact only up to those sets: a set
	// here that contains an undecided one may not be minimal.
	Minimal [][]int
	// Proofs[i] is the Impossible search of Minimal[i], for its certificate.
	Proofs []Result
	// Undecided holds the sets whose search was Undecided.
	Undecided [][]int
	// Stops[i] is the limit that stopped the search of Undecided[i].
	Stops []Stop
}

// MinimalConflicts searches reader subsets smallest first and lists the minimal
// Impossible ones. Supersets of a known conflict are skipped: adding a reader
// can only kill more tuples, so they are Impossible too and not minimal. A
// subset that reads back a spelling already known to work for some readers
// (one of Candidates, or any SAT found so far) is SAT
// without a search; otherwise it is decided by Solve.
func MinimalConflicts(key string, value []byte, readers []reader.Machine, lim Limits) Conflicts {
	var c Conflicts
	n := len(readers)
	if n > MaxReaders {
		all := make([]int, n)
		for i := range all {
			all[i] = i
		}
		c.Undecided, c.Stops = [][]int{all}, []Stop{NoStop}
		return c
	}
	pool := Candidates(value)
	lim.noAlone = true
	var known []int
	for size := 1; size <= n; size++ {
	masks:
		for mask := 1; mask < 1<<n; mask++ {
			var idx []int
			var ms []reader.Machine
			for i := 0; i < n; i++ {
				if mask&(1<<i) != 0 {
					idx = append(idx, i)
					ms = append(ms, readers[i])
				}
			}
			if len(idx) != size {
				continue
			}
			for _, k := range known {
				if mask&k == k {
					continue masks
				}
			}
			for _, s := range pool {
				if ReadsBack(key, value, s, ms) {
					continue masks
				}
			}
			switch r := Solve(key, value, ms, lim); r.Status {
			case SAT:
				pool = append(pool, r.Spelling)
			case Impossible:
				known = append(known, mask)
				c.Minimal = append(c.Minimal, idx)
				c.Proofs = append(c.Proofs, r)
			case Undecided:
				c.Undecided = append(c.Undecided, idx)
				c.Stops = append(c.Stops, r.Stop)
			}
		}
	}
	return c
}
