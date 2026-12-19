// The variables bash 5.2.21 sets or treats specially itself, and what an
// assignment to or a reference of each one reads as in the harness (env0:
// nothing imported; env1: every word of the file imported as v1_<word>).
// Sources at the bash-5.2 tag (variables.c is unchanged by patches 1-21):
//
//	variables.c initialize_shell_variables: imports the environment, then sets
//	  IFS (never imported), PPID (set_ppid: readonly, replaces an imported one),
//	  OPTIND, OPTERR, BASH, BASH_VERSION, BASH_VERSINFO (make_vers_array:
//	  readonly), and UID/EUID (uidset: readonly only when not imported);
//	variables.c initialize_dynamic_variables: SECONDS, RANDOM, SRANDOM, LINENO,
//	  BASHPID, EPOCH*, HISTCMD, BASH_ARGV0... (INIT_DYNAMIC_VAR), and the arrays
//	  GROUPS, BASH_SOURCE... (init_dynamic_array_var: skipped when imported, so an
//	  imported name stays a plain variable);
//	variables.c special_vars[]: names with a hook on assignment (IFS, POSIXLY_CORRECT, ...);
//	shell.c main: a shell that is not interactive unbinds PS1 and PS2 (unbound below);
//	subst.c do_assignment_statements: a failed assignment (readonly) jumps to
//	  DISCARD, which drops the rest of the command line (evalstring.c parse_and_execute).
//
// Every behaviour below is pinned by a real reading in oracle/kat/bash-v2-extra.jsonl.
package bash

import "strings"

// Assignment classes.
const (
	aPlain   uint8 = iota
	aROEnv0        // readonly in env0 only (env1 imports the name): error there, plain in env1
	aROBoth        // readonly in both: "readonly variable", the key is never set
	aShadow        // env0 ignores or does not export it; env1's imported name is plain
	aIgnored       // the assignment changes nothing that is exported, in both envs
	aInteger       // integer attribute: the value is evaluated as arithmetic
	aUnknown       // the dump does not show the value assigned (SHLVL: the dump's exec lowers it) or depends on time
	aMode          // changes how bash reads the rest of the file: outside the fragment
)

var assignClass = map[string]uint8{
	"UID": aROEnv0, "EUID": aROEnv0,
	"PPID": aROBoth, "BASH_VERSINFO": aROBoth, "SHELLOPTS": aROBoth, "BASHOPTS": aROBoth,
	"GROUPS": aShadow, "FUNCNAME": aShadow, "DIRSTACK": aShadow, "BASH_ALIASES": aShadow,
	"BASH_CMDS": aShadow, "BASH_ARGC": aShadow, "BASH_ARGV": aShadow, "BASH_LINENO": aShadow,
	"BASH_SOURCE": aShadow, "RANDOM": aShadow, "SECONDS": aShadow, "EPOCHREALTIME": aShadow,
	"COMP_WORDBREAKS": aShadow,
	"BASHPID":         aIgnored, "BASH_ARGV0": aIgnored, "BASH_SUBSHELL": aIgnored,
	"OPTIND": aInteger, "SRANDOM": aInteger, "HISTCMD": aInteger,
	"SHLVL": aUnknown, "LINENO": aUnknown, "EPOCHSECONDS": aUnknown,
	"POSIXLY_CORRECT": aMode, "BASH_COMPAT": aMode, "IFS": aMode,
}

// Reference classes, for a name the file has not set.
const (
	refPlain uint8 = iota // unset in env0, v1_<name> in env1
	refEnv                // bash sets it in env0 to a non-empty value; env1 imports v1_<name>
	refLose               // varies between runs, depends on the harness, or changes when read
)

// refExact holds the names whose value is the same fixed text in both envs.
var refExact = map[string]string{
	"IFS":           " \t\n",
	"BASH_VERSION":  "5.2.21(1)-release",
	"BASH_VERSINFO": "5",
	"OPTIND":        "1",
	"OPTERR":        "1",
	"SHELLOPTS":     "allexport:braceexpand:hashall:interactive-comments",
	"BASHOPTS": "checkwinsize:cmdhist:complete_fullquote:extquote:force_fignore:globasciiranges:" +
		"globskipdots:hostcomplete:interactive_comments:patsub_replacement:progcomp:promptvars:sourcepath",
}

var refClass = map[string]uint8{
	"UID": refEnv, "EUID": refEnv, "PATH": refEnv, "LC_ALL": refEnv, "TERM": refEnv, "PS4": refEnv,
	"HOSTNAME": refEnv, "HOSTTYPE": refEnv, "MACHTYPE": refEnv, "OSTYPE": refEnv, "SHELL": refEnv,
	"BASH_LOADABLES_PATH": refEnv, "GROUPS": refEnv,
	"BASH":   refLose, // get_bash_name searches the start-up PATH, which env1 may set
	"LINENO": refLose, "PPID": refLose, "SHLVL": refLose, "PWD": refLose, "OLDPWD": refLose,
	"BASH_EXECUTION_STRING": refLose, "BASH_ARGV0": refLose, "BASH_SOURCE": refLose,
	"BASH_LINENO": refLose, "FUNCNAME": refLose, "RANDOM": refLose, "SRANDOM": refLose,
	"SECONDS": refLose, "EPOCHSECONDS": refLose, "EPOCHREALTIME": refLose, "BASHPID": refLose,
	"HISTCMD": refLose, "BASH_COMMAND": refLose, "BASH_SUBSHELL": refLose, "DIRSTACK": refLose,
	"BASH_CMDS": refLose, "BASH_ALIASES": refLose, "BASH_ARGC": refLose, "BASH_ARGV": refLose,
	"COMP_WORDBREAKS": refLose, "PIPESTATUS": refLose, "POSIXLY_CORRECT": refLose,
	"POSIX_PEDANTIC": refLose,
}

// unbound are the names bash unsets at start when the shell is not interactive
// (shell.c main: unbind_variable ("PS1"), unbind_variable ("PS2")), env1's imported
// v1_PS1 included. A reference to one the file has not set reads like a name the
// file unset (unsetNow); an assignment is plain.
var unbound = map[string]bool{"PS1": true, "PS2": true}

// unsetNow reports whether name is unset in both envs: the file unset it, or
// bash did at start, and the file has not set it since.
func (s *state) unsetNow(name string) bool {
	return !s.isSet(name) && (inSet(s.unsets, name) || unbound[name])
}

// special reports whether bash treats name itself in any way.
func special(name string) bool {
	_, a := assignClass[name]
	_, r := refClass[name]
	_, e := refExact[name]
	return a || r || e
}

// watched are the names whose mere presence in the file changes env1: env1
// imports v1_<name>, and bash then starts in POSIX mode (POSIXLY_CORRECT,
// POSIX_PEDANTIC) or exports a clock value with every dump (EPOCHREALTIME,
// EPOCHSECONDS). wire.Env1Names finds them anywhere, comments included.
var watched = []string{"POSIXLY_CORRECT", "POSIX_PEDANTIC", "EPOCHREALTIME", "EPOCHSECONDS"}

// idOther marks an identifier run that can no longer be a watched name.
const idOther = "\xff"

// watch follows the identifier runs of the raw input ([A-Za-z_][A-Za-z0-9_]*,
// as wire.Env1Names reads it) and reports a watched name when its run ends.
func (s *state) watch(b byte) bool {
	if isNameByte(b) && (s.idw != "" || isNameStart(b)) {
		if s.idw != idOther {
			w := s.idw + str(b)
			s.idw = idOther
			for _, x := range watched {
				if strings.HasPrefix(x, w) {
					s.idw = w
					break
				}
			}
		}
		return false
	}
	hit := isWatched(s.idw)
	s.idw = ""
	return hit
}

func isWatched(w string) bool {
	for _, x := range watched {
		if w == x {
			return true
		}
	}
	return false
}

// decimal reports whether v reads as itself under arithmetic evaluation.
func decimal(v string) bool {
	if v == "0" {
		return true
	}
	if v == "" || len(v) > 18 || v[0] < '1' || v[0] > '9' {
		return false
	}
	for i := 1; i < len(v); i++ {
		if v[i] < '0' || v[i] > '9' {
			return false
		}
	}
	return true
}
