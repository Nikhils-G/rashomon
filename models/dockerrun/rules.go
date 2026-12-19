// Rules of the docker-run model, each with a permalink into docker/cli v29.1.3
// pkg/kvfile/kvfile.go, the Go bufio.Scanner it reads lines with, or runc
// v1.3.4 (the runtime docker 29.1.3 starts the container with).
package dockerrun

import "github.com/Nikhils-G/rashomon/reader"

const (
	kv   = "https://github.com/docker/cli/blob/v29.1.3/pkg/kvfile/kvfile.go"
	runc = "https://github.com/opencontainers/runc/blob/v1.3.4/libcontainer/env.go"
	scan = "https://github.com/golang/go/blob/go1.26.6/src/bufio/scan.go"
)

// Rule IDs used in events. RuleBOM, RuleLead and RuleComment emit no event;
// they are listed so explain can name them.
const (
	RuleRaw      reader.RuleID = "docker-run/raw"
	RuleCR       reader.RuleID = "docker-run/cr"
	RuleEOL      reader.RuleID = "docker-run/eol"
	RuleKey      reader.RuleID = "docker-run/key"
	RuleBare     reader.RuleID = "docker-run/bare"
	RuleNoKey    reader.RuleID = "docker-run/nokey"
	RuleKeySpace reader.RuleID = "docker-run/keyspace"
	RuleUTF8     reader.RuleID = "docker-run/utf8"
	RuleTooLong  reader.RuleID = "docker-run/toolong"
	RuleBOM      reader.RuleID = "docker-run/bom"
	RuleLead     reader.RuleID = "docker-run/lead"
	RuleComment  reader.RuleID = "docker-run/comment"
	RuleNul      reader.RuleID = "docker-run/nul"
)

func init() {
	reader.AddRules(
		reader.Rule{ID: RuleRaw, Text: "The value is every byte after the first '=', kept as is: no quote removal, escapes, expansion or inline comments.", Source: kv + "#L115-L118"},
		reader.Rule{ID: RuleCR, Text: "A '\\r' is part of the value unless it is the last byte before the end of the line, which bufio.ScanLines drops.", Source: scan + "#L345-L370"},
		reader.Rule{ID: RuleEOL, Text: "A value ends at the end of its line; values never span lines.", Source: scan + "#L358-L370"},
		reader.Rule{ID: RuleKey, Text: "The key is the text before the first '=', with any byte except space and tab allowed.", Source: kv + "#L103"},
		reader.Rule{ID: RuleBare, Text: "A line without '=' is looked up in the environment and is left out when not found.", Source: kv + "#L121-L127"},
		reader.Rule{ID: RuleNoKey, Text: "A line that starts with '=' after the leading whitespace rejects the whole file.", Source: kv + "#L104-L106"},
		reader.Rule{ID: RuleKeySpace, Text: "A space or tab in the key, which includes a line without '=', rejects the whole file.", Source: kv + "#L111-L113"},
		reader.Rule{ID: RuleUTF8, Text: "A line that is not valid UTF-8 rejects the whole file.", Source: kv + "#L87-L89"},
		reader.Rule{ID: RuleTooLong, Text: "A line of 64 KiB or more, not counting its newline, fills the scanner buffer and rejects the whole file.", Source: scan + "#L196-L202"},
		reader.Rule{ID: RuleBOM, Text: "A UTF-8 byte order mark is removed at the very start of line 1 only.", Source: kv + "#L91-L93"},
		reader.Rule{ID: RuleLead, Text: "Leading Unicode whitespace of each line is removed; trailing whitespace stays in the value.", Source: kv + "#L96"},
		reader.Rule{ID: RuleComment, Text: "An empty line, or one whose first character after the whitespace is '#', is skipped.", Source: kv + "#L98-L101"},
		reader.Rule{ID: RuleNul, Text: "The container runtime keeps the last entry of each name and refuses to start the container when that entry holds a NUL byte, in its name or its value; a NUL in a skipped line or in a bare name no environment holds has no effect.", Source: runc + "#L47-L53"},
	)
}
