// Rules of the npm dotenv 18.0.10 model, each tied to the line of lib/main.js
// (parseRegex, L20-56, and the LINE regex, L8) that decides it.
package npmdotenv

import "github.com/Nikhils-G/rashomon/reader"

const src = "https://github.com/motdotla/dotenv/blob/v18.0.10/lib/main.js"

const (
	ruleLine      reader.RuleID = "npm-dotenv/line"
	ruleUnquoted  reader.RuleID = "npm-dotenv/unquoted"
	ruleQuoted    reader.RuleID = "npm-dotenv/quoted"
	ruleBacktrack reader.RuleID = "npm-dotenv/escaped-quote-close"
	ruleEscape    reader.RuleID = "npm-dotenv/dquote-newline"
	ruleEmpty     reader.RuleID = "npm-dotenv/empty"
	ruleProto     reader.RuleID = "npm-dotenv/proto"
	ruleInnerLS   reader.RuleID = "npm-dotenv/inner-line-separator"
)

func init() {
	reader.AddRules(
		reader.Rule{ID: ruleLine, Source: src + "#L8",
			Text: "A line start, optional whitespace (which may cross lines), an optional 'export ', a key of letters, digits, _ . or -, then '=' or ':' plus one whitespace character begins an assignment; any other line is skipped silently."},
		reader.Rule{ID: ruleUnquoted, Source: src + "#L8",
			Text: "An unquoted value runs to the first '#' or line feed, and surrounding whitespace is trimmed (L37); a value that starts and ends with the same quote loses that pair (L43)."},
		reader.Rule{ID: ruleQuoted, Source: src + "#L8",
			Text: "A value in single, double or back quotes runs, across lines, to the closing quote, provided only whitespace or a comment follows it on that line; the quotes are removed (L43)."},
		reader.Rule{ID: ruleBacktrack, Source: src + "#L8",
			Text: "When the first unescaped closing quote is followed by other text, the regex backtracks to the last backslash-escaped quote that is followed only by whitespace or a comment, and the value ends there."},
		reader.Rule{ID: ruleEscape, Source: src + "#L46-L49",
			Text: "In a value whose trimmed text starts with a double quote, the two characters \\n become a line feed and \\r a carriage return; no other escape is processed."},
		reader.Rule{ID: ruleEmpty, Source: src + "#L34",
			Text: "An assignment with nothing after the separator on its line (or only a comment) sets the key to the empty string."},
		reader.Rule{ID: ruleProto, Source: src + "#L52",
			Text: "The key __proto__ is assigned with obj[key] = value on a plain object, which hits the prototype setter, so the key never appears."},
		reader.Rule{ID: ruleInnerLS, Source: src + "#L43",
			Text: "Unknown: an unquoted value with U+2028 or U+2029 inside, where the multiline quote-strip regex can match at inner line starts; the model does not guess."},
	)
}
