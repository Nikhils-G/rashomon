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
//
// Known protocol gap (not a model choice): "K=v1_K\nK\n" reads the same in env0
// and env1, so the real record says Value v1_K while the model says Env.
package dockerrun

import (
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
	Key    text   // key bytes (phKey)
	Pend   string // phLead: bytes of a rune not yet complete
	Need   uint8  // UTF-8: continuation bytes still expected
	Lo, Hi byte   // UTF-8: allowed range of the next continuation byte
}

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
			out = append(out, reader.Event{Op: reader.OpBegin, Key: s.Key.s, Rule: RuleKey})
			s.Phase, s.Key = phValue, text{}
		default:
			s.Key = s.Key.add(string([]byte{b})) // add, not +=: a long key would be copied once per byte
		}
	case phValue:
		if s.CR {
			out = append(out, reader.Event{Op: reader.OpByte, B: '\r', Rule: RuleCR})
			s.CR = false
		}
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
	switch s.Phase {
	case phKey:
		if isIdent(s.Key.s) {
			out = append(out,
				reader.Event{Op: reader.OpBegin, Key: s.Key.s, Rule: RuleBare},
				reader.Event{Op: reader.OpCommit, Kind: reader.Env, Rule: RuleBare})
		}
	case phValue:
		out = append(out, reader.Event{Op: reader.OpCommit, Kind: reader.Value, Rule: RuleEOL})
	}
	return State{}, out
}

func (Machine) End(st reader.State, out []reader.Event) []reader.Event {
	s := st.(State)
	if s.Phase == phDead {
		return out
	}
	_, out = endLine(s, out)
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
	return s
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
