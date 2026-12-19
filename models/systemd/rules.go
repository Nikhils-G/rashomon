// Rules of the systemd model, each with a permalink into systemd v255
// src/basic/env-file.c, fileio.c, utf8.c or env-util.c.
package systemd

import "github.com/Nikhils-G/rashomon/reader"

const (
	envFile = "https://github.com/systemd/systemd/blob/v255/src/basic/env-file.c"
	fileio  = "https://github.com/systemd/systemd/blob/v255/src/basic/fileio.c"
	utf8c   = "https://github.com/systemd/systemd/blob/v255/src/basic/utf8.c"
	envUtil = "https://github.com/systemd/systemd/blob/v255/src/basic/env-util.c"
)

// Rule IDs used in events. RuleComment, RuleLeadSpace, RuleTrim and RuleDup
// emit no event; they are listed so explain can name them.
const (
	RuleNUL         reader.RuleID = "systemd/nul"
	RuleUTF8        reader.RuleID = "systemd/utf8"
	RuleComment     reader.RuleID = "systemd/comment"
	RuleNoEquals    reader.RuleID = "systemd/no-equals"
	RuleKey         reader.RuleID = "systemd/key"
	RuleName        reader.RuleID = "systemd/name"
	RuleLeadSpace   reader.RuleID = "systemd/lead-space"
	RuleRaw         reader.RuleID = "systemd/raw"
	RuleInnerSpace  reader.RuleID = "systemd/inner-space"
	RuleTrim        reader.RuleID = "systemd/trim"
	RuleEscape      reader.RuleID = "systemd/escape"
	RuleContinue    reader.RuleID = "systemd/continue"
	RuleSingleQuote reader.RuleID = "systemd/squote"
	RuleDoubleQuote reader.RuleID = "systemd/dquote"
	RuleDQEscape    reader.RuleID = "systemd/dq-escape"
	RuleDQKeep      reader.RuleID = "systemd/dq-keep"
	RuleDQContinue  reader.RuleID = "systemd/dq-continue"
	RuleEOL         reader.RuleID = "systemd/eol"
	RuleEOF         reader.RuleID = "systemd/eof"
	RuleDup         reader.RuleID = "systemd/dup"
	RuleArgMax      reader.RuleID = "systemd/arg-max"
	RuleSize        reader.RuleID = "systemd/size"
)

func init() {
	reader.AddRules(
		reader.Rule{ID: RuleNUL, Text: "A NUL byte anywhere in the file refuses the whole file (EBADMSG), so the unit does not start.", Source: fileio + "#L726-L735"},
		reader.Rule{ID: RuleUTF8, Text: "Invalid UTF-8 in a key or value, including U+FDD0-FDEF and U+xFFFE/xFFFF, refuses the whole file, although the log says \"ignoring\".", Source: envFile + "#L288-L313"},
		reader.Rule{ID: RuleComment, Text: "A '#' or ';' as the first non-whitespace byte of a line makes the line a comment; a trailing backslash does not continue it.", Source: envFile + "#L61-L64"},
		reader.Rule{ID: RuleNoEquals, Text: "A line that ends before any '=' is dropped silently.", Source: envFile + "#L76-L79"},
		reader.Rule{ID: RuleKey, Text: "The key is every byte from the first non-whitespace byte of the line to the first '=', minus trailing spaces and tabs.", Source: envFile + "#L75-L95"},
		reader.Rule{ID: RuleName, Text: "A key that is not [A-Za-z_][A-Za-z0-9_]* (for example \"export K\" or a key after a BOM) is dropped by strv_env_clean.", Source: envUtil + "#L28-L52"},
		reader.Rule{ID: RuleLeadSpace, Text: "Whitespace after '=' and after a closing quote is skipped.", Source: envFile + "#L118-L131"},
		reader.Rule{ID: RuleRaw, Text: "An unquoted value byte is kept as is: quotes, '#', ';' and '$' included, with no expansion.", Source: envFile + "#L135-L176"},
		reader.Rule{ID: RuleInnerSpace, Text: "Whitespace inside an unquoted value is kept once a later byte on the line is not whitespace.", Source: envFile + "#L165-L168"},
		reader.Rule{ID: RuleTrim, Text: "Trailing whitespace of an unquoted value is removed at the end of the line or file.", Source: envFile + "#L145-L147"},
		reader.Rule{ID: RuleEscape, Text: "Outside quotes a backslash takes the next byte literally, and that byte is never trimmed.", Source: envFile + "#L178-L188"},
		reader.Rule{ID: RuleContinue, Text: "Outside quotes a backslash before CR or LF drops both, so the value goes on on the next line.", Source: envFile + "#L181-L188"},
		reader.Rule{ID: RuleSingleQuote, Text: "Inside single quotes every byte up to the next ' is kept verbatim, newlines and backslashes included.", Source: envFile + "#L190-L200"},
		reader.Rule{ID: RuleDoubleQuote, Text: "Inside double quotes every byte up to the next unescaped \" is kept, newlines and CR included.", Source: envFile + "#L202-L214"},
		reader.Rule{ID: RuleDQEscape, Text: "Inside double quotes a backslash before \", \\, ` or $ gives just that byte.", Source: envFile + "#L219-L223"},
		reader.Rule{ID: RuleDQKeep, Text: "Inside double quotes a backslash before any other byte keeps both bytes, so \\n stays a backslash and an n.", Source: envFile + "#L224-L231"},
		reader.Rule{ID: RuleDQContinue, Text: "Inside double quotes a backslash before LF drops both.", Source: envFile + "#L233"},
		reader.Rule{ID: RuleEOL, Text: "Outside quotes CR or LF ends the assignment; K= gives an empty value.", Source: envFile + "#L98-L117"},
		reader.Rule{ID: RuleEOF, Text: "At the end of the file a started assignment is kept, so an unterminated quote takes the rest of the file.", Source: envFile + "#L257-L283"},
		reader.Rule{ID: RuleArgMax, Text: "An assignment longer than ARG_MAX-1 bytes is dropped, and ARG_MAX depends on the stack limit (2 MiB at an 8 MiB stack, never under 128 KiB), so one over 131,071 bytes is Unknown.", Source: envUtil + "#L78-L97"},
		reader.Rule{ID: RuleSize, Text: "A file longer than READ_FULL_BYTES_MAX (64 MiB - 1) is refused once the read buffer, rounded up by the allocator, is full: 64 MiB + 64 KiB or more is refused, between that and 64 MiB is Unknown.", Source: fileio + "#L626-L701"},
		reader.Rule{ID: RuleDup, Text: "When a key is assigned twice the last assignment wins.", Source: envUtil + "#L373-L403"},
	)
}
