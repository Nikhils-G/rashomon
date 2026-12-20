// The ${NAME-w} family in a value: ${NAME-w} and ${NAME:-w} give the word w
// when NAME is unset, else its value; ${NAME+w} and ${NAME:+w} give w when NAME
// is set, else nothing; the colon forms treat an empty value as unset:
// https://git.savannah.gnu.org/cgit/bash.git/tree/subst.c?h=bash-5.2 (parameter_brace_expand, parameter_brace_expand_rhs)
//
// braceByte calls defaultOp at the operator. NAME's state there (set by the
// file, unset, bash's fixed text, or set only in env1 as v1_NAME) decides what
// each byte of w does (state.dact); defaultByte reads w and defaultEnd closes
// the expansion. w is modelled only while it holds plain bytes (isDefaultByte):
// any other byte leaves the fragment. Rule bash/param-default (rules.go).
//
// Pinned by TestKATv2Extra (real bash readings, oracle/kat/bash-v2-extra.jsonl
// def-*), TestNULInName (${N<NUL>M-x} and the like) and TestCommitNamesWhy.
package bash

import (
	"strings"

	"github.com/Nikhils-G/rashomon/reader"
)

// What the bytes of a ${NAME-w} family word do (defaultOp decides at the operator).
const (
	dUse      uint8 = iota + 1 // the word is the expansion in both envs
	dSkip                      // the word is discarded in both envs
	dEnvMinus                  // env0 gives the word, env1 gives v1_NAME
	dEnvPlus                   // env0 gives nothing, env1 gives the word
)

// defaultOp starts the word of ${NAME-w} (plus false) or ${NAME+w}; the colon
// forms treat an empty value as unset (subst.c parameter_brace_expand_rhs).
// Only a value word is modelled. NAME's state decides here what the word's
// bytes do: a name the file set gives its value; one it unset, or bash's fixed
// text (refExact), is the same in both envs; any other is unset in env0 and
// v1_NAME in env1 (defaultEnd). Other variables bash sets itself: outside.
func (s *state) defaultOp(plus, colon bool, out []reader.Event) []reader.Event {
	n := s.pname
	s.brace, s.dact = bDef, dSkip
	switch {
	case special(n) && !s.isSet(n) && refExact[n] == "" || len(n) > maxName:
		return s.lose(out)
	case s.wtype == wArg:
		return out // an argument of a command or of echo: its text does not matter
	case s.badID && (s.ret == mDQ || !s.isSet(n) && !special(n) || s.noSplit(n)):
		return out // export's invalid word: quoted, or w, v1_NAME and the value hold no blank to split at
	case s.wtype == wCmd && s.lit:
		s.unknown() // a command word with literal bytes runs whatever its text (endWord)
		return out
	case s.wtype != wAssign:
		return s.lose(out)
	case s.isSet(n):
		v, ok := s.fileVal(n)
		if !ok || s.bi != biNone && holds(s.sc.s, n) {
			s.unknown() // not exact, or a builtin's word, expanded before its assignments
			return out
		}
		s.useOrValue(plus, !colon || v != "", v, rParam)
	case s.unsetNow(n):
		s.useOrValue(plus, false, "", rParam) // unset in env1 too
	case refExact[n] != "":
		s.useOrValue(plus, true, refExact[n], rSpecial) // set in both, never empty
	case plus:
		s.dact = dEnvPlus
	default:
		s.dact = dEnvMinus
	}
	return out
}

// useOrValue: + gives the word when NAME counts as set, else nothing; - gives
// NAME's value v when it counts as set, else the word.
func (s *state) useOrValue(plus, set bool, v string, rule uint8) {
	s.dact = dSkip
	if plus == set {
		s.dact = dUse
	}
	if !plus && set {
		for i := 0; i < len(v); i++ {
			s.add(v[i], rule)
		}
	}
}

// defaultByte handles a byte of the word of a ${NAME-w} family expansion (bDef):
// dact, set by defaultOp, says what it does.
func (s *state) defaultByte(b byte, out []reader.Event) []reader.Event {
	switch {
	case b == '}':
		s.defaultEnd()
	case !isDefaultByte(b):
		return s.lose(out) // quotes, expansions, ~, blanks, braces, operators: not modelled
	case s.dact == dUse:
		s.add(b, rDefault)
	case s.dact == dEnvMinus || s.dact == dEnvPlus:
		if w := s.dword + str(b); s.dword != idOther && strings.HasPrefix("v1_"+s.pname, w) {
			s.dword = w
		} else {
			s.dword = idOther
		}
	}
	return out
}

// defaultEnd closes a ${NAME-w} family expansion. For a NAME the file did not
// set, the two envs give different text unless the word is exactly v1_NAME (-)
// or empty (+). The value is then Env only while no other part of it depends
// on the environment (dflt, envWhy): two such parts could spell the same text
// in both envs (${N-v1_Nx}${N+x}), so a second one makes it Unknown.
func (s *state) defaultEnd() {
	same := s.dact == dEnvMinus && s.dword == "v1_"+s.pname || s.dact == dEnvPlus && s.dword == ""
	switch {
	case s.dact == dUse || s.dact == dSkip:
	case same:
		for i := 0; i < len(s.dword); i++ {
			s.add(s.dword[i], rDefault)
		}
	case s.kind == reader.Env:
		s.unknown()
	default:
		// self: env1's text may spell v1_<key>, so the key is unchanged there (endWord).
		self := s.dact == dEnvPlus || strings.HasPrefix("v1_"+s.key, s.val.s+"v1_"+s.pname)
		s.envWhy(xVar, rDefault)
		s.dflt, s.self = true, s.self || self
	}
	s.exp |= xFull
	s.mode, s.pname, s.dact, s.dword = s.ret, "", 0, ""
}

// isDefaultByte reports the bytes a ${NAME-w} word may hold in the model:
// literal there, never expanded, split or opening a nested construct.
func isDefaultByte(b byte) bool {
	return isNameByte(b) || b >= 0x80 || strings.IndexByte(".:/-,@%+=#", b) >= 0
}
