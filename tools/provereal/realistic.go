// The realistic sample (-sample realistic): seeded values shaped like .env
// secrets, none real (token prefixes split for scanners), and six reader sets.
package main

import (
	"fmt"
	"math/rand"
	"strings"
	"unicode/utf8"

	"github.com/Nikhils-G/rashomon/reader"
)

// realisticValues: n distinct valid UTF-8 values of 12 to 64 bytes, the kinds
// below in turn. Seeded math/rand is stable across Go releases; a test pins it.
func realisticValues(n int) []value {
	r := rand.New(rand.NewSource(20261220))
	const alnum = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789"
	const printable = "!\"#$%&'()*+,-./0123456789:;<=>?@ABCDEFGHIJKLMNOPQRSTUVWXYZ[\\]^_`abcdefghijklmnopqrstuvwxyz{|}~" // 0x21 to 0x7e
	pick := func(a string, k int) (s string) {
		for ; k > 0; k-- {
			s += string(a[r.Intn(len(a))]) // every alphabet here is ASCII
		}
		return s
	}
	one := func(l ...string) string { return l[r.Intn(len(l))] }
	utf := []string{"é", "ü", "ß", "ñ", "日本", "€", "😀", "🔑", "Ω", "—", "\u00a0", "\u2028"}
	quotes := []string{`"`, `'`, `"'`, `'"`, `\"`, `\'`, `""`, `''`}
	seen := map[string]bool{}
	var out []value
	for i := 0; len(out) < n; i++ {
		var s string
		switch i % 12 {
		case 0: // JWT
			s = "eyJ" + pick(alnum+"-_", 6+r.Intn(8)) + ".eyJ" + pick(alnum+"-_", 6+r.Intn(10)) + "." + pick(alnum+"-_", 8+r.Intn(16))
		case 1: // base64 with padding
			s = pick(alnum+"+/", 10+r.Intn(40)) + strings.Repeat("=", 1+r.Intn(2))
		case 2: // a password over every printable ASCII byte
			s = pick(printable, 12+r.Intn(30))
		case 3: // $NAME and ${NAME} forms
			nm := one("HOME", "USER", "DB_PASS", "x", "PATH", "APP_SECRET", "Z", "PWD", "1", "K", "SECRET")
			s = pick(alnum, 3+r.Intn(8)) + one("$"+nm, "${"+nm+"}", "${"+nm+":-dflt}", "${"+nm+"-x}", "$"+nm+"}", "${"+nm, "$"+"${"+nm+"}", "\\$"+nm, "$("+nm+")", "${"+nm+":?err}") + pick(alnum, 2+r.Intn(8))
		case 4: // both quote kinds
			s = pick(alnum, 3+r.Intn(6)) + one(quotes...) + pick(alnum, 3+r.Intn(6)) + one(quotes...) + pick(alnum, 3+r.Intn(6))
		case 5: // backslashes, a trailing one a time in four
			s = pick(alnum, 4+r.Intn(8)) + one(`\n`, `\\`, `\t`, `C:\Users\svc`, `\x41`, `\u00e9`, `\$`, `\#`, `\ `, `\'`) + pick(alnum, 4+r.Intn(8))
			if r.Intn(4) == 0 {
				s += `\`
			}
		case 6: // # with and without a blank before it
			s = pick(alnum, 4+r.Intn(10)) + one("#", " #", "\t#", " # ", "##", "#!") + pick(alnum, 4+r.Intn(10))
		case 7: // leading and trailing blanks
			s = pick(alnum, 8+r.Intn(20))
			if k := r.Intn(4); k < 3 {
				s = []string{s + " ", "  " + s, " " + s + "\t"}[k]
			} else {
				s += " " + pick(alnum, 4) + "  "
			}
		case 8: // UTF-8 with emoji, NBSP and U+2028
			s = pick(alnum, 4+r.Intn(6)) + one(utf...) + pick(alnum, 3+r.Intn(6)) + one(utf...) + pick(alnum, 2)
		case 9: // CR and LF
			s = pick(alnum, 6+r.Intn(10)) + one("\r", "\n", "\r\n", "\n\n") + pick(alnum, 6+r.Intn(10))
		case 10: // a mix
			for k := 3 + r.Intn(5); k > 0; k-- {
				s += pick(alnum, 2+r.Intn(5)) + one("$", "'", `"`, "#", " ", `\`, "=", "`", "${A}", "é", "+", "/", "!", "%", "&", ";", "~")
			}
		case 11: // a Postgres URL with a password
			s = "postgres" + "://u:" + pick(alnum+"@#$%?/:", 8+r.Intn(10)) + "@db:5432/app?ssl=1#x"
		}
		s += pick(alnum, 12-len(s)) // pad to 12 (no draw when longer)
		s = s[:min(len(s), 64)]
		for !utf8.ValidString(s) { // a cut inside a rune
			s = s[:len(s)-1]
		}
		if len(s) >= 12 && !seen[s] {
			seen[s] = true
			out = append(out, value{fmt.Sprintf("realistic/%03d", len(out)), []byte(s)})
		}
	}
	return out
}

// realisticSets: all seven, the six without docker-run, four pairs.
func realisticSets() [][]reader.Machine {
	return append(readerSets()[:2], machines("python-dotenv", "compose"), machines("npm-dotenv", "node-env-file"),
		machines("bash", "systemd"), machines("compose", "docker-run"))
}
