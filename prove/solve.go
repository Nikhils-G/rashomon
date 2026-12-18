// Solve, the restricted alphabet and certificates: the layer the CLI uses on
// top of Search. Mirrors no upstream code.
package prove

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"

	"github.com/Nikhils-G/rashomon/certcheck"
	"github.com/Nikhils-G/rashomon/corpus"
	"github.com/Nikhils-G/rashomon/reader"
)

// Syntax holds every byte some modelled reader treats specially in a value:
// blanks and line ends, quotes, escapes, expansions, comments, shell
// operators, and n r t for the escapes \n \r \t inside double quotes.
const Syntax = "\t\n\r !\"#$&'()*+-:;<=>?[\\]^`{|}~nrt"

// Restricted is the fallback alphabet: the bytes of the value plus Syntax.
func Restricted(value []byte) []byte { return append([]byte(Syntax), value...) }

// Solve runs Search over all 256 bytes. When that stops at the state limit, it
// searches again over Restricted(value). A restricted search can only add a SAT
// answer (Result.Alphabet is then set); otherwise the exact answer is returned,
// with the restricted search's reason appended.
func Solve(key string, value []byte, readers []reader.Machine, lim Limits) Result {
	lim.Alphabet = nil
	r := Search(key, value, readers, lim)
	if r.Status != Undecided || !strings.HasPrefix(r.Reason, "state limit") {
		return r
	}
	lim.Alphabet = Restricted(value)
	r2 := Search(key, value, readers, lim)
	if r2.Status == SAT {
		return r2
	}
	r.Reason += "; then, over the restricted alphabet: " + r2.Reason
	return r
}

// ReadsBack reports whether every reader reads key + "=" + s + "\n" +
// corpus.Sentinel as exactly key=value and Z=end, with reader.Run: the ground
// truth a SAT spelling must meet, whatever found it.
func ReadsBack(key string, value, s []byte, readers []reader.Machine) bool {
	want := reader.Outcome{OK: true, Vars: []reader.Var{
		{Key: key, Kind: reader.Value, Val: string(value)},
		{Key: sentKey, Kind: reader.Value, Val: sentVal},
	}}
	reader.SortVars(want.Vars)
	file := append(append([]byte(key+"="), s...), "\n"+corpus.Sentinel...)
	for _, m := range readers {
		if !reader.Run(m, file).Equal(want) {
			return false
		}
	}
	return true
}

// Certificate turns an Impossible result over all 256 bytes into a certificate
// for certcheck. It holds the value's length and SHA-256, never the value.
func Certificate(key string, value []byte, readers []reader.Machine, r Result) (certcheck.Cert, bool) {
	if r.Status != Impossible || r.Alphabet != nil {
		return certcheck.Cert{}, false
	}
	sum := sha256.Sum256(value)
	c := certcheck.Cert{Version: certcheck.Version, Key: []byte(key), ValueLen: len(value),
		ValueSHA256: hex.EncodeToString(sum[:]), Parent: r.Tree.Parent, Byte: r.Tree.Byte}
	for _, m := range readers {
		d, _ := certcheck.Digest(m.Name())
		c.Readers = append(c.Readers, certcheck.Reader{Name: m.Name(), Digest: d})
	}
	return c, true
}
