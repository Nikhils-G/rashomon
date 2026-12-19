// Rules of the npm dotenv 18.0.10 model, each tied to the line of lib/main.js
// (parseRegex, L20-56, and the LINE regex, L8) that decides it. LINE is
//
//	(?:^|^)\s*(?:export\s+)?([\w.-]+)(?:\s*=\s*?|:\s+?)(\s*'(?:\\'|[^'])*'|\s*"(?:\\"|[^"])*"|\s*`(?:\\`|[^`])*`|[^#\r\n]+)?\s*(?:#.*)?(?:$|$)
//
// and each rule names the part of it that decides its events.
package npmdotenv

import "github.com/Nikhils-G/rashomon/reader"

const src = "https://github.com/motdotla/dotenv/blob/v18.0.10/lib/main.js"

const (
	ruleKey       reader.RuleID = "npm-dotenv/key"
	ruleExport    reader.RuleID = "npm-dotenv/export"
	ruleUnquoted  reader.RuleID = "npm-dotenv/unquoted"
	ruleHash      reader.RuleID = "npm-dotenv/hash"
	ruleEOL       reader.RuleID = "npm-dotenv/eol"
	ruleSquote    reader.RuleID = "npm-dotenv/squote"
	ruleDquote    reader.RuleID = "npm-dotenv/dquote"
	ruleBacktick  reader.RuleID = "npm-dotenv/backtick"
	ruleBacktrack reader.RuleID = "npm-dotenv/escaped-quote-close"
	ruleEscape    reader.RuleID = "npm-dotenv/dquote-newline"
	ruleEmpty     reader.RuleID = "npm-dotenv/empty"
	ruleProto     reader.RuleID = "npm-dotenv/proto"
	ruleInnerLS   reader.RuleID = "npm-dotenv/inner-line-separator"
)

func init() {
	reader.AddRules(
		reader.Rule{ID: ruleKey, Source: src + "#L8",
			Text: "LINE's key ([\\w.-]+) is a run of ASCII letters, digits, _ . or -, after a line start and \\s* (which may cross lines); (?:\\s*=\\s*?|:\\s+?) then needs '=' or ':' plus one whitespace character to begin the assignment. A line LINE does not match is skipped silently."},
		reader.Rule{ID: ruleExport, Source: src + "#L8",
			Text: "LINE's (?:export\\s+)? drops an 'export' prefix and the whitespace after it; the key and separator rules then apply as without it."},
		reader.Rule{ID: ruleUnquoted, Source: src + "#L8",
			Text: "LINE's unquoted alternative [^#\\r\\n]+ takes every character up to the first '#' or line feed; surrounding whitespace is trimmed (L37), and a value that starts and ends with the same quote loses that pair (L43)."},
		reader.Rule{ID: ruleHash, Source: src + "#L8",
			Text: "[^#\\r\\n]+ cannot take a '#', so an unquoted value ends at its first '#', with or without a space before it, and \\s*(?:#.*)? reads the rest of the line as a comment."},
		reader.Rule{ID: ruleEOL, Source: src + "#L8",
			Text: "[^#\\r\\n]+ stops at the line feed (L27 has turned \\r\\n and \\r into \\n) or the end of the file, where $ ends the match: an unquoted value never spans lines."},
		reader.Rule{ID: ruleSquote, Source: src + "#L8",
			Text: "LINE's \\s*'(?:\\\\'|[^'])*' alternative: a single-quoted value runs, across lines, to the first quote not after a backslash, provided only whitespace or a comment follows it on that line; the quotes are removed (L43) and nothing is unescaped."},
		reader.Rule{ID: ruleDquote, Source: src + "#L8",
			Text: "LINE's \\s*\"(?:\\\\\"|[^\"])*\" alternative: a double-quoted value runs, across lines, to the first quote not after a backslash, provided only whitespace or a comment follows it on that line; the quotes are removed (L43)."},
		reader.Rule{ID: ruleBacktick, Source: src + "#L8",
			Text: "LINE's \\s*`(?:\\\\`|[^`])*` alternative: a back-quoted value runs, across lines, to the first back quote not after a backslash, provided only whitespace or a comment follows it on that line; the quotes are removed (L43) and nothing is unescaped or run."},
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
