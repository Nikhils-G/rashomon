package fix

import (
	"bytes"
	"errors"
	"testing"

	"github.com/Nikhils-G/rashomon/prove"
	"github.com/Nikhils-G/rashomon/reader"
)

// FuzzFix over the real models (the truth reader picked by truth, up to 3
// more by mask), with or without --split. For every output file whose model
// read-back found no problem (a file with problems is never written):
//   - bytes outside the rewritten entries are the input's (each Old is
//     replaced by its Entry at its one place in the input);
//   - every reader of the file reads every KEPT or REWRITTEN key as the value
//     the truth reader reads in the input;
//   - the truth reader's own file reads, under the truth reader, every key of
//     the input as before (intent preserved);
//   - fixing the truth reader's own file again changes nothing (idempotent).
//
// fuzzLim keeps one input well under the fuzzer's hang limit: with propLim,
// "A=1\r\nB='x y'\r\n" as bash takes 26 s (127 reader sets, each searched
// to the limit twice). A search that needs more states is undecided, and an
// undecided key is left untouched, so every property still applies.
var fuzzLim = prove.Limits{MaxStates: 100}

func FuzzFix(f *testing.F) {
	for _, s := range []string{
		"PASSWORD=p@ss#word$1\n",
		"# c\nNOTE=hello # comment\nQUOTED=\"abc\"\n",
		"A=1\r\nB='x y'\r\n",
		"export K=a b\n",
		"K=${HOME}\nK2=v\n",
		"PRIVATE_KEY=\"line1\\nline2\"\n",
		"X=1 Y=2\n",
		"K='it''s'\n",
	} {
		f.Add([]byte(s), uint8(0), uint8(0x7f), true)
		f.Add([]byte(s), uint8(5), uint8(0x7f), false)
	}
	all := reader.All()
	if len(all) != len(reader.Names) {
		f.Fatalf("%d models registered, want %d", len(all), len(reader.Names))
	}
	f.Fuzz(func(t *testing.T, src []byte, truthIdx, mask uint8, split bool) {
		if len(src) > 160 {
			src = src[:160]
		}
		truthIdx %= uint8(len(all))
		truth := all[truthIdx]
		// At most 4 readers (the truth's included): fix searches every subset.
		var ms []reader.Machine
		for i, m := range all {
			if (mask|1<<truthIdx)&(1<<i) != 0 && (len(ms) < 3 || i == int(truthIdx)) {
				ms = append(ms, m)
			}
		}
		r, err := Fix(src, Options{Truth: truth, Readers: ms, Split: split, Limits: fuzzLim})
		if errors.Is(err, ErrRefused) {
			return
		}
		if err != nil {
			t.Fatal(err)
		}
		before := reader.Run(truth, src)
		intent := map[string]reader.Var{}
		for _, v := range before.Vars {
			intent[v.Key] = v
		}
		for i, file := range r.Files {
			if len(file.Problems) > 0 {
				continue
			}
			if want, ok := applyEdits(src, file.Keys); ok && !bytes.Equal(want, file.Bytes) {
				t.Fatalf("%q as %s, file %d: bytes outside the rewritten entries changed:\nwant %q\ngot  %q", src, truth.Name(), i, want, file.Bytes)
			}
			own := false
			for _, m := range file.Readers {
				own = own || m.Name() == truth.Name()
				got := map[string]reader.Var{}
				for _, v := range reader.Run(m, file.Bytes).Vars {
					got[v.Key] = v
				}
				for _, k := range file.Keys {
					if k.Status != Kept && k.Status != Rewritten {
						continue
					}
					if in := intent[k.Key]; in.Kind != reader.Value || in.Val != string(k.Value) {
						t.Fatalf("%q as %s: the intent of %q is %q, but the truth reads %+v", src, truth.Name(), k.Key, k.Value, in)
					}
					if g := got[k.Key]; g.Kind != reader.Value || g.Val != string(k.Value) {
						t.Fatalf("%q as %s, file %d: %s reads %q as %+v, want %q", src, truth.Name(), i, m.Name(), k.Key, g, k.Value)
					}
				}
			}
			if !own {
				continue
			}
			after := reader.Run(truth, file.Bytes)
			if !after.Equal(before) {
				t.Fatalf("%q as %s: the truth reader's reading changed:\nbefore %+v\nafter  %+v\nfile %q", src, truth.Name(), before, after, file.Bytes)
			}
			again, err := Fix(file.Bytes, Options{Truth: truth, Readers: file.Readers, Limits: fuzzLim})
			if err != nil || !bytes.Equal(again.Files[0].Bytes, file.Bytes) {
				t.Fatalf("%q as %s: not idempotent (%v):\nonce  %q\ntwice %q", src, truth.Name(), err, file.Bytes, again.Files[0].Bytes)
			}
		}
	})
}

// applyEdits replaces each rewritten or omitted entry's Old by its Entry. It
// reports false (nothing to compare) when some Old occurs more than once in
// src, because Key carries no offset to tell the places apart.
func applyEdits(src []byte, keys []Key) ([]byte, bool) {
	type edit struct {
		at        int
		old, with []byte
	}
	var es []edit
	for _, k := range keys {
		if k.Status != Rewritten && k.Status != Omitted {
			continue
		}
		at := bytes.Index(src, k.Old)
		if at < 0 || bytes.Count(src, k.Old) != 1 {
			return nil, at >= 0 // an Old that is not in the input at all is a failure
		}
		es = append(es, edit{at, k.Old, k.Entry})
	}
	for i := range es {
		for j := range es {
			if i != j && es[i].at <= es[j].at && es[j].at < es[i].at+len(es[i].old) {
				return nil, false // overlapping edits: no single answer
			}
		}
	}
	out := append([]byte(nil), src...)
	// Apply from the last place to the first, so earlier offsets stay valid.
	for done := 0; done < len(es); done++ {
		last := -1
		for i, e := range es {
			if e.old != nil && (last < 0 || e.at > es[last].at) {
				last = i
			}
		}
		e := es[last]
		out = append(out[:e.at:e.at], append(append([]byte(nil), e.with...), out[e.at+len(e.old):]...)...)
		es[last].old = nil
	}
	return out, true
}
