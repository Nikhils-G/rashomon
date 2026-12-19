package split

import (
	"testing"

	"github.com/Nikhils-G/rashomon/certcheck"
	"github.com/Nikhils-G/rashomon/prove"
	"github.com/Nikhils-G/rashomon/reader"
)

// FuzzSplit: with the test-only readers, Minimum's file count equals the
// brute force over every partition, where each group is decided from scratch
// with prove.Solve (solveShare), not with the Facts Minimum used.
// data: byte 0 = number of keys (1-3); then per key a length byte (0-4) and
// the value bytes, mapped onto the alphabet a#'"<LF><space>. mask picks the readers.
func FuzzSplit(f *testing.F) {
	f.Add([]byte{0, 1, 1}, uint8(0x7f)) // A=#
	f.Add([]byte{1, 3, 0, 1, 0, 2, 2, 3}, uint8(0x2b))
	f.Add([]byte{2, 1, 4, 2, 2, 5, 1, 3}, uint8(0x55))
	checkCert = func(certcheck.Cert, []byte) error { return nil } // the toys have no model digest
	f.Cleanup(func() { checkCert = certcheck.Check })
	const alpha = "a#'\"\n "
	f.Fuzz(func(t *testing.T, data []byte, mask uint8) {
		var ms []reader.Machine
		for i, m := range toys {
			if mask&(1<<i) != 0 {
				ms = append(ms, m)
			}
		}
		if len(ms) == 0 || len(data) == 0 {
			return
		}
		next := func() byte {
			if len(data) == 0 {
				return 0
			}
			b := data[0]
			data = data[1:]
			return b
		}
		var wants []Want
		for k := 0; k < 1+int(next()%3); k++ {
			v := make([]byte, next()%5)
			for i := range v {
				v[i] = alpha[int(next())%len(alpha)]
			}
			wants = append(wants, Want{Key: string(rune('A' + k)), Value: v})
		}
		name := ""
		for _, w := range wants {
			name += w.Key + "=" + string(w.Value) + "|"
		}
		memo := map[uint32]bool{}
		direct := func(m uint32) bool {
			if v, ok := memo[m]; ok {
				return v
			}
			v := true
			for _, w := range wants {
				v = v && solveShare(w, ms, m, prove.Limits{})
			}
			memo[m] = v
			return v
		}
		checkAgainstBruteForce(t, name, Analyze(wants, ms, prove.Limits{}), nil, direct)
	})
}
