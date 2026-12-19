// Rules of the bash 5.2.21 model: one plain sentence and an upstream link each.
// Sources are pinned at the bash-5.2 tag of the GNU savannah repository; the
// cgit server does not serve stable line anchors, so links name the file and
// the function (the observed behaviour is pinned by the oracle/kat/bash.jsonl cases).
package bash

import "github.com/Nikhils-G/rashomon/reader"

const src = "https://git.savannah.gnu.org/cgit/bash.git/tree/"

// rule codes index ruleIDs; value bytes keep one code each in the state.
const (
	rAssign uint8 = iota
	rSQuote
	rDQuote
	rDQEscape
	rBackslash
	rContinue
	rAnsiC
	rTilde
	rParam
	rCmdSubst
	rComment
	rCommand
	rPrefix
	rSeparator
	rSyntax
	rBadSubst
	rUnknown
	rNUL
	rUnit
	rComsubExit
	rArrayError
	rRequired
	rArray
	rSpecial
	rDefault
	nRules
)

var ruleIDs = [nRules]reader.RuleID{
	"bash/assign", "bash/squote", "bash/dquote", "bash/dq-escape", "bash/backslash",
	"bash/continuation", "bash/ansi-c", "bash/tilde", "bash/param", "bash/cmdsubst",
	"bash/comment", "bash/command", "bash/prefix-assign", "bash/separator",
	"bash/syntax-error", "bash/bad-subst", "bash/unknown", "bash/nul", "bash/unit", "bash/comsub-exit", "bash/array-error",
	"bash/var-required", "bash/array", "bash/special-var", "bash/param-default",
}

func init() {
	reader.AddRules(
		reader.Rule{ID: ruleIDs[rAssign], Text: "A word NAME=value before any command word, or after export, declare, typeset or readonly, is an assignment; set -a exports it. A name readonly made keeps its value. After export, a word that is no NAME (app.name=x, a lone CR, UTF-8 bytes) is not a valid identifier: bash sets nothing for it and goes on.", Source: src + "general.c?h=bash-5.2 (legal_identifier, assignment); builtins/setattr.def?h=bash-5.2 (set_or_show_attributes)"},
		reader.Rule{ID: ruleIDs[rSQuote], Text: "Inside single quotes every byte is literal, newlines included, until the next single quote.", Source: src + "parse.y?h=bash-5.2 (parse_matched_pair)"},
		reader.Rule{ID: ruleIDs[rDQuote], Text: "Inside double quotes bytes are literal except backslash, dollar, backquote and the closing quote.", Source: src + "parse.y?h=bash-5.2 (parse_matched_pair)"},
		reader.Rule{ID: ruleIDs[rDQEscape], Text: "In double quotes a backslash is removed only before $, `, \", \\ or newline; otherwise both bytes stay.", Source: src + "subst.c?h=bash-5.2 (expand_word_internal, case '\\\\')"},
		reader.Rule{ID: ruleIDs[rBackslash], Text: "Outside quotes a backslash makes the next byte literal and is itself removed.", Source: src + "subst.c?h=bash-5.2 (expand_word_internal, case '\\\\')"},
		reader.Rule{ID: ruleIDs[rContinue], Text: "Backslash-newline outside single quotes is removed before words are formed (line continuation).", Source: src + "parse.y?h=bash-5.2 (shell_getc)"},
		reader.Rule{ID: ruleIDs[rAnsiC], Text: "$'...' decodes C escapes such as \\n, \\t, \\a; an unknown escape keeps the backslash.", Source: src + "lib/sh/strtrans.c?h=bash-5.2 (ansicstr)"},
		reader.Rule{ID: ruleIDs[rTilde], Text: "An unquoted ~ at the start of a value (or after :) becomes $HOME, or a user's home directory; otherwise it stays literal.", Source: src + "subst.c?h=bash-5.2 (expand_word_internal, case '~'; bash_tilde_find_word)"},
		reader.Rule{ID: ruleIDs[rParam], Text: "$NAME, ${NAME}, $1, $#, $$ and the like expand to the environment's value, so the value depends on the environment.", Source: src + "subst.c?h=bash-5.2 (param_expand)"},
		reader.Rule{ID: ruleIDs[rCmdSubst], Text: "$(...) and backquotes run their command: a program is refused in the sandbox, so it expands to nothing and the file is Exec; echo, a builtin, gives its words.", Source: src + "subst.c?h=bash-5.2 (command_substitute)"},
		reader.Rule{ID: ruleIDs[rComment], Text: "A # at the start of a word starts a comment that runs to the end of the line.", Source: src + "parse.y?h=bash-5.2 (read_token, shellcomment)"},
		reader.Rule{ID: ruleIDs[rCommand], Text: "A word that is not an assignment is a command; in the sandbox a program is not found or refused, so the file is Exec. The builtins : true false echo export declare typeset readonly unset start no program.", Source: src + "execute_cmd.c?h=bash-5.2 (execute_disk_command, command_not_found_handle)"},
		reader.Rule{ID: ruleIDs[rPrefix], Text: "Assignments before a command word only go into that command's environment, so the shell keeps none of them.", Source: src + "execute_cmd.c?h=bash-5.2 (execute_simple_command)"},
		reader.Rule{ID: ruleIDs[rSeparator], Text: "; ends a simple command; an empty command before ; (or ;;) is a syntax error. An unquoted & also ends one and runs it in a background subshell: its assignments never reach the shell, a program it starts still runs, and the rest of the line is the next command; inside quotes & is a plain byte.", Source: src + "parse.y?h=bash-5.2 (simple_list1); execute_cmd.c?h=bash-5.2 (execute_command_internal, asynchronous)"},
		reader.Rule{ID: ruleIDs[rSyntax], Text: "A syntax error (unexpected token, quote open at end of file) discards the whole command line and stops sourcing; earlier lines stay set.", Source: src + "builtins/evalstring.c?h=bash-5.2 (parse_and_execute)"},
		reader.Rule{ID: ruleIDs[rBadSubst], Text: "${} is a bad substitution: the rest of that command line is discarded and sourcing goes on with the next line.", Source: src + "subst.c?h=bash-5.2 (parameter_brace_expand, exp_jump_to_top_level)"},
		reader.Rule{ID: ruleIDs[rUnknown], Text: "The input uses a construct outside the model's fragment (arrays, redirections, pipes, arithmetic, most ${...} operators), so the model does not guess whether a command runs or what any later line sets: the whole reading is an abstention.", Source: src + "parse.y?h=bash-5.2"},
		reader.Rule{ID: ruleIDs[rNUL], Text: "NUL bytes are deleted on read, but the byte after a deleted NUL is not checked, so a second NUL in a row survives and cuts the file there; more than 256 deleted NULs refuse the file. A deleted NUL inside a name joins its two halves ($P<NUL>ATH reads $PATH).", Source: src + "builtins/evalfile.c?h=bash-5.2 (_evalfile, the NUL loop)"},
		reader.Rule{ID: ruleIDs[rComsubExit], Text: "A syntax error inside $(...) makes bash exit while sourcing, so no environment comes back: the file counts as refused.", Source: src + "parse.y?h=bash-5.2 (parse_comsub)"},
		reader.Rule{ID: ruleIDs[rArrayError], Text: "A ; or ( inside NAME=(...) is an error bash recovers from: that command line is dropped, the rest of its input line is skipped, and sourcing goes on.", Source: src + "parse.y?h=bash-5.2 (parse_compound_assignment)"},
		reader.Rule{ID: ruleIDs[rRequired], Text: "${NAME?word} and ${NAME:?word} with NAME unset print word and make the shell exit; env1 sets NAME, so the whole file depends on the environment.", Source: src + "subst.c?h=bash-5.2 (parameter_brace_expand_error)"},
		reader.Rule{ID: ruleIDs[rArray], Text: "NAME=(...) makes NAME an array; set -a exports only scalars, so NAME leaves the environment, and a later NAME=x only sets NAME[0].", Source: src + "variables.c?h=bash-5.2 (make_env_array_from_var_list, array vars are skipped)"},
		reader.Rule{ID: ruleIDs[rSpecial], Text: "bash sets some variables itself: $IFS, $BASH, $BASH_VERSION, $OPTIND and a few more read as fixed text; UID, EUID, PPID, SHELLOPTS and BASHOPTS are readonly (the assignment fails and the rest of its line is dropped); arrays and dynamic variables such as GROUPS or RANDOM ignore an assignment; variables that change with time or the process read as unknown. A shell that is not interactive unsets PS1 and PS2 at start, imported ones too, so until the file sets them they are unset in every environment.", Source: src + "variables.c?h=bash-5.2 (initialize_shell_variables, uidset, set_ppid, initialize_dynamic_variables, special_vars); shell.c?h=bash-5.2 (main, unbind_variable (\"PS1\") when interactive_shell is 0)"},
		reader.Rule{ID: ruleIDs[rDefault], Text: "${NAME:-word} gives word when NAME is unset or empty, else its value; ${NAME-word} only when unset; ${NAME:+word} and ${NAME+word} give word when NAME is set (and not empty), else nothing. A NAME the file did not set is unset in env0 and set in env1, so the value depends on the environment.", Source: src + "subst.c?h=bash-5.2 (parameter_brace_expand, parameter_brace_expand_rhs)"},
		reader.Rule{ID: ruleIDs[rUnit], Text: "bash parses a whole command line before running it, so assignments and commands of a line take effect together when the line ends.", Source: src + "builtins/evalstring.c?h=bash-5.2 (parse_and_execute)"},
	)
}
