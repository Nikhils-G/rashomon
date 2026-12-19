// Tests of package split: the partition against brute force, the real models,
// and the edges (undecided searches, failed certificate checks, the key Z).
package split

import (
	"errors"
	"math/bits"
	"math/rand"
	"os"
	"reflect"
	"testing"

	"github.com/Nikhils-G/rashomon/certcheck"
	"github.com/Nikhils-G/rashomon/corpus"
	"github.com/Nikhils-G/rashomon/models/bash"
	"github.com/Nikhils-G/rashomon/models/compose"
	"github.com/Nikhils-G/rashomon/models/dockerrun"
	"github.com/Nikhils-G/rashomon/models/nodeenv"
	"github.com/Nikhils-G/rashomon/models/npmdotenv"
	"github.com/Nikhils-G/rashomon/models/pydotenv"
	"github.com/Nikhils-G/rashomon/models/systemd"
	"github.com/Nikhils-G/rashomon/prove"
	"github.com/Nikhils-G/rashomon/reader"
)

// tm is a test-only reader: KEY=VALUE lines, keys of at most 4 capitals, '#'
// lines are comments. hash: an unquoted value ends at '#'. sq, dq: a value
// that starts with ' or " runs to the matching quote, across lines; the rest
// of that line is ignored.
type tm struct {
	name         string
	hash, sq, dq bool
}

type tmState struct {
	ph  uint8
	key string
}

const (
	pKey = iota
	pVal0
	pVal
	pSQ
	pDQ
	pAfter
	pSkip
)

func (m tm) Name() string        { return m.name }
func (m tm) Start() reader.State { return tmState{} }

func (m tm) Step(st reader.State, b byte, out []reader.Event) (reader.State, []reader.Event) {
	s := st.(tmState)
	ev := func(op reader.Op) {
		out = append(out, reader.Event{Op: op, Key: s.key, B: b, Kind: reader.Value, Rule: "t/x"})
	}
	switch s.ph {
	case pKey:
		switch {
		case b == '\n':
			s = tmState{}
		case b == '=' && s.key != "":
			ev(reader.OpBegin)
			s = tmState{ph: pVal0}
		case b < 'A' || b > 'Z' || len(s.key) == 4:
			s = tmState{ph: pSkip}
		default:
			s.key += string(b)
		}
		return s, out
	case pVal0:
		if m.sq && b == '\'' {
			return tmState{ph: pSQ}, out
		}
		if m.dq && b == '"' {
			return tmState{ph: pDQ}, out
		}
		fallthrough
	case pVal:
		switch {
		case b == '\n':
			ev(reader.OpCommit)
			return tmState{}, out
		case m.hash && b == '#':
			ev(reader.OpCommit)
			return tmState{ph: pSkip}, out
		}
		ev(reader.OpByte)
		return tmState{ph: pVal}, out
	case pSQ, pDQ:
		if (s.ph == pSQ && b == '\'') || (s.ph == pDQ && b == '"') {
			return tmState{ph: pAfter}, out
		}
		ev(reader.OpByte)
		return s, out
	case pAfter:
		if b == '\n' {
			ev(reader.OpCommit)
			return tmState{}, out
		}
		return s, out
	}
	if b == '\n' {
		return tmState{}, out
	}
	return s, out
}

func (m tm) End(st reader.State, out []reader.Event) []reader.Event {
	if s := st.(tmState); s.ph != pKey && s.ph != pSkip {
		out = append(out, reader.Event{Op: reader.OpCommit, Kind: reader.Value, Rule: "t/x"})
	}
	return out
}

var toys = []reader.Machine{
	tm{name: "raw"}, tm{name: "hash", hash: true}, tm{name: "sq", sq: true}, tm{name: "dq", dq: true},
	tm{name: "hash-sq", hash: true, sq: true}, tm{name: "hash-dq", hash: true, dq: true},
	tm{name: "hash-sq-dq", hash: true, sq: true, dq: true},
}

var real7 = []reader.Machine{pydotenv.Machine{}, npmdotenv.Machine{}, nodeenv.Machine{}, compose.Machine{},
	dockerrun.Machine{}, bash.Machine{}, systemd.Machine{}}

// partitions calls fn with every set partition of 0..n-1 (as group masks).
func partitions(n int, fn func([]uint32)) {
	var rec func(i int, groups []uint32)
	rec = func(i int, groups []uint32) {
		if i == n {
			fn(groups)
			return
		}
		for g := range groups {
			groups[g] |= 1 << i
			rec(i+1, groups)
			groups[g] &^= 1 << i
		}
		rec(i+1, append(groups, 1<<i))
	}
	rec(0, nil)
}

func TestPartitionCount(t *testing.T) {
	n := 0
	partitions(7, func([]uint32) { n++ })
	if n != 877 {
		t.Fatalf("%d partitions of 7, want 877 (Bell number)", n)
	}
}

// solveShare decides "m can share a file" for one key from scratch, with
// prove.Solve only: SAT for the group, or IMPOSSIBLE for each reader alone.
func solveShare(w Want, ms []reader.Machine, m uint32, lim prove.Limits) bool {
	var sub []reader.Machine
	for i := range ms {
		if m&(1<<i) != 0 {
			sub = append(sub, ms[i])
		}
	}
	v := string(w.Value)
	for _, sp := range []string{v, "'" + v + "'", `"` + v + `"`} {
		if prove.ReadsBack(w.Key, w.Value, []byte(sp), sub) {
			return true
		}
	}
	if prove.Solve(w.Key, w.Value, sub, lim).Status == prove.SAT {
		return true
	}
	for _, r := range sub {
		if prove.Solve(w.Key, w.Value, []reader.Machine{r}, lim).Status != prove.Impossible {
			return false
		}
	}
	return true
}

// checkAgainstBruteForce compares MinimumFits(f, fits) with all 877
// partitions, using ok as the brute force's notion of a shareable group.
func checkAgainstBruteForce(t *testing.T, name string, f Facts, fits func(uint32) []string, ok func(uint32) bool) {
	t.Helper()
	n := len(f.Readers)
	l := MinimumFits(f, fits)
	if !l.Minimal {
		t.Fatalf("%s: minimality not proven", name)
	}
	var cover uint32
	for _, g := range l.Groups {
		if cover&g != 0 || (!ok(g) && bits.OnesCount32(g) > 1) {
			t.Fatalf("%s: bad group %b in %b", name, g, l.Groups)
		}
		cover |= g
	}
	if cover != 1<<n-1 {
		t.Fatalf("%s: groups %b do not cover the readers", name, l.Groups)
	}
	best := n + 1
	partitions(n, func(gs []uint32) {
		good := true
		for _, g := range gs {
			good = good && (bits.OnesCount32(g) == 1 || ok(g))
		}
		if good && len(gs) < best {
			best = len(gs)
		}
		if len(gs) >= len(l.Groups) {
			return
		}
		// The certificate: some group holds a block.
		for _, g := range gs {
			for _, b := range l.Blocks {
				if b.Blocks(g) {
					return
				}
			}
		}
		t.Fatalf("%s: the layout %b has fewer files and no block refutes it", name, gs)
	})
	if best != len(l.Groups) {
		t.Fatalf("%s: dynamic programming gives %d files, brute force %d", name, len(l.Groups), best)
	}
}

// toyCerts accepts the certificates of the test-only machines, which have no
// model digest; the real models' certificates are checked for real.
func toyCerts(t *testing.T) {
	checkCert = func(certcheck.Cert, []byte) error { return nil }
	t.Cleanup(func() { checkCert = certcheck.Check })
}

func TestSplitMatchesBruteForce(t *testing.T) {
	toyCerts(t)
	rng := rand.New(rand.NewSource(1))
	const alpha = "a#'\"\n "
	cases := 5000
	if testing.Short() {
		cases = 200
	}
	sizes := map[int]int{}
	for c := 0; c < cases; c++ {
		var wants []Want
		for k := 0; k < 1+rng.Intn(3); k++ {
			v := make([]byte, rng.Intn(5))
			for i := range v {
				v[i] = alpha[rng.Intn(len(alpha))]
			}
			wants = append(wants, Want{Key: string(rune('A' + k)), Value: v})
		}
		f := Analyze(wants, toys, prove.Limits{})
		name := ""
		for _, w := range wants {
			name += w.Key + "=" + string(w.Value) + "|"
		}
		checkAgainstBruteForce(t, name, f, nil, f.Shareable)
		// Every third case also has whole files that do not read back: a random
		// fifth of the groups fail, as a line that is not an assignment makes
		// some reader refuse the file (fix checks this; see TestSplitBlockingLine
		// in package fix).
		if c%3 == 0 {
			salt := uint32(rng.Int31())
			fits := func(m uint32) []string {
				if (m*2654435761^salt)%5 == 0 {
					return []string{"refuses the whole file"}
				}
				return nil
			}
			checkAgainstBruteForce(t, name+" (with failing files)", f, fits, func(m uint32) bool { return f.Shareable(m) && fits(m) == nil })
		}
		// The first 30 cases also decide every group from scratch with Solve,
		// so Status (derived from MinimalConflicts) is checked too.
		if c < 30 {
			memo := map[uint32]bool{}
			direct := func(m uint32) bool {
				if v, ok := memo[m]; ok {
					return v
				}
				v := true
				for _, w := range wants {
					v = v && solveShare(w, toys, m, prove.Limits{})
				}
				memo[m] = v
				return v
			}
			for m := uint32(1); m < 1<<len(toys); m++ {
				if direct(m) != f.Shareable(m) {
					t.Fatalf("%s: group %b: Solve says %v, Facts %v", name, m, direct(m), f.Shareable(m))
				}
			}
		}
		sizes[len(Minimum(f).Groups)]++
	}
	if len(sizes) < 3 {
		t.Errorf("generated cases are too easy: file counts %v", sizes)
	}
	t.Logf("files needed: %v", sizes)
}

func TestSplitRealModels(t *testing.T) {
	if testing.Short() {
		t.Skip("real models")
	}
	files := map[string][]Want{
		"demo.env (python-dotenv's reading)": demoWants(t),
		"hash and space":                     {{"A", []byte("x#y")}, {"B", []byte("a b")}},
		"newline and dollar":                 {{"A", []byte("a\nb")}, {"B", []byte("$HOME")}},
	}
	for name, wants := range files {
		f := Analyze(wants, real7, prove.Limits{MaxStates: 20_000})
		checkAgainstBruteForce(t, name, f, nil, f.Shareable)
		for _, g := range Minimum(f).Groups {
			for _, w := range wants {
				if bits.OnesCount32(g) > 1 && !solveShare(w, real7, g, prove.Limits{MaxStates: 20_000}) {
					t.Errorf("%s: group %b cannot share %s", name, g, w.Key)
				}
			}
		}
	}
}

func demoWants(t *testing.T) []Want {
	src, err := os.ReadFile("../demo.env")
	if err != nil {
		t.Fatal(err)
	}
	var wants []Want
	for _, v := range reader.Run(pydotenv.Machine{}, src).Vars {
		wants = append(wants, Want{v.Key, []byte(v.Val)})
	}
	return wants
}

// The headline: demo.env needs two files, and docker-run gets its own.
func TestDemoLayout(t *testing.T) {
	f := Analyze(demoWants(t), real7, prove.Limits{MaxStates: 100_000})
	l := Minimum(f)
	if len(l.Groups) != 2 || !l.Minimal || l.Groups[1] != 1<<4 {
		t.Fatalf("layout %b minimal %v", l.Groups, l.Minimal)
	}
}

func TestPartitionTies(t *testing.T) {
	// Everything shares: one group. Nothing shares: one file each.
	if g := Partition(7, func(uint32) bool { return true }); len(g) != 1 || g[0] != 127 {
		t.Errorf("all: %b", g)
	}
	if g := Partition(3, func(m uint32) bool { return bits.OnesCount32(m) == 1 }); len(g) != 3 || g[0] != 1 || g[1] != 2 || g[2] != 4 {
		t.Errorf("none: %b", g)
	}
}

func TestUndecidedIsNeverShared(t *testing.T) {
	k := Key{Want: Want{"A", []byte("x")}, C: prove.Conflicts{Undecided: [][]int{{0, 1}}}}
	f := Facts{Readers: toys[:2], Keys: []Key{k}}
	l := Minimum(f)
	if len(l.Groups) != 2 || l.Minimal {
		t.Errorf("groups %b minimal %v", l.Groups, l.Minimal)
	}
	k = Key{Want: Want{"A", []byte("x")}, Unproved: [][]int{{0}}}
	if st := k.Status(3); st != prove.Undecided {
		t.Errorf("a superset of an unproved conflict: %v", st)
	}
}

// TestCheapSAT: whenever cheapSAT skips the prover, MinimalConflicts would
// have returned an empty Conflicts (every 7th of the first 4,000 family A values and
// random syntax values, all 7 models).
func TestCheapSAT(t *testing.T) {
	ms := []reader.Machine{pydotenv.Machine{}, npmdotenv.Machine{}, nodeenv.Machine{}, compose.Machine{}, dockerrun.Machine{}, bash.Machine{}, systemd.Machine{}}
	var vals [][]byte
	for i := 0; i < 4000; i += 7 {
		vals = append(vals, []byte(corpus.ValueA(i)))
	}
	rng := rand.New(rand.NewSource(20261219))
	for i := 0; i < 300; i++ {
		v := make([]byte, 1+rng.Intn(6))
		for j := range v {
			v[j] = "ab #'\"\\$=~`"[rng.Intn(11)]
		}
		vals = append(vals, v)
	}
	skipped := 0
	for _, v := range vals {
		w := Want{Key: "K", Value: v}
		if !cheapSAT(w, ms) {
			continue
		}
		skipped++
		if c := prove.MinimalConflicts(w.Key, w.Value, ms, prove.Limits{MaxStates: 2_000}); !reflect.DeepEqual(c, prove.Conflicts{}) {
			t.Fatalf("value %q: cheapSAT holds but MinimalConflicts gives %+v", v, c)
		}
	}
	if skipped == 0 {
		t.Fatal("cheapSAT never held")
	}
	t.Logf("%d of %d values skip the prover", skipped, len(vals))
}

// TestSentinelKeyZ: a user key named Z (the usual sentinel's key) needs no
// file of its own: one file for all seven readers.
func TestSentinelKeyZ(t *testing.T) {
	f := Analyze([]Want{{"Z", []byte("1")}, {"NAME", []byte("hello")}}, real7, prove.Limits{MaxStates: 20_000})
	if l := Minimum(f); len(l.Groups) != 1 || !l.Minimal {
		t.Errorf("groups %b minimal %v", l.Groups, l.Minimal)
	}
	// A conflict on Z itself is proved, with a checked certificate.
	f = Analyze([]Want{{"Z", []byte("a b#c")}}, real7, prove.Limits{MaxStates: 20_000})
	if k := f.Keys[0]; len(k.C.Minimal) == 0 || len(k.Unproved) > 0 {
		t.Errorf("Z=a b#c: minimal %v unproved %v %v", k.C.Minimal, k.Unproved, k.Errs)
	}
}

// TestCertErrorKept: a certificate the checker rejects keeps its error next
// to the unproved set, and every group holding that set is undecided because of it.
func TestCertErrorKept(t *testing.T) {
	boom := errors.New("BOOM: prover and checker disagree")
	defer func(old func(certcheck.Cert, []byte) error) { checkCert = old }(checkCert)
	checkCert = func(certcheck.Cert, []byte) error { return boom }
	f := Analyze([]Want{{"PASSWORD", []byte("p@ss#word$1")}}, real7, prove.Limits{MaxStates: 20_000})
	k := f.Keys[0]
	if len(k.Unproved) == 0 || len(k.Errs) != len(k.Unproved) || len(k.C.Minimal) != 0 {
		t.Fatalf("unproved %v errs %v minimal %v", k.Unproved, k.Errs, k.C.Minimal)
	}
	m := mask(k.Unproved[0])
	if _, err := k.Why(m); k.Status(m) != prove.Undecided || err != boom {
		t.Errorf("status %v, why %v", k.Status(m), err)
	}
}
