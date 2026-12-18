// Rules of the python-dotenv 1.2.4 model, each with the upstream line it
// mirrors at tag v1.2.4.
package pydotenv

import "github.com/Nikhils-G/rashomon/reader"

const src = "https://github.com/theskumar/python-dotenv/blob/v1.2.4/src/dotenv/"

const (
	rUTF8       reader.RuleID = "python-dotenv/utf8"
	rKey        reader.RuleID = "python-dotenv/key"
	rBare       reader.RuleID = "python-dotenv/bare-key"
	rUnquoted   reader.RuleID = "python-dotenv/unquoted"
	rSquote     reader.RuleID = "python-dotenv/squote"
	rDquote     reader.RuleID = "python-dotenv/dquote"
	rEscape     reader.RuleID = "python-dotenv/escape"
	rCommit     reader.RuleID = "python-dotenv/commit"
	rError      reader.RuleID = "python-dotenv/error"
	rInterpLit  reader.RuleID = "python-dotenv/interp-literal"
	rInterpFile reader.RuleID = "python-dotenv/interp-file"
	rInterpEnv  reader.RuleID = "python-dotenv/interp-env"
	rReplay     reader.RuleID = "python-dotenv/unterminated-quote"
	rDepth      reader.RuleID = "python-dotenv/unknown-depth"
	rLost       reader.RuleID = "python-dotenv/unknown-lost"
)

func init() {
	reader.AddRules(
		reader.Rule{ID: rUTF8, Text: "The file is opened in text mode as strict UTF-8, so one invalid byte makes the whole call fail.", Source: src + "main.py#L63"},
		reader.Rule{ID: rKey, Text: "A key is a run of characters other than '=', '#' and whitespace (or a single-quoted run), after an optional 'export ' prefix.", Source: src + "parser.py#L21-L23"},
		reader.Rule{ID: rBare, Text: "A key with no '=' after it is kept with the value None.", Source: src + "parser.py#L168-L169"},
		reader.Rule{ID: rUnquoted, Text: "An unquoted value is the rest of the line, cut at whitespace followed by '#', then right-stripped.", Source: src + "parser.py#L125-L127"},
		reader.Rule{ID: rSquote, Text: "A single-quoted value runs to the next unescaped quote and may span lines.", Source: src + "parser.py#L27"},
		reader.Rule{ID: rDquote, Text: "A double-quoted value runs to the next unescaped quote and may span lines.", Source: src + "parser.py#L28"},
		reader.Rule{ID: rEscape, Text: "Inside double quotes \\\\ \\' \\\" \\a \\b \\f \\n \\r \\t \\v are decoded; inside single quotes only \\\\ and \\'.", Source: src + "parser.py#L33-L34"},
		reader.Rule{ID: rCommit, Text: "The binding ends at an optional comment and the end of the line; '=' then blanks then '#' gives an empty value.", Source: src + "parser.py#L164-L171"},
		reader.Rule{ID: rError, Text: "A statement that does not parse is skipped to the end of its line with a warning.", Source: src + "parser.py#L178-L185"},
		reader.Rule{ID: rInterpLit, Text: "Only ${NAME} and ${NAME:-default} are expanded; anything else with '$' is literal.", Source: src + "variables.py#L5-L15"},
		reader.Rule{ID: rInterpFile, Text: "A name set by an earlier line of the file resolves to that line's value, over the environment.", Source: src + "main.py#L305-L312"},
		reader.Rule{ID: rInterpEnv, Text: "Otherwise the name is looked up in os.environ, and the default is used only when the name is absent.", Source: src + "variables.py#L64-L67"},
		reader.Rule{ID: rReplay, Text: "A quote that never closes fails, and parsing restarts on the line after the opening quote.", Source: src + "parser.py#L179"},
		reader.Rule{ID: rDepth, Text: "Model limit: too many nested unterminated multi-line quotes, so the result is not modelled.", Source: src + "parser.py#L179"},
		reader.Rule{ID: rLost, Text: "Model limit: the prover dropped the value this ${NAME} refers to, so the result is not modelled.", Source: src + "main.py#L305-L312"},
	)
}
