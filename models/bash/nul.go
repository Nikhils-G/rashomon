// NUL bytes, and names joined over a deleted byte. _evalfile deletes each NUL
// of the file before parsing but never checks the byte after one, so a second
// NUL in a row survives and ends the C string: the file ends there. More than
// 256 deleted NULs refuse the file ("cannot execute binary file"):
// https://git.savannah.gnu.org/cgit/bash.git/tree/builtins/evalfile.c?h=bash-5.2 (_evalfile, the NUL loop)
// A deleted NUL inside a name joins its two halves (N<NUL>M=v sets NM), and so
// does a line continuation (N\<newline>M=v):
// https://git.savannah.gnu.org/cgit/bash.git/tree/parse.y?h=bash-5.2 (shell_getc)
// env1 sets only the names spelled in the raw bytes (wire.Env1Names), so a
// joined key (state.joined) is read only when its reading does not need env1
// to import it (joinedNeedsEnv1), and a joined expanded name ($P<NUL>ATH is
// $PATH) is unknown. Rules bash/nul and bash/continuation (rules.go).
//
// Pinned by TestNULInName, TestTooManyNULs, TestCases ("nul removed", "second
// nul cuts the file") and TestKATv2Extra (real bash readings,
// oracle/kat/bash-v2-extra.jsonl nul-* and r2-cont-key-*).
package bash

import "github.com/Nikhils-G/rashomon/reader"

// nulByte handles a NUL byte (stepByte): the end of the file, a refusal, or a deleted byte.
func (s *state) nulByte(out []reader.Event) []reader.Event {
	// _evalfile deletes each NUL but never checks the byte after it: a second
	// NUL in a row survives and ends the C string, so the file ends here.
	if s.nulSkip {
		out = s.envRefuse(s.end(out))
		s.mode = mDead
		return out
	}
	s.nulSkip = true
	if s.nuls++; s.nuls > 256 {
		// _evalfile refuses the file ("cannot execute binary file").
		// shortcut: an OpExec emitted for an earlier line cannot be taken back.
		s.mode = mDead
		return append(out, ev(reader.OpReject, rNUL))
	}
	// Deleted inside a name, the NUL joins two raw identifiers into one name that
	// env1 (wire.Env1Names reads the raw bytes) may not set: $N<NUL>M is $NM.
	switch {
	case s.mode == mParam:
		s.unknown() // as a line continuation there
	case s.mode == mBrace && (s.brace == bName || s.brace == bHashName):
		return s.lose(out)
	case s.mode == mName && s.name.s != "":
		s.joined = true // a key env1 may not import: endWord
	}
	return out
}

// continuation handles a deleted line continuation (step): like a deleted
// NUL, it may join two raw identifiers into one name.
func (s *state) continuation() {
	if s.mode == mParam {
		s.unknown() // the continuation joins two words into a name env1 may not set
	}
	if s.mode == mName && s.name.s != "" {
		s.joined = true // A\<newline>B=v sets AB, a key env1 may not import: endWord
	}
}

// joinedNeedsEnv1 reports whether the assignment that just ended (endWord) has
// a key joined over a NUL or a continuation and a reading that holds only if
// env1 imports that key: one of bash's own variables, or a value env1 may give
// as its own v1_<key>.
func (s *state) joinedNeedsEnv1() bool {
	return s.joined && (assignClass[s.key] != aPlain || s.kind == reader.Value && s.val.s == "v1_"+s.key || s.kind == reader.Env && s.self)
}
