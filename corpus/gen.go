// The generated input families A, A2, B, C, E and R (familyr.go), the symbols
// and tokens they are built from, and the sentinel line that every case of
// A, A2, B and C ends with.
package corpus

import (
	"math/rand/v2"
	"strings"
	"sync"
)

// AlphaA is the 20 symbols of family A: the letters a, n and r (identifier and
// escape letters: \a, \n, \r), space, tab, LF, CR, and the 13 characters that
// readers treat specially.
const AlphaA = "anr \t\n\r#${}()'\"`\\=;~"

// AlphaA2Extra are the 8 symbols family A2 adds: shell pipes, background and
// redirection (side effects), and the characters of ${a:-b}, ${a:?err}, ${a:+b}
// and npm dotenv's "KEY: value" separator.
const AlphaA2Extra = "|&<>:-?+"

// TokensB are the 13 tokens family B builds whole lines from.
var TokensB = []string{"x", "=", "export ", " ", "\t", "#", "'", "\"", "\\", "$", "\n", "\r", ":"}

// Sentinel follows every generated line, so a quote or a trailing backslash
// that swallows the next line shows up as a changed or missing Z.
const Sentinel = "Z=end\n"

// Family is one deterministic set of generated case files.
type Family struct {
	Name  string
	Count int
	File  func(i int) []byte // the whole case file for case i
}

var (
	familiesOnce sync.Once
	families     []Family
)

// Families returns the generated families, built once and shared (A2 holds
// 469,000 values). Family D (named hostile fixtures) lives in testdata/hostile.
func Families() []Family {
	familiesOnce.Do(func() {
		families = []Family{FamilyA(), FamilyA2(), FamilyB(), FamilyC(), FamilyE(), FamilyR(), FamilyS(), FamilyT()}
	})
	return families
}

// FamilyByName returns a generated family.
func FamilyByName(name string) (Family, bool) {
	for _, f := range Families() {
		if f.Name == name {
			return f, true
		}
	}
	return Family{}, false
}

// FamilyA: every value of length 0 to 5 over AlphaA, read as "K=<value>\n" + Sentinel.
// Order: by length, then by symbol index (AlphaA order), most significant first.
func FamilyA() Family {
	n := countWords(len(AlphaA), 0, 5)
	return Family{Name: "A", Count: n, File: func(i int) []byte { return valueFile(ValueA(i)) }}
}

// ValueA is the value of case i of family A.
func ValueA(i int) string { return nthWord(AlphaA, 0, i) }

// FamilyA2: every value of length 1 to 4 over AlphaA + AlphaA2Extra that holds at
// least one extra symbol (values over AlphaA alone are already in family A).
func FamilyA2() Family {
	full := AlphaA + AlphaA2Extra
	var vals []string
	for L := 1; L <= 4; L++ {
		total := pow(len(full), L)
		for j := 0; j < total; j++ {
			w := wordOfLen(full, L, j)
			if strings.ContainsAny(w, AlphaA2Extra) {
				vals = append(vals, w)
			}
		}
	}
	return Family{Name: "A2", Count: len(vals), File: func(i int) []byte { return valueFile(vals[i]) }}
}

// FamilyB: every line of 0 to 5 tokens from TokensB, followed by "\n" + Sentinel.
// It covers key shapes, export, spaces around '=', bare keys and ':' separators.
func FamilyB() Family {
	n := countWords(len(TokensB), 0, 5)
	return Family{Name: "B", Count: n, File: func(i int) []byte {
		return []byte(LineB(i) + "\n" + Sentinel)
	}}
}

// LineB is the line of case i of family B.
func LineB(i int) string {
	L, j := splitIndex(len(TokensB), i)
	var b strings.Builder
	digits := make([]int, L)
	for k := L - 1; k >= 0; k-- {
		digits[k] = j % len(TokensB)
		j /= len(TokensB)
	}
	for _, d := range digits {
		b.WriteString(TokensB[d])
	}
	return b.String()
}

// FamilyC: 50,000 seeded random byte strings of length 1 to 256. Even cases are
// read as a value ("K=<bytes>"), odd cases as a whole line; both end with Sentinel.
// The bytes mix all 256 values, multi-byte UTF-8, Unicode spaces, NUL, invalid
// UTF-8 and a leading BOM.
func FamilyC() Family {
	return Family{Name: "C", Count: 50000, File: func(i int) []byte {
		s := randomBytes(i)
		if i%2 == 0 {
			return append([]byte("K="+string(s)+"\n"), Sentinel...)
		}
		return append(append(s, '\n'), Sentinel...)
	}}
}

// FamilyE: 5,000 seeded multi-key files of 2 to 6 lines: duplicate keys, ${K1}
// references, mixed CRLF and LF, bare keys, export prefixes and comments.
func FamilyE() Family {
	return Family{Name: "E", Count: 5000, File: multiKeyFile}
}

func valueFile(v string) []byte { return []byte("K=" + v + "\n" + Sentinel) }

// --- enumeration helpers ---

func pow(b, e int) int {
	r := 1
	for ; e > 0; e-- {
		r *= b
	}
	return r
}

// countWords is the number of words of length lo..hi over an alphabet of size k.
func countWords(k, lo, hi int) int {
	n := 0
	for L := lo; L <= hi; L++ {
		n += pow(k, L)
	}
	return n
}

// splitIndex turns a global index (lengths from 0 upward) into (length, index within that length).
func splitIndex(k, i int) (int, int) {
	L := 0
	for {
		c := pow(k, L)
		if i < c {
			return L, i
		}
		i -= c
		L++
	}
}

func nthWord(alpha string, lo, i int) string {
	L, j := splitIndex(len(alpha), i+countWords(len(alpha), 0, lo-1))
	return wordOfLen(alpha, L, j)
}

// wordOfLen is word j of length L over alpha, most significant symbol first.
func wordOfLen(alpha string, L, j int) string {
	b := make([]byte, L)
	for k := L - 1; k >= 0; k-- {
		b[k] = alpha[j%len(alpha)]
		j /= len(alpha)
	}
	return string(b)
}

// --- seeded generators (deterministic per case index) ---

const seedC, seedE = 0x7261736830, 0x7261736835 // "rash0", "rash5"

var unicodeSpaces = []string{"\u00a0", "\u0085", "\u2028", "\u3000", "\ufeff", "\u2003"}

func randomBytes(i int) []byte {
	r := rand.New(rand.NewPCG(seedC, uint64(i)))
	n := 1 + r.IntN(256)
	var out []byte
	if r.IntN(100) < 5 {
		out = append(out, 0xEF, 0xBB, 0xBF) // BOM
	}
	for len(out) < n {
		switch p := r.IntN(100); {
		case p < 20: // multi-byte UTF-8 or a Unicode space
			if r.IntN(2) == 0 {
				out = append(out, unicodeSpaces[r.IntN(len(unicodeSpaces))]...)
			} else {
				out = append(out, string(rune(0x80+r.IntN(0x2FF80)))...)
			}
		case p < 25: // invalid UTF-8
			out = append(out, byte(0x80+r.IntN(0x40)))
		case p < 27:
			out = append(out, 0) // NUL
		case p < 60: // the characters readers treat specially
			out = append(out, (AlphaA + AlphaA2Extra)[r.IntN(len(AlphaA)+len(AlphaA2Extra))])
		default: // any byte
			out = append(out, byte(r.IntN(256)))
		}
	}
	return out
}

var (
	eKeys   = []string{"A", "B", "K1", "K2", "Z", "a_b", "K"}
	eValues = []string{"", "x", "a b", "'q'", "\"d\"", "${K1}", "$K2", "#h", "x #c", "\\n", "${A:-d}", "`t`", "$(t)", "v\\"}
)

func multiKeyFile(i int) []byte {
	r := rand.New(rand.NewPCG(seedE, uint64(i)))
	lines := 2 + r.IntN(5)
	var b strings.Builder
	for l := 0; l < lines; l++ {
		key := eKeys[r.IntN(len(eKeys))]
		switch p := r.IntN(100); {
		case p < 8:
			b.WriteString("# " + key)
		case p < 14:
			b.WriteString(key) // bare key
		case p < 22:
			b.WriteString("export " + key + "=" + eValues[r.IntN(len(eValues))])
		case p < 27:
			b.WriteString(key + " = " + eValues[r.IntN(len(eValues))])
		default:
			b.WriteString(key + "=" + eValues[r.IntN(len(eValues))])
		}
		if r.IntN(4) == 0 {
			b.WriteString("\r\n")
		} else {
			b.WriteString("\n")
		}
	}
	return []byte(b.String())
}
