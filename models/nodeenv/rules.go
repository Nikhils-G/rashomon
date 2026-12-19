// Rules of the node-env-file model, each with the upstream line it mirrors at
// Node v24.19.0 (src/node_dotenv.cc, src/node_env_var.cc, src/node.cc,
// lib/internal/process/pre_execution.js).
package nodeenv

import "github.com/Nikhils-G/rashomon/reader"

const (
	src    = "https://github.com/nodejs/node/blob/v24.19.0/src/node_dotenv.cc"
	srcEnv = "https://github.com/nodejs/node/blob/v24.19.0/src/node_env_var.cc"
	srcCLI = "https://github.com/nodejs/node/blob/v24.19.0/src/node.cc"
	srcPre = "https://github.com/nodejs/node/blob/v24.19.0/lib/internal/process/pre_execution.js"
)

const (
	ruleCRLF          reader.RuleID = Name + "/crlf"
	ruleTrimFile      reader.RuleID = Name + "/trim-file"
	ruleComment       reader.RuleID = Name + "/comment"
	ruleNoEquals      reader.RuleID = Name + "/no-equals"
	ruleKey           reader.RuleID = Name + "/key"
	ruleEmptyValue    reader.RuleID = Name + "/empty-value"
	ruleValueTrim     reader.RuleID = Name + "/value-trim"
	ruleEmptyKey      reader.RuleID = Name + "/empty-key"
	ruleExport        reader.RuleID = Name + "/export"
	ruleDQuote        reader.RuleID = Name + "/dquote"
	ruleExpandNewline reader.RuleID = Name + "/expand-newline"
	ruleQuote         reader.RuleID = Name + "/quote"
	ruleUnclosed      reader.RuleID = Name + "/unclosed"
	ruleUnquoted      reader.RuleID = Name + "/unquoted"
	ruleHash          reader.RuleID = Name + "/hash"
	ruleTrimValue     reader.RuleID = Name + "/trim-value"
	ruleUTF8          reader.RuleID = Name + "/utf8-replace"
	ruleUnset         reader.RuleID = Name + "/unset"
	ruleProto         reader.RuleID = Name + "/proto"
	ruleDefer         reader.RuleID = Name + "/defer"
	ruleCollide       reader.RuleID = Name + "/collide"
	ruleNodeOptions   reader.RuleID = Name + "/node-options"
	ruleChannelFD     reader.RuleID = Name + "/channel-fd"
	ruleCoverage      reader.RuleID = Name + "/v8-coverage"
	ruleCapped        reader.RuleID = Name + "/capped"
)

func init() {
	reader.AddRules(
		reader.Rule{ID: ruleCRLF, Text: "Every CR byte is deleted from the whole file before parsing, also inside quotes, so a lone CR is not a line break.", Source: src + "#L130-L131"},
		reader.Rule{ID: ruleTrimFile, Text: "The whole file is trimmed of spaces, tabs and newlines at both ends; a BOM or other Unicode space is not trimmed.", Source: src + "#L133-L134"},
		reader.Rule{ID: ruleComment, Text: "A statement that starts with '#' or a newline is skipped through the next newline, and the next line is not trimmed first.", Source: src + "#L141-L155"},
		reader.Rule{ID: ruleNoEquals, Text: "A line with no '=' before its newline is skipped.", Source: src + "#L157-L170"},
		reader.Rule{ID: ruleKey, Text: "The key is every byte before the first '=', trimmed; there is no key grammar.", Source: src + "#L172-L175"},
		reader.Rule{ID: ruleEmptyValue, Text: "If '=' is followed by a newline or by nothing, the key is set to the empty string before any export prefix is removed.", Source: src + "#L177-L181"},
		reader.Rule{ID: ruleValueTrim, Text: "Spaces, tabs and newlines after '=' are skipped, so an all-blank value takes the next line as its value.", Source: src + "#L183"},
		reader.Rule{ID: ruleEmptyKey, Text: "If the trimmed key is empty, the value text is parsed again as a new statement.", Source: src + "#L185-L189"},
		reader.Rule{ID: ruleExport, Text: "A key that starts with \"export \" (one space) loses that prefix and is trimmed again.", Source: src + "#L191-L198"},
		reader.Rule{ID: ruleDQuote, Text: "A double-quoted value runs to the next double quote anywhere in the file, and the rest of that line is discarded.", Source: src + "#L208-L235"},
		reader.Rule{ID: ruleExpandNewline, Text: "Inside double quotes, each backslash followed by n becomes a newline; no other escape exists.", Source: src + "#L216-L222"},
		reader.Rule{ID: ruleQuote, Text: "A single-quoted or backtick value runs raw to the same quote anywhere in the file, and the rest of that line is discarded.", Source: src + "#L259-L272"},
		reader.Rule{ID: ruleUnclosed, Text: "A quote that never appears again in the file is kept: the value is the quote and the rest of its line, untrimmed.", Source: src + "#L242-L258"},
		reader.Rule{ID: ruleUnquoted, Text: "An unquoted value runs to the end of its line.", Source: src + "#L273-L300"},
		reader.Rule{ID: ruleHash, Text: "An unquoted value ends at its first '#', with or without a space before it.", Source: src + "#L280-L286"},
		reader.Rule{ID: ruleTrimValue, Text: "An unquoted value is trimmed of trailing spaces and tabs.", Source: src + "#L287-L288"},
		reader.Rule{ID: ruleUTF8, Text: "In a file that is not clean UTF-8 (read by node --env-file), each invalid UTF-8 sequence of a value becomes U+FFFD and a NUL ends the value.", Source: srcEnv + "#L144-L157"},
		reader.Rule{ID: ruleUnset, Text: "In a file read by node --env-file, the empty name is never set (setenv rejects it) and an array-index name such as 6 is never read back (process.env has only named interceptors).", Source: srcEnv + "#L581-L590"},
		reader.Rule{ID: ruleProto, Text: "The key __proto__ never appears: the result is copied into a plain object, where assigning __proto__ a string does nothing.", Source: src + "#L95-L101"},
		reader.Rule{ID: ruleDefer, Text: "The empty key, an array-index key, NODE_OPTIONS, NODE_CHANNEL_FD and NODE_V8_COVERAGE are set only at end of input, once the file is known to be clean UTF-8 (read by util.parseEnv) and not read by node --env-file.", Source: src + "#L87-L104"},
		reader.Rule{ID: ruleCollide, Text: "In a file read by node --env-file, keys that may map to one environment name are set in sorted key order, not file order, so the model abstains.", Source: src + "#L67-L85"},
		reader.Rule{ID: ruleNodeOptions, Text: "In a file read by node --env-file, NODE_OPTIONS from the file is applied to node itself, where an option can run code that changes any key or stop node, so the whole reading is Unknown.", Source: srcCLI + "#L909-L910"},
		reader.Rule{ID: ruleChannelFD, Text: "In a file read by node --env-file, NODE_CHANNEL_FD from the file makes node open an IPC channel on that descriptor as it starts, which can stop node, and delete NODE_CHANNEL_FD and NODE_CHANNEL_SERIALIZATION_MODE, so the whole reading is Unknown.", Source: srcPre + "#L582-L597"},
		reader.Rule{ID: ruleCoverage, Text: "In a file read by node --env-file, node rewrites NODE_V8_COVERAGE from the file to an absolute path as it starts, so that key is Unknown.", Source: srcPre + "#L416-L427"},
		reader.Rule{ID: ruleCapped, Text: "Prover only: an unclosed quote whose buffer was capped commits the capped text, which is already too long, and cannot say what the following lines set, so the reading is refused.", Source: src + "#L242-L258"},
	)
}
