// Test-only reader machines for the prover. Each reads lines KEY=VALUE (a line
// without '=' sets nothing) and differs only in how it reads a value, so that
// conflicts between them are easy to argue by hand. They mirror no upstream code.
package prove

import "github.com/Nikhils-G/rashomon/reader"

type mode uint8

const (
	raw     mode = iota // the value is every byte to the end of the line (like docker run)
	hashcut             // an unquoted value ends at '#'; "..." quotes a value on one line
	squote              // '...' quotes a value, newlines included; unterminated at EOF rejects
	trim                // trailing spaces of a value are dropped (a buffer, so it implements Bounded)
	unk                 // like raw, but a '$' in a value is outside the fragment: Unknown
	lost                // like raw, but a '|' in a value loses track of the whole file: OpUnknown
)

type tm struct {
	name string
	mode mode
}

const (
	phKey   uint8 = iota // key bytes so far in Key
	phVal0               // right after '='
	phVal                // inside an unquoted value
	phQuote              // inside a quoted value
	phSkip               // the rest of the line is ignored; '\n' commits
	phDead               // the file was rejected
)

type tmState struct {
	Ph   uint8
	Key  string
	Pend string // trim: spaces not yet emitted
}

func (m tm) Name() string        { return m.name }
func (m tm) Start() reader.State { return tmState{} }

func byteEv(b byte) reader.Event { return reader.Event{Op: reader.OpByte, B: b} }
func commit(k reader.Kind) reader.Event {
	return reader.Event{Op: reader.OpCommit, Kind: k}
}

func (m tm) Step(st reader.State, b byte, out []reader.Event) (reader.State, []reader.Event) {
	s := st.(tmState)
	switch s.Ph {
	case phKey:
		switch b {
		case '=':
			return tmState{Ph: phVal0}, append(out, reader.Event{Op: reader.OpBegin, Key: s.Key})
		case '\n':
			return tmState{}, out
		}
		s.Key += string([]byte{b})
		return s, out
	case phVal0:
		if m.mode == squote && b == '\'' || m.mode == hashcut && b == '"' {
			return tmState{Ph: phQuote}, out
		}
		s.Ph = phVal
		fallthrough
	case phVal:
		switch {
		case b == '\n':
			return tmState{}, append(out, commit(reader.Value))
		case m.mode == hashcut && b == '#':
			return tmState{Ph: phSkip}, out
		case m.mode == unk && b == '$':
			return tmState{Ph: phSkip}, append(out, commit(reader.Unknown))
		case m.mode == lost && b == '|':
			out = append(out, reader.Event{Op: reader.OpUnknown})
		case m.mode == trim && b == ' ':
			s.Pend += " "
			return s, out
		}
		for i := 0; i < len(s.Pend); i++ {
			out = append(out, byteEv(' '))
		}
		s.Pend = ""
		return s, append(out, byteEv(b))
	case phQuote:
		switch {
		case m.mode == squote && b == '\'' || m.mode == hashcut && b == '"':
			return tmState{Ph: phSkip}, out
		case m.mode == hashcut && b == '\n':
			return tmState{Ph: phDead}, append(out, reader.Event{Op: reader.OpReject})
		}
		return s, append(out, byteEv(b))
	case phSkip:
		if b == '\n' {
			return tmState{}, append(out, commit(reader.Value))
		}
	}
	return s, out
}

func (m tm) End(st reader.State, out []reader.Event) []reader.Event {
	switch st.(tmState).Ph {
	case phVal0, phVal, phSkip:
		return append(out, commit(reader.Value))
	case phQuote:
		return append(out, reader.Event{Op: reader.OpReject})
	}
	return out
}

// Canon caps the pending spaces: more than room+1 of them can only be dropped.
func (m tm) Canon(st reader.State, room int) reader.State {
	s := st.(tmState)
	if len(s.Pend) > room+1 {
		s.Pend = s.Pend[:room+1]
	}
	return s
}

// noCanon hides Canon, so the trim reader's states are no longer finite.
type noCanon struct{ reader.Machine }

var (
	mRaw     = tm{"raw", raw}
	mHashcut = tm{"hashcut", hashcut}
	mSquote  = tm{"squote", squote}
	mTrim    = tm{"trim", trim}
	mUnk     = tm{"unk", unk}
	mLost    = tm{"lost", lost}
)
