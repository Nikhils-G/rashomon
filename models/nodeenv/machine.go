// Package nodeenv models the Node.js 24.19.0 built-in .env parser (node --env-file,
// util.parseEnv) as a byte state machine. It mirrors Dotenv::ParseContent in
// https://github.com/nodejs/node/blob/v24.19.0/src/node_dotenv.cc#L127-L304 and, for
// files that are not clean UTF-8, Dotenv::SetEnvironment (#L67-L85) plus
// RealEnvStore::Set in https://github.com/nodejs/node/blob/v24.19.0/src/node_env_var.cc#L144-L157,
// because the harness (oracle/js/harness.js) reads those files with the real
// `node --env-file` instead of util.parseEnv.
//
// Fragment boundary. Modelled exactly:
//   - the whole parser: CR deletion everywhere, trim of " \t\n" (never other spaces,
//     never a BOM), '#' and blank lines, lines without '=', the first '=' splits,
//     keys of any bytes, "export " (one space) prefix, empty values (KEY= keeps
//     "export " in the key, a bare "=" sets the empty key), empty keys re-parsed as a
//     new statement, value trim that also eats newlines, unquoted values cut at the
//     first '#', double quotes with \n expansion and lines after the closing quote
//     discarded, single quotes and backticks, a quote never closed in the rest of the
//     file (value = the quote and the rest of the line), duplicate keys (last wins);
//   - files with a NUL or invalid UTF-8 (node --env-file path): a value is the
//     U+FFFD-repaired value cut at its first NUL (WHATWG maximal-subpart repair, as
//     V8 String::NewFromUtf8 does); an empty name and an array-index name such as
//     "6" are never seen (setenv rejects "", and process.env has only named
//     interceptors, so Object.entries skips index names);
//   - the key __proto__ is never seen: util.parseEnv's ToObject (#L87-L104), and the
//     harness on the other path, assign into a plain object, where assigning
//     __proto__ a string does nothing.
//
// Committed as Unknown (abstention), only in files with a NUL or invalid UTF-8:
//   - a key whose environment name an earlier key already produced, where one of
//     the two holds a NUL, invalid UTF-8 or U+FFFD: SetEnvironment then decides in
//     sorted key order, not in file order;
//   - NODE_OPTIONS: node itself applies it from the file, which can change or stop
//     the process (the model cannot say whether the harness then reports ok=false).
//
// Held keys: the empty key, array-index keys and NODE_OPTIONS read differently on
// the two paths, and which path applies is known only at end of input, so they are
// committed in End. Prover only: Canon caps the undecided buffers; a capped
// unclosed quote refuses the reading (OpReject), because the lines after it are lost.
package nodeenv

import (
	"bytes"
	"strings"

	"github.com/Nikhils-G/rashomon/reader"
)

// Name is the canonical reader name.
const Name = "node-env-file"

func init() { reader.Register(Machine{}) }

// Machine is the node-env-file model. Its states are State values.
type Machine struct{}

type mode uint8

const (
	mTrim     mode = iota // statement start after trim_spaces: ' ', '\t', '\n' are skipped
	mLine                 // statement start without a re-trim (after a comment or a closed quote)
	mSkipLine             // rest of a comment line or of a line after a closing quote, then mLine
	mSkipTrim             // rest of a line after an unquoted value's '#', then mTrim
	mKey                  // key bytes until '=' or '\n'
	mAfterEq              // the byte right after '='
	mValueWS              // spaces, tabs and newlines before the value
	mUnquoted             // an unquoted value
	mQuote                // a quoted value whose closing quote has not been seen
)

// State is the machine state between two bytes. It is comparable.
type State struct {
	mode   mode
	key    text // mKey: raw key bytes; later the key of the open assignment
	ws     text // mUnquoted: trailing spaces and tabs, emitted only if more value follows
	quote  byte // mQuote: the opening quote
	buf    text // mQuote: bytes after the opening quote (CRs removed), all undecided
	capped bool // Canon cut buf: the lines after an unclosed quote are unknown

	vpend seq  // incomplete UTF-8 sequence at the end of the value so far
	vnul  bool // the value hit a NUL: the environment keeps only what came before
	hold  bool // the open assignment is to a held key (see held)
	held  text // its value so far

	rawPend seq  // incomplete UTF-8 sequence at the end of the raw file so far
	dirty   bool // the file so far holds a NUL or invalid UTF-8
	// deferred logs every commit of a held key as name NUL value NUL; only the last
	// entry of each name counts (see eachLast). A held key (the empty key, an array
	// index, NODE_OPTIONS) reads differently once the file turns out unclean, and a
	// committed key cannot be taken back, so held keys are committed at End. Clean
	// so far means no NUL, so NUL separates safely. A log, not a rewritten list, so
	// many held keys cost linear time.
	deferred text
	names    text // every committed environment name, each as tag + name + NUL (see commit)
}

func (Machine) Name() string        { return Name }
func (Machine) Start() reader.State { return State{} }

// Step validates the raw byte (the harness picks its path on the raw file), then
// parses it unless it is a CR, which ParseContent deletes before parsing (L130-L131).
func (Machine) Step(s reader.State, b byte, out []reader.Event) (reader.State, []reader.Event) {
	st := s.(State)
	out = st.step(b, out)
	if st == s.(State) {
		return s, out // reuse the boxed state: most bytes change nothing, and boxing allocates
	}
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
	var tmp [8]byte
	_, rawPend, bad := decode(st.rawPend, b, tmp[:0])
	st.rawPend = rawPend
	if bad || b == 0 {
		st.dirty = true
	}
	if b != '\r' {
		*st, out = st.parse(b, out)
	}
	return out
}

func (Machine) End(s reader.State, out []reader.Event) []reader.Event {
	st := s.(State)
	if st.rawPend.n > 0 {
		st.dirty = true
	}
	st, out = st.end(out)
	eachLast(st.deferred.s, func(name, value string) {
		switch {
		case name == "":
			// node --env-file sets variables with setenv(3), which refuses an empty
			// name, and the harness drops "" on the util.parseEnv path to match.
		case !st.dirty:
			out = append(out, reader.Event{Op: reader.OpBegin, Key: name, Rule: ruleDefer})
			out = appendBytes(out, value, ruleDefer)
			out = append(out, reader.Event{Op: reader.OpCommit, Kind: reader.Value, Rule: ruleDefer})
		case name == "NODE_OPTIONS":
			out = commitUnknown(out, name, ruleNodeOptions)
		}
	})
	return out
}

// Canon caps the undecided buffers for the prover. A double-quoted buffer keeps
// 2*(room+1) bytes because \n expansion emits one byte for two.
//
// A quote buffer is cut only when the kept part holds no '\n' and no NUL, and
// the assignment is committed (not held, not __proto__, both of which drop it
// and let the following lines matter). Then every ending emits more than room
// bytes: the closing quote emits the whole buffer (at least limit bytes, or
// limit/2 for '"'; invalid UTF-8 only grows into U+FFFD), and an unclosed quote
// emits the quote and its first line, which holds the kept part (the file-wide
// trim cannot reach it: the prover's file always ends with the sentinel line).
// A cut unclosed quote at End emits the kept part and commits exactly as the
// uncut one would (same key, same collision check), then refuses the reading,
// because the lines after it are lost; the value is too long either way.
func (Machine) Canon(s reader.State, room int) reader.State {
	st := s.(State)
	if len(st.ws.s) > room+1 {
		st.ws = text{s: st.ws.s[:room+1]}
	}
	limit := room + 1
	if st.quote == '"' {
		limit = 2 * (room + 1)
	}
	if st.mode == mQuote && len(st.buf.s) > limit && !st.hold && !strings.ContainsAny(st.buf.s[:limit], "\n\x00") {
		if name, _ := envName(st.key.s); name != "__proto__" {
			st.buf, st.capped = text{s: st.buf.s[:limit]}, true
		}
	}
	st.key, st.buf, st.names, st.ws = st.key.plain(), st.buf.plain(), st.names.plain(), st.ws.plain()
	st.held = st.held.plain()
	if st.deferred.s != "" { // one entry per name, so equal effects are equal states
		var b strings.Builder
		eachLast(st.deferred.s, func(name, value string) { b.WriteString(name + "\x00" + value + "\x00") })
		st.deferred = text{s: b.String()}
	}
	return st
}

func isSpace(b byte) bool { return b == ' ' || b == '\t' || b == '\n' }

func (st State) parse(b byte, out []reader.Event) (State, []reader.Event) {
	switch st.mode {
	case mTrim, mLine:
		switch {
		case st.mode == mTrim && isSpace(b), st.mode == mLine && b == '\n':
		case b == '#':
			st.mode = mSkipLine
		default:
			st.mode, st.key = mKey, text{}
			return st.parse(b, out)
		}
	case mSkipLine:
		if b == '\n' {
			st.mode = mLine
		}
	case mSkipTrim:
		if b == '\n' {
			st.mode = mTrim
		}
	case mKey:
		switch b {
		case '=':
			st.mode, st.key = mAfterEq, text{s: trim(st.key.s)}
		case '\n':
			st.mode, st.key = mTrim, text{}
		default:
			st.key = st.key.add(string([]byte{b}))
		}
	case mAfterEq:
		switch b {
		case '\n':
			// The '\n' stays in content and is then skipped as a blank line: no re-trim.
			out = st.begin(out, st.key.s, ruleEmptyValue)
			st, out = st.commit(out, ruleEmptyValue)
			st.mode = mLine
		case ' ', '\t':
			st.mode = mValueWS
		default:
			return st.startValue(b, out)
		}
	case mValueWS:
		if !isSpace(b) {
			return st.startValue(b, out)
		}
	case mUnquoted:
		switch b {
		case '\n':
			st, out = st.commit(out, ruleTrimValue)
			st.mode = mTrim
		case '#':
			st, out = st.commit(out, ruleHash)
			st.mode = mSkipTrim
		case ' ', '\t':
			st.ws = st.ws.add(string([]byte{b}))
		default:
			if st.ws.s == "" {
				return st.value(b, ruleUnquoted, out)
			}
			r := joiner{out: out}
			for i := 0; i < len(st.ws.s); i++ {
				st, r.ev = st.value(st.ws.s[i], ruleUnquoted, r.ev[:0])
				r.add()
			}
			st.ws = text{}
			st, r.ev = st.value(b, ruleUnquoted, r.ev[:0])
			r.add()
			out = r.flush()
		}
	case mQuote:
		if b != st.quote {
			st.buf = st.buf.add(string([]byte{b}))
			break
		}
		rule := ruleQuote
		if b == '"' {
			rule = ruleDQuote
		}
		buf := st.buf.s
		r := joiner{out: out}
		for i := 0; i < len(buf); i++ {
			if b == '"' && buf[i] == '\\' && i+1 < len(buf) && buf[i+1] == 'n' {
				st, r.ev = st.value('\n', ruleExpandNewline, r.ev[:0])
				r.add()
				i++
				continue
			}
			st, r.ev = st.value(buf[i], rule, r.ev[:0])
			r.add()
		}
		st, out = st.commit(r.flush(), rule)
		st.mode, st.buf, st.quote = mSkipLine, text{}, 0
	}
	return st, out
}

// startValue handles the first byte of the value after trim_spaces (L183-L198).
func (st State) startValue(b byte, out []reader.Event) (State, []reader.Event) {
	if st.key.s == "" {
		// The value text is not consumed: it is parsed again as a statement (L189).
		st.mode = mTrim
		return st.parse(b, out)
	}
	rule := ruleKey
	if strings.HasPrefix(st.key.s, "export ") {
		st.key, rule = text{s: trim(st.key.s[len("export "):])}, ruleExport
	}
	out = st.begin(out, st.key.s, rule)
	if b == '"' || b == '\'' || b == '`' {
		st.mode, st.quote, st.buf, st.capped = mQuote, b, text{}, false
		return st, out
	}
	st.mode = mUnquoted
	return st.parse(b, out)
}

// end runs at end of input, after the file-wide trim (L134) removed trailing " \t\n".
func (st State) end(out []reader.Event) (State, []reader.Event) {
	switch st.mode {
	case mAfterEq, mValueWS:
		// Nothing but whitespace after '=': the trimmed content is empty (L178).
		out = st.begin(out, st.key.s, ruleEmptyValue)
		st, out = st.commit(out, ruleEmptyValue)
	case mUnquoted:
		st, out = st.commit(out, ruleTrimValue)
	case mQuote:
		// No closing quote anywhere: the value is the quote and the rest of its line,
		// and the lines after it are parsed as statements (L242-L258).
		if st.capped {
			r := joiner{out: out}
			st, r.ev = st.value(st.quote, ruleCapped, r.ev[:0])
			r.add()
			for i := 0; i < len(st.buf.s); i++ {
				st, r.ev = st.value(st.buf.s[i], ruleCapped, r.ev[:0])
				r.add()
			}
			st, out = st.commit(r.flush(), ruleCapped)
			out = append(out, reader.Event{Op: reader.OpWarn, Rule: ruleCapped},
				reader.Event{Op: reader.OpReject, Rule: ruleCapped})
			return st, out
		}
		line, rest, found := strings.Cut(strings.TrimRight(st.buf.s, " \t\n"), "\n")
		r := joiner{out: out}
		st, r.ev = st.value(st.quote, ruleUnclosed, r.ev[:0])
		r.add()
		for i := 0; i < len(line); i++ {
			st, r.ev = st.value(line[i], ruleUnclosed, r.ev[:0])
			r.add()
		}
		st, out = st.commit(r.flush(), ruleUnclosed)
		st.mode, st.buf, st.quote = mTrim, text{}, 0
		if found {
			// the lines after the quote are parsed again here, in this one call
			r = joiner{out: out}
			for i := 0; i < len(rest); i++ {
				st, r.ev = st.parse(rest[i], r.ev[:0])
				r.add()
			}
			return st.end(r.flush())
		}
	}
	return st, out
}

// begin opens an assignment. A key with a NUL or invalid UTF-8 is named as the
// environment would name it, so its Unknown lands on the right record key.
func (st *State) begin(out []reader.Event, key string, rule reader.RuleID) []reader.Event {
	st.key, st.vpend, st.vnul, st.ws = text{s: key}, seq{}, false, text{}
	name, _ := envName(key)
	st.hold, st.held = isHeld(name), text{}
	return append(out, reader.Event{Op: reader.OpBegin, Key: name, Rule: rule})
}

func (st State) commit(out []reader.Event, rule reader.RuleID) (State, []reader.Event) {
	if st.vpend.n > 0 && !st.vnul {
		out = appendBytes(out, fffd, ruleUTF8)
	}
	st.vpend, st.ws = seq{}, text{}
	name, exact := envName(st.key.s)
	// A plain key is its own environment name and no repaired key can name it by
	// accident; two keys of which one is not plain may meet on one name.
	plain := exact && !strings.Contains(name, fffd)
	switch {
	case name == "__proto__":
		out = append(out, reader.Event{Op: reader.OpDrop, Rule: ruleProto})
	case st.dirty && name == "NODE_OPTIONS":
		out = append(out, reader.Event{Op: reader.OpCommit, Kind: reader.Unknown, Rule: ruleNodeOptions})
	case st.dirty && st.hold:
		out = append(out, reader.Event{Op: reader.OpDrop, Rule: ruleUnset})
	case st.hold:
		out = append(out, reader.Event{Op: reader.OpDrop, Rule: ruleDefer})
		st.deferred = st.deferred.add(name + "\x00").add(st.held.s).add("\x00")
	case st.dirty && st.collides(name, plain):
		out = append(out, reader.Event{Op: reader.OpCommit, Kind: reader.Unknown, Rule: ruleCollide})
	default:
		out = append(out, reader.Event{Op: reader.OpCommit, Kind: reader.Value, Rule: rule})
	}
	st.names = addName(st.names, name, plain)
	st.hold, st.held = false, text{}
	return st, out
}

// value emits one parsed value byte as the environment will hold it: invalid UTF-8
// becomes U+FFFD and a NUL ends the value. Both are identities on clean UTF-8.
func (st State) value(b byte, rule reader.RuleID, out []reader.Event) (State, []reader.Event) {
	if st.vnul {
		return st, out
	}
	var tmp [8]byte
	bs, pend, bad := decode(st.vpend, b, tmp[:0])
	st.vpend = pend
	if bad {
		rule = ruleUTF8
	}
	if i := bytes.IndexByte(bs, 0); i >= 0 {
		bs, st.vnul = bs[:i], true
	}
	if st.hold {
		st.held = st.held.add(string(bs))
	}
	return st, appendBytes(out, string(bs), rule)
}

// isHeld: names that util.parseEnv returns but node --env-file never shows (the
// empty name, array indexes), and NODE_OPTIONS, which node --env-file applies.
func isHeld(name string) bool { return name == "" || isArrayIndex(name) || name == "NODE_OPTIONS" }

// eachLast calls f, in log order, for each entry of a deferred log that no later
// entry of the same name replaces: the list that setting each entry in turn,
// dropping any earlier entry of its name, would leave.
func eachLast(list string, f func(name, value string)) {
	last := map[string]int{}
	for i, rest := 0, list; rest != ""; i++ {
		name, r, _ := strings.Cut(rest, "\x00")
		_, rest, _ = strings.Cut(r, "\x00")
		last[name] = i
	}
	for i, rest := 0, list; rest != ""; i++ {
		name, r, _ := strings.Cut(rest, "\x00")
		value, r, _ := strings.Cut(r, "\x00")
		rest = r
		if last[name] == i {
			f(name, value)
		}
	}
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

// joiner joins the value bytes of one burst (a held value released at once) into
// one OpBytes per run with the same rule, so a 2 MB value is one event, not
// two million. Each step's events go into ev, then add moves them to out.
type joiner struct {
	out, ev []reader.Event
	b       []byte
	rule    reader.RuleID
}

func (r *joiner) add() {
	for _, e := range r.ev {
		switch {
		case e.Op != reader.OpByte && e.Op != reader.OpBytes:
			r.out = append(r.flush(), e)
			continue
		case len(r.b) > 0 && e.Rule != r.rule:
			r.flush()
		}
		r.rule = e.Rule
		if e.Op == reader.OpByte {
			r.b = append(r.b, e.B)
		} else {
			r.b = append(r.b, e.Key...)
		}
	}
}

func (r *joiner) flush() []reader.Event {
	r.out, r.b = appendBytes(r.out, string(r.b), r.rule), r.b[:0]
	return r.out
}

func commitUnknown(out []reader.Event, key string, rule reader.RuleID) []reader.Event {
	return append(out, reader.Event{Op: reader.OpBegin, Key: key, Rule: rule},
		reader.Event{Op: reader.OpCommit, Kind: reader.Unknown, Rule: rule})
}

// collides reports whether an earlier key gave the same environment name while
// this key or that one was not plain. SetEnvironment then decides in sorted key
// order (an invalid key always overwrites, a valid one never does), not in file
// order. A later colliding key commits Unknown itself, so the driver's last-wins
// keeps this check sound.
func (st State) collides(name string, plain bool) bool {
	return hasName(st.names, "d"+name) || (!plain && hasName(st.names, "p"+name))
}

// hasName reports whether names holds entry: through the index on the newest
// view of a spilled list (built on first use), else by a scan.
func hasName(names text, entry string) bool {
	if names.tip() {
		g := names.g
		if g.idx == nil {
			g.idx = map[string]int{}
			for off, rest := 0, names.s; rest != ""; {
				e, r, _ := strings.Cut(rest, "\x00")
				g.idx[e] = off
				off, rest = off+len(e)+1, r
			}
		}
		_, ok := g.idx[entry]
		return ok
	}
	return strings.HasPrefix(names.s, entry+"\x00") || strings.Contains(names.s, "\x00"+entry+"\x00")
}

func addName(names text, name string, plain bool) text {
	entry := "d" + name
	if plain {
		entry = "p" + name
	}
	if hasName(names, entry) {
		return names
	}
	off, g := len(names.s), names.g
	names = names.add(entry + "\x00")
	if names.g == g && g != nil && g.idx != nil { // appended in place: keep the index current
		g.idx[entry] = off
	}
	return names
}

// isArrayIndex reports whether V8 treats name as an array index: a canonical
// decimal number up to 2^32-2.
func isArrayIndex(name string) bool {
	if name == "" || len(name) > 10 || (name[0] == '0' && len(name) > 1) {
		return false
	}
	n := 0
	for i := 0; i < len(name); i++ {
		if name[i] < '0' || name[i] > '9' {
			return false
		}
		n = n*10 + int(name[i]-'0')
	}
	return n <= 1<<32-2
}

// trim is trim_spaces (L111-L125): only ' ', '\t' and '\n'.
func trim(s string) string { return strings.Trim(s, " \t\n") }

const fffd = "\uFFFD"

// envName is the name a key gets in the environment: repaired UTF-8 cut at the
// first NUL. exact is false when that differs from the key bytes.
func envName(key string) (string, bool) {
	plain := true
	for i := 0; i < len(key) && plain; i++ {
		plain = key[i] != 0 && key[i] < 0x80
	}
	if plain {
		return key, true
	}
	var out []byte
	pend, exact := seq{}, true
	for i := 0; i < len(key); i++ {
		var bad bool
		out, pend, bad = decode(pend, key[i], out)
		exact = exact && !bad
	}
	if pend.n > 0 {
		out, exact = append(out, fffd...), false
	}
	for i, c := range out {
		if c == 0 {
			return string(out[:i]), false
		}
	}
	return string(out), exact
}

// seq is an incomplete UTF-8 sequence: its first n bytes. It has no pointers, so
// it keeps State small and comparable.
type seq struct {
	b [3]byte
	n uint8
}

// decode feeds one byte to a WHATWG UTF-8 decoder (the repair V8 applies) whose
// incomplete sequence is p. It appends what it can output now, U+FFFD for each
// maximal invalid subpart, and reports whether it replaced anything.
func decode(p seq, b byte, out []byte) ([]byte, seq, bool) {
	if p.n == 0 {
		switch seqLen(b) {
		case 1:
			return append(out, b), seq{}, false
		case 0:
			return append(out, fffd...), seq{}, true
		}
		return out, seq{b: [3]byte{b}, n: 1}, false
	}
	lo, hi := byte(0x80), byte(0xBF)
	if p.n == 1 {
		switch p.b[0] {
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
		// The broken sequence is replaced and b is decoded again on its own.
		out, p, _ = decode(seq{}, b, append(out, fffd...))
		return out, p, true
	}
	if int(p.n)+1 == seqLen(p.b[0]) {
		return append(append(out, p.b[:p.n]...), b), seq{}, false
	}
	p.b[p.n] = b
	p.n++
	return out, p, false
}

// seqLen is the length of the UTF-8 sequence led by b, or 0 if b cannot lead one.
func seqLen(b byte) int {
	switch {
	case b < 0x80:
		return 1
	case b >= 0xC2 && b <= 0xDF:
		return 2
	case b >= 0xE0 && b <= 0xEF:
		return 3
	case b >= 0xF0 && b <= 0xF4:
		return 4
	}
	return 0
}
