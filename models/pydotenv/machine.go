// Package pydotenv models python-dotenv 1.2.4 as read by dotenv_values(path),
// interpolation on, as a byte state machine.
//
// It mirrors, at tag v1.2.4:
//   - src/dotenv/main.py L63 (open in text mode: strict UTF-8, universal newlines),
//     L294-316 resolve_variables (os.environ, then earlier file keys on top);
//   - src/dotenv/parser.py L18-191 (the binding regexes, parse_binding, error recovery);
//   - src/dotenv/variables.py L5-15 and L64-67 (${NAME} and ${NAME:-default}).
//
// Layers, per byte: strict UTF-8 decoding (an invalid byte refuses the file),
// the one leading U+FEFF is dropped, CR and CRLF become LF, then each whole
// character goes to a parser thread. Value characters go through the ${...}
// scanner, which tracks the value under env0 and env1 side by side: the key
// is Env exactly when the two differ.
//
// A quote (a quoted value, or a single-quoted key) that crosses a newline is
// only valid if a closing quote comes later. Upstream decides that by regex
// lookahead; here a second "fallback" thread parses the following lines as
// if the quote never closed (rest_of_line skips to the first newline). If the
// quote closes, the fallback is discarded; at end of input its result is
// replayed. A fallback can itself open a multi-line quote (the other quote
// char), so it gets its own fallback. A third level cannot occur: its opening
// quote follows '=', a blank or a newline, never a backslash, so it would close
// one of the two quotes still open.
//
// FRAGMENT (exact): every byte sequence, including NUL, Unicode whitespace
// (the str.isspace set of CPython 3.12), BOM, CR/CRLF, invalid UTF-8, export
// prefixes, single-quoted keys, all quote forms and escapes, multi-line and
// unterminated quotes, error lines, duplicate keys, ${...} with file keys,
// env0 = {LC_ALL: C} and env1 = v1_<name> for identifier names, also those
// over wire.MaxEnv1Name, which the recorded env1 leaves unset (README
// Not-handled row, models/all TestLongNames).
// UNKNOWN (Commit Unknown, then nothing more is modelled):
//   - after Canon (prover only) dropped a value's bytes, a later ${KEY} of it;
//   - a third nested fallback, believed unreachable (see above): abstain, not guess.
package pydotenv

import (
	"encoding/binary"
	"strings"
	"unicode/utf8"

	"github.com/Nikhils-G/rashomon/reader"
)

const name = "python-dotenv"

// depth is the number of parser threads: the main one plus two nested fallbacks.
const depth = 3

func init() { reader.Register(Machine{}) }

// Machine is the python-dotenv model.
type Machine struct{}

func (Machine) Name() string { return name }

type mode uint8

const (
	mLine     mode = iota // before a binding: \s* (crosses newlines)
	mKey                  // in an unquoted key
	mExport               // after "export" and whitespace
	mSqKey                // inside a single-quoted key
	mAfterKey             // after the key: blanks, then = # or end of line
	mEqual                // after '=': blanks
	mUnq                  // unquoted value
	mQuote                // inside a quoted value
	mAfterQ               // after the closing quote
	mComment              // rest of line is a comment; the binding is done
	mSkip                 // error recovery: skip to after the newline
	mDead                 // Unknown was committed: nothing more is modelled
)

// thread is one deterministic run of parse_binding over the input.
type thread struct {
	mode     mode
	key      text
	exported bool // the export prefix was consumed (it is read once)
	sawWS    bool // blanks followed '=' (parser.py L164)
	begun    bool // OpBegin was emitted for this binding
	q        string
	esc      bool  // the previous quoted char was a backslash
	forked   bool  // this quote already crossed a newline and forked a fallback (a key quote clears it on closing)
	ws       text  // unquoted: a blank run that is kept only if a non-blank follows
	im       uint8 // ${...} scanner: 0 none, 1 '$', 2 name, 3 name ':', 4 default
	iname    text
	idef     text
	p0, p1   string // env0/env1 value bytes not yet matched against the other side
	div      bool   // env0 and env1 values already differ
	v0, v1   text   // the whole value under env0 and env1, for later ${KEY}
	lost     bool   // Canon dropped v0/v1
	unk      bool   // the value used a ${KEY} whose value is unknown
	vars     text   // table of keys set so far (see tableSet); in a fallback, those set since base
	base     text   // a fallback only: the table of the thread it forked from (see fork)
}

// State is the reader state between two bytes. It is comparable.
type State struct {
	utf     string    // bytes of an incomplete UTF-8 character
	cr      bool      // the last char was CR: a following LF is part of it
	started bool      // past the first character (BOM check)
	dead    bool      // the file was refused
	n       uint8     // live threads; threads 0..n-2 are in open quotes
	over    bool      // thread n-1 needed a fallback beyond depth
	th      [1]thread // the main thread
	// fb holds the fallbacks as a [depth-1]thread while n > 1, else nil. Every
	// byte boxes a new State, so keeping the rarely live fallbacks behind an
	// interface makes State about three times smaller; interfaces compare by content.
	fb any
}

// threads unpacks every thread; store packs them back.
func (st *State) threads() (th [depth]thread) {
	th[0] = st.th[0]
	if f, ok := st.fb.([depth - 1]thread); ok {
		copy(th[1:], f[:])
	}
	return th
}

func (st *State) store(th *[depth]thread) {
	st.th[0], st.fb = th[0], nil
	if st.n > 1 {
		st.fb = [depth - 1]thread(th[1:])
	}
}

func (Machine) Start() reader.State { return State{n: 1} }

func (Machine) Step(s reader.State, b byte, out []reader.Event) (reader.State, []reader.Event) {
	st := s.(State)
	out = st.step(b, out)
	return st, out
}

// StepAll implements reader.Batcher: step over src on one unboxed State.
func (Machine) StepAll(s reader.State, src []byte, out []reader.Event) (reader.State, []reader.Event) {
	st := s.(State)
	for _, b := range src {
		out = st.step(b, out)
	}
	return st, out
}

func (st *State) step(b byte, out []reader.Event) []reader.Event {
	if st.dead {
		return out
	}
	buf := st.utf + string([]byte{b})
	if !utf8.FullRuneInString(buf) {
		st.utf = buf
		return out
	}
	st.utf = ""
	if r, size := utf8.DecodeRuneInString(buf); r == utf8.RuneError && size <= 1 {
		st.dead = true
		return append(out, reader.Event{Op: reader.OpReject, Rule: rUTF8})
	} else if !st.started {
		st.started = true
		if r == 0xFEFF {
			return out
		}
	}
	c := buf
	switch {
	case c == "\r":
		c, st.cr = "\n", true
	case c == "\n" && st.cr:
		st.cr = false
		return out
	default:
		st.cr = false
	}
	return st.dispatch(c, out)
}

// dispatch feeds one character to every live thread. Only thread 0 emits
// events; fallbacks keep their effect in their own table.
func (st *State) dispatch(c string, out []reader.Event) []reader.Event {
	if st.n == 1 { // only the main thread: the general path below, without copying threads
		t := &st.th[0]
		wasForked, wasQuote := t.forked, t.inQuote()
		out = t.char(c, out)
		if wasQuote && !t.inQuote() {
			st.over = false
		} else if !wasForked && t.forked {
			st.n, st.fb = 2, [depth - 1]thread{t.fork()}
		}
		return out
	}
	var scratch [8]reader.Event
	th := st.threads()
	defer st.store(&th)
	n := int(st.n)
	for i := 0; i < n; i++ {
		t := &th[i]
		wasForked, wasQuote := t.forked, t.inQuote()
		if i == 0 {
			out = t.char(c, out)
		} else {
			t.char(c, scratch[:0])
		}
		if wasQuote && !t.inQuote() { // the quote closed: its fallbacks are void
			st.n, st.over = uint8(i+1), false
			for j := i + 1; j < depth; j++ {
				th[j] = thread{} // stale threads would make equal states differ
			}
			return out
		}
		if !wasForked && t.forked { // only the last thread can fork
			if n < depth {
				th[n] = t.fork()
				st.n++
			} else {
				st.over = true
			}
		}
	}
	return out
}

func (Machine) End(s reader.State, out []reader.Event) []reader.Event {
	st := s.(State)
	if st.dead {
		return out
	}
	if st.utf != "" {
		return append(out, reader.Event{Op: reader.OpReject, Rule: rUTF8})
	}
	th := st.threads()
	out = th[0].end(out)
	if st.n > 1 { // every open quote failed: the innermost fallback's reading stands
		var scratch [8]reader.Event
		last := th[st.n-1]
		last.end(scratch[:0])
		out = replay(tableCanon(text{s: last.base.s + last.vars.s}).s, out)
	}
	if st.over {
		out = append(out,
			reader.Event{Op: reader.OpBegin, Key: th[st.n-1].key.s, Rule: rDepth},
			reader.Event{Op: reader.OpCommit, Kind: reader.Unknown, Rule: rDepth})
	}
	return out
}

// Canon caps the unquoted blank run (it is emitted only if a non-blank
// follows) and forgets whole-value copies, which only a later ${KEY} reads;
// such a read then commits Unknown.
func (Machine) Canon(s reader.State, room int) reader.State {
	st := s.(State)
	th := st.threads()
	for i := 0; i < int(st.n); i++ {
		t := &th[i]
		if t.mode == mUnq && t.im == 0 && len(t.ws.s) > room+1 {
			t.ws = text{s: t.ws.s[:room+1]}
		}
		if t.v0.s != "" || t.v1.s != "" {
			t.v0, t.v1, t.lost = text{}, text{}, true
		}
		t.key, t.vars, t.base = t.key.plain(), tableCanon(text{s: t.base.s + t.vars.s}), text{}
		t.ws, t.iname, t.idef = t.ws.plain(), t.iname.plain(), t.idef.plain()
	}
	st.store(&th)
	return st
}

// CanonKeys implements reader.KeyBounded: Canon, and an unquoted key (mKey)
// of the main thread with no fallback alive that is no prefix of any of keys
// (nor of "export" before the prefix was read) becomes reader.StandIn. Such a
// key is only ever compared with "export", committed as another key (bare,
// or after '=': the commit kills the prover's reading or is Unknown, the same
// for the stand-in), or forgotten by fail; ${...} looks up only committed keys.
func (m Machine) CanonKeys(s reader.State, room int, keys []string) reader.State {
	st := m.Canon(s, room).(State)
	t := &st.th[0]
	if st.n != 1 || t.mode != mKey {
		return st
	}
	if !t.exported {
		keys = append(keys[:len(keys):len(keys)], "export")
	}
	if stand, ok := reader.StandIn(t.key.s, keys); ok {
		t.key = text{s: stand}
	}
	return st
}

// fork starts a fallback for t. The fallback reads t's table as its base and
// keeps the keys it sets itself in vars, so a fork copies no table: t is in an
// open quote and sets no key while the fallback lives, and base is never
// appended to. Canon and replay join base and vars into one table.
func (t *thread) fork() thread {
	if t.base.s == "" {
		return thread{base: t.vars}
	}
	return thread{base: t.base, vars: t.vars.plain()} // plain: t keeps appending to its own vars in place
}

func (t *thread) inQuote() bool { return t.mode == mQuote || t.mode == mSqKey }

// isSpace is CPython's str.isspace, which is also re's \s for str patterns.
func isSpace(c string) bool {
	if len(c) == 1 {
		b := c[0]
		return b >= 9 && b <= 13 || b >= 0x1c && b <= 0x20
	}
	r, _ := utf8.DecodeRuneInString(c)
	switch {
	case r == 0x85, r == 0xa0, r == 0x1680, r >= 0x2000 && r <= 0x200a,
		r == 0x2028, r == 0x2029, r == 0x202f, r == 0x205f, r == 0x3000:
		return true
	}
	return false
}

// blank is [^\S\r\n]: whitespace that does not end the line.
func blank(c string) bool { return c != "\n" && isSpace(c) }

func ev(op reader.Op, rule reader.RuleID) reader.Event { return reader.Event{Op: op, Rule: rule} }

// char consumes one decoded, newline-normalised character.
func (t *thread) char(c string, out []reader.Event) []reader.Event {
	switch t.mode {
	case mLine:
		if isSpace(c) {
			return out
		}
		return t.keyStart(c, out)
	case mExport:
		if blank(c) {
			return out
		}
		return t.keyStart(c, out)
	case mKey:
		switch {
		case c == "=":
			return t.begin(out)
		case c == "#":
			t.mode = mComment
			return t.bare(out)
		case c == "\n":
			out = t.bare(out)
			t.reset()
			return out
		case blank(c) && t.key.s == "export" && !t.exported:
			t.key, t.exported, t.mode = text{}, true, mExport
		case blank(c):
			t.mode = mAfterKey
		default:
			t.key = t.key.add(c)
		}
		return out
	case mSqKey:
		if c == "'" {
			if t.key.s == "" { // '([^']+)' needs one char
				return t.fail(c, out)
			}
			// forked is per quote: the value's quote after '=' may cross a newline and need its own fallback
			t.mode, t.forked = mAfterKey, false
			return out
		}
		if c == "\n" {
			t.forked = true
		}
		t.key = t.key.add(c)
		return out
	case mAfterKey:
		switch {
		case blank(c):
			return out
		case c == "=":
			return t.begin(out)
		case c == "#":
			t.mode = mComment
			return t.bare(out)
		case c == "\n":
			out = t.bare(out)
			t.reset()
			return out
		}
		return t.fail(c, out)
	case mEqual:
		switch {
		case blank(c):
			t.sawWS = true
		case c == "#" && t.sawWS:
			out = t.commit(out)
		case c == "'" || c == "\"":
			t.mode, t.q = mQuote, c
		case c == "\n":
			out = t.commit(out)
			t.reset()
		default:
			t.mode = mUnq
			out = t.feed(c, rUnquoted, out)
		}
		return out
	case mUnq:
		switch {
		case c == "\n":
			out = t.commit(out) // the blank run is dropped: rstrip
			t.reset()
		case blank(c):
			t.ws = t.ws.add(c)
		case c == "#" && t.ws.s != "":
			out = t.commit(out)
		default:
			ws := t.ws.s
			t.ws = text{}
			out = t.feed(ws+c, rUnquoted, out) // one feed: the blank run and c are one run of bytes
		}
		return out
	case mQuote:
		if c == "\n" {
			t.forked = true
		}
		switch {
		case t.esc:
			t.esc = false
			return t.escape(c, out)
		case c == "\\":
			t.esc = true
		case c == t.q:
			t.mode = mAfterQ
		default:
			out = t.feed(c, t.quoteRule(), out)
		}
		return out
	case mAfterQ:
		switch {
		case blank(c):
			return out
		case c == "#":
			out = t.commit(out)
			return out
		case c == "\n":
			out = t.commit(out)
			t.reset()
			return out
		}
		return t.fail(c, out)
	case mComment, mSkip:
		if c == "\n" {
			t.reset()
		}
	}
	return out
}

// end handles end of input for one thread.
func (t *thread) end(out []reader.Event) []reader.Event {
	switch t.mode {
	case mKey, mAfterKey:
		return t.bare(out)
	case mExport, mSqKey, mQuote:
		return t.fail("", out)
	case mEqual, mUnq, mAfterQ:
		return t.commit(out)
	}
	return out
}

func (t *thread) keyStart(c string, out []reader.Event) []reader.Event {
	switch c {
	case "#":
		t.mode = mComment // key None: a comment line, silently skipped
	case "'":
		t.mode = mSqKey
	case "=", "\n":
		return t.fail(c, out) // _unquoted_key needs one char
	default:
		t.mode, t.key = mKey, text{s: c}
	}
	return out
}

// reset ends a binding; only the table (and a dead thread's mode) survives.
func (t *thread) reset() {
	m := mLine
	if t.mode == mDead {
		m = mDead
	}
	*t = thread{mode: m, vars: t.vars, base: t.base}
}

func (t *thread) begin(out []reader.Event) []reader.Event {
	t.mode, t.begun = mEqual, true
	return append(out, reader.Event{Op: reader.OpBegin, Key: t.key.s, Rule: rKey})
}

// bare commits a key without '=': value None.
func (t *thread) bare(out []reader.Event) []reader.Event {
	t.vars = tableSet(t.vars, t.key.s, 'n', "", "")
	return append(out,
		reader.Event{Op: reader.OpBegin, Key: t.key.s, Rule: rBare},
		reader.Event{Op: reader.OpCommit, Kind: reader.NoValue, Rule: rBare})
}

// fail is parse_binding's except branch: the binding is dropped with a warning
// and _rest_of_line skips to after the next newline (c itself if it is one).
func (t *thread) fail(c string, out []reader.Event) []reader.Event {
	out = append(out, ev(reader.OpWarn, rError))
	if t.begun {
		out = append(out, ev(reader.OpDrop, rError))
	}
	t.reset()
	if c != "\n" {
		t.mode = mSkip
	}
	return out
}

// commit ends a value: flush the ${ scanner, then Value or Env.
func (t *thread) commit(out []reader.Event) []reader.Event {
	out = t.flush(out)
	kind, letter := reader.Value, byte('v')
	if t.div || t.p0 != "" || t.p1 != "" {
		kind, letter = reader.Env, 'e'
	}
	if t.unk {
		kind = reader.Unknown
	}
	if t.lost || t.unk {
		letter = 'u'
	}
	t.vars = tableSet(t.vars, t.key.s, letter, t.v0.s, t.v1.s)
	out = append(out, reader.Event{Op: reader.OpCommit, Kind: kind, Rule: rCommit})
	if t.unk {
		t.mode = mDead
		return append(out, ev(reader.OpStop, rLost))
	}
	t.mode = mComment // the rest of the line can only be a comment; at a newline callers reset
	return out
}

func (t *thread) quoteRule() reader.RuleID {
	if t.q == "'" {
		return rSquote
	}
	return rDquote
}

// escape decodes a backslash pair inside quotes (parser.py L33-34, L107-111).
func (t *thread) escape(c string, out []reader.Event) []reader.Event {
	dec := ""
	if c == "\\" || c == "'" {
		dec = c
	} else if t.q == "\"" {
		switch c {
		case "\"":
			dec = c
		case "a":
			dec = "\a"
		case "b":
			dec = "\b"
		case "f":
			dec = "\f"
		case "n":
			dec = "\n"
		case "r":
			dec = "\r"
		case "t":
			dec = "\t"
		case "v":
			dec = "\v"
		}
	}
	if dec == "" {
		out = t.feed("\\", t.quoteRule(), out)
		return t.feed(c, t.quoteRule(), out)
	}
	return t.feed(dec, rEscape, out)
}

// feed passes decided value characters through the ${...} scanner
// (variables.py L5-15, applied by finditer).
func (t *thread) feed(s string, rule reader.RuleID, out []reader.Event) []reader.Event {
	for len(s) > 0 {
		if t.im == 0 && s[0] != '$' {
			// Every byte up to the next '$' is literal: emit them in one go. A '$'
			// never sits inside a UTF-8 sequence, so this is the rune-by-rune walk.
			n := strings.IndexByte(s, '$')
			if n < 0 {
				n = len(s)
			}
			out = t.emit(s[:n], s[:n], rule, out)
			s = s[n:]
			continue
		}
		_, size := utf8.DecodeRuneInString(s)
		c := s[:size]
		s = s[size:]
		switch t.im {
		case 0:
			t.im = 1 // c is "$"
		case 1:
			if c == "{" {
				t.im, t.iname = 2, text{}
			} else { // a lone '$' is literal; c may start another one
				t.im = 0
				out = t.emit("$", "$", rInterpLit, out)
				s = c + s
			}
		case 2:
			switch c {
			case "}":
				out = t.resolve(false, out)
			case ":":
				t.im = 3
			default:
				t.iname = t.iname.add(c)
			}
		case 3:
			if c == "-" {
				t.im, t.idef = 4, text{}
			} else { // ${name:x never matches; every '$' before it fails at the same ':'
				lit := "${" + t.iname.s + ":"
				t.im, t.iname = 0, text{}
				out = t.emit(lit, lit, rInterpLit, out)
				s = c + s
			}
		case 4:
			if c == "}" {
				out = t.resolve(true, out)
			} else {
				t.idef = t.idef.add(c)
			}
		}
	}
	return out
}

// flush ends the value: a pending ${ with no closing } is literal (no later
// '$' in it can find a '}' either).
func (t *thread) flush(out []reader.Event) []reader.Event {
	lit := ""
	switch t.im {
	case 1:
		lit = "$"
	case 2:
		lit = "${" + t.iname.s
	case 3:
		lit = "${" + t.iname.s + ":"
	case 4:
		lit = "${" + t.iname.s + ":-" + t.idef.s
	}
	t.im, t.iname, t.idef = 0, text{}, text{}
	return t.emit(lit, lit, rInterpLit, out)
}

// resolve is Variable.resolve over the env main.py L305-311 builds with
// override=True: os.environ, then earlier file keys on top.
func (t *thread) resolve(hasDef bool, out []reader.Event) []reader.Event {
	n, d := t.iname.s, ""
	if hasDef {
		d = t.idef.s
	}
	t.im, t.iname, t.idef = 0, text{}, text{}
	letter, v0, v1, ok := tableGet(t.vars, n)
	if !ok && t.base.s != "" {
		letter, v0, v1, ok = tableGet(t.base, n)
	}
	if ok {
		if letter == 'u' {
			t.unk = true
		}
		return t.emit(v0, v1, rInterpFile, out)
	}
	v0, v1 = d, d
	if n == "LC_ALL" { // the harness's env0 is exactly {LC_ALL: C}
		v0 = "C"
	}
	if isIdent(n) { // env1 sets every identifier word of the file to v1_<word>
		v1 = "v1_" + n
	}
	return t.emit(v0, v1, rInterpEnv, out)
}

func isIdent(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c == '_' || c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || i > 0 && c >= '0' && c <= '9') {
			return false
		}
	}
	return s != ""
}

// emit appends s0 (env0) and s1 (env1) to the value. The env0 bytes are
// emitted: they are the value whenever the key ends up Value.
func (t *thread) emit(s0, s1 string, rule reader.RuleID, out []reader.Event) []reader.Event {
	out = appendBytes(out, s0, rule)
	if !t.lost {
		t.v0 = t.v0.add(s0)
		t.v1 = t.v1.add(s1)
	}
	if t.div {
		return out
	}
	p0, p1 := t.p0+s0, t.p1+s1
	i := 0
	for ; i < len(p0) && i < len(p1); i++ {
		if p0[i] != p1[i] { // a differing byte never becomes equal again
			t.div, t.p0, t.p1 = true, "", ""
			return out
		}
	}
	t.p0, t.p1 = p0[i:], p1[i:]
	return out
}

// The table maps key -> kind letter (v, n, e, u) and the env0/env1 values,
// as length-prefixed fields in one text, so State stays comparable. A key set
// again is moved to the end, so equal histories give equal tables. On the
// newest view of a spilled table a key set again is only appended, so Run
// stays linear: its old entry stays behind, tableGet finds the newest one and
// tableCanon (Canon, replay) drops the others, which gives the moved-to-the-end
// table exactly.
func tableSet(tab text, key string, letter byte, v0, v1 string) text {
	// Sized up front: growing it by appends would allocate several copies of a long value.
	entry := string(appendEntry(make([]byte, 0, len(key)+len(v0)+len(v1)+3*binary.MaxVarintLen64+1), key, letter, v0, v1))
	if _, _, _, ok := tableGet(tab, key); !ok || tab.tip() { // append, keeping the index current
		off, g := len(tab.s), tab.g
		tab = tab.add(entry)
		if tab.g == g && g != nil && g.idx != nil {
			g.idx[key] = off
		}
		return tab
	}
	var b []byte
	rest := tab.s
	for rest != "" {
		k, l, a, c, r := tableNext(rest)
		if k != key {
			b = appendEntry(b, k, l, a, c)
		}
		rest = r
	}
	return text{}.add(string(b) + entry)
}

// tableGet looks key up: through the index on the newest view of a spilled
// table (built on first use), else by a scan.
func tableGet(tab text, key string) (byte, string, string, bool) {
	if tab.tip() {
		g := tab.g
		if g.idx == nil {
			g.idx = map[string]int{}
			for rest := tab.s; rest != ""; {
				k, _, _, _, r := tableNext(rest)
				g.idx[k] = len(tab.s) - len(rest)
				rest = r
			}
		}
		off, ok := g.idx[key]
		if !ok {
			return 0, "", "", false
		}
		_, l, a, c, _ := tableNext(tab.s[off:])
		return l, a, c, true
	}
	var l byte
	var a, c string
	found := false
	for rest := tab.s; rest != ""; {
		k, kl, ka, kc, r := tableNext(rest)
		if k == key { // the last entry of a key is its newest
			l, a, c, found = kl, ka, kc, true
		}
		rest = r
	}
	return l, a, c, found
}

// tableCanon returns tab as a plain text without the stale entries of keys
// set again (see tableSet).
func tableCanon(tab text) text {
	last := map[string]int{}
	n := 0
	for rest := tab.s; rest != ""; n++ {
		k, _, _, _, r := tableNext(rest)
		last[k] = n
		rest = r
	}
	if len(last) == n {
		return tab.plain()
	}
	var b []byte
	i := 0
	for rest := tab.s; rest != ""; i++ {
		k, l, a, c, r := tableNext(rest)
		if last[k] == i {
			b = appendEntry(b, k, l, a, c)
		}
		rest = r
	}
	return text{s: string(b)}
}

func appendEntry(b []byte, key string, letter byte, v0, v1 string) []byte {
	for _, f := range []string{key, v0, v1} {
		b = binary.AppendUvarint(b, uint64(len(f)))
		b = append(b, f...)
	}
	return append(b, letter)
}

func tableNext(tab string) (key string, letter byte, v0, v1, rest string) {
	var f [3]string
	for i := range f {
		n, w := binary.Uvarint([]byte(tab[:min(len(tab), binary.MaxVarintLen64)]))
		f[i], tab = tab[w:w+int(n)], tab[w+int(n):]
	}
	return f[0], tab[0], f[1], f[2], tab[1:]
}

// replay emits a fallback thread's whole table at end of input.
func replay(tab string, out []reader.Event) []reader.Event {
	for tab != "" {
		k, l, v0, _, r := tableNext(tab)
		tab = r
		out = append(out, reader.Event{Op: reader.OpBegin, Key: k, Rule: rReplay})
		kind := reader.Value
		switch l {
		case 'n':
			kind = reader.NoValue
		case 'e':
			kind = reader.Env
		case 'u':
			kind = reader.Unknown
		default:
			out = appendBytes(out, v0, rReplay)
		}
		out = append(out, reader.Event{Op: reader.OpCommit, Kind: kind, Rule: rReplay})
	}
	return out
}

// appendBytes emits s as value bytes: one OpBytes for a run, OpByte for one byte.
func appendBytes(out []reader.Event, s string, rule reader.RuleID) []reader.Event {
	switch len(s) {
	case 0:
		return out
	case 1:
		return append(out, reader.Event{Op: reader.OpByte, B: s[0], Rule: rule})
	}
	return append(out, reader.Event{Op: reader.OpBytes, Key: s, Rule: rule})
}
