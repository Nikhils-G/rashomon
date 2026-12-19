// Tests of the search's fold, Canon room, limits, tree and Unknown bookkeeping
// on scripted readers whose events are fixed by hand, where the test machines
// of testmachines_test.go do not reach.
package prove

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Nikhils-G/rashomon/reader"
)

// script is a test-only reader: each byte emits the events its table lists
// (an Exec, which kills, for a byte not listed); End emits nothing.
type script map[byte][]reader.Event

func (script) Name() string        { return "script" }
func (script) Start() reader.State { return 0 }
func (m script) Step(s reader.State, b byte, out []reader.Event) (reader.State, []reader.Event) {
	if evs, ok := m[b]; ok {
		return s, append(out, evs...)
	}
	return s, append(out, reader.Event{Op: reader.OpExec})
}
func (script) End(s reader.State, out []reader.Event) []reader.Event { return out }

func begin(k string) reader.Event { return reader.Event{Op: reader.OpBegin, Key: k} }

// TestFoldCommits: a commit lives only as the key with exactly the value.
func TestFoldCommits(t *testing.T) {
	for _, c := range []struct {
		name, val string
		evs       []reader.Event
		want      verdict
	}{
		{"the key as the value", "a", []reader.Event{begin("K"), byteEv('a'), commit(reader.Value)}, live},
		{"the key as another kind", "a", []reader.Event{begin("K"), byteEv('a'), commit(reader.NoValue)}, dead},
		{"another key, for an empty value", "", []reader.Event{begin("J"), commit(reader.Value)}, dead},
	} {
		if _, v := newLane(mRaw, "K", []byte(c.val)).fold(slot{}, c.evs, false); v != c.want {
			t.Errorf("%s: %v, want %v", c.name, v, c.want)
		}
	}
}

type roomRec struct {
	script
	rooms *[]int
}

func (m roomRec) Canon(s reader.State, room int) reader.State {
	*m.rooms = append(*m.rooms, room)
	return s
}

// TestFeedRoom: a live step outside the tail calls Canon with room = the value
// bytes still to come, at least len("end"); a dead step and the tail do not.
func TestFeedRoom(t *testing.T) {
	var rooms []int
	l := newLane(roomRec{script{'K': nil, '=': {begin("K")}, 'a': {byteEv('a')}, '\n': {commit(reader.Value)}}, &rooms}, "K", []byte("aaaaa"))
	s := slot{st: l.m.Start()}
	for _, b := range []byte("K=aaax") { // x runs a command: dead
		s, _ = l.feed(s, b, false)
	}
	l.feed(slot{at: inKey, n: 5}, '\n', true)
	if want := []int{5, 5, 4, 3, 3}; !slices.Equal(rooms, want) {
		t.Errorf("rooms %v, want %v", rooms, want)
	}
}

// TestLimitBoundaries: MaxStates 1 keeps only the root, eight readers (a full
// tuple) are searched, the default value limit is 64 KiB, the alphabet tried
// is reported sorted, and a deadline already passed stops before the root is
// expanded.
func TestLimitBoundaries(t *testing.T) {
	one := []reader.Machine{mRaw}
	if r := Search(testKey, []byte("a"), one, Limits{MaxStates: 1}); r.Stop != StateLimit {
		t.Errorf("MaxStates 1: %v %q", r.Status, r.Reason)
	}
	eight := []reader.Machine{mRaw, mRaw, mRaw, mRaw, mRaw, mRaw, mRaw, mRaw}
	if r := Search(testKey, []byte("a"), eight, Limits{}); r.Status != SAT {
		t.Errorf("eight readers: %v %q", r.Status, r.Reason)
	}
	if r := Search(testKey, make([]byte, 64<<10+1), one, Limits{}); r.Status != Undecided || !strings.Contains(r.Reason, "longer than 65536") {
		t.Errorf("a value of 64 KiB + 1: %v %q", r.Status, r.Reason)
	}
	if r := Search(testKey, []byte("a"), one, Limits{}); r.Status != SAT || !r.Shortest || r.Unknown != nil {
		t.Errorf("plain: %v shortest %v unknown %v", r.Status, r.Shortest, r.Unknown)
	}
	// Found over a restricted alphabet: not claimed shortest over all 256 bytes.
	if r := Search(testKey, []byte("a"), one, Limits{Alphabet: []byte("ba")}); r.Status != SAT || string(r.Alphabet) != "ab" || r.Shortest {
		t.Errorf("alphabet ba: %v, tried %q, shortest %v", r.Status, r.Alphabet, r.Shortest)
	}
	if r := Search(testKey, []byte("a"), one, Limits{Deadline: time.Now().Add(-time.Second)}); r.Stop != TimeLimit {
		t.Errorf("deadline passed: %v %q", r.Status, r.Reason)
	}
}

// TestUnknownOnSentinelKey: an Unknown on a byte that begins the sentinel's
// key, before the tail, is still recorded, so the search ends UNDECIDED, not
// IMPOSSIBLE. The value b cannot be spelled; $ begins Z, emits a byte the
// sentinel's value does not start with, and loses track of the file.
func TestUnknownOnSentinelKey(t *testing.T) {
	sc := script{'K': nil, '=': {begin("K")}, 'a': {byteEv('a')}, '\n': {commit(reader.Value)}, 'Z': {begin("Z")},
		'$': {begin("Z"), byteEv('x'), {Op: reader.OpUnknown}}}
	if r := Search(testKey, []byte("b"), []reader.Machine{sc}, Limits{}); r.Status != Undecided || r.Stop != ModelUnknown {
		t.Errorf("got %v %q", r.Status, r.Reason)
	}
}

// TestUnknownAtAccept: an Unknown that only the tail meets is recorded too.
// Before the tail, Z begins another key and its commit kills; in the tail it
// commits the sentinel and then loses track of the file.
func TestUnknownAtAccept(t *testing.T) {
	sc := script{'K': nil, '=': {begin("K")}, 'a': {byteEv('a')}, '\n': {commit(reader.Value)},
		'Z': {begin("Z"), byteEv('e'), byteEv('n'), byteEv('d'), commit(reader.Value), {Op: reader.OpUnknown}}}
	if r := Search(testKey, []byte("a"), []reader.Machine{sc}, Limits{}); r.Status != Undecided || r.Stop != ModelUnknown || len(r.Unknown) != 1 {
		t.Errorf("got %v %q %v", r.Status, r.Reason, r.Unknown)
	}
}

// TestSolveFallbacks: the escaped spelling of a value with a newline is the
// answer only when it reads back; and in a set of two to eight readers, one
// that alone cannot hold the value answers for the set, and says so.
func TestSolveFallbacks(t *testing.T) {
	if r := Solve(testKey, []byte("a\n$"), []reader.Machine{mUnk}, Limits{}); r.Status == SAT {
		t.Errorf("unk and a\\n$: SAT with %q, which does not read back", r.Spelling)
	}
	v := []byte("a\nb")
	alone := Search(testKey, v, []reader.Machine{mRaw}, Limits{})
	for _, ms := range [][]reader.Machine{{mRaw, mSquote}, {mRaw, mSquote, mSquote, mSquote, mSquote, mSquote, mSquote, mSquote}} {
		if r := Solve(testKey, v, ms, Limits{}); r.Status != Impossible || r.Reason != "raw alone cannot hold the value" {
			t.Errorf("raw and %d squote: %v %q, want impossible because of raw alone", len(ms)-1, r.Status, r.Reason)
		}
	}
	// A spelling people write that reads back needs no search, for eight readers too.
	eight := []reader.Machine{mRaw, mRaw, mRaw, mRaw, mRaw, mRaw, mRaw, mRaw}
	if r := Solve(testKey, []byte("a"), eight, Limits{}); r.Status != SAT || len(r.Tree.Parent) != 0 {
		t.Errorf("eight raw: %v with a tree of %d nodes", r.Status, len(r.Tree.Parent))
	}
	// ShortStates bounds the shortness check when MaxStates is unset (the browser page).
	if r := Solve(testKey, []byte("a#b"), []reader.Machine{mHashcut}, Limits{ShortStates: 1}); r.Status != SAT || r.Shortest {
		t.Errorf("ShortStates 1: %v shortest %v %q", r.Status, r.Shortest, r.Reason)
	}
	// alone keeps to the caller's state limit too.
	if r := Solve(testKey, v, []reader.Machine{mRaw, mSquote}, Limits{MaxStates: 1}); r.Status != Undecided {
		t.Errorf("MaxStates 1: %v %q", r.Status, r.Reason)
	}
	// Its certificate binds the value with a fresh 32-byte salt.
	if c, ok := Certificate(testKey, v, []reader.Machine{mRaw}, alone); !ok || len(c.Salt) != 32 {
		t.Errorf("certificate: %v, a salt of %d bytes", ok, len(c.Salt))
	}
	// An exhaustive IMPOSSIBLE carries no limit and no reason.
	if r := Solve(testKey, []byte("#"), []reader.Machine{mHashcut, mSquote}, Limits{}); r.Status != Impossible || r.Stop != NoStop || r.Reason != "" {
		t.Errorf("hashcut and squote: %v stop %d %q", r.Status, r.Stop, r.Reason)
	}
}

// TestCandidates: the value bare, in double quotes, in single quotes, and in
// double quotes with a backslash before each \ " $ and backtick, the last only
// when it differs from the plain double quotes.
func TestCandidates(t *testing.T) {
	got := Candidates([]byte("a\\\"$`b"))
	want := []string{"a\\\"$`b", "\"a\\\"$`b\"", "'a\\\"$`b'", "\"a\\\\\\\"\\$\\`b\""}
	if len(got) != len(want) {
		t.Fatalf("got %q", got)
	}
	for i := range want {
		if string(got[i]) != want[i] {
			t.Errorf("candidate %d: %q, want %q", i, got[i], want[i])
		}
	}
	if got := Candidates([]byte("ab")); len(got) != 3 {
		t.Errorf("ab: %q, want no escaped copy of the double quotes", got)
	}
}

// TestUndecidedSetOnce: MinimalConflicts lists an undecided reader set once,
// with the stop of its search (a model answered unknown, not a limit).
func TestUndecidedSetOnce(t *testing.T) {
	c := MinimalConflicts(testKey, []byte("$"), []reader.Machine{mUnk}, Limits{})
	if len(c.Minimal) != 0 || len(c.Undecided) != 1 || len(c.Stops) != 1 || c.Stops[0] != ModelUnknown {
		t.Errorf("got %+v", c)
	}
}

// TestDropLeavesNoTrace: no two nodes of the tree hold equal tuples. The
// prefix begins nothing, d begins another key and drops it, v assigns K=v and
// any other byte runs a command, so the root and "v" are the whole tree.
// A prefix that kills a reader is IMPOSSIBLE with an empty tree.
func TestDropLeavesNoTrace(t *testing.T) {
	sc := script{'K': nil, '=': nil, 'd': {begin("J"), {Op: reader.OpDrop}}, 'v': {begin("K"), byteEv('v'), commit(reader.Value)}}
	if r := Search(testKey, []byte("v"), []reader.Machine{sc}, Limits{}); r.Status != Impossible || len(r.Tree.Parent) != 2 {
		t.Errorf("got %v with %d nodes, want impossible with 2", r.Status, len(r.Tree.Parent))
	}
	if r := Search(testKey, []byte("v"), []reader.Machine{mRaw, script{}}, Limits{}); r.Status != Impossible || len(r.Tree.Parent) != 0 {
		t.Errorf("dead prefix: %v with %d nodes", r.Status, len(r.Tree.Parent))
	}
}
