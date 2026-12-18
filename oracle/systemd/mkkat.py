# Writes oracle/kat/systemd.jsonl: known answers for systemd 255 EnvironmentFile=,
# written by hand from prep/readers-bash-zsh-systemd.md section 4 (env-file.c
# parse_env_file_internal, env-util.c env_assignment_is_valid, fileio.c
# read_full_file at v255) and the verified facts of 17 Dec. Expectations are
# written before running anything; kat.py then checks them against the real lib.
#
# Usage: python3 -I mkkat.py > ../kat/systemd.jsonl
import base64
import json
import sys

# (name, file bytes, want vars as [(key, value)] or None for ok:false, why, env1 or None)
CASES = [
    ("fact-password", b"PASSWORD=p@ss#word$1\n", [(b"PASSWORD", b"p@ss#word$1")],
     "verified 17 Dec; VALUE state appends # and $ literally, no expansion (merge_env_file is not used)"),
    ("fact-private-key", b'PRIVATE_KEY="line1\\nline2"\n', [(b"PRIVATE_KEY", b"line1\\nline2")],
     "verified 17 Dec; DOUBLE_QUOTE_VALUE_ESCAPE keeps both bytes for \\ + n (only \"\\`$ and LF are special)"),
    ("fact-quoted", b'QUOTED="abc"\n', [(b"QUOTED", b"abc")],
     "verified 17 Dec; a quote at value start opens DOUBLE_QUOTE_VALUE, the closing quote is dropped"),
    ("fact-cmd", b"CMD=$(echo ran-a-command)\n", [(b"CMD", b"$(echo ran-a-command)")],
     "verified 17 Dec; EnvironmentFile= never expands or executes ($ is an ordinary VALUE byte)"),
    ("fact-note", b"NOTE=hello # comment\n", [(b"NOTE", b"hello # comment")],
     "verified 17 Dec; # starts a comment only in PRE_KEY, so it is part of an unquoted value"),
    ("single-quote-verbatim", b"K='a\\nb $x'\n", [(b"K", b"a\\nb $x")],
     "SINGLE_QUOTE_VALUE appends everything verbatim until the next '"),
    ("dq-escape-quote", b'K="a\\"b"\n', [(b"K", b'a"b')],
     "DOUBLE_QUOTE_VALUE_ESCAPE: \\\" appends only the quote (SHELL_NEED_ESCAPE)"),
    ("dq-escape-backslash", b'K="a\\\\b"\n', [(b"K", b"a\\b")],
     "DOUBLE_QUOTE_VALUE_ESCAPE: \\\\ appends one backslash"),
    ("dq-escape-dollar-backtick", b'K="a\\$b\\`c"\n', [(b"K", b"a$b`c")],
     "DOUBLE_QUOTE_VALUE_ESCAPE: \\$ and \\` append only the escaped byte"),
    ("dq-escape-other", b'K="a\\xb"\n', [(b"K", b"a\\xb")],
     "DOUBLE_QUOTE_VALUE_ESCAPE: any other byte keeps both bytes"),
    ("dq-line-continuation", b'K="a\\\nb"\n', [(b"K", b"ab")],
     "DOUBLE_QUOTE_VALUE_ESCAPE: backslash + LF drops both"),
    ("dq-multiline", b'K="a\nb"\nZ=end\n', [(b"K", b"a\nb"), (b"Z", b"end")],
     "DOUBLE_QUOTE_VALUE appends LF literally; quotes may span lines"),
    ("unquoted-escape-letter", b"K=a\\nb\n", [(b"K", b"anb")],
     "VALUE_ESCAPE appends the escaped byte itself, so \\n becomes n"),
    ("unquoted-escape-backslash", b"K=a\\\\b\n", [(b"K", b"a\\b")],
     "VALUE_ESCAPE: \\\\ becomes one backslash"),
    ("unquoted-continuation", b"K=a\\\n  b\nZ=end\n", [(b"K", b"a  b"), (b"Z", b"end")],
     "VALUE_ESCAPE drops the LF; leading blanks of the next line stay in the value"),
    ("comment-hash", b"# c\nK=v\n", [(b"K", b"v")], "PRE_KEY: # starts COMMENT until newline"),
    ("comment-semicolon", b"; c\nK=v\n", [(b"K", b"v")], "COMMENTS = #; (string-util.h), ; also starts a comment"),
    ("comment-no-continuation", b"# c \\\nK=v\n", [(b"K", b"v")],
     "COMMENT: backslash + newline goes back to PRE_KEY, a comment never continues since v254"),
    ("indented-comment", b"   # c\nK=v\n", [(b"K", b"v")], "PRE_KEY skips whitespace before deciding on a comment"),
    ("export-dropped", b"export K=v\nZ=end\n", [(b"Z", b"end")],
     "no export support in env-file.c: key 'export K' fails env_name_is_valid and strv_env_clean drops it"),
    ("invalid-utf8", b"K=\xff\nZ=end\n", None,
     "check_utf8ness_and_warn returns -EINVAL from the push callback: whole file rejected, unit does not start"),
    ("nul-byte", b"K=a\x00b\nZ=end\n", None, "read_full_file with ret_size=NULL rejects any NUL with -EBADMSG"),
    ("crlf", b"K=v\r\nZ=end\r\n", [(b"K", b"v"), (b"Z", b"end")],
     "NEWLINE = \\n\\r: CR ends the value, the LF is skipped as whitespace in PRE_KEY"),
    ("cr-in-double-quotes", b'K="a\r\nb"\n', [(b"K", b"a\r\nb")], "DOUBLE_QUOTE_VALUE appends CR and LF verbatim"),
    ("adjacent-quotes", b'K="a" "b"\n', [(b"K", b"ab")],
     "after a closing quote the state is PRE_VALUE: whitespace skipped, a new quote opens"),
    ("quote-after-text", b'K=x"y"\n', [(b"K", b'x"y"')], "VALUE appends quotes literally once a value started"),
    ("space-before-quote", b"K= 'x'\n", [(b"K", b"x")], "PRE_VALUE skips whitespace before the quote"),
    ("trailing-blanks", b"K=v  \t\nZ=end\n", [(b"K", b"v"), (b"Z", b"end")],
     "VALUE trims trailing whitespace at newline"),
    ("key-trailing-space", b"A =1\n", [(b"A", b"1")], "trailing whitespace of the key is stripped (last_key_whitespace)"),
    ("key-inner-space", b"A B=1\nZ=end\n", [(b"Z", b"end")],
     "key 'A B' fails env_name_is_valid ([A-Za-z0-9_], no leading digit); dropped by strv_env_clean"),
    ("key-leading-digit", b"1K=v\nZ=end\n", [(b"Z", b"end")], "env_name_is_valid_n: first byte may not be a digit"),
    ("key-dot", b"a.b=1\nZ=end\n", [(b"Z", b"end")], "VALID_BASH_ENV_NAME_CHARS has no dot"),
    ("unterminated-quote", b'K="abc\nZ=end\n', [(b"K", b"abc\nZ=end\n")],
     "EOF in DOUBLE_QUOTE_VALUE pushes everything up to EOF"),
    ("bom", b"\xef\xbb\xbfK=v\nZ=end\n", [(b"Z", b"end")],
     "U+FEFF passes the UTF-8 check, becomes part of the first key, which env_name_is_valid then drops"),
    ("duplicate-last-wins", b"K=a\nK=b\n", [(b"K", b"b")], "strv_env_replace_consume replaces the earlier entry"),
    ("empty-value", b"K=\nL=\"\"\n", [(b"K", b""), (b"L", b"")], "PRE_VALUE at newline pushes NULL value, strjoin gives K="),
    ("bare-key", b"K\nZ=end\n", [(b"Z", b"end")], "KEY state at newline drops the line silently"),
    ("empty-file", b"", [], "nothing to push; load_env_file returns 0 with an empty list"),
    ("trailing-backslash-eof", b"K=a\\", [(b"K", b"a")], "EOF in VALUE_ESCAPE pushes the value without the backslash"),
    ("eof-no-newline-trim", b"K=v  ", [(b"K", b"v")], "EOF in VALUE strips trailing whitespace like a newline"),
    ("leading-blank-lines", b"\n\n  \tK=v\n", [(b"K", b"v")], "PRE_KEY skips whitespace and blank lines"),
    ("value-equals", b"K=a=b\n", [(b"K", b"a=b")], "only the first = ends the key; later ones are value bytes"),
    ("env1-no-expansion", b"K=$HOME ${K1}\n", [(b"K", b"$HOME ${K1}")],
     "EnvironmentFile= does no expansion; PID 1 parses before the unit environment exists", {"HOME": "v1_HOME", "K1": "v1_K1"}),
]


def b64(b):
    return base64.b64encode(b).decode()


for case in CASES:
    name, data, want, why = case[:4]
    env1 = case[4] if len(case) > 4 else None
    rec = {"name": name, "file": b64(data), "env": "env1" if env1 else "env0"}
    if env1:
        rec["env1"] = env1
    if want is None:
        rec["want"] = {"ok": False, "x": False, "vars": {}}
    else:
        rec["want"] = {"ok": True, "x": False, "vars": {b64(k): b64(v) for k, v in want}}
    rec["why"] = why
    sys.stdout.write(json.dumps(rec, separators=(",", ":")) + "\n")
