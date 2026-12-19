// Package dockerrun models `docker run --env-file`: docker/cli v29.1.3
// pkg/kvfile parseKeyValueFile, as a byte state machine.
//
// It mirrors
// https://github.com/docker/cli/blob/v29.1.3/pkg/kvfile/kvfile.go#L81-L130
// and the bufio.Scanner/ScanLines behaviour it relies on,
// https://github.com/golang/go/blob/go1.26.6/src/bufio/scan.go#L196-L202 and #L345-L370.
//
// Fragment: every construct is modelled exactly; the model never commits Unknown.
//   - lines end at '\n'; one '\r' right before the end of a line is dropped
//   - a line of 65536 bytes or more (not counting '\n') rejects the file
//   - every line must be valid UTF-8 (utf8.Valid), else the file is rejected
//   - a BOM is stripped only at byte 0 of line 1
//   - leading unicode.IsSpace runes are trimmed; an empty line or a '#' first
//     character is skipped
//   - the key is the text before the first '='; an empty key, or a space or tab
//     in the key, rejects the file; any other byte is a key byte
//   - the value is every byte after the first '=', verbatim
//   - a line without '=' is a lookup: Env when the key is an identifier
//     ([A-Za-z_][A-Za-z0-9_]*, the words the protocol sets in env1), else no effect
//   - duplicates: last wins (the harness and the daemon keep the last entry)
//   - the container runtime refuses the file when the entry it keeps for a
//     name (the last) holds a NUL, in its name or value (runc v1.3.4
//     libcontainer/env.go#L47-L53): a NUL in a key with '=' refuses at once;
//     a NUL value refuses at the end unless a later line of that name has no
//     NUL; a later bare line of that name refuses only where the lookup misses
//     (OpEnvRefuse). A NUL in a comment or a bare name has no effect.
//
// Known protocol gap (not a model choice): "K=v1_K\nK\n" reads the same in env0
// and env1, so the real record says Value v1_K while the model says Env.
package dockerrun

import (
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/Nikhils-G/rashomon/reader"
)

// Name is the canonical reader name.
const Name = "docker-run"

// MaxLine is bufio.MaxScanTokenSize: the scanner fails once a line's bytes
// (without its '\n') fill the 64 KiB buffer.
const MaxLine = 64 * 1024

const (
	phLead    uint8 = iota // trimming leading whitespace
	phKey                  // before the first '='
	phValue                // after the first '='
	phComment              // the line is skipped
	phDead                 // the file was rejected
)

// State is the reader state between two bytes. Fields that do not apply to the
// current phase are always zero, so equal situations give equal states.
type State struct {
	Phase  uint8
	Line1  bool   // no rune of the file read yet: a BOM here is stripped
	N      int    // bytes on this line so far, for the scanner limit
	CR     bool   // a '\r' is pending: dropped if the line ends next, kept otherwise
	Key    text   // key bytes (phKey, phValue)
	Nul    bool   // phValue: the value holds a NUL
	Pend   string // phLead: bytes of a rune not yet complete
	Need   uint8  // UTF-8: continuation bytes still expected
	Lo, Hi byte   // UTF-8: allowed range of the next continuation byte
	// Names whose kept entry so far holds a NUL (see setNul), kept across lines.
	Nuls      text // name + "\x00" + tag + "\n" entries, the latest per name counts; "" when Bad == Bad0 == 0
	Bad, Bad0 int  // names tagged nulAll and nulEnv0
}

// Tags of a name in State.Nuls: its kept entry holds a NUL in every
// environment, only where the lookup misses its later bare line, or none.
const (
	nulAll  byte = 'a'
	nulEnv0 byte = 'e'
	nulNone byte = 'c'
)

// Machine is the docker-run model.
type Machine struct{}

func init() { reader.Register(Machine{}) }

func (Machine) Name() string { return Name }

func (Machine) Start() reader.State { return State{Line1: true} }

func reject(out []reader.Event, rule reader.RuleID) (State, []reader.Event) {
	return State{Phase: phDead}, append(out, reader.Event{Op: reader.OpReject, Rule: rule})
}

func (Machine) Step(st reader.State, b byte, out []reader.Event) (reader.State, []reader.Event) {
	return step(st.(State), b, out)
}

// StepAll implements reader.Batcher: step over src on one unboxed State.
func (Machine) StepAll(st reader.State, src []byte, out []reader.Event) (reader.State, []reader.Event) {
	s := st.(State)
	for _, b := range src {
		s, out = step(s, b, out)
	}
	return s, out
}

func step(s State, b byte, out []reader.Event) (State, []reader.Event) {
	if s.Phase == phDead {
		return s, out
	}
	if b == '\n' {
		return endLine(s, out)
	}
	s.N++
	if s.N >= MaxLine {
		return reject(out, RuleTooLong)
	}
	if !s.utf8Step(b) {
		return reject(out, RuleUTF8)
	}
	switch s.Phase {
	case phLead:
		return lead(s, b, out)
	case phKey:
		if s.CR {
			s.Key = s.Key.add("\r")
			s.CR = false
		}
		switch b {
		case '\r':
			s.CR = true
		case ' ', '\t':
			return reject(out, RuleKeySpace)
		case '=':
			if strings.IndexByte(s.Key.s, 0) >= 0 { // every entry of this name holds the NUL
				return reject(out, RuleNul)
			}
			out = append(out, reader.Event{Op: reader.OpBegin, Key: s.Key.s, Rule: RuleKey})
			s.Phase = phValue
		default:
			s.Key = s.Key.add(string([]byte{b})) // add, not +=: a long key would be copied once per byte
		}
	case phValue:
		if s.CR {
			out = append(out, reader.Event{Op: reader.OpByte, B: '\r', Rule: RuleCR})
			s.CR = false
		}
		s.Nul = s.Nul || b == 0
		if b == '\r' {
			s.CR = true
		} else {
			out = append(out, reader.Event{Op: reader.OpByte, B: b, Rule: RuleRaw})
		}
	}
	return s, out
}

// lead handles a byte before the first non-space rune of a line. A multi-byte
// rune is held in Pend until complete, because U+00A0, U+3000 and friends are
// trimmed while other runes start the key.
func lead(s State, b byte, out []reader.Event) (State, []reader.Event) {
	s.Pend += string([]byte{b})
	if s.Need > 0 {
		return s, out
	}
	r, _ := utf8.DecodeRuneInString(s.Pend)
	bom := s.Line1 && r == '\uFEFF' // only the first rune of the file can be the stripped BOM
	s.Line1 = false
	if bom || unicode.IsSpace(r) {
		s.Pend = ""
		return s, out
	}
	switch r {
	case '#':
		s.Phase, s.Pend = phComment, ""
	case '=':
		return reject(out, RuleNoKey)
	default:
		s.Phase, s.Key, s.Pend = phKey, text{s: s.Pend}, ""
	}
	return s, out
}

// endLine finishes the current line at '\n' or at end of input.
func endLine(s State, out []reader.Event) (State, []reader.Event) {
	if s.Need > 0 {
		return reject(out, RuleUTF8)
	}
	next := State{Nuls: s.Nuls, Bad: s.Bad, Bad0: s.Bad0}
	switch s.Phase {
	case phKey:
		if isIdent(s.Key.s) {
			out = append(out,
				reader.Event{Op: reader.OpBegin, Key: s.Key.s, Rule: RuleBare},
				reader.Event{Op: reader.OpCommit, Kind: reader.Env, Rule: RuleBare})
			if next.Bad > 0 && next.nulTag(s.Key.s) == nulAll {
				next.setNul(s.Key.s, nulEnv0) // env1 sets every identifier: its found value is kept there
			}
		}
	case phValue:
		out = append(out, reader.Event{Op: reader.OpCommit, Kind: reader.Value, Rule: RuleEOL})
		if s.Nul {
			next.setNul(s.Key.s, nulAll)
		} else if next.Bad+next.Bad0 > 0 {
			next.setNul(s.Key.s, nulNone)
		}
	}
	return next, out
}

// nulTag is the tag of name's latest entry in Nuls, nulNone when it has none:
// through an index of tag offsets on the newest view of a spilled Nuls (built
// on first use), else by a scan. Linear time over a whole file.
func (s *State) nulTag(name string) byte {
	if !s.Nuls.tip() {
		tag := nulNone
		for rest := s.Nuls.s; rest != ""; {
			var e string
			e, rest, _ = strings.Cut(rest, "\n")
			if e[:len(e)-2] == name {
				tag = e[len(e)-1]
			}
		}
		return tag
	}
	g := s.Nuls.g
	if g.idx == nil {
		g.idx = map[string]int{}
		for off := 0; off < len(s.Nuls.s); {
			e, _, _ := strings.Cut(s.Nuls.s[off:], "\n")
			g.idx[e[:len(e)-2]] = off + len(e) - 1
			off += len(e) + 1
		}
	}
	if off, ok := g.idx[name]; ok {
		return s.Nuls.s[off]
	}
	return nulNone
}

// setNul gives name the tag and keeps Bad and Bad0 current. Names never hold
// a NUL (one refuses at its '=') or a '\n', so entries split unambiguously.
func (s *State) setNul(name string, tag byte) {
	old := s.nulTag(name)
	if old == tag {
		return
	}
	for _, d := range [2]struct {
		t byte
		n int
	}{{old, -1}, {tag, 1}} {
		switch d.t {
		case nulAll:
			s.Bad += d.n
		case nulEnv0:
			s.Bad0 += d.n
		}
	}
	if s.Bad+s.Bad0 == 0 {
		s.Nuls = text{}
		return
	}
	off, g := len(s.Nuls.s), s.Nuls.g
	s.Nuls = s.Nuls.add(name + "\x00" + string([]byte{tag}) + "\n")
	if s.Nuls.g == g && g != nil && g.idx != nil {
		g.idx[name] = off + len(name) + 1
	}
}

// compactNuls is Nuls as one entry per name that still holds a NUL, sorted:
// equal sets, equal states. It only reads Nuls (no index is built), so Canon
// stays safe on a state shared between goroutines.
func compactNuls(s State) text {
	if s.Nuls.s == "" {
		return text{}
	}
	tags := map[string]byte{}
	for rest := s.Nuls.s; rest != ""; {
		var e string
		e, rest, _ = strings.Cut(rest, "\n")
		tags[e[:len(e)-2]] = e[len(e)-1]
	}
	names := make([]string, 0, len(tags))
	for n, t := range tags {
		if t != nulNone {
			names = append(names, n)
		}
	}
	sort.Strings(names)
	var b strings.Builder
	for _, n := range names {
		b.WriteString(n + "\x00" + string([]byte{tags[n]}) + "\n")
	}
	return text{s: b.String()}
}

func (Machine) End(st reader.State, out []reader.Event) []reader.Event {
	s := st.(State)
	if s.Phase == phDead {
		return out
	}
	s, out = endLine(s, out)
	switch {
	case s.Phase == phDead:
	case s.Bad > 0:
		out = append(out, reader.Event{Op: reader.OpReject, Rule: RuleNul})
	case s.Bad0 > 0:
		out = append(out, reader.Event{Op: reader.OpEnvRefuse, Rule: RuleNul})
	}
	return out
}

// Canon implements reader.Bounded. In a value every further byte of the line is
// emitted, except at most one final '\r'. So when N+room+2 < MaxLine the line
// limit can only be reached after more than room bytes were emitted, a reading
// the prover discards anyway: N no longer matters and is reset to 0.
func (Machine) Canon(st reader.State, room int) reader.State {
	s := st.(State)
	if s.Phase == phValue && s.N+room+2 < MaxLine {
		s.N = 0
	}
	s.Key = s.Key.plain()
	s.Nuls = compactNuls(s)
	return s
}

// CanonKeys implements reader.KeyBounded: Canon, then three collapses.
//
//   - A key that is no prefix of any of keys becomes reader.StandIn, with a
//     '-' in front when it is not an identifier. Such a key only ever begins
//     another key's assignment (whose commit kills the prover's reading) or,
//     at the end of its line, commits Env (an identifier) or nothing (not
//     one); a key byte keeps an identifier one only if it is [A-Za-z0-9_],
//     whatever came before. So only its identifier class matters.
//   - An unfinished rune at a line start (Pend) that is no prefix of a
//     multi-byte space, of the BOM on line 1, or of any of keys becomes a
//     fixed lead byte with the same continuation ranges (Need, Lo, Hi). Every
//     valid end of either is a non-space rune that starts a key of the first
//     kind, so both reach the same state.
//   - N = 0 outside a value. This forgets how close the line is to MaxLine,
//     an over-approximation (see reader.KeyBounded).
func (m Machine) CanonKeys(st reader.State, room int, keys []string) reader.State {
	s := m.Canon(st, room).(State)
	switch s.Phase {
	case phValue:
		return s
	case phKey:
		if stand, ok := reader.StandIn(s.Key.s, keys); ok {
			if !isIdent(s.Key.s) {
				stand = "-" + stand
			}
			s.Key = text{s: stand}
		}
	case phLead:
		if s.Need > 0 && !prefixOfSpace(s.Pend, s.Line1) {
			lead := standLead(s.Need, s.Lo, s.Hi)
			if _, ok := reader.StandIn(lead, keys); ok && !prefixOfSpace(lead, s.Line1) {
				if _, ok := reader.StandIn(s.Pend, keys); ok {
					s.Pend = lead
				}
			}
		}
	}
	s.N = 0
	return s
}

// spaces holds the UTF-8 forms of the multi-byte runes unicode.IsSpace accepts.
var spaces = func() (out []string) {
	for r := rune(0x80); r <= 0x3000; r++ {
		if unicode.IsSpace(r) {
			out = append(out, string(r))
		}
	}
	return out
}()

// prefixOfSpace reports whether p begins a multi-byte space, or the BOM on line 1.
func prefixOfSpace(p string, line1 bool) bool {
	if line1 && len(p) <= 3 && p == "\uFEFF"[:len(p)] {
		return true
	}
	for _, sp := range spaces {
		if len(p) <= len(sp) && sp[:len(p)] == p {
			return true
		}
	}
	return false
}

// standLead is a one-byte rune prefix that expects need more bytes, the next
// in [lo, hi]; none of them begins a space (U+00xx, U+1xxx to U+3xxx).
func standLead(need, lo, hi byte) string {
	switch {
	case need == 1:
		return "\xc4"
	case need == 2 && lo == 0xA0:
		return "\xe0"
	case need == 2 && hi == 0x9F:
		return "\xed"
	case need == 2:
		return "\xe4"
	case lo == 0x90:
		return "\xf0"
	case hi == 0x8F:
		return "\xf4"
	}
	return "\xf1"
}

// utf8Step advances the per-line UTF-8 check (the acceptRanges of utf8.Valid).
func (s *State) utf8Step(b byte) bool {
	if s.Need > 0 {
		if b < s.Lo || b > s.Hi {
			return false
		}
		s.Need--
		s.Lo, s.Hi = 0x80, 0xBF
		if s.Need == 0 {
			s.Lo, s.Hi = 0, 0
		}
		return true
	}
	switch {
	case b < 0x80:
		return true
	case b >= 0xC2 && b <= 0xDF:
		s.Need, s.Lo, s.Hi = 1, 0x80, 0xBF
	case b == 0xE0:
		s.Need, s.Lo, s.Hi = 2, 0xA0, 0xBF
	case b == 0xED:
		s.Need, s.Lo, s.Hi = 2, 0x80, 0x9F
	case b >= 0xE1 && b <= 0xEF:
		s.Need, s.Lo, s.Hi = 2, 0x80, 0xBF
	case b == 0xF0:
		s.Need, s.Lo, s.Hi = 3, 0x90, 0xBF
	case b >= 0xF1 && b <= 0xF3:
		s.Need, s.Lo, s.Hi = 3, 0x80, 0xBF
	case b == 0xF4:
		s.Need, s.Lo, s.Hi = 3, 0x80, 0x8F
	default:
		return false
	}
	return true
}

// isIdent mirrors the env1 word regexp [A-Za-z_][A-Za-z0-9_]* matched whole.
// A bare key always starts a match (it follows '\n', a space rune, a BOM or
// the start of the file) and ends one (it is followed by '\r', '\n' or EOF), so
// an identifier key is set in env1 and found by the lookup; any other key is
// set in neither environment.
func isIdent(k string) bool {
	if k == "" {
		return false
	}
	for i := 0; i < len(k); i++ {
		c := k[i]
		if c == '_' || c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || i > 0 && c >= '0' && c <= '9' {
			continue
		}
		return false
	}
	return true
}
