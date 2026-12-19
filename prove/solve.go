// Solve, the restricted alphabet and certificates: the layer the CLI uses on
// top of Search. Mirrors no upstream code.
package prove

import (
	"crypto/rand"
	"strings"
	"time"

	"github.com/Nikhils-G/rashomon/certcheck"
	"github.com/Nikhils-G/rashomon/reader"
)

// Syntax holds every byte some modelled reader treats specially in a value:
// blanks and line ends, quotes, escapes, expansions, comments, shell
// operators, and n r t for the escapes \n \r \t inside double quotes.
const Syntax = "\t\n\r !\"#$&'()*+-:;<=>?[\\]^`{|}~nrt"

// Restricted is the fallback alphabet: the bytes of the value plus Syntax.
func Restricted(value []byte) []byte { return append([]byte(Syntax), value...) }

// Solve first tries a few spellings people write (see quick). When none reads
// back, it runs Search over all 256 bytes, and when that stops at the state
// limit, it searches again over Restricted(value). A restricted search can only
// add a SAT answer (Result.Alphabet is then set); otherwise the exact answer is
// returned, with the restricted search's reason appended. IMPOSSIBLE therefore
// only ever comes from the exhaustive search, with its Tree for a certificate.
//
// A value holding a CR or LF gets one more spelling, tried only when every
// search was undecided: in double quotes with \r and \n escapes (python-dotenv
// and npm-dotenv decode them there). When it reads back it is the answer, SAT
// with Shortest false; so it never changes an answer the searches give.
//
// Before the full search of two or more readers, each reader is searched
// alone with a small budget (alone). One that alone is IMPOSSIBLE makes the
// set IMPOSSIBLE, and Tree is then that one reader's search, so it certifies
// that reader only: certify through MinimalConflicts, which finds that reader
// as a minimal set (it decides single readers first, with the same answer).
func Solve(key string, value []byte, readers []reader.Machine, lim Limits) Result {
	lim.Alphabet, lim.maxLen = nil, 0
	if r, ok := tooLong(key, value, readers); ok {
		return r
	}
	if r, ok := quick(key, value, readers, lim); ok {
		return r
	}
	if useAlone && !lim.noAlone {
		if r, ok := alone(key, value, readers, lim); ok {
			return r
		}
	}
	r := solveSearch(key, value, readers, lim)
	if r.Status != Undecided || len(readers) == 0 || len(readers) > MaxReaders {
		return r
	}
	if esc := escaped(value); esc != nil && ReadsBack(key, value, esc, readers) {
		return Result{Status: SAT, Spelling: esc, Stop: r.Stop, Unknown: r.Unknown,
			Reason: "maybe not the shortest: the search for a shorter spelling stopped: " + r.Reason}
	}
	return r
}

// useAlone is false only in the test that compares Solve with and without alone.
var useAlone = true

// Budget of each one-reader search in alone (systemd, dotted key: 332 tuples, ~60 ms).
const (
	aloneStates = 4_000
	aloneTime   = 150 * time.Millisecond
)

// alone searches each reader by itself within aloneStates and aloneTime and
// returns the first IMPOSSIBLE answer. A reader that cannot hold the value
// (systemd and a dotted key, docker-run and a newline) is then answered in
// milliseconds, where the search of the whole set may run to its limits.
//
// It answers IMPOSSIBLE only when Solve of that reader alone does too: a
// reader that one of Candidates or escaped reads back for (Solve's SAT
// answers that need no search) is skipped, and the small search is a prefix
// of Solve's own breadth-first one. So it never turns a SAT answer into
// IMPOSSIBLE: a spelling that works for the set works for each reader.
// In MinimalConflicts, which decides every single reader first, it never
// fires (a reader IMPOSSIBLE alone has no superset searched), and only costs
// its small budget once per reader that needs a search.
func alone(key string, value []byte, readers []reader.Machine, lim Limits) (Result, bool) {
	if len(readers) < 2 || len(readers) > MaxReaders {
		return Result{}, false
	}
	cheap := Limits{MaxStates: aloneStates, MaxValue: lim.MaxValue, Deadline: time.Now().Add(aloneTime)}
	if lim.MaxStates > 0 && lim.MaxStates < aloneStates {
		cheap.MaxStates = lim.MaxStates
	}
	if !lim.Deadline.IsZero() && lim.Deadline.Before(cheap.Deadline) {
		cheap.Deadline = lim.Deadline
	}
	spellings := Candidates(value)
	if esc := escaped(value); esc != nil {
		spellings = append(spellings, esc)
	}
readers:
	for _, m := range readers {
		one := []reader.Machine{m}
		for _, s := range spellings {
			if ReadsBack(key, value, s, one) {
				continue readers
			}
		}
		if r := Search(key, value, one, cheap); r.Status == Impossible {
			r.Reason = m.Name() + " alone cannot hold the value"
			return r, true
		}
	}
	return Result{}, false
}

// solveSearch is Search over all 256 bytes, then, after a state limit, over
// Restricted(value).
func solveSearch(key string, value []byte, readers []reader.Machine, lim Limits) Result {
	r := Search(key, value, readers, lim)
	if r.Status != Undecided || r.Stop != StateLimit {
		return r
	}
	lim.Alphabet = Restricted(value)
	r2 := Search(key, value, readers, lim)
	if r2.Status == SAT {
		return r2
	}
	// The restricted search ran last, so its stop is the one a caller acts on
	// (a time limit there means the deadline passed).
	r.Reason += "; then, over the restricted alphabet: " + r2.Reason
	r.Stop = r2.Stop
	return r
}

// escaped is the value in double quotes with a backslash before each \ " $ and
// `, and CR and LF written \r and \n; nil when the value has neither
// (Candidates then already holds that spelling).
func escaped(value []byte) []byte {
	if !strings.ContainsAny(string(value), "\r\n") {
		return nil
	}
	out := []byte{'"'}
	for _, c := range value {
		switch c {
		case '\r':
			out = append(out, '\\', 'r')
		case '\n':
			out = append(out, '\\', 'n')
		case '\\', '"', '$', '`':
			out = append(out, '\\', c)
		default:
			out = append(out, c)
		}
	}
	return append(out, '"')
}

// shortStates bounds the shortness check after a quick witness, so that a
// witness costs about a second at most; Limits.MaxStates still applies.
const shortStates = 20_000

// Candidates are the spellings people write, which quick, MinimalConflicts,
// split and fix try before any search: the value bare, in double quotes, in
// single quotes, and in double quotes with a backslash before each \ " $ and `
// (the escapes bash, python-dotenv and systemd need there).
func Candidates(value []byte) [][]byte {
	v := string(value)
	var esc strings.Builder
	for _, c := range value {
		if strings.IndexByte("\\\"$`", c) >= 0 {
			esc.WriteByte('\\')
		}
		esc.WriteByte(c)
	}
	out := [][]byte{value, []byte(`"` + v + `"`), []byte("'" + v + "'")}
	if e := `"` + esc.String() + `"`; e != `"`+v+`"` {
		out = append(out, []byte(e))
	}
	return out // by length, then by byte order: '"' < '\''
}

// quick returns the first candidate that every reader reads back.
//
// Lower bound, within the fragment (package comment). No modelled reader
// emits more value bytes than the spelling has bytes, except through a
// reference to the key's own earlier assignment (K=${K}${K}, outside the
// fragment: TestSelfReferenceIsOutsideFragment), and one more exception: a
// byte that a UTF-8 repair replaces (npm-dotenv, node-env-file, compose;
// python-dotenv refuses the file) becomes U+FFFD, three bytes. Escapes (\n, \x41, $'\u00e9', \$, $$) and line-end rewrites
// (CRLF and CR to LF) only ever shrink, an expansion makes the key Env (dead
// for the prover), and
// npm-dotenv's backtracking re-reads text for later lines, never twice for the
// key's value. The bytes after the spelling (tailOf(key)) never
// reach the key's value in an accepting reading: they start a new line, and a
// quote left open to swallow them would also swallow the sentinel. So every spelling
// has at least len(value) - 2*k bytes, k = the number of U+FFFD in the value
// (TestLowerBound checks this on random spellings of every model).
//
// A bare value that reads back therefore is the shortest within the fragment when k == 0 (among
// equally short spellings it is not necessarily the first in byte order).
// Otherwise a breadth-first search over spellings shorter than the witness,
// limited to shortStates tuples, decides: a shorter SAT replaces the witness;
// an exhausted search with no Unknown proves it shortest; else the witness is
// returned with Shortest false, the Alphabet of the last check and a Reason.
func quick(key string, value []byte, readers []reader.Machine, lim Limits) (Result, bool) {
	var w []byte
	for _, c := range Candidates(value) {
		if ReadsBack(key, value, c, readers) {
			w = c
			break
		}
	}
	if w == nil || len(readers) == 0 || len(readers) > MaxReaders {
		return Result{}, false
	}
	if len(w) <= len(value)-2*strings.Count(string(value), "\uFFFD") {
		return Result{Status: SAT, Spelling: w, Shortest: true}, true
	}
	limit := shortStates
	if lim.ShortStates > 0 {
		limit = lim.ShortStates
	}
	if lim.MaxStates <= 0 || lim.MaxStates > limit {
		lim.MaxStates = limit
	}
	lim.maxLen = len(w)
	// Only a search that ran out of shorter spellings, with no Unknown, proves w shortest.
	exhausted := func(r Result) bool {
		return r.Status == Undecided && r.Unknown == nil && r.Stop == LengthBound
	}
	r := Search(key, value, readers, lim)
	if exhausted(r) {
		return Result{Status: SAT, Spelling: w, Shortest: true, Tree: r.Tree}, true
	}
	if r.Status != SAT {
		lim.Alphabet = Restricted(value)
		r = Search(key, value, readers, lim)
	}
	switch {
	case r.Status == SAT:
		return r, true
	case exhausted(r):
		return Result{Status: SAT, Spelling: w, Alphabet: r.Alphabet, Tree: r.Tree}, true
	}
	return Result{Status: SAT, Spelling: w, Alphabet: r.Alphabet, Tree: r.Tree, Stop: r.Stop,
		Reason: "maybe not the shortest: the check for a shorter spelling stopped: " + r.Reason}, true
}

// ReadsBack reports whether every reader reads key + "=" + s + "\n" + the
// sentinel line as exactly key=value and Sentinel(key), with reader.Run: the
// ground truth a SAT spelling must meet, whatever found it.
func ReadsBack(key string, value, s []byte, readers []reader.Machine) bool {
	want := reader.Outcome{OK: true, Vars: []reader.Var{
		{Key: key, Kind: reader.Value, Val: string(value)},
		Sentinel(key),
	}}
	reader.SortVars(want.Vars)
	file := append(append([]byte(key+"="), s...), tailOf(key)...)
	for _, m := range readers {
		if !reader.Run(m, file).Equal(want) {
			return false
		}
	}
	return true
}

// Certificate turns an Impossible result over all 256 bytes into a certificate
// for certcheck; none when key and value cannot fit a reader's declared limit
// (tooLong). It binds the value with a fresh random salt and
// HMAC-SHA256(salt, value) (certcheck.ValueMAC), never the value or its length.
func Certificate(key string, value []byte, readers []reader.Machine, r Result) (certcheck.Cert, bool) {
	if _, long := tooLong(key, value, readers); long || r.Status != Impossible || r.Alphabet != nil {
		return certcheck.Cert{}, false
	}
	salt := make([]byte, 32)
	if _, err := rand.Read(salt); err != nil {
		return certcheck.Cert{}, false
	}
	c := certcheck.Cert{Version: certcheck.Version, Key: []byte(key), Salt: salt,
		ValueMAC: certcheck.ValueMAC(salt, value), Parent: r.Tree.Parent, Byte: r.Tree.Byte}
	for _, m := range readers {
		d, _ := certcheck.Digest(m.Name())
		c.Readers = append(c.Readers, certcheck.Reader{Name: m.Name(), Digest: d})
	}
	return c, true
}
