// Reference reading of npm dotenv 18.0.10 parse(Buffer): a direct transcription
// of parseRegex (lib/main.js L20-56) and its LINE regex (L8) into Go regexp, kept
// next to the state machine so a differential test can compare the two.
// https://github.com/motdotla/dotenv/blob/v18.0.10/lib/main.js#L8-L56
//
// Go's regexp picks the same match a backtracking engine prefers (leftmost-first,
// greedy and lazy as written), so the alternation and backtracking of LINE carry
// over. What differs is made explicit:
//   - JS \s is a Unicode class (jsSpace below); \w is ASCII in both.
//   - With /m, JS ^ and $ also hold at U+2028 and U+2029, and . stops there. Go has
//     no lookahead, so the loop tries each JS line start itself, anchors the regex
//     there, and lets the final group consume the terminator that $ only looks at.
//   - Go regexp has no backreference, so L43's /^(['"`])([\s\S]*)\1$/mg is a loop.
package npmdotenv

import (
	"regexp"
	"strings"

	"github.com/Nikhils-G/rashomon/reader"
)

const jsSpace = `[\t\n\v\f\r \x{a0}\x{1680}\x{2000}-\x{200a}\x{2028}\x{2029}\x{202f}\x{205f}\x{3000}\x{feff}]`

// lineRE is L8 with \s spelled out, the leading (?:^|^) handled by the caller,
// and (?:$|$) turned into group 3: end of text or the line terminator itself.
var lineRE = regexp.MustCompile(`\A` + jsSpace + `*(?:export` + jsSpace + `+)?([\w.-]+)(?:` + jsSpace + `*=` + jsSpace + `*?|:` + jsSpace + `+?)` +
	`(` + jsSpace + `*'(?:\\'|[^'])*'|` + jsSpace + `*"(?:\\"|[^"])*"|` + jsSpace + "*`(?:\\\\`|[^`])*`" + `|[^#\r\n]+)?` +
	jsSpace + `*(?:#[^\n\r\x{2028}\x{2029}]*)?(\z|[\n\x{2028}\x{2029}])`)

// Reference reads src the way parseRegex does and returns the Outcome.
func Reference(src []byte) reader.Outcome {
	text := normalizeJS(decodeJS(src))
	obj := map[string]string{}
	last := 0
	for {
		matched := false
		for s := last; s <= len(text); s++ {
			if s > 0 && !endsWithLT(text[:s]) {
				continue
			}
			m := lineRE.FindStringSubmatchIndex(text[s:])
			if m == nil {
				continue
			}
			key := text[s+m[2] : s+m[3]]
			value := ""
			if m[4] >= 0 {
				value = text[s+m[4] : s+m[5]]
			}
			value = strings.TrimFunc(value, isSpace)
			maybeQuote := byte(0)
			if value != "" {
				maybeQuote = value[0]
			}
			value = stripQuotesJS(value)
			if maybeQuote == '"' {
				value = strings.ReplaceAll(value, `\n`, "\n")
				value = strings.ReplaceAll(value, `\r`, "\r")
			}
			if key != "__proto__" { // the prototype setter ignores a string
				obj[key] = value
			}
			last = s + m[6] // lastIndex: $ does not consume the terminator
			matched = true
			break
		}
		if !matched {
			break
		}
	}
	o := reader.Outcome{OK: true, Vars: []reader.Var{}}
	for k, v := range obj {
		o.Vars = append(o.Vars, reader.Var{Key: k, Kind: reader.Value, Val: v})
	}
	reader.SortVars(o.Vars)
	return o
}

// decodeJS is Buffer.toString(): UTF-8 with WHATWG replacement.
func decodeJS(src []byte) string {
	var b strings.Builder
	pend := ""
	for _, c := range src {
		var rs [2]rune
		var n int
		pend, rs, n = decodeByte(pend, c)
		for _, r := range rs[:n] {
			b.WriteRune(r)
		}
	}
	if pend != "" {
		b.WriteRune('\uFFFD')
	}
	return b.String()
}

// normalizeJS is L27: lines.replace(/\r\n?/mg, '\n').
func normalizeJS(s string) string {
	return strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n")
}

func endsWithLT(s string) bool {
	return strings.HasSuffix(s, "\n") || strings.HasSuffix(s, "\u2028") || strings.HasSuffix(s, "\u2029")
}

// stripQuotesJS is value.replace(/^(['"`])([\s\S]*)\1$/mg, '$2') (L43): at each
// JS line start holding a quote, the greedy [\s\S]* reaches the furthest equal
// quote that sits at a JS line end; the search then resumes after the match.
func stripQuotesJS(v string) string {
	var b strings.Builder
	done := 0
	for p := 0; p < len(v); p++ {
		if (p > 0 && !endsWithLT(v[:p])) || !isQuote(rune(v[p])) {
			continue
		}
		for j := len(v) - 1; j > p; j-- {
			if v[j] == v[p] && startsWithLT(v[j+1:]) {
				b.WriteString(v[done:p])
				b.WriteString(v[p+1 : j])
				done = j + 1
				p = j
				break
			}
		}
	}
	b.WriteString(v[done:])
	return b.String()
}

// startsWithLT: JS $ with /m holds before s (end of text or a line terminator).
func startsWithLT(s string) bool {
	return s == "" || s[0] == '\n' || strings.HasPrefix(s, "\u2028") || strings.HasPrefix(s, "\u2029")
}
