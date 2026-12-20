// Rules of the Docker Compose 2.40.3 env_file reader (compose-go v2.9.1
// dotenv/parser.go, dotenv/godotenv.go, template/template.go). Each rule links
// the upstream line that decides it, at the pinned tag.
package compose

import "github.com/Nikhils-G/rashomon/reader"

const src = "https://github.com/compose-spec/compose-go/blob/v2.9.1/"

const (
	ruleKey          reader.RuleID = "compose/key"
	ruleKeyChar      reader.RuleID = "compose/key-char"
	ruleKeySpace     reader.RuleID = "compose/key-space"
	ruleExportEOF    reader.RuleID = "compose/export-eof"
	ruleEOFKey       reader.RuleID = "compose/eof-key"
	ruleInherit      reader.RuleID = "compose/inherit"
	ruleInheritOdd   reader.RuleID = "compose/inherit-odd"
	ruleUnquoted     reader.RuleID = "compose/unquoted"
	ruleComment      reader.RuleID = "compose/inline-comment"
	ruleCommit       reader.RuleID = "compose/commit"
	ruleSquote       reader.RuleID = "compose/squote"
	ruleDquote       reader.RuleID = "compose/dquote"
	ruleQuoteEscape  reader.RuleID = "compose/quote-escape"
	ruleEscape       reader.RuleID = "compose/escape"
	ruleOctal        reader.RuleID = "compose/octal"
	ruleUnterminated reader.RuleID = "compose/unterminated"
	ruleDollarEsc    reader.RuleID = "compose/dollar-escape"
	ruleDollarLit    reader.RuleID = "compose/dollar-literal"
	ruleVar          reader.RuleID = "compose/var"
	ruleDefault      reader.RuleID = "compose/var-default"
	ruleAlt          reader.RuleID = "compose/var-alt"
	ruleAltDef       reader.RuleID = "compose/var-alt-defined"
	ruleRequired     reader.RuleID = "compose/var-required"
	ruleNested       reader.RuleID = "compose/var-nested"
	ruleFold         reader.RuleID = "compose/var-fold"
	ruleOctalName    reader.RuleID = "compose/var-octal-name"
	ruleInvalid      reader.RuleID = "compose/invalid-template"
)

func init() {
	reader.AddRules(
		reader.Rule{ID: ruleKey, Text: "A key ends at '=', ':' or a newline; trailing whitespace is trimmed and leading spaces of the value are skipped.", Source: src + "dotenv/parser.go#L115-L146"},
		reader.Rule{ID: ruleKeyChar, Text: "A key character other than a letter, a digit, _ . - [ ] or a space or tab refuses the whole file.", Source: src + "dotenv/parser.go#L122-L132"},
		reader.Rule{ID: ruleKeySpace, Text: "A key that still holds an ASCII space after trimming refuses the whole file.", Source: src + "dotenv/parser.go#L49-L51"},
		reader.Rule{ID: ruleExportEOF, Text: "'export' followed only by whitespace up to the end of the file refuses it (zero length string).", Source: src + "dotenv/parser.go#L135-L137"},
		reader.Rule{ID: ruleEOFKey, Text: "A last line with no '=', ':' or newline becomes the value of the empty key.", Source: src + "dotenv/parser.go#L108-L146"},
		reader.Rule{ID: ruleInherit, Text: "A bare KEY line takes its value from the environment and is left out when the environment does not set it.", Source: src + "dotenv/parser.go#L53-L60"},
		reader.Rule{ID: ruleInheritOdd, Text: "A bare key that is not a plain identifier may or may not be set by the test environment, so the model abstains.", Source: src + "dotenv/parser.go#L53-L60"},
		reader.Rule{ID: ruleUnquoted, Text: "An unquoted value runs to the end of the line, without backslash escapes.", Source: src + "dotenv/parser.go#L152-L161"},
		reader.Rule{ID: ruleComment, Text: "In an unquoted value, a space followed by '#' starts a comment that ends the value (its trailing whitespace is trimmed); '#' without a space before it is kept.", Source: src + "dotenv/parser.go#L158"},
		reader.Rule{ID: ruleCommit, Text: "Trailing Unicode whitespace of an unquoted value is trimmed and the value is stored; a later assignment of the same key wins.", Source: src + "dotenv/parser.go#L159-L161"},
		reader.Rule{ID: ruleSquote, Text: "A single-quoted value is kept as written, may span lines, and only \\' loses its backslash.", Source: src + "dotenv/parser.go#L164-L204"},
		reader.Rule{ID: ruleDquote, Text: "A double-quoted value may span lines and is then escape-expanded and interpolated.", Source: src + "dotenv/parser.go#L194-L202"},
		reader.Rule{ID: ruleQuoteEscape, Text: "Inside quotes, a backslash before the closing quote character keeps the quote and drops the backslash.", Source: src + "dotenv/parser.go#L185-L189"},
		reader.Rule{ID: ruleEscape, Text: "In double quotes \\a \\b \\f \\n \\r \\t \\v \\\\ become control bytes, \\$ becomes $$, and any other backslash pair stays as written.", Source: src + "dotenv/parser.go#L216-L246"},
		reader.Rule{ID: ruleOctal, Text: "In double quotes \\0 and three octal digits up to 377 become that code point in UTF-8; other \\0 forms stay as written.", Source: src + "dotenv/parser.go#L226-L243"},
		reader.Rule{ID: ruleUnterminated, Text: "A quote that is never closed refuses the whole file.", Source: src + "dotenv/parser.go#L207-L213"},
		reader.Rule{ID: ruleDollarEsc, Text: "$$ is a literal $.", Source: src + "template/template.go#L178-L180"},
		reader.Rule{ID: ruleDollarLit, Text: "A $ not followed by $, a name or '{' is kept as written.", Source: src + "template/template.go#L39-L50"},
		reader.Rule{ID: ruleVar, Text: "$NAME and ${NAME} read the environment first, then earlier lines of the file, so the value depends on the environment.", Source: src + "dotenv/godotenv.go#L170-L182"},
		reader.Rule{ID: ruleDefault, Text: "${NAME-default} and ${NAME:-default} give the variable when set, so the value depends on the environment.", Source: src + "template/template.go#L323-L341"},
		reader.Rule{ID: ruleAlt, Text: "${NAME+alt} and ${NAME:+alt} give alt only when the variable is set, so a non-empty alt depends on the environment.", Source: src + "template/template.go#L303-L321"},
		reader.Rule{ID: ruleAltDef, Text: "${NAME+alt} after earlier assignments may be decided by the file itself; the model does not track earlier values and abstains.", Source: src + "template/template.go#L303-L321"},
		reader.Rule{ID: ruleRequired, Text: "${NAME?err} and ${NAME:?err} refuse the file when the variable is missing (or empty, with ':') and pass it when set, so the whole file depends on the environment; after an earlier assignment with ':', or in a part of a value the model does not follow, it abstains on the whole file.", Source: src + "template/template.go#L343-L360"},
		reader.Rule{ID: ruleNested, Text: "A '{' inside a default or alternate is matched by brace counting that skips a byte; the model abstains.", Source: src + "template/template.go#L255-L270"},
		reader.Rule{ID: ruleOctalName, Text: "In double quotes escapes are expanded before interpolation, so an octal escape that gives a letter, digit or _ can build a variable name that is no word of the file; the model abstains.", Source: src + "dotenv/parser.go#L194-L202"},
		reader.Rule{ID: ruleFold, Text: "Case-insensitive name matching also accepts the non-ASCII letters U+017F and U+212A; the model abstains near them.", Source: src + "template/template.go#L39-L50"},
		reader.Rule{ID: ruleInvalid, Text: "${ without a valid name, operator and closing brace on the same line refuses the whole file.", Source: src + "template/template.go#L189-L191"},
	)
}
