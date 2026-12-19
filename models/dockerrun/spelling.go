// The docker-run spelling lemma used by the prover: which bytes s make the line
// "KEY=" + s read as a given value. Mirrors kvfile.go#L85-L118 at docker/cli
// v29.1.3, bufio.ScanLines (scan.go#L345-L370 at go1.26.6) and runc v1.3.4
// libcontainer/env.go#L47-L53.
package dockerrun

import (
	"strings"
	"unicode/utf8"
)

// Lemma. Let a line be "K=" + s followed by '\n' or end of input, where s
// holds no '\n' and K is a key kvfile keeps as is: valid UTF-8, non-empty, no
// space, tab, '=' or NUL, not starting with '#', a Unicode space or (on line
// 1) a BOM. Then docker-run reads K as exactly v if and only if
//
//	dropCR(s) == v, s is valid UTF-8 without a NUL, and len("K=") + len(s) < MaxLine.
//
// Proof, following parseKeyValueFile line by line:
//  1. ScanLines returns the line up to its '\n' with one trailing '\r' removed
//     (dropCR, scan.go#L345-L350); s has no '\n', so the token is "K=" + dropCR(s).
//     The scanner fails unless the bytes before '\n' fit in MaxLine-1 (scan.go#L196-L202).
//  2. utf8.Valid must hold (L87-L89); '\r' is ASCII, so that is s being valid.
//  3. The BOM strip, the whitespace trim and the comment test (L91-L101)
//     change nothing, by the assumptions on K's first rune.
//  4. strings.Cut at the first '=' (L103) splits at the '=' after K, because K
//     has no '='. The key passes L104-L113, and the line is kept as is
//     (L115-L118); the harness splits it at the same '=' again, so the value is
//     exactly dropCR(s).
//  5. runc refuses the file when the entry it keeps for K holds a NUL
//     (env.go#L47-L53). If this line's entry is kept, K reads as v only when
//     v has no NUL; if a later line of K is kept, K does not read as this v.
//
// Hence the line spellings of v are: none if v holds '\n' or a NUL or is not
// valid UTF-8; only v+"\r" if v ends in '\r' (s = v would lose that '\r'); and
// exactly v and v+"\r" otherwise. So docker-run has no freedom but one optional
// trailing '\r': any reader that reads both v and v+"\r" differently from v
// cannot agree with docker-run on one line.

// Spellings returns every s for which the line "K=" + s (one-byte key, then
// '\n' or end of input, s without '\n') reads as exactly value, shortest first.
func Spellings(value string) []string {
	if strings.ContainsAny(value, "\n\x00") || !utf8.ValidString(value) {
		return nil
	}
	var out []string
	for _, s := range []string{value, value + "\r"} {
		if strings.TrimSuffix(s, "\r") == value && len("K=")+len(s) < MaxLine {
			out = append(out, s)
		}
	}
	return out
}

// OnlySpelling returns the shortest line spelling docker-run reads as exactly
// value, or false when there is none (a '\n' or NUL in the value, invalid
// UTF-8, or a line too long). It is unique up to one optional trailing '\r': see the lemma
// and Spellings. For a key longer than one byte, the caller must check
// len(key)+1+len(spelling) < MaxLine.
func OnlySpelling(value string) (string, bool) {
	s := Spellings(value)
	if len(s) == 0 {
		return "", false
	}
	return s[0], true
}
