// Tests of the checker's own fold (apply), steps (step, next, acceptsAny),
// limits and format, on scripted readers whose events are fixed by hand, so
// they do not lean on build, which uses the same step function as Check.
package certcheck

import (
	"fmt"
	"strings"
	"testing"

	"github.com/Nikhils-G/rashomon/reader"
)

// script is a test-only reader: each byte emits the events its table lists
// (an Exec, which kills, for a byte not listed), and End emits end.
type script struct {
	on  map[byte][]reader.Event
	end []reader.Event
}

func (script) Name() string        { return "test-script" }
func (script) Start() reader.State { return 0 }
func (m script) Step(s reader.State, b byte, out []reader.Event) (reader.State, []reader.Event) {
	if evs, ok := m.on[b]; ok {
		return s, append(out, evs...)
	}
	return s, append(out, reader.Event{Op: reader.OpExec})
}
func (m script) End(s reader.State, out []reader.Event) []reader.Event { return append(out, m.end...) }

var (
	cmt  = reader.Event{Op: reader.OpCommit, Kind: reader.Value}
	drop = reader.Event{Op: reader.OpDrop}
)

func beg(k string) reader.Event { return reader.Event{Op: reader.OpBegin, Key: k} }
func byt(b byte) reader.Event   { return reader.Event{Op: reader.OpByte, B: b} }
func run(s string) reader.Event { return reader.Event{Op: reader.OpBytes, Key: s} }

// useScript registers m so that Check finds it, with the digest "test".
func useScript(t *testing.T, m script) Reader {
	reader.Register(m)
	digests[m.Name()] = "test"
	t.Cleanup(func() { delete(digests, m.Name()) })
	return Reader{Name: m.Name(), Digest: "test"}
}

// TestApplyFragment: a slot stays alive only on the clean path of the package
// comment: the value's bytes in order (OpByte or OpBytes), the key committed as
// exactly the value, other keys begun and dropped, the sentinel only in the tail.
func TestApplyFragment(t *testing.T) {
	for _, c := range []struct {
		name, val   string
		tail        bool
		evs         []reader.Event
		want        verdict
		keyOK, sent bool
	}{
		{"the value byte by byte", "ab", false, []reader.Event{beg("K"), byt('a'), byt('b'), cmt}, alive, true, false},
		{"the value as a run", "ab", false, []reader.Event{beg("K"), byt('a'), run("b"), cmt}, alive, true, false},
		{"a wrong byte", "ab", false, []reader.Event{beg("K"), byt('a'), byt('x')}, dead, false, false},
		{"a byte past the value", "ab", false, []reader.Event{beg("K"), byt('a'), byt('b'), byt('c')}, dead, false, false},
		{"a run past the value", "ab", false, []reader.Event{beg("K"), byt('a'), run("bc")}, dead, false, false},
		{"a wrong run", "ab", false, []reader.Event{beg("K"), run("ax")}, dead, false, false},
		{"a short value", "ab", false, []reader.Event{beg("K"), byt('a'), cmt}, dead, false, false},
		{"another kind", "ab", false, []reader.Event{beg("K"), run("ab"), {Op: reader.OpCommit, Kind: reader.NoValue}}, dead, false, false},
		{"another key dropped", "ab", false, []reader.Event{beg("J"), run("zz"), byt('z'), drop}, alive, false, false},
		{"another key committed", "", false, []reader.Event{beg("J"), cmt}, dead, false, false},
		{"the sentinel outside the tail", "ab", false, []reader.Event{beg("Z"), run("end"), cmt}, dead, false, false},
		{"the sentinel in the tail", "ab", true, []reader.Event{beg("Z"), run("end"), cmt}, alive, false, true},
	} {
		s, v := newLane(nil, "K", c.val).apply(slot{}, c.evs, c.tail)
		if v != c.want || s.keyOK != c.keyOK || s.sentinel != c.sent {
			t.Errorf("%s: %v keyOK %v sentinel %v, want %v %v %v", c.name, v, s.keyOK, s.sentinel, c.want, c.keyOK, c.sent)
		}
	}
	// next steps outside the tail, where the sentinel's key is another key.
	l := newLane(script{on: map[byte][]reader.Event{'z': {beg("Z"), run("end"), cmt}}}, "K", "v")
	if _, v := next([]*lane{l}, tuple{}, 'z'); v != dead {
		t.Errorf("next: committing the sentinel's key before the tail is %v, want dead", v)
	}
}

type withCanon struct {
	script
	rooms *[]int
}

func (m withCanon) Canon(s reader.State, room int) reader.State {
	*m.rooms = append(*m.rooms, room)
	return s
}

type withKeys struct {
	script
	rooms *[]int
}

func (m withKeys) CanonKeys(s reader.State, room int, keys []string) reader.State {
	*m.rooms = append(*m.rooms, room)
	return s
}

// TestStepCanonRoom: a live step outside the tail, the prefix KEY= included,
// canonicalises with room = the value bytes still to come, at least
// len(sentVal), through Canon or CanonKeys; a dead step and the tail never do.
func TestStepCanonRoom(t *testing.T) {
	sc := script{on: map[byte][]reader.Event{'K': nil, '=': {beg("K")}, 'a': {byt('a')}, '\n': {cmt}}}
	var rooms []int
	for _, m := range []reader.Machine{withCanon{sc, &rooms}, withKeys{sc, &rooms}} {
		rooms = nil
		l := newLane(m, "K", "aaaaa")
		start, _ := startTuple([]*lane{l}, "K")
		s := start[0]
		for _, b := range []byte("aaax") { // x runs a command: dead
			s, _ = l.step(s, b, false)
		}
		l.step(slot{at: atKey, n: 5}, '\n', true)
		if want := []int{5, 5, 4, 3, 3}; fmt.Sprint(rooms) != fmt.Sprint(want) {
			t.Errorf("%T: rooms %v, want %v", m, rooms, want)
		}
	}
}

// TestAcceptsAny: a tuple accepts only if after the tail and End every reader
// committed both the key and the sentinel exactly; End's events are tail too.
func TestAcceptsAny(t *testing.T) {
	clean := map[byte][]reader.Event{'\n': {cmt}, 'Z': {beg("Z")}, '=': nil, 'e': {byt('e')}, 'n': {byt('n')}, 'd': {byt('d')}}
	quiet := map[byte][]reader.Event{'\n': nil, 'Z': nil, '=': nil, 'e': nil, 'n': nil, 'd': nil}
	noSent := map[byte][]reader.Event{'\n': {cmt}, 'Z': nil, '=': nil, 'e': nil, 'n': nil, 'd': nil}
	spelled := slot{at: atKey, n: 1} // the value v read, not yet committed
	for _, c := range []struct {
		name  string
		on    map[byte][]reader.Event
		end   []reader.Event
		start slot
		want  verdict
	}{
		{"both committed", clean, nil, spelled, alive},
		{"the key not committed", clean, nil, slot{}, dead},
		{"the sentinel not committed", noSent, nil, spelled, dead},
		{"End runs a command", clean, []reader.Event{{Op: reader.OpExec}}, spelled, dead},
		{"End commits the sentinel", noSent, []reader.Event{beg("Z"), run("end"), cmt}, spelled, alive},
		{"nothing read", quiet, nil, spelled, dead},
	} {
		l := newLane(script{c.on, c.end}, "K", "v")
		if v := acceptsAny([]*lane{l}, tuple{c.start}); v != c.want {
			t.Errorf("%s: %v, want %v", c.name, v, c.want)
		}
	}
}

// TestScriptedCertificates: Check on a scripted reader without Canon. The
// prefix begins nothing, v assigns K=v, d begins another key and drops it,
// any other byte runs a command. So the start and "v" are a closed set: a
// commit or a drop leads back to a slot equal to one already listed.
func TestScriptedCertificates(t *testing.T) {
	sc := script{on: map[byte][]reader.Event{'K': nil, '=': nil, 'd': {beg("J"), drop}, 'v': {beg("K"), byt('v'), cmt}}}
	c := Cert{Version: Version, Key: []byte("K"), Readers: []Reader{useScript(t, sc)}, Parent: []int32{-1, 0}, Byte: []byte{0, 'v'}}
	bind(&c, "v")
	if err := Check(c, []byte("v")); err != nil {
		t.Errorf("honest scripted certificate: %v", err)
	}
	// For the value NUL the only live successor of the start is on byte 0x00.
	delete(sc.on, 'v')
	sc.on[0] = []reader.Event{beg("K"), byt(0), cmt}
	useScript(t, sc)
	c.Parent, c.Byte = c.Parent[:1], c.Byte[:1]
	bind(&c, "\x00")
	if err := Check(c, []byte("\x00")); err == nil || !strings.Contains(err.Error(), "byte 0x00") {
		t.Errorf("got %v, want the live successor on byte 0x00", err)
	}
}

// TestFormatVersion2: a certificate of format version 2, the one rashomon
// prove --cert writes, with the shortest salt allowed (16 bytes), verifies; a
// salt one byte shorter fails.
func TestFormatVersion2(t *testing.T) {
	salt := []byte("0123456789abcdef")
	c := Cert{Version: 2, Key: []byte("A B"), Salt: salt, ValueMAC: ValueMAC(salt, []byte("v")), // docker-run refuses the prefix
		Readers: []Reader{{Name: "docker-run", Digest: digests["docker-run"]}}}
	if err := Check(c, []byte("v")); err != nil {
		t.Errorf("version 2, key %q: %v", c.Key, err)
	}
	c.Salt = salt[:15]
	c.ValueMAC = ValueMAC(c.Salt, []byte("v"))
	if err := Check(c, []byte("v")); err == nil {
		t.Error("a 15-byte salt: accepted")
	}
}

// TestReaderCount: a certificate lists 1 to 8 readers, the prover's tuple width.
func TestReaderCount(t *testing.T) {
	c := Cert{Version: Version, Key: []byte("A B")} // docker-run refuses the prefix
	bind(&c, "v")
	for len(c.Readers) < 8 {
		c.Readers = append(c.Readers, Reader{Name: "docker-run", Digest: digests["docker-run"]})
	}
	if err := Check(c, []byte("v")); err != nil {
		t.Errorf("8 readers: %v", err)
	}
	c.Readers = append(c.Readers, c.Readers[0])
	if err := Check(c, []byte("v")); err == nil {
		t.Error("9 readers: accepted")
	}
}

// TestFitsBoundary: an assignment of exactly systemd's MaxLine (131,071 bytes)
// fits and one byte more does not; an empty value's smallest witness file is
// KEY= and the tail.
func TestFitsBoundary(t *testing.T) {
	sd, _ := reader.Get("systemd")
	key := strings.Repeat("K", 131071-len("=123456"))
	if err := fits(sd, key, []byte("123456")); err != nil {
		t.Errorf("at the line limit: %v", err)
	}
	if err := fits(sd, key, []byte("1234567")); err == nil {
		t.Error("one byte over the line limit: fits")
	}
	if err := fits(fileLimited{sd, len("KEY=\nZ=end\n")}, "KEY", nil); err != nil {
		t.Errorf("empty value at the file limit: %v", err)
	}
}
