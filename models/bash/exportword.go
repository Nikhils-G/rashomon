// export's words that are no NAME: export app.name=x, export K:x, a word with
// a CR or a UTF-8 byte. bash prints "not a valid identifier", sets nothing
// for that word and goes on with its next word (the line with its next command):
// https://git.savannah.gnu.org/cgit/bash.git/tree/builtins/setattr.def?h=bash-5.2 (set_or_show_attributes)
// https://git.savannah.gnu.org/cgit/bash.git/tree/general.c?h=bash-5.2 (legal_identifier)
//
// The model reads such a word only when one literal byte already decides it
// (badIDByte, which sets state.badID in nameByte) and no expansion can split it
// into a NAME (noSplit). Its expansions still run; endWord then sets nothing,
// and defaultOp and named do not need its value. Rule bash/assign (rules.go).
//
// Pinned by TestKATv2Extra (real bash readings, oracle/kat/bash-v2-extra.jsonl exp-*).
package bash

import "strings"

// badIDByte reports a byte that, unquoted after first bytes that are all NAME
// bytes (first: it starts the word), makes an export word no NAME and no
// NAME=value, whatever follows: no expansion, quote removal, glob or brace can
// take it out (setattr.def set_or_show_attributes: "not a valid identifier", and
// export goes on with its next word). Not -, + or ~ first (options, tilde) and
// never * ? [ { (a glob or brace could spell a NAME).
func badIDByte(b byte, first bool) bool {
	return b >= 0x80 || b == '\r' || strings.IndexByte(".,:/@%^!]}=", b) >= 0 ||
		first && b >= '0' && b <= '9' || !first && (b == '-' || b == '#' || b == '~')
}

// noSplit reports whether $name, unquoted in export's invalid word, stays one
// word: the file set it, before this command, to an exact value with no blank.
func (s *state) noSplit(name string) bool {
	v, ok := s.fileVal(name)
	return ok && !holds(s.sc.s, name) && !strings.ContainsAny(v, " \t\n")
}
