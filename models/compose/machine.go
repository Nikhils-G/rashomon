// Package compose models how Docker Compose 2.40.3 reads a service env_file:
// compose-go v2.9.1 dotenv/parser.go (statement, key, quotes, escapes),
// dotenv/godotenv.go (BOM, lookup order) and template/template.go
// (interpolation), on the path types/project.go#L676-L708 takes.
// https://github.com/compose-spec/compose-go/blob/v2.9.1/dotenv/parser.go
//
// The upstream parser works on the whole string; this machine reads it byte by
// byte in two layers. Layer 1 finds statements, keys and the value text (after
// the unquoted comment cut and trim, or after the double-quote escape pass).
// Layer 2 (t*) runs the interpolation pattern over that text as it arrives.
//
// Fragment. Exact: BOM, Unicode spaces, comments, export, every key character
// rule and key error, bare keys named like identifiers (Env), the final line
// without a terminator (empty key), unquoted values with " #" and trailing
// Unicode trim, both quote kinds across lines, every escape and octal form,
// unterminated quotes, $$, a literal $, $NAME, ${NAME}, ${NAME-d}, ${NAME:-d},
// ${NAME+}, ${NAME:+}, ${NAME+alt} before any assignment, and every invalid
// ${ (all rejects). ${NAME?e} and ${NAME:?e} before any assignment: env0
// refuses the file and env1 accepts it, so the model emits OpEnvRefuse at the
// end (every key becomes Env; a key committed Unknown stays Unknown). A NAME over wire.MaxEnv1Name bytes is unset in env1 too: a reject.
// Unknown (committed for the key, never guessed):
//   - ${NAME?e} and ${NAME:?e} once an earlier assignment exists (it may set NAME);
//   - '{' inside a default or alternate (brace counting skips a byte);
//   - ${NAME+alt} with a non-empty alt once an earlier assignment exists;
//   - U+017F or U+212A where a name could start or go on ((?i) folds them to s, k);
//   - in double quotes, an octal escape that gives [A-Za-z0-9_] where a name
//     could start or go on, or inside an alternate: the name it builds may be no
//     word of the file, which env1 then leaves unset;
//   - a bare key that is not [A-Za-z_][A-Za-z0-9_]* (env1 may not set it).
//
// Unknown for the whole file (OpUnknown): a ${NAME:?e} once an earlier
// assignment exists, a ${NAME?e} the model stopped following, and a '?' in the
// rest of a value it stopped following. Each may refuse the file in env0 alone,
// which makes every other key Env.
//
// A bare identifier key over 1024 bytes is unset in both environments: no key.
//
// Not modelled: an env0 value that happens to equal env1's "v1_<name>" text.
package compose

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/Nikhils-G/rashomon/reader"
)

// Name is the canonical reader name.
const Name = "compose"

const bom = "\xEF\xBB\xBF"

type phase uint8

const (
	pBOM      phase = iota // the first bytes may be one UTF-8 BOM
	pStart                 // skipping Unicode space before a statement
	pComment               // skipping to the end of the line
	pKey                   // reading a key
	pExportSp              // after "export" + \s: dropping isSpace
	pVal0                  // after the key terminator: dropping isSpace
	pUnq                   // unquoted value
	pQuote                 // inside ' or "
	pDead                  // the file was refused
)

// Template (layer 2) states.
type tstate uint8

const (
	t0       tstate = iota
	tDollar         // after $
	tName           // inside $NAME
	tBrace          // after ${
	tBName          // inside ${NAME
	tColon          // after ${NAME:
	tDefault        // inside the default of ${NAME-... or ${NAME:-...
	tAlt            // after ${NAME+ or ${NAME:+, nothing yet
	tAltSet         // inside a non-empty alternate
	tReq            // inside the message of ${NAME?... or ${NAME:?...
	tSkip           // the key is Unknown: interpolation is no longer followed
)

// state is comparable: every buffer is a string.
type state struct {
	ph    phase
	bom   uint8         // BOM bytes matched so far
	part  string        // incomplete UTF-8 rune
	key   text          // key bytes (pKey), then the key being assigned
	exp   bool          // "export" was already stripped in this statement
	ws    text          // unquoted: trailing whitespace not yet known to stay
	q     byte          // the open quote
	esc   bool          // the previous quoted byte was an unescaped backslash
	octOn bool          // double quote: inside \0 + digits
	oct   string        // the digits after \0 (at most 3)
	fb    string        // a possible U+017F or U+212A where a name may go on
	fbr   reader.RuleID // the rule of fb's first byte
	t     tstate
	kind  reader.Kind   // Value, Env or Unknown, for the current value
	why   reader.RuleID // the rule that set kind
	def   bool          // an earlier statement assigned a key
	defs  text          // set of the keys assigned so far (env0 finds them in the file)
	name  string        // the ${NAME so far, capped at maxName+1 bytes
	req   uint8         // tReq: 1 for '?', 2 for ':?'
	ref   bool          // a ${NAME?e} refuses the file in env0 only
	maybe bool          // a ${NAME?e} may refuse the file in env0 only: OpUnknown at the end
}

// maxName is wire.MaxEnv1Name: env1 sets no name longer than this.
const maxName = 1024

// Machine is the compose model.
type Machine struct{}

func init() { reader.Register(Machine{}) }

func (Machine) Name() string { return Name }

func (Machine) Start() reader.State { return state{} }

func (Machine) Step(st reader.State, b byte, out []reader.Event) (reader.State, []reader.Event) {
	s := st.(state)
	out = s.step(b, out)
	return s, out
}

// StepAll implements reader.Batcher: step over src on one unboxed state.
func (Machine) StepAll(st reader.State, src []byte, out []reader.Event) (reader.State, []reader.Event) {
	s := st.(state)
	for _, b := range src {
		out = s.step(b, out)
	}
	return s, out
}

func (Machine) End(st reader.State, out []reader.Event) []reader.Event {
	s := st.(state)
	return s.end(out)
}

// Canon caps the pending trailing whitespace. Its tail is kept because a last
// byte ' ' decides whether a following '#' starts a comment.
func (Machine) Canon(st reader.State, room int) reader.State {
	s := st.(state)
	if len(s.ws.s) > room+1 {
		s.ws = text{s: s.ws.s[len(s.ws.s)-(room+1):]}
	}
	s.ws, s.defs, s.key = s.ws.plain(), s.defs.plain(), s.key.plain()
	return s
}

func runeBased(p phase) bool { return p >= pStart && p != pComment && p != pQuote && p != pDead }

func (s *state) step(b byte, out []reader.Event) []reader.Event {
	switch s.ph {
	case pDead:
		return out
	case pBOM:
		if b == bom[s.bom] {
			if s.bom++; s.bom == 3 {
				s.ph = pStart
			}
			return out
		}
		return s.replayBOM(int(b), out)
	case pComment:
		if b == '\n' {
			s.ph = pStart
		}
		return out
	case pQuote:
		return s.quote(b, out)
	}
	s.part += string([]byte{b}) // not string(b): that would encode b as a rune
	for s.part != "" && runeBased(s.ph) && utf8.FullRuneInString(s.part) {
		r, n := utf8.DecodeRuneInString(s.part)
		rb := s.part[:n]
		s.part = s.part[n:]
		out = s.rune(r, rb, out)
	}
	if s.part != "" && !runeBased(s.ph) {
		rest := s.part
		s.part = ""
		for i := 0; i < len(rest); i++ {
			out = s.step(rest[i], out)
		}
	}
	return out
}

// replayBOM feeds the bytes of a partial BOM as data (only an exact BOM is
// stripped: dotenv/godotenv.go#L56-L58), then b if b >= 0.
func (s *state) replayBOM(b int, out []reader.Event) []reader.Event {
	pre := bom[:s.bom]
	s.ph, s.bom = pStart, 0
	for i := 0; i < len(pre); i++ {
		out = s.step(pre[i], out)
	}
	if b >= 0 {
		out = s.step(byte(b), out)
	}
	return out
}

func (s *state) end(out []reader.Event) []reader.Event {
	if s.ph == pBOM {
		out = s.replayBOM(-1, out)
	}
	// An incomplete rune at the end is invalid: each byte decodes as U+FFFD.
	for s.part != "" && runeBased(s.ph) {
		rb := s.part[:1]
		s.part = s.part[1:]
		out = s.rune(utf8.RuneError, rb, out)
	}
	switch s.ph {
	case pKey:
		// No terminator: the loop ends with key "" and the whole text as value.
		out = append(out, reader.Event{Op: reader.OpBegin, Key: "", Rule: ruleEOFKey})
		v := strings.TrimRightFunc(s.key.s, unicode.IsSpace)
		out = appendBytes(out, v, ruleEOFKey)
		out = append(out, reader.Event{Op: reader.OpCommit, Kind: reader.Value, Rule: ruleEOFKey})
	case pExportSp:
		out = s.reject(ruleExportEOF, out)
	case pVal0, pUnq:
		out = s.finish(ruleCommit, out)
	case pQuote:
		out = s.reject(ruleUnterminated, out)
	}
	// Every key becomes Env; reader.Run keeps a key committed Unknown Unknown.
	if s.ref && s.ph != pDead {
		out = append(out, reader.Event{Op: reader.OpEnvRefuse, Rule: ruleRequired})
	}
	if s.maybe && s.ph != pDead {
		out = append(out, reader.Event{Op: reader.OpUnknown, Rule: ruleRequired})
	}
	return out
}

// isSpace is parser.go#L280-L285: Unicode space without the line break.
func isSpace(r rune) bool {
	switch r {
	case '\t', '\v', '\f', '\r', ' ', 0x85, 0xA0:
		return true
	}
	return false
}

func (s *state) rune(r rune, rb string, out []reader.Event) []reader.Event {
	switch s.ph {
	case pStart:
		if unicode.IsSpace(r) {
			return out
		}
		if r == '#' {
			s.ph = pComment
			return out
		}
		s.ph, s.key, s.exp = pKey, text{}, false
		return s.keyRune(r, rb, out)
	case pExportSp:
		if isSpace(r) {
			return out
		}
		s.ph = pKey
		return s.keyRune(r, rb, out)
	case pKey:
		return s.keyRune(r, rb, out)
	case pVal0:
		if isSpace(r) {
			return out
		}
		if r == '"' || r == '\'' {
			s.ph, s.q = pQuote, byte(r)
			return out
		}
		s.ph = pUnq
		return s.unq(r, rb, out)
	case pUnq:
		return s.unq(r, rb, out)
	}
	return out
}

func (s *state) keyRune(r rune, rb string, out []reader.Event) []reader.Event {
	// ^export\s+ (RE2 \s is [\t\n\f\r ]) is stripped once per statement.
	if !s.exp && s.key.s == "export" && (r == ' ' || r == '\t' || r == '\n' || r == '\f' || r == '\r') {
		s.exp, s.key, s.ph = true, text{}, pExportSp
		return s.rune(r, rb, out)
	}
	switch {
	case r == '=' || r == ':' || r == '\n':
		key := strings.TrimRightFunc(s.key.s, unicode.IsSpace)
		if strings.Contains(key, " ") {
			return s.reject(ruleKeySpace, out)
		}
		if r == '\n' {
			s.ph = pStart
			return s.inherit(key, out)
		}
		s.ph, s.key = pVal0, text{s: key}
		s.ws, s.esc, s.octOn, s.oct, s.fb = text{}, false, false, "", ""
		s.t, s.kind, s.why = t0, reader.Value, ""
		return append(out, reader.Event{Op: reader.OpBegin, Key: key, Rule: ruleKey})
	case isSpace(r) || r == '_' || r == '.' || r == '-' || r == '[' || r == ']' ||
		unicode.IsLetter(r) || unicode.IsNumber(r):
		s.key = s.key.add(rb) // add, not +=: a long key would be copied once per byte
		return out
	}
	return s.reject(ruleKeyChar, out)
}

// inherit handles a bare key. env0 sets nothing and env1 sets every identifier.
func (s *state) inherit(key string, out []reader.Event) []reader.Event {
	if key == "" || isIdent(key) && len(key) > maxName {
		return out // nothing sets the empty name; env1 sets no name this long
	}
	kind, rule := reader.Env, ruleInherit
	if !isIdent(key) {
		kind, rule = reader.Unknown, ruleInheritOdd
	}
	return append(out,
		reader.Event{Op: reader.OpBegin, Key: key, Rule: rule},
		reader.Event{Op: reader.OpCommit, Kind: kind, Rule: rule})
}

func isIdent(k string) bool {
	for i := 0; i < len(k); i++ {
		c := k[i]
		if !(c == '_' || c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || i > 0 && c >= '0' && c <= '9') {
			return false
		}
	}
	return k != ""
}

func (s *state) unq(r rune, rb string, out []reader.Event) []reader.Event {
	switch {
	case r == '\n':
		s.ph = pStart
		return s.finish(ruleCommit, out)
	case r == '#' && strings.HasSuffix(s.ws.s, " "):
		s.ph = pComment
		return s.finish(ruleComment, out)
	case unicode.IsSpace(r):
		s.ws = s.ws.add(rb)
		return out
	}
	// Bytes go through the template machine one by one until it is back in t0
	// with no pending fold letter; from there every byte up to a '$' is literal
	// (tbyte in t0), so the rest of the blank run, and r without a '$', go out as one run.
	ws := s.ws.s
	s.ws = text{}
	for len(ws) > 0 && (s.t != t0 || s.fb != "") && s.ph != pDead {
		out = s.tfeed(ws[0], ruleUnquoted, out)
		ws = ws[1:]
	}
	if s.ph == pDead {
		return out // refused: the rest of the run would only repeat the OpReject
	}
	if s.t == t0 && s.fb == "" {
		if !strings.Contains(rb, "$") {
			ws, rb = ws+rb, ""
		}
		if s.kind == reader.Value {
			out = appendBytes(out, ws, ruleUnquoted)
		}
	}
	for i := 0; i < len(rb); i++ {
		out = s.tfeed(rb[i], ruleUnquoted, out)
	}
	return out
}

// finish ends the value text (pending whitespace is trailing, so dropped) and
// commits the assignment, with rule end unless a template rule set its kind.
func (s *state) finish(end reader.RuleID, out []reader.Event) []reader.Event {
	s.ws = text{}
	out = s.tend(out)
	if s.ph == pDead {
		return out
	}
	rule := s.why
	if rule == "" {
		rule = end
	}
	s.def = true
	s.defs = addSet(s.defs, s.key.s)
	return append(out, reader.Event{Op: reader.OpCommit, Kind: s.kind, Rule: rule})
}

func (s *state) quote(b byte, out []reader.Event) []reader.Event {
	if s.octOn {
		if b >= '0' && b <= '9' && len(s.oct) < 3 {
			if s.oct += string([]byte{b}); len(s.oct) == 3 {
				out = s.octal(out)
			}
			return out
		}
		if out = s.octal(out); s.ph == pDead {
			return out
		}
	}
	if s.esc {
		s.esc = false
		if b == s.q {
			return s.qbyte(b, ruleQuoteEscape, out)
		}
		if s.q == '\'' {
			return s.qbyte(b, ruleSquote, s.qbyte('\\', ruleSquote, out))
		}
		switch b {
		case 'a', 'b', 'f', 'n', 'r', 't', 'v':
			return s.tfeed("\a\b\f\n\r\t\v"[strings.IndexByte("abfnrtv", b)], ruleEscape, out)
		case '\\':
			return s.tfeed('\\', ruleEscape, out)
		case '$':
			return s.tfeed('$', ruleEscape, s.tfeed('$', ruleEscape, out))
		case '0':
			s.octOn, s.oct = true, ""
			return out
		}
		return s.tfeed(b, ruleDquote, s.tfeed('\\', ruleDquote, out))
	}
	switch b {
	case s.q:
		s.ph = pStart
		return s.finish(ruleCommit, out)
	case '\\':
		s.esc = true
		return out
	}
	rule := ruleDquote
	if s.q == '\'' {
		rule = ruleSquote
	}
	return s.qbyte(b, rule, out)
}

// qbyte adds one byte of quoted text: as is for ', through interpolation for ".
func (s *state) qbyte(b byte, rule reader.RuleID, out []reader.Event) []reader.Event {
	if s.q == '\'' {
		return s.emit(b, rule, out)
	}
	return s.tfeed(b, rule, out)
}

// octal resolves \0 + digits like strconv.UnquoteChar on \ + digits: exactly
// three octal digits up to 377 give that code point, encoded as UTF-8. Any
// other form is \ + digits: expandEscapes returns the match after it dropped
// the 0 (parser.go#L226-L243).
func (s *state) octal(out []reader.Event) []reader.Event {
	d := s.oct
	s.octOn, s.oct = false, ""
	// An invalid form keeps the rewritten match: "\0" + d minus its "0".
	text := `\` + d
	if len(d) == 3 {
		v, ok := 0, true
		for i := 0; i < 3; i++ {
			ok = ok && d[i] <= '7'
			v = v*8 + int(d[i]-'0')
		}
		if ok && v <= 255 {
			if v < 0x80 && s.buildsName(byte(v)) {
				s.setUnknown(ruleOctalName)
				return out
			}
			text = string(rune(v))
		}
	}
	for i := 0; i < len(text); i++ {
		out = s.tfeed(text[i], ruleOctal, out)
	}
	return out
}

func (s *state) emit(b byte, rule reader.RuleID, out []reader.Event) []reader.Event {
	if s.kind != reader.Value {
		return out
	}
	return append(out, reader.Event{Op: reader.OpByte, B: b, Rule: rule})
}

func (s *state) setEnv(rule reader.RuleID) {
	if s.kind == reader.Value {
		s.kind, s.why = reader.Env, rule
	}
}

// setUnknown stops following the value. Inside ${NAME?e} the refusal it may
// still give is no longer known, so the whole file becomes Unknown.
func (s *state) setUnknown(rule reader.RuleID) {
	s.maybe = s.maybe || s.t == tReq
	s.kind, s.why, s.t = reader.Unknown, rule, tSkip
}

// buildsName reports whether an octal escape's byte b would start or go on a
// name (in an alternate too: the model does not follow names there). Env1 sets
// only words of the file, and a name built this way may be none.
func (s *state) buildsName(b byte) bool {
	switch s.t {
	case tDollar, tBrace:
		return nameStart(b)
	case tName, tBName, tAlt, tAltSet:
		return nameChar(b)
	}
	return false
}

func (s *state) reject(rule reader.RuleID, out []reader.Event) []reader.Event {
	s.ph = pDead
	return append(out, reader.Event{Op: reader.OpReject, Rule: rule})
}

func nameStart(b byte) bool { return b == '_' || b >= 'A' && b <= 'Z' || b >= 'a' && b <= 'z' }
func nameChar(b byte) bool  { return nameStart(b) || b >= '0' && b <= '9' }

// fold: lead bytes of U+017F (C5 BF) and U+212A (E2 84 AA), the only
// non-ASCII runes (?i)[_a-z] matches (checked over U+0080..U+2FFFF).
func fold(b byte) bool { return b == 0xC5 || b == 0xE2 }

const fold1, fold2 = "\xC5\xBF", "\xE2\x84\xAA"

// tfeed runs one byte of value text through the interpolation pattern
// template/template.go#L39-L50. A braced form with an operator ends at the
// first '}' when its default holds no '{' (getFirstBraceClosingIndex, L255),
// and the rest is interpolated again, which equals scanning on (L193-L204).
func (s *state) tfeed(b byte, rule reader.RuleID, out []reader.Event) []reader.Event {
	if s.fb == "" {
		return s.tbyte(b, rule, true, out)
	}
	s.fb += string([]byte{b})
	switch {
	case s.fb == fold1 || s.fb == fold2:
		s.fb = ""
		s.setUnknown(ruleFold)
		return out
	case strings.HasPrefix(fold2, s.fb):
		return out
	}
	return s.unfold(out)
}

// unfold replays pending bytes that turned out not to be a folding letter.
func (s *state) unfold(out []reader.Event) []reader.Event {
	pend, rule := s.fb, s.fbr
	s.fb = ""
	out = s.tbyte(pend[0], rule, false, out)
	for i := 1; i < len(pend) && s.ph != pDead; i++ {
		out = s.tfeed(pend[i], rule, out)
	}
	return out
}

// tbyte is tfeed without the pending fold bytes; mayFold is false on replay.
func (s *state) tbyte(b byte, rule reader.RuleID, mayFold bool, out []reader.Event) []reader.Event {
	if mayFold && fold(b) && (s.t == tDollar || s.t == tName || s.t == tBrace || s.t == tBName) {
		s.fb, s.fbr = string([]byte{b}), rule
		return out
	}
	switch s.t {
	case t0:
		if b == '$' {
			s.t = tDollar
			return out
		}
		return s.emit(b, rule, out)
	case tDollar:
		switch {
		case b == '$':
			s.t = t0
			return s.emit('$', ruleDollarEsc, out)
		case b == '{':
			s.t = tBrace
		case nameStart(b):
			s.setEnv(ruleVar)
			s.t = tName
		default:
			s.t = t0
			return s.tfeed(b, rule, s.emit('$', ruleDollarLit, out))
		}
	case tName:
		switch {
		case nameChar(b):
		default:
			s.t = t0
			return s.tfeed(b, rule, out)
		}
	case tBrace:
		switch {
		case nameStart(b):
			s.t, s.name = tBName, string([]byte{b})
		default:
			return s.reject(ruleInvalid, out)
		}
	case tBName, tColon:
		switch {
		case s.t == tBName && nameChar(b):
			if len(s.name) <= maxName {
				s.name += string([]byte{b})
			}
		case s.t == tBName && b == '}':
			s.setEnv(ruleVar)
			s.t = t0
		case s.t == tBName && b == ':':
			s.t = tColon
		case b == '-':
			s.setEnv(ruleDefault)
			s.t = tDefault
		case b == '+':
			s.t = tAlt
		case b == '?':
			s.req = 1
			if s.t == tColon {
				s.req = 2
			}
			s.t = tReq
		default:
			return s.reject(ruleInvalid, out)
		}
	case tSkip:
		// Not followed, but a '?' here may be a ${NAME?e} that refuses in env0 only.
		s.maybe = s.maybe || b == '?'
	case tDefault, tAlt, tAltSet, tReq:
		switch b {
		case '}':
			if s.t == tReq {
				// The message holds no '{', so substituting it cannot fail.
				// Lookup order: environment, then earlier keys of the file.
				switch {
				case inSet(s.defs, s.name):
					if s.req == 2 { // ':?' with an earlier value that may be empty
						s.setUnknown(ruleRequired)
						return out
					}
					s.setEnv(ruleRequired) // both environments find NAME
				case len(s.name) > maxName: // unset in env1 too
					return s.reject(ruleRequired, out)
				default:
					s.setEnv(ruleRequired)
					s.ref = true
				}
			}
			s.t = t0
		case '{':
			s.setUnknown(ruleNested)
		case '\n': // '.' does not match a newline, so no closing brace can follow
			return s.reject(ruleInvalid, out)
		default:
			if s.t == tAlt {
				// env0 (unset) gives "", env1 gives the non-empty alternate.
				if s.def {
					s.setUnknown(ruleAltDef)
					return out
				}
				s.setEnv(ruleAlt)
				s.t = tAltSet
			}
		}
	}
	return out
}

// tend ends the value text: a trailing $ is literal, an open ${ is invalid.
func (s *state) tend(out []reader.Event) []reader.Event {
	if s.fb != "" {
		out = s.unfold(out)
		if s.ph == pDead {
			return out
		}
	}
	t := s.t
	s.t = t0
	switch t {
	case tDollar:
		return s.emit('$', ruleDollarLit, out)
	case tBrace, tBName, tColon, tDefault, tAlt, tAltSet, tReq:
		return s.reject(ruleInvalid, out)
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
