// Package bash models bash 5.2.21 sourcing a .env file with "set -a; . ./case.env"
// in the Rashomon sandbox v2, where every program start is refused and most
// builtins run as in real bash (oracle/sh2/worker lists the five it disables).
// It mirrors, at the bash-5.2 tag: parse.y (shell_getc, read_token, parse_matched_pair),
// subst.c (expand_word_internal, param_expand, bash_tilde_find_word),
// lib/sh/strtrans.c (ansicstr), builtins/evalfile.c (_evalfile NUL loop) and
// builtins/evalstring.c (parse_and_execute: one whole command line is parsed, then run).
//
// FRAGMENT modelled exactly:
//
//   - NAME=value words before the command word, several per line and per simple command;
//     a non-assignment word is a command (not found: Exec) and drops that command's
//     assignments; ";" separates simple commands; "#" at a word start is a comment.
//     A command named by a path (/usr/bin/id, ./x) is the same: the sandbox refuses
//     every program start, so bash reports it not found or not executable (Exec).
//     An unquoted "&" also ends one and runs it in a background subshell: none of
//     its assignments reach the shell (NAME=v&k=1 sets only k), a command there still
//     tries to run a program (Exec), and the rest of the line is the next command;
//     "&" with no command before it is a syntax error.
//
//   - Builtins (no Exec): export, declare and typeset with NAME=value and NAME words
//     (NAME=value values expand as assignments, plus brace expansion: unknown);
//     readonly the same, and a later assignment to that name fails like UID's;
//     unset NAME of a name the file did not set (it is then empty in env1 too);
//     : true false echo with any words; $(echo words) and `echo words` give the words.
//     export with a word that is no NAME (badIDByte: . / : @ CR UTF-8 and the like after
//     NAME bytes, or a digit . / = ! first): "not a valid identifier", nothing set, and
//     export goes on with its next word, the line with its next command. That word's
//     expansions still run: quoted ones, and unquoted ones that cannot split it
//     ($N unset, $1, $#, $$, ${N:-w}, a value the file set with no blank).
//     kill, enable, suspend, ulimit and umask are disabled in the sandbox: commands.
//
//   - Inside $(...): comments, a lone $, a line continuation between words, and the
//     syntax errors "( ;", "( }", "{ }" and a quote after "NAME (".
//
//   - Unquoted bytes, backslash escapes, line continuation, single quotes, double quotes
//     (\$ \` \" \\ \newline), $'...' with the simple C escapes, $"..." (C locale).
//
//   - $NAME, ${NAME}, ${#NAME}, $1..$9, $#, $$, $@, $*: Env. ~ at the start of a value or
//     after ':' : Env ($HOME) when the prefix is empty, literal when it can name no user.
//
//   - $(...) and `...` holding only blanks (no command: "") or only plain words (a command:
//     Exec, ""). ${} and ${<bad>}: bad substitution, the rest of the line is discarded.
//
//   - Syntax errors: quote, $(, ${ or ` open at end of file, ")" , "(" after a word,
//     ";" or ";;" with no command, "}" as a command: the whole line is dropped and
//     sourcing stops (OpStop). CR is an ordinary byte; NUL bytes follow _evalfile.
//     A deleted NUL joins a name's halves (N<NUL>M=v sets NM), and so does a line
//     continuation (N\<newline>M=v). env1 sets only the names spelled in the raw
//     bytes (wire.Env1Names), so a NUL inside an expanded name ($P<NUL>ATH is
//     $PATH), or either inside a key whose reading needs env1 to import it (a
//     v1_<key> value, bash's own variables: U\<newline>ID=1 is readonly in env1 too),
//     is outside.
//
//   - NAME=(...) arrays: with set -a bash exports only scalars, so the name leaves the
//     environment (and stays an array for later NAME= lines). Unknown when the name
//     was exported earlier (reader.Run cannot delete a key) or ")" is followed by a word byte.
//
//   - ${NAME?w} and ${NAME:?w}: env0 exits there, env1 goes on, so every key is Env
//     (OpEnvRefuse; a key committed Unknown stays Unknown, so an abstention stays one).
//
//   - ${NAME-w}, ${NAME:-w}, ${NAME+w}, ${NAME:+w} in a value, w plain bytes (name
//     bytes, UTF-8, . : / - , @ % + = #): a NAME the file set gives its value or w
//     (the colon forms treat empty as unset), one it unset gives w or nothing, bash's
//     fixed text (IFS, BASH_VERSION, OPTIND...) likewise; any other NAME is unset in
//     env0 and v1_NAME in env1, so the value is Env (Unknown when another part of
//     it also depends on the environment). As a command argument the text does not
//     matter; in a command word with literal bytes it is an unknown part.
//
//   - A name set earlier in the file expands, inside an assignment, to the file's value
//     when that value is exact (Value); otherwise Unknown. ~ uses the file's own HOME,
//     ~root is /root (the image's /etc/passwd).
//
//   - NAME ( must be followed by ")" and "{" by a command: anything else is a syntax
//     error (inside $(...) bash exits). After a bad ( or ; in NAME=(...) bash drops the
//     rest of the physical line, plus the next one when its read_token peek met a
//     backslash-newline.
//
//   - Variables bash sets itself (special.go): UID and EUID are readonly in env0 only
//     (Env), PPID, SHELLOPTS, BASHOPTS and BASH_VERSINFO in both (never set); a readonly
//     assignment ends what the model follows on its line. GROUPS, FUNCNAME, RANDOM and the
//     other arrays and dynamic names ignore an assignment in env0 (Env); BASHPID,
//     BASH_ARGV0 and BASH_SUBSHELL ignore it in both. $IFS, $BASH_VERSION, $BASH_VERSINFO,
//     $OPTIND, $OPTERR, $SHELLOPTS, $BASHOPTS read as fixed text, ${10} and up as "";
//     $UID, $PATH, $GROUPS and the like are set in env0 too, so they never vanish.
//     PS1 and PS2 are unset in both envs (shell.c unbinds them when the shell is not
//     interactive, env1's v1_PS1 too): until the file sets one, it reads like a name the
//     file unset ($PS1 empty, ${PS1-w} is w, ${#PS1} is 0, $PS1 as a command word vanishes).
//
// OUTSIDE (Unknown): bash's variables that vary or change the reader (SHLVL, LINENO,
// EPOCHSECONDS assigned; IFS, POSIXLY_CORRECT, BASH_COMPAT assigned; $RANDOM, $LINENO,
// $PPID, $BASH and the like read; POSIXLY_CORRECT, POSIX_PEDANTIC, EPOCHREALTIME or
// EPOCHSECONDS anywhere in the file, which env1 imports), NAME[...]=, +=, redirections, pipes,
// && and &>, || , subshells and groups, arithmetic, the other ${...} operators and a
// ${NAME-w} word with any other byte (quotes, $, \, ~, braces, blanks) or of bash's
// other variables, & after a bad substitution, ${NAME?w}, a readonly error, readonly or
// unset, $0 $? $! $- $_, \0-\7 \x \u \U \c escapes in
// $'...', ~user (but root) and ~+ ~- ~N, function definitions, reserved words, exec
// and ., command words that may expand to nothing, brace expansion in a command word
// ({true,x} runs the builtin true, {,} runs nothing), substitutions holding anything
// else, more than 256 NUL bytes, a NUL inside an expanded name; every other builtin, and builtins with options,
// quotes, expansions or assignments before them, unset of a name the file set,
// echo and export inside a substitution but $(echo plain words); an export word
// that a glob, brace, tilde or quote could turn into a NAME (* ? [ { quote first,
// - + ~ first) or that an unquoted split could (bash's own variables such as $IFS
// and $PS4, a value with a blank or of this command, $(echo ...)), and declare,
// typeset or readonly of a word that is no NAME.
// After such a construct the model is "lost": it emits OpUnknown (whether a command runs
// and which keys later lines set is no longer known, so the whole reading is an
// abstention), commits Unknown for the keys of that line and for every later line that
// starts with NAME=, and emits nothing else.
package bash

import (
	"strings"

	"github.com/Nikhils-G/rashomon/reader"
)

// Machine is the bash model.
type Machine struct{}

func init() { reader.Register(Machine{}) }

// Name implements reader.Machine.
func (Machine) Name() string { return "bash" }

const (
	mBlank uint8 = iota // between words
	mName               // first bytes of a word in command position, all NAME bytes so far
	mWord               // unquoted part of a word
	mSQ
	mDQ
	mAnsi
	mAnsiEsc
	mParam      // after $X: the rest of the parameter name
	mBrace      // inside ${
	mParenStart // just after $(
	mParen      // inside $(
	mBack       // inside `
	mBackEsc    // after \ inside `
	mSeek       // looking for the closing byte of a construct we cannot parse
	mSkipLine   // after an error inside NAME=(...): the rest of the line is discarded (seek: the bad byte while its peek is pending)
	mComment
	mTilde     // after ~ at a value start: the tilde prefix
	mArr       // inside NAME=( ... ), between elements
	mArrEnd    // just after the ) of NAME=(...)
	mFunc      // after NAME ( in command position: only ")" may follow (seek ')' inside $(...))
	mSubNote   // a comment inside $(...): up to the newline
	mSubDollar // a $ inside $(...): a lone $ is a plain word
	mSubEsc    // a backslash inside $(...)
	mLost
	mDead
)

const (
	wNone uint8 = iota
	wName
	wAssign
	wCmd
	wArg
	wElem // an element of NAME=(...): its bytes do not matter, its expansions do
)

// kAbsent marks an assignment list entry that leaves the environment (an array).
const kAbsent = reader.Kind(0xFF)

// Expansion classes, for a command word with no literal byte: it vanishes
// (xSubst), vanishes in env0 only (xVar: unset names, positional parameters),
// never vanishes (xFull: $#, $$, ~) or is outside the fragment (xUnk).
const (
	xVar uint8 = 1 << iota
	xSubst
	xFull
	xUnk
)

const (
	bStart uint8 = iota
	bName
	bHash
	bDigit
	bVar1  // ${@ or ${*
	bFull1 // ${$
	bHashName
	bBad
	bColon // ${NAME:
	bReq   // the word of ${NAME?w} or ${NAME:?w}
	bReqSQ // a single-quoted part of that word
	bReqDQ // a double-quoted part of that word
	bDef   // the word of ${NAME-w}, ${NAME:-w}, ${NAME+w} or ${NAME:+w} (dact says what its bytes do)
)

// What the bytes of a ${NAME-w} family word do (defaultOp decides at the operator).
const (
	dUse      uint8 = iota + 1 // the word is the expansion in both envs
	dSkip                      // the word is discarded in both envs
	dEnvMinus                  // env0 gives the word, env1 gives v1_NAME
	dEnvPlus                   // env0 gives nothing, env1 gives the word
)

// state is comparable: buffers are strings. sc and pend hold encoded assignments.
type state struct {
	mode, ret, wtype, brace uint8
	esc, dollar, tildeOK    bool
	pidJust                 bool // the last two bytes were $$ (see step)
	name                    text // the word in command position while it is all NAME bytes
	key                     string
	val, vrule              text // the value so far and the rule of each of its bytes
	kind                    reader.Kind
	lit, failed             bool   // word has literal bytes / a bad substitution
	exp                     uint8  // expansions in the word: xVar | xSubst | xFull | xUnk
	cmd                     string // first bytes of a command word, for reserved words
	cmdQuoted               bool
	tilde                   string
	sub                     text // the text of $(...) or `...` so far
	seek                    byte // mSeek: ')', '}', or '{' (a group with no command yet)
	nwords                  uint8
	sc                      text // assignments of the current simple command
	scAny, scCmd, scExec    bool
	scDiscard               bool  // a bad substitution happened in this simple command
	scSoft                  uint8 // a command word that expands to nothing: 1 always, 2 in env0 only
	pend                    text
	pexec                   bool
	pexecRule               uint8
	discard                 bool // the rest of the line is discarded at run time
	lostStart               bool
	lostName                text
	nulSkip                 bool
	nuls                    uint16
	pname                   string // the name being expanded, capped at maxName+1 bytes
	defs, arrs              text   // sets of the names exported so far / turned into arrays
	dvals                   text   // the exported assignments so far, as list entries, latest last
	akey                    string // the key of the open NAME=(...)
	self                    bool   // env1 may give this assignment its own v1_<key> (unchanged: no effect)
	abs1                    bool   // some key may be absent from env1's effect
	ref                     bool   // ${NAME?w}: env0 exits, env1 goes on
	roLine                  bool   // a readonly assignment failed on this line: bash discards the rest of it
	idw                     string // the raw input's current identifier run, while it may be a watched name (special.go)
	bi                      uint8  // the builtin the current simple command runs (biNone: none so far)
	ros, unsets             text   // sets of the names the file made readonly / unset (and has not set since)
	biLine                  bool   // readonly or unset took effect on this line
	subSeek                 bool   // mSeek is inside $(...): a syntax error there makes bash exit
	inner, innerBI          bool   // innerRun: the text of a substitution / a builtin that may print ran there
	commentLine             bool   // only inside one Step: the line being flushed ended in a comment
	ampJust                 bool   // the last byte was an & that ended a command (see step)
	dact                    uint8  // inside a ${NAME-w} family word: what its bytes do
	dword                   string // that word while it is a prefix of v1_NAME, else "\xff" (bounded by pname)
	dflt                    bool   // a ${NAME-w} that depends on the environment made this value Env
	badID                   bool   // an export word whose literal byte already makes it no NAME (badIDByte)
	joined                  bool   // a NUL or a line continuation was deleted inside the word's first NAME bytes (endWord)
	cbrace                  uint8  // a command word's unquoted braces so far: 1 after {, 2 after { then , or . (word)
}

// Builtins bash runs without starting a program (sandbox v2 leaves them
// enabled, oracle/sh2/worker). The model reads the simple forms exactly:
// export, declare and typeset with NAME=value and NAME words, readonly the
// same (and the name stays readonly), unset NAME, and : true false echo with
// any arguments (echo only writes to stdout); export also with words that are
// no NAME (badIDByte). Every other use of a builtin is outside the fragment.
// kill, enable, suspend, ulimit and umask are disabled in the sandbox, so
// they read as commands, like any other name.
const (
	biNone     uint8 = iota
	biNoop           // : true false echo
	biExport         // export
	biDeclare        // declare typeset: as export, but a word that is not a NAME is outside
	biReadonly       // readonly
	biUnset          // unset
	biOther          // any other enabled builtin
)

var builtins = map[string]uint8{":": biNoop, "true": biNoop, "false": biNoop, "echo": biNoop,
	"export": biExport, "declare": biDeclare, "typeset": biDeclare, "readonly": biReadonly, "unset": biUnset,
	"[": biOther, "alias": biOther, "bg": biOther, "bind": biOther, "break": biOther, "builtin": biOther,
	"caller": biOther, "cd": biOther, "command": biOther, "compgen": biOther, "complete": biOther,
	"compopt": biOther, "continue": biOther, "dirs": biOther, "disown": biOther,
	"eval": biOther, "exit": biOther, "fc": biOther, "fg": biOther, "getopts": biOther, "hash": biOther,
	"help": biOther, "history": biOther, "jobs": biOther, "let": biOther, "local": biOther,
	"logout": biOther, "mapfile": biOther, "popd": biOther, "printf": biOther, "pushd": biOther,
	"pwd": biOther, "read": biOther, "readarray": biOther, "return": biOther, "set": biOther,
	"shift": biOther, "shopt": biOther, "source": biOther, "test": biOther, "times": biOther,
	"trap": biOther, "type": biOther, "unalias": biOther, "wait": biOther}

// maxName is wire.MaxEnv1Name: env1 sets no name longer than this.
const maxName = 1024

// Start implements reader.Machine.
func (Machine) Start() reader.State { return state{lostStart: true} }

// Step implements reader.Machine.
func (Machine) Step(st reader.State, b byte, out []reader.Event) (reader.State, []reader.Event) {
	s := st.(state)
	out = s.stepByte(b, out)
	return s, out
}

// StepAll implements reader.Batcher: stepByte over src on one unboxed state.
func (Machine) StepAll(st reader.State, src []byte, out []reader.Event) (reader.State, []reader.Event) {
	s := st.(state)
	for _, b := range src {
		out = s.stepByte(b, out)
	}
	return s, out
}

func (s *state) stepByte(b byte, out []reader.Event) []reader.Event {
	if s.mode == mDead {
		return out
	}
	if s.mode != mLost && s.watch(b) {
		out = s.lose(out) // env1 imports the name: see watched
	}
	if b == 0 {
		// _evalfile deletes each NUL but never checks the byte after it: a second
		// NUL in a row survives and ends the C string, so the file ends here.
		if s.nulSkip {
			out = s.envRefuse(s.end(out))
			s.mode = mDead
			return out
		}
		s.nulSkip = true
		if s.nuls++; s.nuls > 256 {
			// _evalfile refuses the file ("cannot execute binary file").
			// shortcut: an OpExec emitted for an earlier line cannot be taken back.
			s.mode = mDead
			return append(out, ev(reader.OpReject, rNUL))
		}
		// Deleted inside a name, the NUL joins two raw identifiers into one name that
		// env1 (wire.Env1Names reads the raw bytes) may not set: $N<NUL>M is $NM.
		switch {
		case s.mode == mParam:
			s.unknown() // as a line continuation there
		case s.mode == mBrace && (s.brace == bName || s.brace == bHashName):
			return s.lose(out)
		case s.mode == mName && s.name.s != "":
			s.joined = true // a key env1 may not import: endWord
		}
		return out
	}
	s.nulSkip = false
	return s.step(b, out)
}

// End implements reader.Machine.
func (Machine) End(st reader.State, out []reader.Event) []reader.Event {
	s := st.(state)
	if s.mode == mDead {
		return out
	}
	if s.mode != mLost && isWatched(s.idw) {
		out = s.lose(out)
	}
	return s.envRefuse(s.end(out))
}

// envRefuse emits OpEnvRefuse for a pending ${NAME?w}: env0 exits there, so
// every key is Env. A key committed Unknown stays Unknown (reader.Run keeps it).
func (s *state) envRefuse(out []reader.Event) []reader.Event {
	if s.ref && s.mode != mLost {
		s.ref = false
		out = append(out, ev(reader.OpEnvRefuse, rRequired))
	}
	return out
}

// Canon implements reader.Bounded: every value buffer longer than room becomes
// one fixed doomed buffer of room+1 bytes, whatever its bytes were, so an open
// quote that runs past the target value reaches the same state on every path.
//
// Why this is sound: bash emits each assignment whole inside one Step (Begin,
// bytes, Commit at the end of its line, in flush), so between two Steps no
// assignment is half emitted, and by the Bounded contract at most room more
// value bytes can be emitted. A value buffer is only ever appended
// to, cleared (an expansion makes it Env or Unknown), replaced by a later
// assignment of the same key (put), dropped (a command word, an array), compared
// with "v1_"+key (endWord), or emitted. Emitting more than room bytes kills the
// slot whatever the bytes are, and appending keeps it longer than room, so the
// bytes matter only for the "v1_"+key test: the current word is kept as it is
// while it is still a prefix of "v1_"+key. The doomed buffer starts with 0xFF,
// which no NAME holds, so it never becomes "v1_"+key either. The tilde prefix
// needs no cap: it grows only while it is a prefix of a user name (userPrefix).
// dvals keeps its bytes (a later $NAME copies them), and needs no cap: a live
// slot has committed no key but the target, and that one only as the target.
func (Machine) Canon(st reader.State, room int) reader.State {
	s := st.(state)
	if len(s.val.s) > room && !strings.HasPrefix("v1_"+s.key, s.val.s) {
		s.val, s.vrule = doomed(room)
	}
	s.val, s.vrule, s.defs, s.arrs, s.dvals = s.val.plain(), s.vrule.plain(), s.defs.plain(), s.arrs.plain(), s.dvals.plain()
	s.name, s.sub, s.lostName = s.name.plain(), s.sub.plain(), s.lostName.plain()
	s.ros, s.unsets = s.ros.plain(), s.unsets.plain()
	s.sc, s.pend = text{s: capList(s.sc.s, room)}, text{s: capList(s.pend.s, room)}
	return s
}

// doomed is the canonical value buffer (and its rule codes) of a value that
// is longer than room bytes.
func doomed(room int) (val, vrule text) {
	return text{s: strings.Repeat("\xff", room+1)}, text{s: strings.Repeat(str(rAssign), room+1)}
}

func ev(op reader.Op, rule uint8) reader.Event { return reader.Event{Op: op, Rule: ruleIDs[rule]} }

func isNameStart(b byte) bool { return b == '_' || b|0x20 >= 'a' && b|0x20 <= 'z' }
func isNameByte(b byte) bool  { return isNameStart(b) || b >= '0' && b <= '9' }
func isBlank(b byte) bool     { return b == ' ' || b == '\t' }

// isMeta reports bytes that end an unquoted word (parse.y shellbreak).
func isMeta(b byte) bool {
	switch b {
	case ' ', '\t', '\n', ';', '&', '|', '(', ')', '<', '>':
		return true
	}
	return false
}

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

// isPlain reports bytes that, inside $(...) or `...`, can only be part of a command word.
func isPlain(b byte) bool {
	return isNameByte(b) || b >= 0x80 || b == '\r' || b == '-' || b == '.' || b == ',' || b == '@' || b == '%' || b == '+'
}

// users of the pinned bash:5.2.21 image (/etc/passwd): ~name expands only for these.
var users = []string{"root", "bin", "daemon", "adm", "lp", "sync", "shutdown", "halt", "mail", "news",
	"uucp", "operator", "man", "postmaster", "cron", "ftp", "sshd", "at", "squid", "xfs", "games",
	"cyrus", "vpopmail", "ntp", "smmsp", "guest", "nobody"}

func userPrefix(p string, whole bool) bool {
	for _, u := range users {
		if whole && u == p || !whole && len(u) >= len(p) && u[:len(p)] == p {
			return true
		}
	}
	return false
}

var reserved = map[string]bool{"if": true, "then": true, "else": true, "elif": true, "fi": true, "case": true,
	"esac": true, "for": true, "select": true, "while": true, "until": true, "do": true, "done": true,
	"in": true, "function": true, "time": true, "coproc": true, "{": true, "}": true, "!": true,
	"[[": true, "]]": true, "exec": true, ".": true, "command_not_found_handle": true}

func (s *state) step(b byte, out []reader.Event) []reader.Event {
	if s.mode == mLost {
		return s.lostStep(b, out)
	}
	if s.pidJust {
		switch {
		case b == '{' || b == '(':
			// bash's lexer reads $${ and $$( as $ then ${ or $(, which must close
			// (K="$${" is a syntax error, not the pid and a brace): not modelled.
			return s.lose(out)
		case b == '\\' && !s.esc, b == '\n' && s.esc:
			// a backslash, or the newline of a line continuation: the byte after
			// it decides, as if the continuation were not there
		default:
			s.pidJust = false
		}
	}
	if s.ampJust {
		switch {
		case b == '&' || b == '>':
			return s.lose(out) // && (an AND list) and &> (a redirection): not modelled
		case b == '\\' && !s.esc, b == '\n' && s.esc:
			// a line continuation: the byte after it decides
		default:
			s.ampJust = false
		}
	}
	if s.esc {
		s.esc = false
		if b == '\n' {
			if s.mode == mParam {
				s.unknown() // the continuation joins two words into a name env1 may not set
			}
			if s.mode == mName && s.name.s != "" {
				s.joined = true // A\<newline>B=v sets AB, a key env1 may not import: endWord
			}
			return out // line continuation: both bytes vanish
		}
		return s.escaped(b, out)
	}
	if s.dollar {
		s.dollar = false
		return s.dollarByte(b, out)
	}
	switch s.mode {
	case mBlank:
		return s.blank(b, out)
	case mName:
		switch {
		case isNameByte(b) && (s.name.s != "" || isNameStart(b)):
			s.name = s.name.add(str(b))
		case b == '=' && s.name.s != "":
			s.wtype, s.key, s.kind, s.mode, s.tildeOK = wAssign, s.name.s, reader.Value, mWord, true
			s.self = strings.HasPrefix(s.key, "v1_") // literal bytes could spell v1_<key>
		case (b == '+' || b == '[') && s.name.s != "":
			return s.lose(out)
		case b == '\\':
			s.esc = true // a continuation keeps the name going
		default:
			s.badID = s.bi == biExport && badIDByte(b, s.name.s == "")
			if s.bi == biNone || !isMeta(b) {
				s.toCmd() // a builtin's NAME argument ends at a meta byte; anything else is not one
			}
			return s.word(b, out)
		}
	case mWord:
		return s.word(b, out)
	case mSQ:
		if b == '\'' {
			s.mode = mWord
		} else {
			s.add(b, rSQuote)
		}
	case mDQ:
		switch b {
		case '"':
			s.mode = mWord
		case '\\':
			s.esc = true
		case '$':
			s.dollar = true
		case '`':
			s.mode, s.ret, s.sub = mBack, mDQ, text{}
		default:
			s.add(b, rDQuote)
		}
	case mAnsi:
		switch b {
		case '\'':
			s.mode = mWord
		case '\\':
			s.mode = mAnsiEsc
		default:
			s.add(b, rAnsiC)
		}
	case mAnsiEsc:
		s.mode = mAnsi
		if c, ok := ansiEsc[b]; ok {
			s.add(c, rAnsiC)
		} else if b == '\n' || b == 'x' || b == 'u' || b == 'U' || b == 'c' || b >= '0' && b <= '7' {
			s.unknown()
		} else {
			s.add('\\', rAnsiC)
			s.add(b, rAnsiC)
		}
	case mParam:
		if isNameByte(b) {
			s.pname = capName(s.pname, b)
			return out
		}
		if b == '\\' {
			s.esc = true
			return out
		}
		s.mode = s.ret
		return s.step(b, s.named(true, out))
	case mBrace:
		return s.braceByte(b, out)
	case mParenStart:
		if b == '(' {
			return s.lose(out) // $(( arithmetic
		}
		s.mode = mParen
		return s.step(b, out)
	case mParen:
		switch b {
		case ')':
			return s.closeSub(true, out)
		case '(':
			// The parser reads $(...) with the line, so an error at this ( exits bash.
			_, stopped, lost, in := innerRun(s.sub.s+"(", false)
			switch {
			case stopped && !lost:
				return s.comsubExit(out)
			case in.mode == mFunc:
				s.mode, s.seek = mFunc, ')'
			case in.mode == mSeek && in.seek == '(':
				s.mode, s.seek, s.subSeek = mSeek, '(', true // a subshell: its first token decides
			default:
				s.mode, s.seek = mSeek, ')'
			}
		case '#', '$', '\\':
			if s.subError() {
				return s.comsubExit(out)
			}
			switch {
			case b == '$':
				s.mode = mSubDollar
			case b == '\\':
				s.mode = mSubEsc
			case s.subWordStart():
				s.mode = mSubNote
			default:
				s.mode, s.seek = mSeek, ')'
			}
		case '\'', '"', '`':
			// Only bash's full grammar finds the closing ) now; an end of file
			// with no ) left is still certain: a syntax error.
			if s.subError() {
				return s.comsubExit(out)
			}
			s.mode, s.seek = mSeek, ')'
		default:
			s.sub = s.sub.add(str(b))
		}
	case mSubNote:
		// parse_comsub reads $(...) with the real parser, so a ) in a comment
		// does not close it; the comment's text does not matter.
		if b == '\n' {
			s.sub, s.mode = s.sub.add("\n"), mParen
		}
	case mSubDollar:
		if isMeta(b) && b != '(' {
			s.sub, s.mode = s.sub.add("$"), mParen // a $ before a blank or an operator is a plain word
			return s.step(b, out)
		}
		s.mode, s.seek = mSeek, ')'
		return s.step(b, out)
	case mSubEsc:
		switch {
		case b == '\n' && s.subWordStart():
			s.mode = mParen // a line continuation between words
			return out
		case b == '\n':
			// Inside a word: $(}\<LF> makes bash exit, $(a\<LF>b) runs ab.
			return s.lose(out) // shortcut: only the continuation between words is probed
		}
		s.mode, s.seek = mSeek, ')'
		return s.step(b, out)
	case mBack:
		switch b {
		case '`':
			return s.closeSub(false, out)
		case '\\':
			s.mode = mBackEsc
		default:
			s.sub = s.sub.add(str(b))
		}
	case mBackEsc:
		// In `...` a backslash quotes only $ ` \ (and " inside double quotes).
		s.mode = mBack
		if b == '$' || b == '`' || b == '\\' || b == '"' && s.ret == mDQ {
			s.sub = s.sub.add(str(b))
		} else {
			s.sub = s.sub.add("\\" + str(b))
		}
	case mSeek:
		switch s.seek {
		case '{', '(': // the first token of a group or of a subshell
			switch {
			case isBlank(b) || b == '\n':
				return out
			case b == ';' || s.seek == '{' && (b == '&' || b == '|'):
				return s.seekError(out) // "{ ;", "( ;": a list needs a command first
			case b == '}':
				s.seek = 'g' // a reserved word, if a blank or an operator follows
				return out
			case b == '(' && s.seek == '{':
				s.seek = '(' // a subshell in the group
				return out
			}
			if s.seek == '{' {
				s.seek = '}'
			} else {
				s.seek = ')'
			}
		case 'g':
			if isMeta(b) {
				return s.seekError(out) // "{ }", "( }"
			}
			return s.lose(out)
		}
		if b == s.seek || b == '(' || b == ')' {
			return s.lose(out)
		}
	case mFunc:
		switch {
		case isBlank(b):
		case b == '\\':
			s.esc = true
		case b == ')':
			return s.lose(out) // a function definition
		case s.seek == ')' && (b == '\'' || b == '"' || b == '`'):
			// The next token is quoted: bash reads it whole first, so only an end
			// of file inside it is certain (an EOF error, not an exit).
			s.mode, s.seek = mSeek, b
		case s.seek == ')':
			return s.comsubExit(out)
		default:
			return s.syntax(out) // function_def: WORD '(' ')'
		}
	case mArr:
		return s.arrByte(b, out)
	case mArrEnd:
		return s.arrEnd(b, out)
	case mSkipLine:
		// jump_to_top_level(DISCARD) drops the rest of shell_getc's physical line,
		// so a backslash there continues nothing. But read_token peeked at the byte
		// after the bad ( or ; (after ";;" once more), and a backslash-newline at
		// that peek had already pulled the next line in: that line goes too.
		switch {
		case s.seek == 0:
		case b == '\\':
			s.esc = true // a newline next: continuation, peek again; else escaped ends the peek
			return out
		case b == ';' && s.seek == ';':
			s.seek = ':' // ";;": one more peek, for ";;&"
		default:
			s.seek = 0
		}
		if b == '\n' {
			s.mode = mBlank
		}
	case mComment:
		if b == '\n' && s.wtype == wElem {
			s.mode = mArr // a comment inside NAME=(...)
		} else if b == '\n' {
			s.mode, s.commentLine = mBlank, true
			return s.blank(b, out)
		}
	case mTilde:
		return s.tildeByte(b, out)
	}
	return out
}

var ansiEsc = map[byte]byte{'a': 7, 'b': 8, 'e': 27, 'E': 27, 'f': 12, 'n': '\n', 'r': '\r', 't': '\t',
	'v': 11, '\\': '\\', '\'': '\'', '"': '"', '?': '?'}

// blank handles a byte between words.
func (s *state) blank(b byte, out []reader.Event) []reader.Event {
	switch {
	case isBlank(b):
	case b == '\n':
		s.endSC()
		out = s.flush(out)
	case b == '#':
		s.mode = mComment
	case b == ';':
		if !s.scAny {
			return s.syntax(out)
		}
		s.endSC()
	case b == ')':
		return s.syntax(out)
	case b == '(':
		switch {
		case !s.scAny:
			s.mode, s.seek = mSeek, '(' // a subshell
		case (s.scCmd || s.bi != biNone) && s.nwords == 1:
			s.mode, s.seek = mFunc, 0
		default:
			return s.syntax(out)
		}
	case b == '&':
		return s.background(out)
	case b == '|' || b == '<' || b == '>':
		return s.lose(out)
	case b == '\\':
		s.esc = true // a word starts with an escaped byte, or a continuation
	default:
		if s.scSoft != 0 || s.roLine {
			return s.lose(out) // a word after a vanishing command word, or after a readonly error
		}
		s.startWord()
		return s.step(b, out)
	}
	return out
}

func (s *state) startWord() {
	s.scAny = true
	if s.nwords < 2 {
		s.nwords++
	}
	if s.scCmd || s.bi == biNoop {
		s.wtype, s.mode = wArg, mWord
	} else {
		s.wtype, s.mode = wName, mName
	}
}

// toCmd turns the word in command position into a command word.
func (s *state) toCmd() {
	s.wtype, s.mode, s.cmd = wCmd, mWord, s.name.s
	s.lit = s.name.s != ""
	s.name = text{}
}

// word handles a byte in the unquoted part of a word.
func (s *state) word(b byte, out []reader.Event) []reader.Event {
	if b == '\\' {
		s.esc = true // tildeOK and an unquoted keyword survive a line continuation
		return out
	}
	tildeOK := s.tildeOK
	s.tildeOK = false
	if s.wtype == wAssign && tildeOK && b == '~' {
		s.mode, s.tilde = mTilde, ""
		return out
	}
	if s.wtype == wAssign && b == '(' && s.val.s == "" && !s.lit && s.exp == 0 && !s.failed {
		if assignClass[s.key] != aPlain || s.bi != biNone {
			return s.lose(out) // an array of one of bash's own variables
		}
		s.mode, s.akey, s.wtype = mArr, s.key, wElem // NAME=( is an array
		return out
	}
	if isMeta(b) {
		if out = s.endWord(out); s.mode == mLost || s.mode == mDead {
			s.lostStart = b == '\n'
			return out
		}
		if s.mode == mSeek {
			return s.step(b, out)
		}
		if s.akey != "" {
			s.mode, s.wtype = mArr, wElem
			return s.arrByte(b, out)
		}
		s.mode = mBlank
		return s.blank(b, out)
	}
	switch b {
	case '\\':
		s.esc = true
		s.cmdQuoted = true
	case '\'':
		s.mode, s.lit, s.cmdQuoted = mSQ, true, true
	case '"':
		s.mode, s.lit, s.cmdQuoted = mDQ, true, true
	case '`':
		s.mode, s.ret, s.sub, s.cmdQuoted = mBack, mWord, text{}, true
	case '$':
		s.dollar, s.cmdQuoted = true, true
	default:
		if b == '{' && s.wtype == wAssign && s.bi != biNone {
			s.unknown() // a builtin's arguments get brace expansion: export A={a,b} sets A=b
		}
		if s.wtype == wCmd && s.bi == biNone {
			// Brace expansion of a command word: {true,x} runs the builtin true,
			// {export,A=1} sets A, {,} runs nothing. Its words are not followed.
			// shortcut: any , or . inside the braces counts ({a.b} does not expand), probe before narrowing.
			switch {
			case b == '{' && s.cbrace == 0:
				s.cbrace = 1
			case (b == ',' || b == '.') && s.cbrace == 1:
				s.cbrace = 2
			case b == '}' && s.cbrace == 2:
				return s.lose(out)
			}
		}
		s.add(b, rAssign)
		if b == ':' && s.wtype == wAssign {
			s.tildeOK = true
		}
	}
	return out
}

// escaped handles the byte after a backslash that is not a newline.
func (s *state) escaped(b byte, out []reader.Event) []reader.Event {
	if s.dollar {
		s.dollar = false
		s.add('$', rAssign)
	}
	switch s.mode {
	case mBlank:
		if s.scSoft != 0 || s.roLine {
			return s.lose(out)
		}
		s.startWord()
		s.toCmdIfName()
		s.add(b, rBackslash)
	case mName:
		s.toCmd()
		s.cmdQuoted = true
		s.add(b, rBackslash)
	case mWord:
		s.tildeOK, s.cmdQuoted = false, true
		s.add(b, rBackslash)
	case mTilde:
		s.tildeLiteral()
		s.mode = mWord
		s.add(b, rBackslash)
	case mParam:
		s.mode = s.ret
		if out = s.named(true, out); s.mode == mLost {
			return s.lostStep(b, out)
		}
		return s.escaped(b, out)
	case mArr:
		s.mode, s.lit = mWord, true // an element starting with an escaped byte
	case mArrEnd:
		return s.lose(out) // ")\x": one scalar word, not modelled
	case mFunc:
		if s.seek == ')' {
			return s.comsubExit(out)
		}
		return s.syntax(out)
	case mSkipLine:
		s.seek = 0 // the peek saw a backslash, not a continuation
	case mDQ:
		if b == '$' || b == '`' || b == '"' || b == '\\' {
			s.add(b, rDQEscape)
		} else {
			s.add('\\', rDQEscape)
			s.add(b, rDQEscape)
		}
	}
	return out
}

func (s *state) toCmdIfName() {
	if s.wtype == wName {
		s.toCmd()
		s.cmdQuoted = true
	}
}

// dollarByte decides what a $ means from the byte after it.
func (s *state) dollarByte(b byte, out []reader.Event) []reader.Event {
	inDQ := s.mode == mDQ
	switch {
	case b == '_':
		s.unknown()
		s.ret, s.mode = s.mode, mParam
	case isNameStart(b):
		s.ret, s.mode, s.pname = s.mode, mParam, str(b) // named decides the expansion
	case (b == '@' || b == '*') && s.bi != biNone:
		s.unknown() // how a builtin's NAME=value argument joins the positional parameters is not probed
	case b >= '1' && b <= '9' || b == '@' || b == '*':
		s.env(xVar)
	case b == '#' || b == '$':
		s.env(xFull)
		s.pidJust = b == '$'
	case b == '0' || b == '?' || b == '!' || b == '-':
		s.unknown()
	case b == '{':
		s.ret, s.mode, s.brace = s.mode, mBrace, bStart
	case b == '(':
		s.ret, s.mode, s.sub = s.mode, mParenStart, text{}
	case b == '[':
		return s.lose(out)
	case b == '\\':
		s.esc, s.dollar = true, true // $\<newline> continues the line: the $ is still undecided
	case b == '\'' && !inDQ:
		s.mode, s.lit = mAnsi, true
	case b == '"' && !inDQ:
		s.mode, s.lit = mDQ, true // $"..." is plain "..." in the C locale
	default:
		s.add('$', rAssign)
		return s.step(b, out)
	}
	return out
}

func (s *state) braceByte(b byte, out []reader.Event) []reader.Event {
	quoteLike := b == '\'' || b == '"' || b == '`' || b == '$' || b == '\\' || b == '{'
	switch s.brace {
	case bStart:
		switch {
		case b == '}':
			return s.badSubst(out)
		case b == '_' || b == '!' || b == '0' || b == '?' || b == '-' || quoteLike:
			return s.lose(out)
		case isNameStart(b):
			s.brace, s.pname = bName, str(b)
		case b == '#':
			s.brace = bHash
		case b >= '1' && b <= '9':
			s.brace, s.pname = bDigit, str(b)
		case b == '@' || b == '*':
			s.brace = bVar1
		case b == '$':
			s.brace = bFull1
		default:
			s.brace = bBad
		}
	case bName, bHashName:
		switch {
		case isNameByte(b):
			s.pname = capName(s.pname, b)
		case b == '}':
			if s.brace == bHashName && s.wtype == wAssign && s.unsetNow(s.pname) {
				s.exp |= xFull
				s.add('0', rParam) // unset in both envs: length 0
				s.mode, s.pname = s.ret, ""
				return out
			}
			if s.brace == bHashName {
				s.env(xFull) // ${#NAME} is a length: never empty
			}
			s.mode = s.ret
			return s.named(s.brace == bName, out)
		case s.brace == bName && b == '?':
			s.brace = bReq
		case s.brace == bName && b == ':':
			s.brace = bColon
		case s.brace == bName && (b == '-' || b == '+'):
			return s.defaultOp(b == '+', false, out)
		case quoteLike || isOperator(b):
			return s.lose(out)
		default:
			s.brace = bBad
		}
	case bHash:
		switch {
		case b == '}':
			s.env(xFull)
			s.mode = s.ret
		case isNameStart(b) && b != '_':
			s.brace, s.pname = bHashName, str(b)
		default:
			return s.lose(out)
		}
	case bDigit, bVar1, bFull1:
		switch {
		case b == '}':
			switch {
			case s.brace == bFull1:
				s.env(xFull)
			case s.brace == bDigit && len(s.pname) > 1:
				s.exp |= xSubst // only $1..$9 are ever set: ${10} and up are empty in both envs
			case s.brace == bVar1 && s.bi != biNone:
				s.unknown()
			default:
				s.env(xVar)
			}
			s.mode, s.pname = s.ret, ""
		case s.brace == bDigit && b >= '0' && b <= '9':
			s.pname = capName(s.pname, b)
		default:
			return s.lose(out)
		}
	case bBad:
		switch {
		case b == '}':
			return s.badSubst(out)
		case quoteLike:
			return s.lose(out)
		}
	case bColon:
		switch b {
		case '?':
			s.brace = bReq
		case '-', '+':
			return s.defaultOp(b == '+', true, out)
		default:
			return s.lose(out)
		}
	case bDef:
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
	case bReq:
		switch {
		case b == '}':
			return s.required(out)
		case b == '\'' && s.ret != mDQ:
			s.brace = bReqSQ
		case b == '"' && s.ret != mDQ:
			s.brace = bReqDQ
		case quoteLike || b == '\n':
			return s.lose(out) // the word may hold expansions or nested braces
		}
	case bReqSQ:
		switch b {
		case '\'':
			s.brace = bReq
		case '\n':
			return s.lose(out)
		}
	case bReqDQ:
		switch b {
		case '"':
			s.brace = bReq
		case '$', '`', '\\', '\n':
			return s.lose(out)
		}
	}
	return out
}

// required ends ${NAME?w} or ${NAME:?w}. env0 does not set NAME, so bash prints
// w and exits there; env1 sets NAME to v1_NAME and goes on (subst.c,
// parameter_brace_expand_error). The whole file then depends on the environment.
func (s *state) required(out []reader.Event) []reader.Event {
	n := s.pname
	if len(n) > maxName || special(n) || s.isSet(n) || s.unsetNow(n) || s.abs1 || s.wtype == wAssign && strings.HasPrefix(s.key, n) {
		// Set by the file, unset in env1 too, or a key env1 may leave unchanged.
		return s.lose(out)
	}
	s.envWhy(xFull, rRequired) // env1: a value, never empty
	s.ref, s.mode = true, s.ret
	return out
}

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

// named finishes the expansion of s.pname ($NAME, ${NAME}; ${#NAME} when
// plain is false). A name the file set earlier expands to the file's value:
// exact inside an assignment (no word splitting there) when that value is.
// A name bash sets itself reads as special.go says.
func (s *state) named(plain bool, out []reader.Event) []reader.Event {
	n := s.pname
	s.pname = ""
	if s.badID && s.mode != mDQ && special(n) {
		s.unknown() // unquoted, $IFS or $PS4 split export's word: a NAME may come out (export PATH)
		return out
	}
	if v, ok := refExact[n]; ok && !s.isSet(n) {
		switch {
		case !plain:
			s.unknown()
		case s.wtype == wAssign:
			s.exp |= xFull
			for i := 0; i < len(v); i++ {
				s.add(v[i], rSpecial)
			}
		case strings.Trim(v, " \t\n") == "":
			s.exp |= xSubst // unquoted $IFS splits into no word at all
		default:
			s.exp |= xFull
		}
		return out
	}
	if c := refClass[n]; c != refPlain && !s.isSet(n) {
		switch {
		case c == refLose:
			return s.lose(out)
		case !plain:
			s.unknown()
		default:
			s.envWhy(xFull, rSpecial) // set in env0 too: as a command word it is a command in both
			if s.wtype == wAssign && strings.HasPrefix(s.key, n) {
				s.self = true
			}
		}
		return out
	}
	switch {
	case s.unsetNow(n):
		if !plain {
			s.unknown()
		}
		s.exp |= xSubst // unset by the file: empty in both envs
	case !s.isSet(n):
		if plain {
			s.env(xVar)
			if s.wtype == wAssign && strings.HasPrefix(s.key, n) {
				s.self = true // env1 gives v1_<name>, a prefix of v1_<key>
			}
		}
	case plain && s.wtype == wAssign:
		s.fileExpand(n, rParam)
	case s.badID && (s.mode == mDQ || plain && s.noSplit(n)):
		// export's invalid word stays one word with no NAME: its value does not matter
	default:
		s.unknown()
	}
	return out
}

// fileExpand appends the value the file gave name, or commits Unknown when
// that value is not exact (Env, Unknown or an array).
func (s *state) fileExpand(name string, rule uint8) {
	v, ok := s.fileVal(name)
	if !ok || s.bi != biNone && holds(s.sc.s, name) {
		// A builtin's words are all expanded before it assigns any of them.
		s.unknown()
		return
	}
	s.exp |= xFull
	for i := 0; i < len(v); i++ {
		s.add(v[i], rule)
	}
}

// fileVal returns the value the file set name to last, and whether that value
// is the same in env0 and env1. An Env value is not: K=v1_K reads as Env but
// expands to the same bytes in both.
func (s *state) fileVal(name string) (string, bool) {
	if inSet(s.arrs, name) {
		return "", false
	}
	for _, list := range []string{s.sc.s, s.pend.s} {
		if kind, val, ok := find(list, name); ok {
			return val, kind == reader.Value
		}
	}
	kind, val, ok := lookup(s.dvals, name)
	return val, ok && kind == reader.Value
}

// noSplit reports whether $name, unquoted in export's invalid word, stays one
// word: the file set it, before this command, to an exact value with no blank.
func (s *state) noSplit(name string) bool {
	v, ok := s.fileVal(name)
	return ok && !holds(s.sc.s, name) && !strings.ContainsAny(v, " \t\n")
}

// isSet reports whether the file has set name so far (this line included).
func (s *state) isSet(name string) bool {
	return inSet(s.defs, name) || inSet(s.arrs, name) || holds(s.pend.s, name) || holds(s.sc.s, name)
}

func capName(n string, b byte) string {
	if len(n) <= maxName {
		n += str(b)
	}
	return n
}

// arrByte handles a byte between the elements of NAME=(...) (parse.y,
// parse_compound_assignment reads them with read_token).
func (s *state) arrByte(b byte, out []reader.Event) []reader.Event {
	switch {
	case isBlank(b) || b == '\n':
	case b == '#':
		s.mode = mComment
	case b == ')':
		s.mode = mArrEnd
	case b == ';' || b == '(':
		return s.arrayError(b, out)
	case b == '&' || b == '|' || b == '<' || b == '>' || b == '[':
		return s.lose(out)
	case b == '\\':
		s.esc = true
	default:
		s.mode = mWord
		return s.word(b, out)
	}
	return out
}

// arrEnd: after ")" a meta byte ends the array assignment; any other byte
// makes the whole thing one scalar word, which the model does not follow.
func (s *state) arrEnd(b byte, out []reader.Event) []reader.Event {
	if !isMeta(b) {
		return s.lose(out)
	}
	// A bad substitution in an element discards the whole line anyway.
	s.sc = put(s.sc, s.akey, kAbsent, "", "")
	s.akey, s.wtype = "", wNone
	out = s.endWord(out) // only resets the word fields
	s.mode = mBlank
	return s.blank(b, out)
}

func isOperator(b byte) bool {
	switch b {
	case ':', '-', '=', '+', '?', '#', '%', '/', '^', ',', '@', '[', '~':
		return true
	}
	return false
}

// badSubst: the expansion fails at run time, which discards the rest of the line.
// Expansion order inside one simple command is only modelled when nothing ran before.
func (s *state) badSubst(out []reader.Event) []reader.Event {
	if s.scExec || s.sc.s != "" || s.scDiscard {
		return s.lose(out)
	}
	s.failed, s.scDiscard, s.discard = true, true, true
	s.mode = s.ret
	return out
}

func (s *state) tildeByte(b byte, out []reader.Event) []reader.Event {
	switch {
	case isMeta(b) || b == ':' || b == '/':
		s.tildeResolve()
		s.mode = mWord
		return s.word(b, out)
	case b == '\\':
		s.esc = true
		return out
	case s.tilde == "" && (b == '+' || b == '-' || b >= '0' && b <= '9'):
		s.unknown() // ~+ ~- ~N: directory stack
		s.mode = mWord
		return s.word(b, out)
	case userPrefix(s.tilde+str(b), false):
		s.tilde += str(b)
		return out
	}
	s.tildeLiteral()
	s.mode = mWord
	return s.word(b, out)
}

func (s *state) tildeResolve() {
	switch {
	case s.tilde == "" && s.isSet("HOME"):
		s.fileExpand("HOME", rTilde) // the file's own HOME (an empty one gives "")
	case s.tilde == "" && inSet(s.unsets, "HOME"):
		s.unknown() // bash falls back to the passwd entry
	case s.tilde == "":
		s.envWhy(xFull, rTilde) // $HOME
		if s.wtype == wAssign && strings.HasPrefix(s.key, "HOME") {
			s.self = true
		}
	case s.tilde == "root":
		s.exp |= xFull
		for _, c := range []byte("/root") { // root's home in the image's /etc/passwd
			s.add(c, rTilde)
		}
	case userPrefix(s.tilde, true):
		s.unknown()
	default:
		s.tildeLiteral()
	}
	s.tilde = ""
}

func (s *state) tildeLiteral() {
	s.add('~', rTilde)
	for i := 0; i < len(s.tilde); i++ {
		s.add(s.tilde[i], rTilde)
	}
	s.tilde = ""
}

// add appends a literal byte to the current word.
func (s *state) add(b byte, rule uint8) {
	s.lit = true
	switch s.wtype {
	case wAssign:
		if s.kind == reader.Value {
			s.val = s.val.add(str(b))
			s.vrule = s.vrule.add(str(rule))
		}
	case wCmd:
		if len(s.cmd) < 25 {
			s.cmd += str(b)
		}
	}
}

func (s *state) env(class uint8) { s.envWhy(class, rParam) }

// envWhy makes the assignment Env; its entry keeps rule as its one rule code,
// so the commit names why (flush).
func (s *state) envWhy(class, rule uint8) {
	s.exp |= class
	if s.dflt && s.wtype == wAssign {
		s.unknown() // a second part that depends on the environment (defaultEnd)
		return
	}
	if s.wtype == wAssign && s.kind == reader.Value {
		s.kind, s.val, s.vrule = reader.Env, text{}, text{s: str(rule)}
	}
}

func (s *state) unknown() {
	s.exp |= xUnk
	if s.wtype == wAssign {
		s.kind, s.val, s.vrule = reader.Unknown, text{}, text{}
	}
}

func (s *state) execNow(rule uint8, out []reader.Event) []reader.Event {
	if s.scDiscard {
		return s.lose(out) // would depend on the order bash expands words in
	}
	s.scExec = true
	s.pexecRule = rule
	return out
}

// endWord finishes the current word.
func (s *state) endWord(out []reader.Event) []reader.Event {
	switch s.wtype {
	case wName:
		if s.bi != biNone {
			if out = s.nameArg(out); s.mode == mLost {
				return out
			}
			break
		}
		s.toCmd()
		fallthrough
	case wCmd:
		switch {
		case s.badID && s.exp&xUnk == 0:
			// export says "not a valid identifier" and goes on: nothing is set. Its
			// expansions still run ($(...): Exec; ${N?}: env0 exits).
		case s.bi != biNone:
			return s.lose(out) // a builtin argument that is not NAME or NAME=value: options, quotes, expansions
		case !s.cmdQuoted && s.cmd == "}" && s.nwords == 1:
			return s.syntax(out)
		case !s.cmdQuoted && s.cmd == "{" && s.nwords == 1:
			s.mode, s.seek = mSeek, '{' // a group: only a missing } or no command is certain
			return out
		case s.exp&xUnk != 0 && mayBeBuiltin(s.cmd) || !s.cmdQuoted && reserved[s.cmd] && (s.nwords == 1 || s.cmd != "{" && s.cmd != "}"):
			return s.lose(out) // a keyword, exec or ., or a word that may spell a builtin
		case builtins[s.cmd] != biNone:
			if s.inner && s.cmd != ":" && s.cmd != "true" && s.cmd != "false" {
				// It may print (echo, export alone): closeSub abstains. Read on as a
				// command, so a later syntax error in the text is still found.
				s.innerBI, s.scCmd, s.pexecRule = true, true, rCommand
				break
			}
			if builtins[s.cmd] == biOther || s.exp != 0 || s.cmdQuoted || s.sc.s != "" {
				// Not modelled; or the name holds an expansion (export$X is export in
				// env0 only), is quoted, or follows assignments (temporary for a builtin).
				return s.lose(out)
			}
			s.bi = builtins[s.cmd]
		case !s.lit && s.exp&xFull == 0:
			// The word expands to nothing (in env0 at least), so no command runs there.
			s.scSoft = 1
			if s.exp&xVar != 0 {
				s.scSoft = 2
			}
		default:
			s.scCmd = true
			s.pexecRule = rCommand
		}
	case wAssign:
		if s.joined && (assignClass[s.key] != aPlain || s.kind == reader.Value && s.val.s == "v1_"+s.key || s.kind == reader.Env && s.self) {
			return s.lose(out) // a reading that holds only if env1 imports the key, joined over a NUL or a continuation
		}
		if s.bi == biUnset || s.bi != biNone && (assignClass[s.key] != aPlain || inSet(s.ros, s.key)) {
			return s.lose(out) // unset A=1; export of one of bash's own variables or a readonly one
		}
		if s.bi == biNone && inSet(s.ros, s.key) && !s.failed {
			s.roLine = true // readonly: the assignment fails and bash drops the rest of the line
			break
		}
		if c := assignClass[s.key]; c != aPlain && !s.failed {
			var keep bool
			if out, keep = s.specialAssign(c, out); s.mode == mLost {
				return out
			}
			if !keep {
				break
			}
		} else if !unbound[s.key] && (s.kind == reader.Value && s.val.s == "v1_"+s.key || s.kind == reader.Env && s.self) {
			// env1 may keep its own v1_<key>: no change there, so the key is Env
			// (and, if env0 refuses, absent: see required). bash dropped an unbound one.
			s.kind, s.val, s.vrule, s.abs1 = reader.Env, text{}, text{s: str(rParam)}, true
		}
		if !s.failed {
			s.sc = put(s.sc, s.key, s.kind, s.val.s, s.vrule.s)
			if s.bi == biReadonly && !s.discard && !inSet(s.ros, s.key) {
				s.ros, s.biLine = addSet(s.ros, s.key), true
			}
		}
	}
	s.wtype, s.name, s.key, s.val, s.vrule, s.cmd = wNone, text{}, "", text{}, text{}, ""
	s.lit, s.exp, s.failed, s.cmdQuoted, s.tildeOK, s.dflt, s.badID, s.joined, s.cbrace = false, 0, false, false, false, false, false, false, 0
	return out
}

// specialAssign applies the assignment class c (special.go) to the assignment
// that just ended. keep is false when bash never sets the key.
func (s *state) specialAssign(c uint8, out []reader.Event) (o []reader.Event, keep bool) {
	envOrUnknown := func() {
		if s.self || s.kind == reader.Unknown || s.kind == reader.Value && s.val.s == "v1_"+s.key {
			s.kind = reader.Unknown // env1 may keep its v1_<key> unchanged: absent there too
		} else {
			s.kind = reader.Env // env0: never exported; env1: the imported name takes it
		}
		s.val, s.vrule = text{}, text{s: str(rSpecial)}
	}
	switch c {
	case aROEnv0:
		envOrUnknown()
		s.roLine = true
		return out, true
	case aROBoth:
		s.roLine = true
		return out, false
	case aShadow:
		envOrUnknown()
		return out, true
	case aIgnored:
		return out, false
	case aInteger:
		if s.kind == reader.Value && decimal(s.val.s) {
			return out, true
		}
	case aUnknown:
		s.kind, s.val, s.vrule = reader.Unknown, text{}, text{}
		return out, true
	}
	return s.lose(out), false // aMode, or an integer value that arithmetic may change
}

// mayBeBuiltin reports whether a command word whose literal bytes are lit
// may, with unknown expansions added, spell a builtin or the name . : those
// are at most 9 bytes of a-z, ':', '[' and '.'.
func mayBeBuiltin(lit string) bool {
	if len(lit) > 9 {
		return false
	}
	for i := 0; i < len(lit); i++ {
		if c := lit[i]; (c < 'a' || c > 'z') && c != ':' && c != '[' && c != '.' {
			return false
		}
	}
	return true
}

// nameArg finishes a NAME argument of export, declare, typeset, readonly or
// unset. export NAME does nothing to the environment: with set -a every name
// the file set is exported already, and a name it did not set has no value in
// env0 and its imported value in env1. Names bash sets itself (some held as
// unexported shell variables) and the worker's own function are outside.
func (s *state) nameArg(out []reader.Event) []reader.Event {
	n := s.name.s
	if special(n) || n == "_" || n == "command_not_found_handle" ||
		s.bi == biUnset && (s.isSet(n) || inSet(s.ros, n)) {
		return s.lose(out) // unset of a key the file set: reader.Run cannot delete it
	}
	switch {
	case s.discard: // an earlier command of this line failed: this one never runs
	case s.bi == biReadonly && !inSet(s.ros, n):
		s.ros, s.biLine = addSet(s.ros, n), true
	case s.bi == biUnset && !inSet(s.unsets, n):
		s.unsets, s.biLine = addSet(s.unsets, n), true
	}
	return out
}

// seekError is a syntax error found while seeking: inside $(...) bash exits.
func (s *state) seekError(out []reader.Event) []reader.Event {
	if s.subSeek {
		return s.comsubExit(out)
	}
	return s.syntax(out)
}

// subWordStart reports whether the $(... text read so far ends between words.
func (s *state) subWordStart() bool {
	return s.sub.s == "" || isMeta(s.sub.s[len(s.sub.s)-1])
}

// echoOut is the output of a $(...) or `...` text that is only `echo` and
// plain words (no option, quote, expansion or glob byte): the words joined by
// one space; the substitution strips the newline echo ends with.
func echoOut(sub string) (string, bool) {
	words := strings.FieldsFunc(sub, func(r rune) bool { return r == ' ' || r == '\t' })
	if len(words) == 0 || words[0] != "echo" || len(words) > 1 && words[1][0] == '-' {
		return "", false
	}
	for i := 0; i < len(sub); i++ {
		if !isPlain(sub[i]) && !isBlank(sub[i]) {
			return "", false
		}
	}
	return strings.Join(words[1:], " "), true
}

// endSC finishes a simple command.
func (s *state) endSC() {
	if !s.discard {
		if s.scSoft == 2 {
			// env1 runs the command, env0 keeps the assignments: they depend on the environment.
			s.sc = text{s: envAll(s.sc.s)}
			s.abs1 = s.abs1 || s.sc.s != ""
		}
		if !s.scCmd {
			s.pend = s.pend.add(s.sc.s)
		}
		if s.scCmd || s.scExec || s.scSoft == 2 {
			s.pexec = true
		}
	}
	s.sc, s.scAny, s.scCmd, s.scExec, s.scDiscard, s.scSoft, s.nwords, s.bi = text{}, false, false, false, false, 0, 0, biNone
}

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

// flush runs the finished command line: its assignments and commands take effect.
func (s *state) flush(out []reader.Event) []reader.Event {
	comment := s.commentLine
	s.commentLine = false
	if s.ref && s.abs1 {
		return s.lose(out) // env1's key set is not known exactly
	}
	each(s.pend.s, func(key string, kind reader.Kind, val, vrule string) {
		switch {
		case kind == kAbsent && inSet(s.defs, key):
			kind = reader.Unknown // exported earlier: reader.Run cannot delete it
		case kind == kAbsent:
			if !inSet(s.arrs, key) {
				s.arrs = addSet(s.arrs, key)
			}
			return
		case inSet(s.arrs, key):
			return // NAME=x on an array sets NAME[0]: still not exported
		case key == "_":
			return // bash resets $_ after every command; the dump always shows the same value
		}
		if !inSet(s.defs, key) {
			s.defs = addSet(s.defs, key)
		}
		s.dvals = addEntry(s.dvals, key, kind, val, vrule)
		out = append(out, reader.Event{Op: reader.OpBegin, Key: key, Rule: ruleIDs[rAssign]})
		for i := 0; i < len(val); {
			// One OpBytes per run of bytes with the same rule: a 2 MB value is a few
			// events, not 2 million (48 bytes each).
			j := i + 1
			for j < len(val) && vrule[j] == vrule[i] {
				j++
			}
			out = append(out, reader.Event{Op: reader.OpBytes, Key: val[i:j], Rule: ruleIDs[vrule[i]]})
			i = j
		}
		// The commit names what decided the reading: the rule that made the
		// value Env or Unknown (the entry's one rule code), a comment that ended
		// the line, else the line taking effect as a unit.
		why := rUnit
		switch {
		case kind != reader.Value && vrule != "":
			why = vrule[0]
		case kind == reader.Value && comment:
			why = rComment
		}
		out = append(out, reader.Event{Op: reader.OpCommit, Kind: kind, Rule: ruleIDs[why]})
	})
	if s.pexec {
		out = append(out, ev(reader.OpExec, s.pexecRule))
	}
	s.pend, s.pexec, s.discard, s.roLine, s.biLine = text{}, false, false, false, false
	s.mode = mBlank
	return out
}

func (s *state) syntax(out []reader.Event) []reader.Event {
	if s.ref && s.abs1 {
		return s.lose(out)
	}
	out = s.envRefuse(out) // OpStop hides every later event
	s.mode = mDead
	return append(out, ev(reader.OpStop, rSyntax))
}

// lose leaves the fragment: the file's effect becomes unknown (OpUnknown: a
// pipe or a redirection may run a command with no assignment on its line), and
// every key the current line may set becomes Unknown.
func (s *state) lose(out []reader.Event) []reader.Event {
	out = append(out, ev(reader.OpUnknown, rUnknown))
	unk := func(key string, _ reader.Kind, _, _ string) {
		out = append(out, reader.Event{Op: reader.OpBegin, Key: key, Rule: ruleIDs[rUnknown]},
			reader.Event{Op: reader.OpCommit, Kind: reader.Unknown, Rule: ruleIDs[rUnknown]})
	}
	each(s.pend.s, unk)
	each(s.sc.s, unk)
	if s.wtype == wAssign {
		unk(s.key, 0, "", "")
	}
	if s.akey != "" {
		unk(s.akey, 0, "", "") // inside or just after NAME=(...)
	}
	*s = state{mode: mLost, nulSkip: s.nulSkip, nuls: s.nuls}
	return out
}

// lostStep keeps reporting later NAME= lines as Unknown.
func (s *state) lostStep(b byte, out []reader.Event) []reader.Event {
	switch {
	case b == '\n':
		s.lostStart, s.lostName = true, text{}
	case !s.lostStart:
	case isNameByte(b) && (s.lostName.s != "" || isNameStart(b)):
		s.lostName = s.lostName.add(str(b))
	case b == '=' && s.lostName.s != "":
		out = append(out, reader.Event{Op: reader.OpBegin, Key: s.lostName.s, Rule: ruleIDs[rUnknown]},
			reader.Event{Op: reader.OpCommit, Kind: reader.Unknown, Rule: ruleIDs[rUnknown]})
		s.lostStart, s.lostName = false, text{}
	default:
		s.lostStart, s.lostName = false, text{}
	}
	return out
}

// end handles the end of input (or a surviving NUL byte).
func (s *state) end(out []reader.Event) []reader.Event {
	if s.mode == mLost {
		return out
	}
	if s.esc {
		return s.lose(out) // a backslash at end of file
	}
	switch s.mode {
	case mParen, mSubNote, mSubDollar, mSubEsc:
		if s.subError() {
			return s.comsubExit(out)
		}
		return s.syntax(out)
	case mFunc:
		if s.seek == ')' {
			return s.lose(out) // shortcut: end of file in a function header inside $( is not probed
		}
		return s.syntax(out)
	case mSeek:
		if s.seek == 'g' {
			return s.lose(out) // shortcut: "( }" right at the end of file is not probed
		}
		return s.syntax(out)
	case mSQ, mDQ, mAnsi, mAnsiEsc, mParenStart, mBack, mBackEsc, mBrace, mArr:
		return s.syntax(out) // unexpected EOF while looking for the closing quote
	case mArrEnd:
		return s.arrEnd('\n', out)
	case mParam:
		ret := s.ret
		if out = s.named(true, out); s.mode == mLost {
			return out
		}
		switch ret {
		case mDQ:
			return s.syntax(out) // "$a at the end of the file: the quote is still open
		case mWord, mBlank, mName:
		default:
			return s.lose(out) // $NAME ended the file inside another construct: not probed
		}
	case mTilde:
		s.tildeResolve()
	}
	if s.dollar {
		s.dollar = false
		s.add('$', rAssign)
	}
	s.mode = mWord
	out = s.word('\n', out)
	if s.mode == mSeek || s.mode == mArr || s.mode == mArrEnd {
		return s.syntax(out)
	}
	return out
}

// arrayError: a ; or ( inside NAME=(...) is a syntax error that bash recovers
// from (parse_compound_assignment discards): the whole line is dropped, the rest
// of the input line is skipped, and sourcing goes on.
func (s *state) arrayError(bad byte, out []reader.Event) []reader.Event {
	if s.biLine {
		return s.lose(out) // readonly or unset already took effect, but the line never runs
	}
	*s = state{mode: mSkipLine, seek: bad, nulSkip: s.nulSkip, nuls: s.nuls,
		defs: s.defs, arrs: s.arrs, dvals: s.dvals, abs1: s.abs1, ref: s.ref,
		ros: s.ros, unsets: s.unsets}
	return append(out, ev(reader.OpWarn, rArrayError))
}

// closeSub finishes $(...) (paren) or `...`: its text runs as a script in a
// subshell, so we read it with this same model. $(...) is parsed with the
// line, so its syntax errors are the line's; `...` is parsed only when it runs.
func (s *state) closeSub(paren bool, out []reader.Event) []reader.Event {
	if v, ok := echoOut(s.sub.s); ok {
		s.sub, s.mode = text{}, s.ret
		switch s.wtype {
		case wAssign:
			s.exp |= xFull
			for i := 0; i < len(v); i++ {
				s.add(v[i], rCmdSubst)
			}
		case wArg, wElem:
		default:
			return s.lose(out) // the output becomes a command word or a name
		}
		return out
	}
	if s.ros.s != "" || s.unsets.s != "" {
		return s.lose(out) // the subshell inherits them; innerRun starts afresh
	}
	sub := s.sub.s
	exec, stopped, lost, in := innerRun(sub, true)
	s.sub, s.mode = text{}, s.ret
	s.exp |= xSubst
	switch {
	case lost:
		return s.lose(out)
	case stopped && paren:
		return s.comsubExit(out)
	case stopped && !strings.Contains(sub, "\n"):
		// A syntax error in a one-line `...`: bash parses the whole line before it
		// runs any of it, so nothing runs and the output is empty.
		return out
	case stopped:
		// On a later line of `...`: bash ran the lines before it, which is not
		// followed here.
		return s.lose(out)
	case in.innerBI:
		return s.lose(out) // a builtin there may print: the output is not modelled
	case exec:
		return s.execNow(rCmdSubst, out)
	}
	return out
}

// subError reports a syntax error in the $(... text read so far.
func (s *state) subError() bool {
	_, stopped, lost, _ := innerRun(s.sub.s, false)
	return stopped && !lost
}

// comsubExit: a syntax error inside $(...) makes bash 5.2 exit, so no
// environment is dumped and the harness records the file as refused.
func (s *state) comsubExit(out []reader.Event) []reader.Event {
	s.mode = mDead
	return append(out, ev(reader.OpReject, rComsubExit))
}

// innerRun reads a substitution's text as a script. final: the text is complete,
// so an error at its end (an open quote or group) counts too. in is the state
// the text ends in.
func innerRun(src string, final bool) (exec, stopped, lost bool, in state) {
	s := state{lostStart: true, inner: true}
	var evs []reader.Event
	for i := 0; i < len(src) && s.mode != mDead; i++ {
		if evs = s.step(src[i], evs); s.mode == mLost {
			return false, false, true, s
		}
	}
	if s.mode != mDead && final {
		if evs = s.end(evs); s.mode == mLost {
			return false, false, true, s
		}
	}
	for _, e := range evs {
		switch {
		case e.Op == reader.OpExec:
			exec = true
		case e.Op == reader.OpStop:
			stopped = true
		case e.Op == reader.OpCommit && e.Kind == reader.Unknown:
			lost = true
		}
	}
	return exec, stopped, lost, s
}

// --- encoded assignment lists: kind, key length, key, value length, value, rules ---
//
// A list is an append-only log (put appends, so a line of n assignments costs
// O(n), not a copy of the list per assignment). A key's entry is its last one,
// except that a key once absent stays absent: NAME=x after NAME=(...) sets NAME[0].
// each and find read the log that way; capList (Canon) and envAll rewrite it
// compacted: one entry per key, in the order of each key's last entry.

func put(list text, key string, kind reader.Kind, val, vrule string) text {
	return list.add(enc(key, kind, val, vrule))
}

// find returns key's entry in list.
func find(list, key string) (kind reader.Kind, val string, ok bool) {
	absent := false
	for rest := list; rest != ""; {
		var k, v string
		var kd reader.Kind
		k, kd, v, _, rest = entry(rest)
		if k == key {
			kind, val, ok = kd, v, true
			absent = absent || kd == kAbsent
		}
	}
	if absent {
		kind, val = kAbsent, ""
	}
	return kind, val, ok
}

// lookup finds key's latest entry in an append-only text of list entries:
// through an index of entry offsets on the newest view of a spilled text
// (built on first use), else by a scan. Linear time over a whole file.
func lookup(t text, key string) (kind reader.Kind, val string, ok bool) {
	if !t.tip() {
		return find(t.s, key)
	}
	g := t.g
	if g.idx == nil {
		g.idx = map[string]int{}
		for off := 0; off < len(t.s); {
			k, _, _, _, rest := entry(t.s[off:])
			g.idx[k] = off
			off = len(t.s) - len(rest)
		}
	}
	off, ok := g.idx[key]
	if !ok {
		return 0, "", false
	}
	_, kind, val, _, _ = entry(t.s[off:])
	return kind, val, true
}

// addEntry appends an entry to t, keeping lookup's index current on an in-place append.
func addEntry(t text, key string, kind reader.Kind, val, vrule string) text {
	off, g := len(t.s), t.g
	t = t.add(enc(key, kind, val, vrule))
	if t.g == g && g != nil && g.idx != nil {
		g.idx[key] = off
	}
	return t
}

func holds(list, key string) bool {
	for rest := list; rest != ""; {
		var k string
		if k, _, _, _, rest = entry(rest); k == key {
			return true
		}
	}
	return false
}

func envAll(list string) string {
	var out strings.Builder
	each(list, func(k string, kd reader.Kind, _, _ string) {
		if kd == reader.Value {
			kd = reader.Env
		}
		out.WriteString(enc(k, kd, "", ""))
	})
	return out.String()
}

// capList makes every value longer than room the doomed buffer (see Canon).
func capList(list string, room int) string {
	var out strings.Builder
	each(list, func(k string, kd reader.Kind, v, r string) {
		if len(v) > room {
			dv, dr := doomed(room)
			v, r = dv.s, dr.s
		}
		out.WriteString(enc(k, kd, v, r))
	})
	return out.String()
}

// enc encodes an entry. vrule has one rule code per byte of val, or for an
// Env or Unknown entry (val empty) at most one: the rule that made it so.
func enc(key string, kind reader.Kind, val, vrule string) string {
	return string([]byte{byte(kind)}) + u32(len(key)) + key + u32(len(val)) + val + u32(len(vrule)) + vrule
}

func u32(n int) string { return string([]byte{byte(n >> 24), byte(n >> 16), byte(n >> 8), byte(n)}) }

func get32(s string) int { return int(s[0])<<24 | int(s[1])<<16 | int(s[2])<<8 | int(s[3]) }

// entry decodes the first entry of a list.
func entry(list string) (key string, kind reader.Kind, val, vrule, rest string) {
	kind = reader.Kind(list[0])
	kl := get32(list[1:])
	key = list[5 : 5+kl]
	list = list[5+kl:]
	vl := get32(list)
	val, list = list[4:4+vl], list[4+vl:]
	rl := get32(list)
	return key, kind, val, list[4 : 4+rl], list[4+rl:]
}

// each calls f for every key's entry, in the order of each key's last entry.
func each(list string, f func(key string, kind reader.Kind, val, vrule string)) {
	last := map[string]int{} // key -> offset of its last entry
	absent := map[string]bool{}
	for off := 0; off < len(list); {
		k, kd, _, _, rest := entry(list[off:])
		last[k] = off
		absent[k] = absent[k] || kd == kAbsent
		off = len(list) - len(rest)
	}
	for off := 0; off < len(list); {
		key, kind, val, vrule, rest := entry(list[off:])
		if last[key] == off {
			if absent[key] {
				kind, val, vrule = kAbsent, "", ""
			}
			f(key, kind, val, vrule)
		}
		off = len(list) - len(rest)
	}
}

// str is one byte as a string (string(b) would UTF-8-encode bytes >= 0x80).
func str(b byte) string { return string([]byte{b}) }
