// Package split finds the fewest files that give every selected reader its
// intended value for every key (design F8), with a certificate that no layout
// with fewer files exists.
//
// A group of readers can share one file when, for every key, either the whole
// group has a common spelling (prove SAT), or no reader of the group can hold
// the value at all (prove IMPOSSIBLE for each one alone): the key is then
// omitted from that file. The minimum partition comes from dynamic programming
// over all 2^n reader subsets. It mirrors no upstream code.
package split

import (
	"math/bits"
	"runtime"
	"sync"
	"sync/atomic"

	"github.com/Nikhils-G/rashomon/certcheck"
	"github.com/Nikhils-G/rashomon/prove"
	"github.com/Nikhils-G/rashomon/reader"
)

// Want is one key and its intended value.
type Want struct {
	Key   string
	Value []byte
}

// Key is what the prover says about one key: its minimal conflicting sets
// over Facts.Readers, each with a certificate that certcheck accepted.
type Key struct {
	Want
	C prove.Conflicts
	// Unproved holds conflicts whose certificate failed the check. Their
	// supersets were never searched, so each one counts as undecided.
	Unproved [][]int
}

// Facts is the prover's answer for every key over the same readers.
type Facts struct {
	Readers []reader.Machine
	Keys    []Key
}

func mask(set []int) uint32 {
	var m uint32
	for _, i := range set {
		m |= 1 << i
	}
	return m
}

// checkCert is certcheck.Check; tests with test-only machines, which have no
// model digest, replace it.
var checkCert = certcheck.Check

// Analyze runs prove.MinimalConflicts for every key and checks every proof.
// Keys are independent, so they run side by side on GOMAXPROCS goroutines.
func Analyze(wants []Want, readers []reader.Machine, lim prove.Limits) Facts {
	f := Facts{Readers: readers}
	if len(wants) > 0 {
		f.Keys = make([]Key, len(wants))
	}
	each(len(wants), func(i int) { f.Keys[i] = analyze(wants[i], readers, lim) })
	return f
}

func analyze(w Want, readers []reader.Machine, lim prove.Limits) Key {
	k := Key{Want: w}
	var c prove.Conflicts
	if !cheapSAT(w, readers) {
		c = prove.MinimalConflicts(w.Key, w.Value, readers, lim)
	}
	k.C = prove.Conflicts{Undecided: c.Undecided}
	for i, set := range c.Minimal {
		sub := make([]reader.Machine, len(set))
		for j, r := range set {
			sub[j] = readers[r]
		}
		cert, ok := prove.Certificate(w.Key, w.Value, sub, c.Proofs[i])
		if !ok || checkCert(cert, w.Value) != nil {
			k.Unproved = append(k.Unproved, set)
			continue
		}
		k.C.Minimal = append(k.C.Minimal, set)
		k.C.Proofs = append(k.C.Proofs, c.Proofs[i])
	}
	return k
}

// each calls fn(0) .. fn(n-1) on GOMAXPROCS goroutines and waits for all.
func each(n int, fn func(i int)) {
	var next atomic.Int64
	var wg sync.WaitGroup
	for w := 0; w < min(n, runtime.GOMAXPROCS(0)); w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := int(next.Add(1) - 1); i < n; i = int(next.Add(1) - 1) {
				fn(i)
			}
		}()
	}
	wg.Wait()
}

// cheapSAT reports whether one of MinimalConflicts' first spellings (the value
// bare, in single or double quotes) reads back for every reader. Then it reads
// back for every subset too, so MinimalConflicts would search nothing and
// return an empty Conflicts; this skips its 2^n subset loop (most keys).
func cheapSAT(w Want, readers []reader.Machine) bool {
	if len(readers) > prove.MaxReaders {
		return false
	}
	v := string(w.Value)
	for _, s := range []string{v, "'" + v + "'", `"` + v + `"`} {
		if prove.ReadsBack(w.Key, w.Value, []byte(s), readers) {
			return true
		}
	}
	return false
}

// Status says whether the readers in m have a common spelling. MinimalConflicts
// searched every set that contains no conflict found before it, so a set is
// Impossible when it contains a proven conflict, Undecided when it was
// undecided itself or contains an unproved conflict, and SAT otherwise.
func (k Key) Status(m uint32) prove.Status {
	for _, s := range k.C.Minimal {
		if sm := mask(s); m&sm == sm {
			return prove.Impossible
		}
	}
	for _, s := range k.C.Undecided {
		if mask(s) == m {
			return prove.Undecided
		}
	}
	for _, s := range k.Unproved {
		if sm := mask(s); m&sm == sm {
			return prove.Undecided
		}
	}
	return prove.SAT
}

// Omitted reports whether no reader in m can hold the value alone.
func (k Key) Omitted(m uint32) bool {
	for i := 0; i < 32; i++ {
		if m&(1<<i) != 0 && k.Status(1<<i) != prove.Impossible {
			return false
		}
	}
	return m != 0
}

type share uint8

const (
	no share = iota
	yes
	maybe // only an undecided search stands in the way
)

func (f Facts) share(m uint32) share {
	out := yes
	for _, k := range f.Keys {
		switch st := k.Status(m); {
		case st == prove.SAT || k.Omitted(m):
		case st == prove.Impossible && !k.maybeOmitted(m):
			return no
		default:
			out = maybe
		}
	}
	return out
}

// maybeOmitted: every reader of m is Impossible or Undecided alone.
func (k Key) maybeOmitted(m uint32) bool {
	for i := 0; i < 32; i++ {
		if m&(1<<i) != 0 && k.Status(1<<i) == prove.SAT {
			return false
		}
	}
	return true
}

// Shareable reports whether the readers in m can share one file for sure.
func (f Facts) Shareable(m uint32) bool { return f.share(m) == yes }

// Partition returns a minimum partition of readers 0..n-1 into groups for
// which ok holds; ok must hold for every single reader. Groups are masks,
// ordered by their lowest reader. Ties go to the larger first group.
func Partition(n int, ok func(m uint32) bool) []uint32 {
	full := uint32(1)<<n - 1
	good := make([]bool, full+1)
	for m := uint32(1); m <= full; m++ {
		good[m] = ok(m)
	}
	best := make([]int, full+1)
	pick := make([]uint32, full+1)
	for m := uint32(1); m <= full; m++ {
		best[m] = n + 1
		low := m & -m
		for s := m; s > 0; s = (s - 1) & m {
			if s&low != 0 && good[s] && best[m^s]+1 < best[m] {
				best[m], pick[m] = best[m^s]+1, s
			}
		}
	}
	var groups []uint32
	for m := full; m > 0; m ^= pick[m] {
		groups = append(groups, pick[m])
	}
	return groups
}

// Block is one reason a group cannot share a file, for one key. Either Set is
// a minimal conflicting set (no common spelling, with a checked certificate),
// or every reader in Cannot is IMPOSSIBLE alone while every reader in Can holds
// the value alone: a group with one of each can neither carry nor omit the key.
type Block struct {
	Key    string
	Set    []int
	Cannot []int
	Can    []int
}

// Layout is the answer of Minimum.
type Layout struct {
	Groups []uint32 // masks over Facts.Readers
	// Minimal: no layout with fewer files exists, even if every undecided
	// search were SAT. Then every layout with fewer files puts some Block
	// inside one file.
	Minimal bool
	Blocks  []Block
}

// Minimum finds the fewest files. A group whose sharing is undecided is never
// used, except a single reader, which always gets a file of its own.
func Minimum(f Facts) Layout {
	n := len(f.Readers)
	one := func(m uint32) bool { return bits.OnesCount32(m) == 1 }
	l := Layout{Groups: Partition(n, func(m uint32) bool { return one(m) || f.share(m) == yes })}
	loose := Partition(n, func(m uint32) bool { return one(m) || f.share(m) != no })
	l.Minimal = len(loose) == len(l.Groups)
	for _, k := range f.Keys {
		var cannot, can []int
		for i := 0; i < n; i++ {
			switch k.Status(1 << i) {
			case prove.Impossible:
				cannot = append(cannot, i)
			case prove.SAT:
				can = append(can, i)
			}
		}
		if len(cannot) > 0 && len(can) > 0 {
			l.Blocks = append(l.Blocks, Block{Key: k.Key, Cannot: cannot, Can: can})
		}
		for _, s := range k.C.Minimal {
			// Members of a larger conflict are SAT alone unless a search was
			// undecided; only blocks made of decided facts go in the certificate.
			if len(s) > 1 && mask(s)&mask(can) == mask(s) {
				l.Blocks = append(l.Blocks, Block{Key: k.Key, Set: s})
			}
		}
	}
	return l
}

// Blocks reports whether the group m contains this block.
func (b Block) Blocks(m uint32) bool {
	if b.Set != nil {
		return m&mask(b.Set) == mask(b.Set)
	}
	return m&mask(b.Cannot) != 0 && m&mask(b.Can) != 0
}
