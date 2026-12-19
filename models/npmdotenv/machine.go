// Package npmdotenv models npm dotenv 18.0.10 parse(Buffer), the default
// (classic) parser: parseRegex in lib/main.js, L20-56, with the LINE regex at L8:
// https://github.com/motdotla/dotenv/blob/v18.0.10/lib/main.js#L8-L56
//
// Upstream is one global, multiline regex run over the decoded text. This file
// is the same reading as an explicit state machine over bytes:
//
//  1. Buffer.toString(): UTF-8 with WHATWG replacement (one U+FFFD per maximal
//     invalid subpart), L24.  2. CRLF and lone CR become LF, L27.
//  3. LINE.exec in a loop, L30. A match starts at a line start (after LF,
//     U+2028 or U+2029). Its whitespace class is JS \s, which crosses lines.
//     Quoted alternatives are tried before the unquoted one; when no closing
//     quote leaves only whitespace or a comment on its line, the regex
//     backtracks to an escaped quote (\q) or to the unquoted alternative, and
//     the lines after the opening one are read again. The machine keeps the
//     quoted text in its state and replays it through itself in that case.
//  4. trim, strip one pair of outer quotes, and for double quotes expand \n
//     and \r, L37-49. 5. obj[key] = value, so the last duplicate wins and
//     "__proto__" vanishes (it hits the prototype setter), L52.
//
// Fragment boundary. Everything above is modelled exactly, with one exception:
// an unquoted value whose trimmed text holds U+2028 or U+2029 inside commits
// Unknown, because there L43's /m flag lets the quote-strip regex match at
// inner line starts. For the prover, Canon caps unquoted buffers and, where a
// sound bound exists, quoted ones (see Canon): an open quote keeps its whole
// text otherwise, because the replay needs it.
package npmdotenv

import (
	"strings"
	"unicode/utf8"

	"github.com/Nikhils-G/rashomon/reader"
)

// Name is the canonical reader name.
const Name = "npm-dotenv"

// Machine is the npm dotenv model. It implements reader.Machine and reader.Bounded.
type Machine struct{}

func init() { reader.Register(Machine{}) }

func (Machine) Name() string { return Name }

type mode uint8

const (
	mLine     mode = iota // at a line start, inside LINE's leading \s*
	mSkip                 // LINE cannot match from here: wait for the next line start
	mKey                  // reading [\w.-]+
	mAfterKey             // whitespace after the key: "export\s+", or "\s*=" still possible
	mColon                // after "KEY:": ":\s+?" needs exactly one whitespace character
	mValLead              // after the separator, in the quoted alternatives' leading \s*
	mQuoted               // inside a quoted alternative (the hypothesis), or after its closing quote
	mUnquoted             // inside [^#\r\n]+
)

// state is comparable: buffers are strings.
type state struct {
	pend string // bytes of an incomplete UTF-8 sequence
	cr   bool   // the last byte was CR, so a following LF is part of the same line break

	mode       mode
	key        text // the key being read, then the key of the current assignment
	exported   bool // mKey: the export prefix was taken, so "export" is now a plain key
	exportable bool // mAfterKey: the key is "export" and may be the prefix
	sawLT      bool // mAfterKey: the whitespace crossed a line terminator
	sawNL      bool // mValLead, mQuoted: a LF came right after the separator, so the unquoted alternative is empty
	noQuote    bool // mValLead: replaying the unquoted alternative, so a quote is a plain character
	q          byte // mQuoted: the quote; mUnquoted: the first character if it is a quote, else 0
	raw        text // mQuoted: text after the opening quote; mUnquoted with q != 0: the value so far
	close      int  // mQuoted: 1 + index of the closing quote in raw, 0 while open
	ws         text // mUnquoted: pending whitespace (trimmed if the value ends here)
	wsLS       bool // mUnquoted: ws holds U+2028 or U+2029
	unk        bool // mUnquoted: U+2028 or U+2029 inside the value
}

func (Machine) Start() reader.State { return state{} }

func (Machine) Step(s reader.State, b byte, out []reader.Event) (reader.State, []reader.Event) {
	st := s.(state)
	out = st.step(b, out)
	return st, out
}

// StepAll implements reader.Batcher: step over src on one unboxed state.
func (Machine) StepAll(s reader.State, src []byte, out []reader.Event) (reader.State, []reader.Event) {
	st := s.(state)
	for _, b := range src {
		out = st.step(b, out)
	}
	return st, out
}

func (st *state) step(b byte, out []reader.Event) []reader.Event {
	var rs [2]rune
	var n int
	st.pend, rs, n = decodeByte(st.pend, b)
	for _, r := range rs[:n] {
		*st, out = st.normalize(r, out)
	}
	return out
}

func (Machine) End(s reader.State, out []reader.Event) []reader.Event {
	st := s.(state)
	if st.pend != "" { // a sequence cut short by the end of input decodes to one U+FFFD
		st, out = st.normalize(utf8.RuneError, out)
	}
	return st.end(out)
}

// Canon caps the pending buffers of an unquoted value. Trailing whitespace is
// emitted only if more value follows. A quote-first value of more than 2*room+5
// bytes reads as more than room bytes (stripping removes 2 bytes, and an \n
// escape turns 2 bytes into 1), so cutting it keeps the value too long.
//
// It also caps two buffers of a quoted value (mQuoted), except for __proto__
// (whose drop lets later lines matter) and after "KEY=\n" (sawNL: a failed
// quote then commits the empty value and re-reads every line of raw):
//
//   - An open quote whose first room+1 bytes are all plain characters (not
//     whitespace, a quote, '#' or '\') keeps only those. Every way the
//     assignment can end then commits a value that holds them, so one of more
//     than room bytes: (a) the closing quote: the body, and no \n or \r escape
//     can shrink a prefix without '\'; (b) a backtrack: only to an escaped quote,
//     which needs a '\', so beyond the prefix; (c) the unquoted alternative:
//     q + raw up to the first line end or '#', none of which is in the prefix;
//     trim and L43's quote strip (also its /m form, where the model says
//     Unknown) remove only whitespace and quote characters. So the reading is
//     dead at that commit whatever the cut text held (the commit of another key
//     kills too), and the cut state is dead there as well: its raw is the same
//     prefix plus at most the character just read.
//   - After the closing quote, the whitespace that follows it keeps room+1
//     characters. Only the unquoted alternative (c) uses its exact content, and
//     there it is followed by a non-space character, so all of it is emitted
//     in a value: more than room+1 characters make that value too long either
//     way. Committing the body (a), a backtrack's lineRestFits and its replay
//     in mSkip, and any re-read line where it is skipped as blanks do not
//     depend on how many there are.
func (Machine) Canon(s reader.State, room int) reader.State {
	st := s.(state)
	st.ws, st.raw, st.key = st.ws.plain(), st.raw.plain(), st.key.plain()
	if room < 0 {
		room = 0
	}
	switch {
	case st.mode == mQuoted && st.key.s != "__proto__" && !st.sawNL:
		if n := plainPrefix(st.raw.s, room+1); st.close == 0 && n < len(st.raw.s) {
			st.raw = text{s: st.raw.s[:n]}
		}
		if st.close > 0 {
			ws, n := st.raw.s[st.close:], 0
			for i := range ws {
				if n == room+1 {
					st.raw = text{s: st.raw.s[:st.close+i]}
					break
				}
				n++
			}
		}
		return st
	case st.mode != mUnquoted:
		return st
	}
	if len(st.ws.s) > room+1 {
		st.ws = text{s: st.ws.s[:room+1]}
	}
	if st.q != 0 && len(st.raw.s) > 2*room+6 {
		st.raw = text{s: st.raw.s[:2*room+6]}
	}
	return st
}

// plainPrefix returns the length of the shortest prefix of s that holds at
// least want bytes, all in plain characters: ones that no reading of a quoted
// value can drop, shrink or end at (not whitespace, a quote, '#' or '\\'; a
// character is emitted as its UTF-8 bytes). It returns len(s) if there is none.
func plainPrefix(s string, want int) int {
	for i, r := range s {
		if i >= want {
			return i
		}
		if isSpace(r) || isQuote(r) || r == '#' || r == '\\' {
			return len(s)
		}
	}
	return len(s)
}

// normalize applies L27: "\r\n" and a lone "\r" both become "\n".
func (st state) normalize(r rune, out []reader.Event) (state, []reader.Event) {
	if r == '\n' && st.cr {
		st.cr = false
		return st, out
	}
	st.cr = r == '\r'
	if r == '\r' {
		r = '\n'
	}
	return st.feed(r, out)
}

// reset keeps the decoder fields and clears the parse fields, so equal parse
// situations are equal states.
func (st state) reset(m mode) state { return state{pend: st.pend, cr: st.cr, mode: m} }

// feed runs one decoded, normalized character through the LINE regex.
func (st state) feed(r rune, out []reader.Event) (state, []reader.Event) {
	switch st.mode {
	case mLine:
		switch {
		case isSpace(r):
		case isKey(r):
			st.mode, st.key = mKey, text{s: string(r)}
		default:
			st.mode = mSkip
		}
	case mSkip:
		if isLT(r) {
			st.mode = mLine
		}
	case mKey:
		switch {
		case isKey(r):
			st.key = st.key.add(string(r)) // add, not +=: a long key would be copied once per byte
		case r == '=':
			return st.begin(out)
		case r == ':':
			st.mode = mColon
		case isSpace(r):
			st.mode, st.sawLT = mAfterKey, isLT(r)
			st.exportable = st.key.s == "export" && !st.exported
		default:
			st.mode = mSkip
		}
	case mAfterKey:
		switch {
		case isSpace(r):
			st.sawLT = st.sawLT || isLT(r)
		case r == '=': // \s*= may cross lines: "A\n=b" sets A
			return st.begin(out)
		case isKey(r) && (st.exportable || st.sawLT):
			// Either "export\s+" was the prefix, or this match failed after its
			// whitespace crossed a line, and LINE matches afresh from that line,
			// where "export" may be a prefix again.
			exported := st.exportable && !st.sawLT
			st = st.reset(mKey)
			st.key, st.exported = text{s: string(r)}, exported
		default:
			st.mode = mSkip
		}
	case mColon:
		if isSpace(r) { // ":\s+?" takes exactly one character, even a LF
			return st.begin(out)
		}
		st.mode = mSkip
	case mValLead:
		switch {
		case r == '\n':
			st.sawNL = true
		case isSpace(r):
		case isQuote(r) && !st.noQuote:
			st.mode, st.q, st.raw, st.close = mQuoted, byte(r), text{}, 0
		case r == '#':
			out = st.commitEmpty(out)
			st = st.reset(mSkip)
		case st.sawNL:
			// The quoted alternatives failed and [^#\r\n]+ cannot start at a LF:
			// the value is empty and LINE matches afresh on a later line.
			out = st.commitEmpty(out)
			return st.reset(mLine).feed(r, out)
		default:
			st.mode, st.sawNL, st.noQuote = mUnquoted, false, false
			if isQuote(r) {
				st.q, st.raw = byte(r), text{s: string(r)}
			} else {
				out = emit(out, string(r), ruleUnquoted)
			}
		}
	case mUnquoted:
		switch {
		case r == '\n' || r == '#':
			out = st.finishUnquoted(out)
			if r == '#' {
				return st.reset(mSkip), out
			}
			return st.reset(mLine), out
		case isSpace(r):
			st.ws = st.ws.add(string(r))
			st.wsLS = st.wsLS || isLT(r)
		default:
			if st.ws.s != "" {
				// the blank run and r are one run of value bytes
				st.unk = st.unk || st.wsLS
				ws := st.ws.s
				st.ws, st.wsLS = text{}, false
				return st.putUnquoted(ws+string(r), out)
			}
			st, out = st.putUnquoted(string(r), out)
		}
	case mQuoted:
		if st.close == 0 {
			if r == rune(st.q) && !strings.HasSuffix(st.raw.s, `\`) {
				st.close = len(st.raw.s) + 1
			}
			st.raw = st.raw.add(string(r))
			return st, out
		}
		switch {
		case isLT(r) || r == '#':
			out = st.commitBody(st.raw.s[:st.close-1], ruleQuoted, out)
			if r == '#' {
				return st.reset(mSkip), out
			}
			return st.reset(mLine), out
		case isSpace(r):
			st.raw = st.raw.add(string(r))
		default:
			st.raw = st.raw.add(string(r))
			return st.fallback(out, false)
		}
	}
	return st, out
}

// end handles the end of input.
func (st state) end(out []reader.Event) []reader.Event {
	switch st.mode {
	case mValLead:
		out = st.commitEmpty(out)
	case mUnquoted:
		out = st.finishUnquoted(out)
	case mQuoted:
		if st.close > 0 {
			out = st.commitBody(st.raw.s[:st.close-1], ruleQuoted, out)
		} else {
			_, out = st.fallback(out, true)
		}
	}
	return out
}

// fallback runs when the quoted alternative cannot end at the first unescaped
// closing quote (something other than whitespace or a comment follows it on its
// line), or the input ended before one. The regex then backtracks: first to the
// furthest escaped quote \q whose line rest fits, else to [^#\r\n]+ from just
// after the separator. Either way the text after that point is read again.
func (st state) fallback(out []reader.Event, eof bool) (state, []reader.Event) {
	body := st.raw.s
	if st.close > 0 {
		body = st.raw.s[:st.close-1]
	}
	for i := len(body) - 1; i >= 1; i-- {
		if body[i] == st.q && body[i-1] == '\\' && lineRestFits(st.raw.s[i+1:], eof) {
			out = st.commitBody(body[:i], ruleBacktrack, out)
			return st.reset(mSkip).replay(st.raw.s[i+1:], out, eof)
		}
	}
	text := string(st.q) + st.raw.s
	if st.sawNL {
		text = "\n" + text
	}
	ns := st.reset(mValLead)
	ns.key, ns.noQuote = st.key, true
	return ns.replay(text, out, eof)
}

func (st state) replay(text string, out []reader.Event, eof bool) (state, []reader.Event) {
	j := joiner{out: out}
	for _, r := range text {
		st, j.ev = st.feed(r, j.ev[:0])
		j.add()
	}
	if eof {
		j.ev = st.end(j.ev[:0])
		j.add()
	}
	return st, j.flush()
}

// joiner joins the value bytes of one burst (text read again in one call)
// into one OpBytes per run with the same rule, so a 2 MB value is one event,
// not two million. Each step's events go into ev, then add moves them to out.
type joiner struct {
	out, ev []reader.Event
	b       []byte
	rule    reader.RuleID
}

func (j *joiner) add() {
	for _, e := range j.ev {
		switch {
		case e.Op != reader.OpByte && e.Op != reader.OpBytes:
			j.out = append(j.flush(), e)
			continue
		case len(j.b) > 0 && e.Rule != j.rule:
			j.flush()
		}
		j.rule = e.Rule
		if e.Op == reader.OpByte {
			j.b = append(j.b, e.B)
		} else {
			j.b = append(j.b, e.Key...)
		}
	}
}

func (j *joiner) flush() []reader.Event {
	j.out, j.b = emit(j.out, string(j.b), j.rule), j.b[:0]
	return j.out
}

// lineRestFits reports whether LINE's tail \s*(?:#.*)?$ matches right after a
// closing quote: only non-terminator whitespace, then '#', a line terminator,
// or (at end of input) nothing.
func lineRestFits(rest string, eof bool) bool {
	for _, r := range rest {
		switch {
		case isLT(r) || r == '#':
			return true
		case !isSpace(r):
			return false
		}
	}
	return eof
}

func (st state) begin(out []reader.Event) (state, []reader.Event) {
	out = append(out, reader.Event{Op: reader.OpBegin, Key: st.key.s, Rule: ruleLine})
	key := st.key
	st = st.reset(mValLead)
	st.key = key
	return st, out
}

func (st state) putUnquoted(s string, out []reader.Event) (state, []reader.Event) {
	if st.q != 0 {
		st.raw = st.raw.add(s)
		return st, out
	}
	return st, emit(out, s, ruleUnquoted)
}

func (st state) finishUnquoted(out []reader.Event) []reader.Event {
	if st.unk {
		return st.commit(reader.Unknown, ruleInnerLS, out)
	}
	if st.q == 0 {
		return st.commit(reader.Value, ruleUnquoted, out)
	}
	v := st.raw.s // a quote-first value: L43 strips the pair only if it also ends with that quote
	if len(v) >= 2 && v[len(v)-1] == st.q {
		v = v[1 : len(v)-1]
	}
	return st.commitBody(v, ruleUnquoted, out)
}

// commitBody emits a value whose trimmed text started with st.q (L40) and
// commits it. Only a double quote expands \n and \r (L46-49). One left-to-right
// pass equals upstream's two replaces: a \n match and a \r match never overlap.
func (st state) commitBody(v string, rule reader.RuleID, out []reader.Event) []reader.Event {
	// Plain runs go out as one event each; a run of escapes is collected first.
	var esc []byte
	start := 0
	for i := 0; i < len(v); i++ {
		if st.q == '"' && v[i] == '\\' && i+1 < len(v) && (v[i+1] == 'n' || v[i+1] == 'r') {
			out = emit(out, v[start:i], rule)
			b := byte('\n')
			if v[i+1] == 'r' {
				b = '\r'
			}
			esc = append(esc, b)
			i++
			start = i + 1
			continue
		}
		if len(esc) > 0 {
			out, esc = emit(out, string(esc), ruleEscape), esc[:0]
		}
	}
	if len(esc) > 0 {
		out = emit(out, string(esc), ruleEscape)
	}
	return st.commit(reader.Value, rule, emit(out, v[start:], rule))
}

func (st state) commitEmpty(out []reader.Event) []reader.Event {
	return st.commit(reader.Value, ruleEmpty, out)
}

func (st state) commit(k reader.Kind, rule reader.RuleID, out []reader.Event) []reader.Event {
	if st.key.s == "__proto__" {
		return append(out, reader.Event{Op: reader.OpDrop, Rule: ruleProto})
	}
	return append(out, reader.Event{Op: reader.OpCommit, Kind: k, Rule: rule})
}

// emit appends s as value bytes: one OpBytes for a run, OpByte for one byte.
func emit(out []reader.Event, s string, rule reader.RuleID) []reader.Event {
	switch len(s) {
	case 0:
		return out
	case 1:
		return append(out, reader.Event{Op: reader.OpByte, B: s[0], Rule: rule})
	}
	return append(out, reader.Event{Op: reader.OpBytes, Key: s, Rule: rule})
}

// isSpace is JS \s and String.prototype.trim's set: WhiteSpace (Zs, TAB, VT, FF,
// U+FEFF) and LineTerminator. U+0085 and U+180E are not in it.
func isSpace(r rune) bool {
	switch r {
	case '\t', '\n', '\v', '\f', '\r', ' ', 0xA0, 0x1680, 0x2028, 0x2029, 0x202F, 0x205F, 0x3000, 0xFEFF:
		return true
	}
	return r >= 0x2000 && r <= 0x200A
}

// isLT: where JS ^ and $ (with /m) and . stop. CR never gets here (L27).
func isLT(r rune) bool { return r == '\n' || r == 0x2028 || r == 0x2029 }

// isKey is [\w.-]: JS \w is ASCII only.
func isKey(r rune) bool {
	return r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' || r == '.' || r == '-'
}

func isQuote(r rune) bool { return r == '\'' || r == '"' || r == '`' }

// decodeByte is the WHATWG UTF-8 decoder that Buffer.toString() uses: a
// sequence cut short becomes one U+FFFD and the byte that cut it is decoded
// again. It returns the pending bytes and the decoded characters (0 to 2).
func decodeByte(pend string, b byte) (string, [2]rune, int) {
	if pend == "" {
		switch {
		case b < 0x80:
			return "", [2]rune{rune(b)}, 1
		case b >= 0xC2 && b <= 0xF4:
			return string([]byte{b}), [2]rune{}, 0
		}
		return "", [2]rune{utf8.RuneError}, 1
	}
	lo, hi := byte(0x80), byte(0xBF)
	if len(pend) == 1 {
		switch pend[0] {
		case 0xE0:
			lo = 0xA0
		case 0xED:
			hi = 0x9F
		case 0xF0:
			lo = 0x90
		case 0xF4:
			hi = 0x8F
		}
	}
	if b < lo || b > hi {
		p, rs, n := decodeByte("", b)
		return p, [2]rune{utf8.RuneError, rs[0]}, 1 + n
	}
	pend += string([]byte{b})
	need := 2
	if pend[0] >= 0xF0 {
		need = 4
	} else if pend[0] >= 0xE0 {
		need = 3
	}
	if len(pend) < need {
		return pend, [2]rune{}, 0
	}
	r, _ := utf8.DecodeRuneInString(pend)
	return "", [2]rune{r}, 1
}
