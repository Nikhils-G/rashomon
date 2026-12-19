// Package reader defines how Rashomon models a program that reads .env files.
//
// Each of the seven models is an explicit state machine over bytes. The same
// machine reads whole files (check, fix read-back, replay against the real
// programs) and drives the prover, which searches for one spelling that a set
// of readers all read as the same value. Models and the real programs both
// produce an Outcome, so the two can be compared exactly.
package reader

import (
	"slices"
	"strings"
)

// Kind says what a reader did with one key.
type Kind uint8

const (
	// Value: the key is set to exactly Var.Val, whatever the environment holds.
	Value Kind = iota
	// NoValue: the key is present but has no value (python-dotenv reads a bare KEY as None).
	NoValue
	// Env: the value, or whether the key is set at all, depends on the environment.
	Env
	// Unknown: models only. The input uses a construct outside the model's fragment,
	// so the model refuses to guess. Real-program records never contain Unknown.
	Unknown
)

// Letter is the one-letter code used in records: v, n, e or u.
func (k Kind) Letter() byte { return "vneu"[k] }

// KindFromLetter is the inverse of Letter.
func KindFromLetter(c byte) (Kind, bool) {
	switch c {
	case 'v':
		return Value, true
	case 'n':
		return NoValue, true
	case 'e':
		return Env, true
	case 'u':
		return Unknown, true
	}
	return 0, false
}

func (k Kind) String() string {
	return [...]string{"value", "no-value", "env", "unknown"}[k]
}

// Var is the final effect of a file on one key.
type Var struct {
	Key  string // exact key bytes
	Kind Kind
	Val  string // exact value bytes; empty unless Kind == Value
}

// Outcome is the canonical effect of reading one file.
type Outcome struct {
	OK   bool  // false: the reader refused the whole file and set nothing
	Exec bool  // reading the file ran, or tried to run, a command (bash)
	Vars []Var // one entry per key, sorted by key bytes
	// Unknown (models only): the model could not follow the file to its end,
	// so the file's whole effect (Exec, later keys) is unknown. Such a reading
	// is an abstention. Real-program records never set it.
	Unknown bool
}

// Equal reports whether two outcomes are identical, byte for byte.
func (o Outcome) Equal(p Outcome) bool {
	if o.OK != p.OK || o.Exec != p.Exec || o.Unknown != p.Unknown || len(o.Vars) != len(p.Vars) {
		return false
	}
	for i := range o.Vars {
		if o.Vars[i] != p.Vars[i] {
			return false
		}
	}
	return true
}

// SortVars puts vars in canonical order (by key bytes). strings.Compare orders
// by bytes like bytes.Compare, without copying each key on every comparison.
func SortVars(vs []Var) {
	slices.SortFunc(vs, func(a, b Var) int { return strings.Compare(a.Key, b.Key) })
}

// Op is the kind of an Event a machine emits.
type Op uint8

const (
	OpBegin  Op = iota // start an assignment to Event.Key; the value starts empty
	OpByte             // append Event.B to the current value
	OpCommit           // finish the current assignment with Event.Kind
	OpDrop             // abandon the current assignment (the reader skips this line)
	OpExec             // the reader ran or tried to run a command
	OpStop             // later input has no effect (bash stops sourcing at a syntax error)
	OpReject           // the reader refuses the whole file: Outcome.OK = false
	OpWarn             // the reader reported a problem and went on (documents the upstream warning; Run ignores it, so it is never compared)
	// OpEnvRefuse: the reader refuses the whole file in some environments but
	// not in others (compose and bash ${C:?msg} with C unset). The file's effect
	// then depends on the environment, so every key becomes Env (PROTOCOL merge rule).
	OpEnvRefuse
	// OpUnknown: the model cannot follow the file from here on (bash after a
	// pipe, a redirection or a construct outside its fragment), so it does not
	// know whether a command runs or which later keys are set. Run sets
	// Outcome.Unknown; such a reading is an abstention, never a match.
	OpUnknown
	// OpBytes appends every byte of Event.Key to the current value, in order.
	// It means exactly the run of OpByte events with the same rule, in one
	// event, so a model that releases a long held value (an unterminated
	// quote, a blank run) does not need one event per byte.
	OpBytes
)

// RuleID names one rule of one reader, for example "bash/squote". See Rule.
type RuleID string

// Event is one step of a reading. Every event carries the rule that produced it
// (see Rule); the model tests use Trace to check which rule decided each byte.
type Event struct {
	Op   Op
	Key  string // OpBegin: the key
	B    byte   // OpByte: the value byte
	Kind Kind   // OpCommit: how the assignment ended
	Rule RuleID
}

// State is one reader's state between two input bytes. It MUST be a comparable
// value (a struct of plain fields: no slices, maps or pointers; keep buffers as
// strings), because the prover uses states as map keys.
type State any

// Machine is a reader model.
//
// Duplicate keys: the driver lets a later Commit replace an earlier one (last
// wins). A reader where the first assignment wins must emit OpDrop for later ones.
type Machine interface {
	// Name is one of Names.
	Name() string
	// Start returns the state before the first byte.
	Start() State
	// Step consumes one byte, appends any events to out and returns them.
	Step(s State, b byte, out []Event) (State, []Event)
	// End is called once at end of input; it appends any final events.
	End(s State, out []Event) []Event
}

// Bounded is implemented by machines whose states hold a buffer that may later
// be emitted or dropped, such as trailing whitespace a reader trims at the end
// of a value. The prover calls Canon(s, room) when at most room more value bytes
// can still be emitted: a machine must then cap such buffers at room+1 bytes, so
// the set of reachable states stays finite. (A buffer longer than room can only
// be dropped, never emitted, so its exact length no longer matters.)
//
// A Canon (or CanonKeys) may forget a length counter that the exact model
// turns into Unknown past a limit only when the model declares that limit
// through LineLimited; forgetting a counter whose limit can only refuse is an
// over-approximation (see KeyBounded) and needs no declaration.
type Bounded interface {
	Canon(s State, room int) State
}

// LineLimited is implemented by a model whose real program reads past a limit
// in a way that depends on the process (systemd: the stack limit), so the
// exact model answers Unknown there, while its Canon forgets the counters. The
// prover and certcheck answer UNDECIDED, without searching, for a key and value
// whose own assignment or smallest witness file does not fit: there every
// spelling is Unknown, and a search with the counters forgotten would not see
// it. So an IMPOSSIBLE covers only spellings whose lines and file stay within
// these limits.
type LineLimited interface {
	// MaxLine is the longest assignment, key "=" value as read, the model reads exactly.
	MaxLine() int
	// MaxFile is the longest file, in bytes, the model reads exactly.
	MaxFile() int
}

// KeyBounded is an optional extension of Bounded. The prover and certcheck
// call CanonKeys(s, room, keys) in place of Canon when a machine has it; keys
// are the only assignment keys the search tells apart (the key searched for
// and the sentinel's key), every other key is just "another key". CanonKeys
// does what Canon does and may also replace a pending key buffer whose bytes
// can no longer grow into any of keys by a fixed stand-in of the same class
// for the model (for example "a valid name" or "not a valid name"), and drop a
// counter of that line's length. The contract is an over-approximation: every
// continuation the exact state reads cleanly, the canonical state reads
// cleanly too, with the same events up to the identity of keys outside keys.
// So an exhausted search still proves IMPOSSIBLE. A canonical state may accept
// a spelling with a line longer than a model's line limit that the exact
// state refuses; every caller that reports a SAT spelling reads it back with
// Run, limits included. prove TestCanonDifferential checks CanonKeys against
// no canonicalisation on every short spelling.
type KeyBounded interface {
	CanonKeys(s State, room int, keys []string) State
}

// StandIn is the stand-in CanonKeys uses for a pending key k: n underscores,
// n one more than the longest of keys, so neither it nor any continuation of
// it is one of keys. ok is false when k is a prefix of one of keys, and so
// must be kept.
func StandIn(k string, keys []string) (stand string, ok bool) {
	n := 0
	for _, key := range keys {
		if strings.HasPrefix(key, k) {
			return "", false
		}
		n = max(n, len(key))
	}
	return strings.Repeat("_", n+1), true
}

// Batcher is an optional fast path for Run. StepAll steps through a whole
// chunk of bytes without boxing the state on every byte. It MUST produce
// exactly the events that calling Step on each byte in turn would produce
// (models test this with a differential test). The prover never uses it.
type Batcher interface {
	StepAll(s State, src []byte, out []Event) (State, []Event)
}

// Rule documents one rule of one reader. The registry is documentation of the
// models, checked by their tests (the rules their events name must be registered);
// no command prints it.
type Rule struct {
	ID     RuleID
	Text   string // one plain sentence
	Source string // permalink to the upstream source line, at the pinned version
}

var (
	rules    = map[RuleID]Rule{}
	machines = map[string]Machine{}
)

// Names lists the seven readers, in the order used in records and in output.
var Names = []string{"python-dotenv", "npm-dotenv", "node-env-file", "compose", "docker-run", "bash", "systemd"}

// Register adds a model. Each model file calls it from init.
func Register(m Machine) { machines[m.Name()] = m }

// Get returns the model with this name.
func Get(name string) (Machine, bool) { m, ok := machines[name]; return m, ok }

// All returns the registered models in Names order.
func All() []Machine {
	var out []Machine
	for _, n := range Names {
		if m, ok := machines[n]; ok {
			out = append(out, m)
		}
	}
	return out
}

// AddRules registers rule documentation. Each model's rules.go (models/<reader>/rules.go)
// calls it from init.
func AddRules(rs ...Rule) {
	for _, r := range rs {
		rules[r.ID] = r
	}
}

// RuleFor returns the documentation of a rule.
func RuleFor(id RuleID) (Rule, bool) { r, ok := rules[id]; return r, ok }
