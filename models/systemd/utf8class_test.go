// Tests of utf8Rep, the class of an unfinished UTF-8 sequence CanonKeys keeps.
package systemd

import (
	"slices"
	"testing"
)

// TestUTF8RepExact: every unfinished sequence and its stand-in accept exactly
// the same completions (every string of continuation bytes; any other byte is
// refused after both), except that all doomed ones (no valid completion) are
// one class, and the stand-in is one of its own class.
func TestUTF8RepExact(t *testing.T) {
	if testing.Short() {
		t.Skip("exhaustive; about 2 s")
	}
	var all []string
	eachPending(func(p []byte) { all = append(all, string(p)) })
	if n := len(all); n != 32+16*(1+64)+8*(1+64+4096) {
		t.Fatalf("%d unfinished sequences", n)
	}
	complete := func(p string, c []byte) bool {
		ok := true
		for _, b := range c {
			if p, ok = utf8Step(p, b); !ok {
				return false
			}
		}
		return p == ""
	}
	classes := map[string]bool{}
	for _, p := range all {
		q := utf8Rep(p)
		classes[q] = true
		if utf8Rep(q) != q {
			t.Fatalf("%q -> %q -> %q", p, q, utf8Rep(q))
		}
		need := func(p string) int { return map[byte]int{0xC: 2, 0xD: 2, 0xE: 3, 0xF: 4}[p[0]>>4] - len(p) }
		valid := func(p string) (some bool, set []bool) {
			c := make([]byte, need(p))
			for i := 0; i < 1<<(6*len(c)); i++ {
				for j := range c {
					c[j] = 0x80 | byte(i>>(6*j)&0x3F)
				}
				ok := complete(p, c)
				some, set = some || ok, append(set, ok)
			}
			return some, set
		}
		someP, setP := valid(p)
		someQ, setQ := valid(q)
		if someP != someQ || someP && (need(p) != need(q) || !slices.Equal(setP, setQ)) {
			t.Fatalf("%q and %q differ", p, q)
		}
		if _, ok := utf8Step(q, 'a'); ok {
			t.Fatalf("%q accepts an ASCII byte", q)
		}
	}
	if len(classes) != len(utf8Classes.first) {
		t.Errorf("%d classes used, %d built", len(classes), len(utf8Classes.first))
	}
	t.Logf("%d sequences, %d classes", len(all), len(classes))
}
