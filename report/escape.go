// Escaping and masking: everything from a file that reaches a terminal or a
// log goes through Escape, and values are replaced by a fingerprint unless the
// user asks to see them. Mirrors no upstream code.
package report

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"hash"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Escape makes s safe to print. Printable UTF-8 passes through; \ and " get a
// backslash; LF, CR and tab become \n \r \t; every byte of anything else
// (controls, ESC, DEL, C1 controls, bidi and other format runes, Unicode
// spaces, invalid UTF-8) becomes \xNN. The result holds no byte below 0x20 and
// no DEL, so a hostile file cannot send terminal sequences.
func Escape(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); {
		r, n := utf8.DecodeRuneInString(s[i:])
		switch {
		case r == '\\' || r == '"':
			b.WriteByte('\\')
			b.WriteByte(byte(r))
		case r == '\n':
			b.WriteString(`\n`)
		case r == '\r':
			b.WriteString(`\r`)
		case r == '\t':
			b.WriteString(`\t`)
		case (r == utf8.RuneError && n == 1) || !unicode.IsPrint(r):
			for _, c := range []byte(s[i : i+n]) {
				fmt.Fprintf(&b, `\x%02x`, c)
			}
		default:
			b.WriteString(s[i : i+n])
		}
		i += n
	}
	return b.String()
}

// KeyText is a key for display: bare when it is a plain name, else quoted and
// escaped, so a trailing space or an empty key stays visible.
func KeyText(k string) string {
	plain := k != ""
	for i := 0; i < len(k); i++ {
		c := k[i]
		if !(c == '_' || c == '.' || c == '-' || c >= '0' && c <= '9' || c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z') {
			plain = false
			break
		}
	}
	if plain {
		return k
	}
	return `"` + Escape(k) + `"`
}

// NewFPKey returns a fresh random fingerprint key. A new key per run means
// equal values match within one output, but a fingerprint in a CI log cannot
// be brute-forced back to the value.
func NewFPKey() []byte {
	k := make([]byte, 32)
	if _, err := rand.Read(k); err != nil {
		panic("report: no randomness: " + err.Error())
	}
	return k
}

// Fingerprint is the first 3 bytes of HMAC-SHA256(key, v), in hex.
func Fingerprint(key []byte, v string) string {
	m := hmac.New(sha256.New, key)
	m.Write([]byte(v))
	return hex.EncodeToString(m.Sum(nil)[:3])
}

// Options control how values are written.
type Options struct {
	ShowValues bool
	FPKey      []byte // nil: a fresh random key

	mac hash.Hash // HMAC under FPKey, made once per output: hmac.New per value was slow
}

// fp is Fingerprint(o.key(), v).
// KeyLabel is how a key name is printed: KeyText, or, for a name that may be
// bytes of a secret (Row.InValue) while values are hidden, its length and
// fingerprint like a value.
func (o *Options) KeyLabel(key string, inValue bool) string {
	if inValue && !o.ShowValues {
		return "key len=" + strconv.Itoa(len(key)) + " fp=" + o.fp(key)
	}
	return KeyText(key)
}

func (o *Options) fp(v string) string {
	if o.mac == nil {
		o.mac = hmac.New(sha256.New, o.key())
	}
	o.mac.Reset()
	o.mac.Write([]byte(v))
	var sum [sha256.Size]byte
	return hex.EncodeToString(o.mac.Sum(sum[:0])[:3])
}

func (o *Options) key() []byte {
	if o.FPKey == nil {
		o.FPKey = NewFPKey()
	}
	return o.FPKey
}
