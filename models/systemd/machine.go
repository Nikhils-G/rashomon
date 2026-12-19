// Package systemd models systemd 255 EnvironmentFile=: load_env_file() and the
// strv_env_clean_with_callback() filter PID 1 runs on its result, as a byte
// state machine.
//
// It is a port of parse_env_file_internal and load_env_file_push,
// https://github.com/systemd/systemd/blob/v255/src/basic/env-file.c#L23-L286 and #L418-L443,
// the NUL check of read_full_file,
// https://github.com/systemd/systemd/blob/v255/src/basic/fileio.c#L726-L735,
// utf8_is_valid,
// https://github.com/systemd/systemd/blob/v255/src/basic/utf8.c#L149-L170 and #L551-L585,
// and the name check of strv_env_clean_with_callback,
// https://github.com/systemd/systemd/blob/v255/src/basic/env-util.c#L28-L52 and #L542-L575,
// as called from https://github.com/systemd/systemd/blob/v255/src/core/execute.c#L773-L787.
//
// Fragment: every construct below is modelled exactly.
//   - any NUL byte anywhere rejects the file
//   - '#' or ';' as the first non-whitespace byte of a line starts a comment to
//     the end of the line; a backslash never continues a comment (v254+)
//   - a line without '=' is dropped; the key is the text before the first '='
//     minus trailing space/tab, so "export K" and a BOM-prefixed key are keys too
//   - keys that are not [A-Za-z_][A-Za-z0-9_]* are dropped after parsing
//   - unquoted values: leading whitespace skipped, trailing whitespace trimmed,
//     backslash takes the next byte literally, backslash-newline joins lines
//   - '...' is verbatim; "..." unescapes only \" \\ \` \$ and drops \<LF>
//   - quotes count only at value start or right after a closing quote
//   - an unterminated quote takes the rest of the file
//   - invalid UTF-8 (systemd's rules: also U+FDD0-FDEF and U+xFFFE/xFFFF) in a
//     pushed key or value rejects the whole file
//   - no variable expansion, no export keyword; duplicates: last wins
//
// Size limits. strv_env_clean_with_callback drops an assignment "key=value"
// longer than sc_arg_max()-1 bytes (env_assignment_is_valid; the name and value
// checks, ARG_MAX-2 and ARG_MAX-3, are implied by it),
// https://github.com/systemd/systemd/blob/v255/src/basic/env-util.c#L28-L97 and
// https://github.com/systemd/systemd/blob/v255/src/basic/env-util.h#L12-L16.
// sc_arg_max() is sysconf(_SC_ARG_MAX): in glibc the larger of 131,072 and a
// quarter of the stack limit, so 2,097,152 at the usual 8 MiB stack. The real
// answer for a longer assignment therefore depends on the stack limit of the
// process, and the model commits Unknown for any valid key whose assignment is
// longer than 131,071 bytes. (A dropped assignment also removes an earlier
// assignment of the same key, as the duplicate scan looks at it; Unknown covers
// that too.) read_full_file refuses a file longer than READ_FULL_BYTES_MAX,
// 64 MiB - 1, but only after its buffer is full, and the buffer is the
// allocator's usable size, which is larger,
// https://github.com/systemd/systemd/blob/v255/src/basic/fileio.c#L34 and #L626-L701.
// With glibc on x86_64 a file of 67,112,942 bytes is still read and one of
// 67,112,943 is refused (measured with oracle/harness/systemd). The model
// refuses a file of 64 MiB + 64 KiB or more, which covers pages up to 64 KiB,
// and reads a file between 64 MiB and that as Unknown, unless it refuses it
// for another reason (a NUL or invalid UTF-8 refuses it either way).
package systemd

import (
	"sort"
	"sync"

	"github.com/Nikhils-G/rashomon/reader"
)

// Name is the canonical reader name.
const Name = "systemd"

// Parser states, named as in env-file.c, plus stDead after a rejection.
const (
	stPreKey uint8 = iota
	stKey
	stPreValue
	stValue
	stValueEscape
	stSingleQuote
	stDoubleQuote
	stDoubleQuoteEscape
	stComment
	stCommentEscape
	stDead
)

// State is the reader state between two bytes. Fields that do not apply to the
// current parser state are zero, so equal situations give equal states.
type State struct {
	St    uint8
	Key   text   // stKey: key bytes so far, untrimmed
	Valid bool   // after '=': the key is a valid name, so value bytes are emitted
	Pend  text   // stValue: trailing whitespace, kept only if a later byte is not whitespace
	U     string // after '=': bytes of a UTF-8 sequence in the value not yet complete
	Len   int    // after '=' with a valid key: bytes of "key=value" emitted so far
	Size  int    // bytes of the file read so far
}

// Size limits (see the package comment).
const (
	maxAssignment    = 131072 - 1      // smallest sc_arg_max() - 1: longer may be dropped
	readFullBytesMax = 64<<20 - 1      // READ_FULL_BYTES_MAX: longer may be refused
	refuseFrom       = 64<<20 + 64<<10 // from this length the file is always refused
)

// Machine is the systemd model.
type Machine struct{}

func init() { reader.Register(Machine{}) }

func (Machine) Name() string { return Name }

// MaxLine implements reader.LineLimited: push commits Unknown for a longer
// assignment (env_assignment_is_valid against sc_arg_max(),
// https://github.com/systemd/systemd/blob/v255/src/basic/env-util.c#L78-L97).
func (Machine) MaxLine() int { return maxAssignment }

// MaxFile implements reader.LineLimited: End answers Unknown, or step refuses,
// for a longer file (READ_FULL_BYTES_MAX,
// https://github.com/systemd/systemd/blob/v255/src/basic/fileio.c#L34).
func (Machine) MaxFile() int { return readFullBytesMax }

func (Machine) Start() reader.State { return State{} }

func reject(out []reader.Event, rule reader.RuleID) (State, []reader.Event) {
	return State{St: stDead}, append(out, reader.Event{Op: reader.OpReject, Rule: rule})
}

func isWhitespace(b byte) bool { return b == ' ' || b == '\t' || b == '\n' || b == '\r' }
func isNewline(b byte) bool    { return b == '\n' || b == '\r' }

func (Machine) Step(st reader.State, b byte, out []reader.Event) (reader.State, []reader.Event) {
	return step(st.(State), b, out)
}

// StepAll implements reader.Batcher: step over src on one unboxed State.
func (Machine) StepAll(st reader.State, src []byte, out []reader.Event) (reader.State, []reader.Event) {
	s := st.(State)
	for _, b := range src {
		s, out = step(s, b, out)
	}
	return s, out
}

func step(s State, b byte, out []reader.Event) (State, []reader.Event) {
	if s.St == stDead {
		return s, out
	}
	if b == 0 {
		return reject(out, RuleNUL)
	}
	if s.Size++; s.Size >= refuseFrom {
		return reject(out, RuleSize)
	}
	switch s.St {
	case stPreKey:
		switch {
		case b == '#' || b == ';':
			s.St = stComment
		case !isWhitespace(b):
			s.St, s.Key = stKey, text{s: string([]byte{b})}
		}
	case stKey:
		switch {
		case isNewline(b):
			out = append(out, reader.Event{Op: reader.OpWarn, Rule: RuleNoEquals})
			s = State{Size: s.Size}
		case b == '=':
			return startValue(s.Key.s, s.Size, out)
		default:
			s.Key = s.Key.add(string([]byte{b})) // add, not +=: a long key would be copied once per byte
		}
	case stPreValue:
		switch {
		case isNewline(b):
			return push(s, out, RuleEOL)
		case b == '\'':
			s.St = stSingleQuote
		case b == '"':
			s.St = stDoubleQuote
		case b == '\\':
			s.St = stValueEscape
		case !isWhitespace(b):
			s.St = stValue
			return appendByte(s, b, out, RuleRaw)
		}
	case stValue:
		switch {
		case isNewline(b):
			return push(s, out, RuleEOL)
		case b == '\\':
			// An escape keeps the whitespace before it: last_value_whitespace is reset.
			s, out = flush(s, out)
			s.St = stValueEscape
		case b == ' ' || b == '\t':
			if s.U != "" {
				return reject(out, RuleUTF8)
			}
			s.Pend = s.Pend.add(string([]byte{b}))
		default:
			s, out = flush(s, out)
			return appendByte(s, b, out, RuleRaw)
		}
	case stValueEscape:
		s.St = stValue
		if isNewline(b) {
			return s, append(out, reader.Event{Op: reader.OpWarn, Rule: RuleContinue})
		}
		return appendByte(s, b, out, RuleEscape)
	case stSingleQuote:
		if b == '\'' {
			s.St = stPreValue
			return s, out
		}
		return appendByte(s, b, out, RuleSingleQuote)
	case stDoubleQuote:
		switch b {
		case '"':
			s.St = stPreValue
		case '\\':
			s.St = stDoubleQuoteEscape
		default:
			return appendByte(s, b, out, RuleDoubleQuote)
		}
	case stDoubleQuoteEscape:
		s.St = stDoubleQuote
		switch b {
		case '"', '\\', '`', '$':
			return appendByte(s, b, out, RuleDQEscape)
		case '\n':
			return s, append(out, reader.Event{Op: reader.OpWarn, Rule: RuleDQContinue})
		}
		// Any other byte keeps the backslash, "like the real shell does".
		s, out = appendByte(s, '\\', out, RuleDQKeep)
		if s.St == stDead {
			return s, out
		}
		return appendByte(s, b, out, RuleDQKeep)
	case stComment:
		switch {
		case b == '\\':
			s.St = stCommentEscape
		case isNewline(b):
			s.St = stPreKey
		}
	case stCommentEscape:
		if isNewline(b) {
			s.St = stPreKey
		} else {
			s.St = stComment
		}
	}
	return s, out
}

// startValue handles the '=' that ends a key. From here the pair is always
// pushed (at the next newline or at EOF), so the key's UTF-8 check, which
// load_env_file_push does first, can be decided now.
func startValue(key string, size int, out []reader.Event) (State, []reader.Event) {
	for len(key) > 0 && (key[len(key)-1] == ' ' || key[len(key)-1] == '\t') {
		key = key[:len(key)-1]
	}
	if !validUTF8(key) {
		return reject(out, RuleUTF8)
	}
	s := State{St: stPreValue, Valid: validName(key), Size: size}
	if s.Valid {
		s.Len = len(key) + 1
		out = append(out, reader.Event{Op: reader.OpBegin, Key: key, Rule: RuleKey})
	} else {
		out = append(out, reader.Event{Op: reader.OpWarn, Rule: RuleName})
	}
	return s, out
}

// appendByte adds one byte to the value: checked as UTF-8, and emitted when the
// key is valid (an invalid key's value still decides whether the file is refused).
func appendByte(s State, b byte, out []reader.Event, rule reader.RuleID) (State, []reader.Event) {
	u, ok := utf8Step(s.U, b)
	if !ok {
		return reject(out, RuleUTF8)
	}
	s.U = u
	if s.Valid {
		s.Len++
		out = append(out, reader.Event{Op: reader.OpByte, B: b, Rule: rule})
	}
	return s, out
}

// flush emits the pending whitespace, which a later byte has made certain.
// Pend is only spaces and tabs, already checked as UTF-8 when they arrived.
func flush(s State, out []reader.Event) (State, []reader.Event) {
	if s.Valid {
		s.Len += len(s.Pend.s)
		switch len(s.Pend.s) {
		case 0:
		case 1:
			out = append(out, reader.Event{Op: reader.OpByte, B: s.Pend.s[0], Rule: RuleInnerSpace})
		default:
			out = append(out, reader.Event{Op: reader.OpBytes, Key: s.Pend.s, Rule: RuleInnerSpace})
		}
	}
	s.Pend = text{}
	return s, out
}

// push ends the assignment: pending whitespace is trimmed, an unfinished UTF-8
// sequence refuses the file, and a valid key is committed: as Unknown when the
// assignment is too long for the smallest ARG_MAX.
func push(s State, out []reader.Event, rule reader.RuleID) (State, []reader.Event) {
	if s.U != "" {
		return reject(out, RuleUTF8)
	}
	switch {
	case s.Valid && s.Len > maxAssignment:
		out = append(out, reader.Event{Op: reader.OpCommit, Kind: reader.Unknown, Rule: RuleArgMax})
	case s.Valid:
		out = append(out, reader.Event{Op: reader.OpCommit, Kind: reader.Value, Rule: rule})
	}
	return State{Size: s.Size}, out
}

func (Machine) End(st reader.State, out []reader.Event) []reader.Event {
	s := st.(State)
	switch s.St {
	case stDead:
		return out
	case stPreValue, stValue, stValueEscape, stSingleQuote, stDoubleQuote, stDoubleQuoteEscape:
		if s, out = push(s, out, RuleEOF); s.St == stDead {
			return out
		}
	}
	if s.Size > readFullBytesMax {
		out = append(out, reader.Event{Op: reader.OpUnknown, Rule: RuleSize})
	}
	return out
}

// Canon implements reader.Bounded: Pend is the only buffer that may be emitted
// later, and beyond room+1 bytes only its being non-empty matters.
//
// Canon also zeroes the two length counters, Len and Size, or every byte would
// make a new state and the prover's search would never close. The prover then
// searches the model without its size limits. Both limits only change a
// reading whose assignment is over 131,071 bytes or whose file is 64 MiB or
// more, into Unknown or a refusal; on every shorter file the two models read
// the same. A prover spelling is short (the value is at most 64 KiB by
// default), and every caller that reports one reads it back with reader.Run,
// limits included (prove.ReadsBack). An IMPOSSIBLE answer covers every spelling
// that stays under the limits, the only ones whose real reading does not depend
// on the stack limit or the allocator. The model declares both limits
// (MaxLine, MaxFile), and the prover and certcheck answer UNDECIDED for a key
// and value that cannot fit them.
func (Machine) Canon(st reader.State, room int) reader.State {
	s := st.(State)
	s.Len, s.Size = 0, 0
	if room < 0 {
		room = 0
	}
	if len(s.Pend.s) > room+1 {
		s.Pend = text{s: s.Pend.s[:room+1]}
	}
	s.Pend, s.Key = s.Pend.plain(), s.Key.plain()
	return s
}

// CanonKeys implements reader.KeyBounded: Canon, and a key whose text
// without trailing blanks (startValue trims them) is no prefix of any of keys
// becomes reader.StandIn of its class. Such a key never begins one of keys.
//
// An ASCII key: a '-' in front when that text is not a valid name and a ' '
// after it when blanks trail. At '=' its trimmed text is valid UTF-8 exactly
// when the bytes after the ASCII prefix are, and it is a valid name exactly
// when the prefix is one, no blank trails it, and the bytes after it keep it
// one, so the stand-in reads every continuation the same, up to the key's
// identity.
//
// A key with a byte >= 0x80 is never a valid name, so at '=' it only warns
// (no key is begun) or, when its trimmed text is not valid UTF-8, refuses the
// file. Whether it does depends only on the key's UTF-8 state, and blanks
// never change it: after an unfinished sequence a blank is invalid however
// the key ends, after a finished one it is valid trimmed or not. The stand-in
// is "-" + StandIn + that state: "\x80" (a stray continuation byte, which no
// continuation makes valid) when the key is already invalid, else the bytes
// of the unfinished sequence (none when the key ends on a whole character),
// as utf8Rep gives them.
//
// A key that is a prefix of keys followed by blanks that no key continues,
// whose text with one blank is no prefix either, keeps one blank: a later
// non-blank byte makes it no prefix of keys either way, and '=' trims the
// blanks.
//
// CanonKeys also replaces U, the unfinished sequence in a value, by utf8Rep(U):
// its bytes were emitted when they arrived, so U only decides which later
// bytes refuse the file. And it empties Pend after an invalid key, whose
// value is never emitted.
func (m Machine) CanonKeys(st reader.State, room int, keys []string) reader.State {
	s := m.Canon(st, room).(State)
	s.U = utf8Rep(s.U)
	if !s.Valid {
		s.Pend = text{} // flush and push emit it only for a valid key
	}
	if s.St != stKey {
		return s
	}
	core := s.Key.s
	for len(core) > 0 && (core[len(core)-1] == ' ' || core[len(core)-1] == '\t') {
		core = core[:len(core)-1]
	}
	stand, ok := reader.StandIn(core, keys)
	if !ok {
		// A prefix of keys with blanks after it that no key continues:
		// only the prefix (the key at '=') and that blanks trail matter.
		_, past := reader.StandIn(s.Key.s, keys)
		if _, one := reader.StandIn(core+" ", keys); past && one && len(core) < len(s.Key.s) {
			s.Key = text{s: core + " "}
		}
		return s
	}
	u, valid, ascii := "", true, true
	for i := 0; i < len(s.Key.s) && valid; i++ {
		ascii = ascii && s.Key.s[i] < 0x80
		u, valid = utf8Step(u, s.Key.s[i])
	}
	switch {
	case !valid:
		s.Key = text{s: "-" + stand + "\x80"}
	case !ascii:
		s.Key = text{s: "-" + stand + utf8Rep(u)}
	default:
		if !validName(core) {
			stand = "-" + stand
		}
		if len(core) < len(s.Key.s) {
			stand += " "
		}
		s.Key = text{s: stand}
	}
	return s
}

// validName is env_name_is_valid without the ARG_MAX bound, which push applies
// to the whole assignment.
func validName(k string) bool {
	if k == "" || k[0] >= '0' && k[0] <= '9' {
		return false
	}
	for i := 0; i < len(k); i++ {
		c := k[i]
		if !(c == '_' || c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9') {
			return false
		}
	}
	return true
}

func validUTF8(str string) bool {
	u := ""
	for i := 0; i < len(str); i++ {
		var ok bool
		if u, ok = utf8Step(u, str[i]); !ok {
			return false
		}
	}
	return u == ""
}

// utf8Step feeds one byte to utf8_encoded_valid_unichar. pend holds the bytes
// of the current sequence; it returns the new pend ("" once a character is
// complete) and false as soon as the sequence cannot be valid.
func utf8Step(pend string, b byte) (string, bool) {
	if pend == "" {
		switch {
		case b < 0x80:
			return "", true
		case b&0xE0 == 0xC0, b&0xF0 == 0xE0, b&0xF8 == 0xF0:
			return string([]byte{b}), true
		}
		// A continuation byte, or a 5- or 6-byte lead whose value is always
		// above U+10FFFF or overlong.
		return "", false
	}
	if b&0xC0 != 0x80 {
		return "", false
	}
	pend += string([]byte{b})
	lead := pend[0]
	n := 2
	if lead&0xF0 == 0xE0 {
		n = 3
	} else if lead&0xF8 == 0xF0 {
		n = 4
	}
	if len(pend) < n {
		return pend, true
	}
	cp := rune(lead) & (0x7F >> n)
	for i := 1; i < n; i++ {
		cp = cp<<6 | rune(pend[i])&0x3F
	}
	minimal := [...]rune{0, 0, 0x80, 0x800, 0x10000}[n]
	if cp < minimal || !unicharValid(cp) {
		return "", false
	}
	return "", true
}

// utf8Rep is the first unfinished sequence (as utf8Step keeps it in pend; by
// sequence length, then length, then byte order) that every string of
// continuation bytes completes validly or not exactly when it does pend; any
// other byte after either refuses. All doomed sequences, which nothing
// completes validly, are one class whatever their length: each later byte
// either extends one or refuses. The 12 classes are found once, on first use.
func utf8Rep(pend string) string {
	if pend == "" {
		return ""
	}
	utf8Classes.once.Do(buildUTF8Classes)
	return utf8Classes.first[utf8SigOf(pend)]
}

var utf8Classes struct {
	once  sync.Once
	bad   [5][][2]rune // per sequence length: the code points utf8Step refuses, merged ranges
	first map[utf8Sig]string
}

// utf8Sig is the class of an unfinished sequence: the continuation bytes it
// still needs and the code points its completions cover that utf8Step
// refuses (below the shortest form, or not unicharValid), as ranges of
// offsets in that window. A doomed one is the zero utf8Sig.
type utf8Sig struct {
	need   int
	nbad   int
	ranges [4][2]rune
}

func utf8SigOf(pend string) utf8Sig {
	n := 4
	if pend[0] < 0xE0 {
		n = 2
	} else if pend[0] < 0xF0 {
		n = 3
	}
	cp := rune(pend[0]) & (0x7F >> n)
	for i := 1; i < len(pend); i++ {
		cp = cp<<6 | rune(pend[i])&0x3F
	}
	shift := 6 * (n - len(pend))
	lo := cp << shift
	hi := lo + 1<<shift - 1
	sig := utf8Sig{need: n - len(pend)}
	for _, r := range utf8Classes.bad[n] {
		if r[0] <= lo && r[1] >= hi {
			return utf8Sig{}
		}
		if r[1] >= lo && r[0] <= hi {
			sig.ranges[sig.nbad] = [2]rune{max(r[0], lo) - lo, min(r[1], hi) - lo} // at most 4: TestUTF8RepExact
			sig.nbad++
		}
	}
	return sig
}

// buildUTF8Classes merges the refused ranges and gives each class its first
// sequence.
func buildUTF8Classes() {
	for n := 2; n <= 4; n++ {
		bad := [][2]rune{{0, [...]rune{0, 0, 0x80, 0x800, 0x10000}[n] - 1}, {0xD800, 0xDFFF}, {0xFDD0, 0xFDEF}}
		for q := rune(0); q <= 0x10; q++ {
			bad = append(bad, [2]rune{q<<16 | 0xFFFE, q<<16 | 0xFFFF})
		}
		bad = append(bad, [2]rune{0x110000, 1<<21 - 1})
		sort.Slice(bad, func(i, j int) bool { return bad[i][0] < bad[j][0] })
		merged := bad[:1]
		for _, r := range bad[1:] {
			if last := &merged[len(merged)-1]; r[0] <= last[1]+1 {
				last[1] = max(last[1], r[1])
			} else {
				merged = append(merged, r)
			}
		}
		utf8Classes.bad[n] = merged
	}
	first := map[utf8Sig]string{}
	eachPending(func(p []byte) {
		if sig := utf8SigOf(string(p)); first[sig] == "" {
			first[sig] = string(p)
		}
	})
	utf8Classes.first = first
}

// eachPending calls f on every unfinished sequence utf8Step can hold: an n-byte
// lead and k-1 < n-1 continuation bytes, by n, then k, then byte order. p is
// reused between calls.
func eachPending(f func(p []byte)) {
	var buf [3]byte
	for n := 2; n <= 4; n++ {
		for k := 1; k < n; k++ {
			for l := 0x100 - 0x80>>(n-1); l < 0x100-0x80>>n; l++ {
				for t := 0; t < 1<<(6*(k-1)); t++ {
					p := append(buf[:0], byte(l))
					for i := k - 2; i >= 0; i-- {
						p = append(p, 0x80|byte(t>>(6*i)&0x3F))
					}
					f(p)
				}
			}
		}
	}
}

// unicharValid is unichar_is_valid.
func unicharValid(c rune) bool {
	return c < 0x110000 && c&^0x7FF != 0xD800 && !(c >= 0xFDD0 && c <= 0xFDEF) && c&0xFFFE != 0xFFFE
}
