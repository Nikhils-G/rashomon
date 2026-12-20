// An unquoted & ends a simple command and runs it in a background subshell:
// https://git.savannah.gnu.org/cgit/bash.git/tree/parse.y?h=bash-5.2 (simple_list1)
// https://git.savannah.gnu.org/cgit/bash.git/tree/execute_cmd.c?h=bash-5.2 (execute_command_internal, asynchronous)
// The subshell is a fork, so none of the command's assignments reach the
// shell, while a program it starts still counts (the worker waits for the
// job). The rest of the line is the next command; & with no command before it
// is a syntax error. && (an AND list) and &> (a redirection) are outside the
// fragment: afterAmp reads the byte after the &. Rule bash/separator (rules.go).
//
// Pinned by TestKATv2Extra (real bash readings, oracle/kat/bash-v2-extra.jsonl
// amp-*) and TestLostIsFileUnknown (A=1 && true, A=1 &>f, id &).
package bash

import "github.com/Nikhils-G/rashomon/reader"

// background ends a simple command at an unquoted & (parse.y simple_list1):
// bash runs it in a forked subshell, so none of its assignments reach this
// shell, while a program it starts still counts (the worker waits for the job).
// The rest of the line is the next command. & with no command before it is a
// syntax error. Outside: a bad substitution, ${NAME?w}, a readonly error and
// readonly or unset, whose effects the model applies before the line ends.
func (s *state) background(out []reader.Event) []reader.Event {
	switch {
	case !s.scAny:
		return s.syntax(out)
	case s.scDiscard || s.ref || s.roLine || s.bi == biReadonly || s.bi == biUnset:
		return s.lose(out)
	}
	s.sc = text{}
	s.endSC()
	s.ampJust = true
	return out
}

// afterAmp handles the byte after an & that ended a command (ampJust): it
// reports whether that byte makes && or &>, which the model does not follow.
// A line continuation in between keeps ampJust set: the byte after it decides.
func (s *state) afterAmp(b byte) bool {
	switch {
	case b == '&' || b == '>':
		return true // && (an AND list) and &> (a redirection): not modelled
	case b == '\\' && !s.esc, b == '\n' && s.esc:
		// a line continuation: the byte after it decides
	default:
		s.ampJust = false
	}
	return false
}
