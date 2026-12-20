// The JSON API of the browser playground (web/). Every function takes
// the file bytes plus a JSON options string and returns a JSON string, so the
// syscall/js glue in main_js.go stays a few lines. Keys and values always come
// twice: escaped for display (report.Escape) and base64 (exact bytes). The
// page, not this file, decides whether a value is shown.
package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/Nikhils-G/rashomon/certcheck"
	"github.com/Nikhils-G/rashomon/explain"
	"github.com/Nikhils-G/rashomon/fix"
	"github.com/Nikhils-G/rashomon/internal/mask"
	"github.com/Nikhils-G/rashomon/prove"
	"github.com/Nikhils-G/rashomon/reader"
	"github.com/Nikhils-G/rashomon/report"
)

// Search limits, smaller than the CLI's (500,000 and 100,000): wasm runs about
// 1,000 states/s with six readers and the page blocks while it searches. A
// hit shows UNDECIDED.
const (
	proveDefault   = 20_000
	proveMaxStates = 100_000 // the most a page may ask for
	fixMaxStates   = 20_000
)

func b64(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }

func errJSON(err error) string {
	b, _ := json.Marshal(map[string]string{"error": err.Error()})
	return string(b)
}

func toJSON(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return errJSON(err)
	}
	return string(b)
}

// check is exactly `rashomon check NAME --json --show-values`.
func check(src []byte, name string) string {
	rep := report.Build(src, reader.All())
	rep.Path = name
	hidden := mask.Names(src) // as rashomon check marks them
	for i := range rep.Keys {
		rep.Keys[i].InValue = rep.Keys[i].InValue || hidden[rep.Keys[i].Key]
	}
	var b bytes.Buffer
	if err := report.WriteJSON(&b, rep, report.Options{ShowValues: true}); err != nil {
		return errJSON(err)
	}
	return b.String()
}

// outVar and outDoc are one reader's Outcome on the wire. Kind is the letter
// of reader.Kind (v n e u).
type outVar struct {
	Key      string  `json:"key"`
	KeyB64   string  `json:"key_b64"`
	Kind     string  `json:"kind"`
	Value    *string `json:"value,omitempty"`     // set for kind "v" only; an empty value is ""
	ValueB64 *string `json:"value_b64,omitempty"` // likewise
}

type outDoc struct {
	OK   bool     `json:"ok"`
	X    bool     `json:"x"`
	Vars []outVar `json:"vars"`
}

func encodeOutcome(o reader.Outcome) outDoc {
	d := outDoc{OK: o.OK, X: o.Exec, Vars: []outVar{}}
	for _, v := range o.Vars {
		ov := outVar{Key: report.Escape(v.Key), KeyB64: b64(v.Key), Kind: string(v.Kind.Letter())}
		if v.Kind == reader.Value {
			e, b := report.Escape(v.Val), b64(v.Val)
			ov.Value, ov.ValueB64 = &e, &b
		}
		d.Vars = append(d.Vars, ov)
	}
	return d
}

// decodeOutcome reads the base64 fields only; Key and Value are ignored.
func decodeOutcome(d outDoc) (reader.Outcome, error) {
	o := reader.Outcome{OK: d.OK, Exec: d.X}
	for _, ov := range d.Vars {
		k, err := base64.StdEncoding.DecodeString(ov.KeyB64)
		if err != nil || len(ov.Kind) != 1 {
			return o, fmt.Errorf("bad var %q", ov.KeyB64)
		}
		kind, ok := reader.KindFromLetter(ov.Kind[0])
		var vb string
		if ov.ValueB64 != nil {
			vb = *ov.ValueB64
		}
		val, err := base64.StdEncoding.DecodeString(vb)
		if !ok || err != nil {
			return o, fmt.Errorf("bad var %q", ov.KeyB64)
		}
		o.Vars = append(o.Vars, reader.Var{Key: string(k), Kind: kind, Val: string(val)})
	}
	reader.SortVars(o.Vars)
	return o, nil
}

// real is what one real parser reads, env0 and env1 merged.
func real(read readFunc, src []byte) string { return toJSON(encodeOutcome(realOutcome(read, src))) }

// compare sets a real reading against the model of the same reader. arg is
// {"reader": name, "real": outDoc}; the outDoc comes from real() or from the
// vendored npm dotenv in the page. Abstain: the
// model said Unknown somewhere, so the case is not compared (PROTOCOL).
// Differ lists the keys whose readings differ, escaped; "(the whole file)"
// when ok or x differ.
func compare(src []byte, arg string) string {
	var in struct {
		Reader string `json:"reader"`
		Real   outDoc `json:"real"`
	}
	if err := json.Unmarshal([]byte(arg), &in); err != nil {
		return errJSON(err)
	}
	m, ok := reader.Get(in.Reader)
	if !ok {
		return errJSON(fmt.Errorf("no model named %q", in.Reader))
	}
	ro, err := decodeOutcome(in.Real)
	if err != nil {
		return errJSON(err)
	}
	mo := reader.Run(m, src)
	res := struct {
		Real    outDoc   `json:"real"`
		Agree   bool     `json:"agree"`
		Abstain bool     `json:"abstain"`
		Differ  []string `json:"differ"`
	}{Real: encodeOutcome(ro), Agree: ro.Equal(mo), Differ: []string{}}
	for _, v := range mo.Vars {
		res.Abstain = res.Abstain || v.Kind == reader.Unknown
	}
	if ro.OK != mo.OK || ro.Exec != mo.Exec {
		res.Differ = append(res.Differ, "(the whole file)")
	}
	rv, mv := map[string]reader.Var{}, map[string]reader.Var{}
	for _, v := range ro.Vars {
		rv[v.Key] = v
	}
	for _, v := range mo.Vars {
		mv[v.Key] = v
	}
	res.Differ = append(res.Differ, differKeys(rv, mv)...)
	return toJSON(res)
}

// differKeys: the keys whose var differs or is missing on one side, sorted, escaped.
func differKeys(a, b map[string]reader.Var) []string {
	var keys []reader.Var
	for k, v := range a {
		if w, ok := b[k]; !ok || w != v {
			keys = append(keys, reader.Var{Key: k})
		}
	}
	for k := range b {
		if _, ok := a[k]; !ok {
			keys = append(keys, reader.Var{Key: k})
		}
	}
	reader.SortVars(keys)
	out := []string{}
	for _, v := range keys {
		out = append(out, report.Escape(v.Key))
	}
	return out
}

// selectReaders returns the named models in reader.Names order; empty means all.
func selectReaders(list []string) ([]reader.Machine, error) {
	if len(list) == 0 {
		return reader.All(), nil
	}
	want := map[string]bool{}
	for _, n := range list {
		if _, ok := reader.Get(n); !ok {
			return nil, fmt.Errorf("no model named %q", n)
		}
		want[n] = true
	}
	var ms []reader.Machine
	for _, m := range reader.All() {
		if want[m.Name()] {
			ms = append(ms, m)
		}
	}
	return ms, nil
}

type proveOpts struct {
	KeyB64    string   `json:"key_b64"`
	As        string   `json:"as"`
	Readers   []string `json:"readers"`
	MaxStates int      `json:"max_states"`
}

func names(ms []reader.Machine) []string {
	out := []string{}
	for _, m := range ms {
		out = append(out, m.Name())
	}
	return out
}

func pick(ms []reader.Machine, idx []int) []reader.Machine {
	out := make([]reader.Machine, len(idx))
	for i, j := range idx {
		out[i] = ms[j]
	}
	return out
}

// proveKey mirrors cmd/rashomon prove (decide): SAT is read back by every
// model, every IMPOSSIBLE minimal set gets a certificate checked by certcheck.
func proveKey(src []byte, optsJSON string) string {
	var o proveOpts
	if err := json.Unmarshal([]byte(optsJSON), &o); err != nil {
		return errJSON(err)
	}
	keyB, err := base64.StdEncoding.DecodeString(o.KeyB64)
	if err != nil {
		return errJSON(err)
	}
	key := string(keyB)
	asM, ok := reader.Get(o.As)
	if !ok {
		return errJSON(fmt.Errorf("no model named %q", o.As))
	}
	ms, err := selectReaders(o.Readers)
	if err != nil {
		return errJSON(err)
	}
	value, err := report.TargetValue(asM, src, key)
	if err != nil {
		return errJSON(err)
	}
	lim := prove.Limits{MaxStates: proveDefault}
	if o.MaxStates > 0 {
		lim.MaxStates = min(o.MaxStates, proveMaxStates)
	}
	type doc struct {
		Status      string     `json:"status"` // sat, impossible or undecided
		Readers     []string   `json:"readers"`
		States      int        `json:"states"`
		Line        string     `json:"line,omitempty"` // KEY=spelling, escaped
		LineB64     string     `json:"line_b64,omitempty"`
		Shortest    bool       `json:"shortest,omitempty"`
		Minimal     [][]string `json:"minimal,omitempty"`
		Undecided   [][]string `json:"undecided_sets,omitempty"`
		Certificate string     `json:"certificate,omitempty"` // the certificate file, as the CLI writes it
		Reason      string     `json:"reason,omitempty"`
	}
	d := doc{Readers: names(ms), Status: "undecided"}
	if len(ms) == 0 {
		d.Reason = "no readers"
		return toJSON(d)
	}
	// Solve tries the cheap spellings first (bare, quoted), so a plain secret
	// is answered at once even at wasm speed; its IMPOSSIBLE is over all 256
	// bytes and so has a certificate.
	lim.ShortStates = 2_000 // about 2 s in wasm; an unproven witness says so
	r := prove.Solve(key, value, ms, lim)
	d.States = len(r.Tree.Parent)
	switch r.Status {
	case prove.Undecided:
		d.Reason = r.Reason
		return toJSON(d)
	case prove.SAT:
		if !prove.ReadsBack(key, value, r.Spelling, ms) {
			d.Reason = "internal error: the spelling found does not read back"
			return toJSON(d)
		}
		line := key + "=" + string(r.Spelling)
		d.Status, d.Line, d.LineB64, d.Shortest = "sat", report.Escape(line), b64(line), r.Shortest
		return toJSON(d)
	}
	c := prove.MinimalConflicts(key, value, ms, lim)
	var certs []certcheck.Cert
	for i, set := range c.Minimal {
		sub := pick(ms, set)
		cert, ok := prove.Certificate(key, value, sub, c.Proofs[i])
		if !ok {
			d.Reason = "internal error: a minimal set has no certificate"
			return toJSON(d)
		}
		if err := certcheck.Check(cert, value); err != nil {
			d.Reason = "certificate check failed: " + err.Error()
			return toJSON(d)
		}
		certs = append(certs, cert)
		d.Minimal = append(d.Minimal, names(sub))
	}
	for _, set := range c.Undecided {
		d.Undecided = append(d.Undecided, names(pick(ms, set)))
	}
	if len(certs) == 0 {
		d.Reason = "impossible, but no minimal set was decided within the limit"
		return toJSON(d)
	}
	body, err := json.Marshal(certs)
	if err != nil {
		return errJSON(err)
	}
	d.Status, d.Certificate = "impossible", string(body)+"\n"
	return toJSON(d)
}

type fixOpts struct {
	As      string   `json:"as"`
	Readers []string `json:"readers"`
}

// fixFile plans the rewrite (split: the fewest files) like `rashomon fix
// --as AS [--split]`. It writes nothing; the page offers the bytes as downloads.
func fixFile(src []byte, optsJSON string, splitFiles bool) string {
	var o fixOpts
	if err := json.Unmarshal([]byte(optsJSON), &o); err != nil {
		return errJSON(err)
	}
	asM, ok := reader.Get(o.As)
	if !ok {
		return errJSON(fmt.Errorf("no model named %q", o.As))
	}
	ms, err := selectReaders(o.Readers)
	if err != nil {
		return errJSON(err)
	}
	// A key name that may be bytes of a secret (report.Row.InValue) is masked
	// in the problem and reason texts; the page masks it in its key lists.
	hidden := mask.Names(src)
	mask := &report.Options{}
	keyName := func(k string) string { return mask.KeyLabel(k, hidden[k]) }
	res, err := fix.Fix(src, fix.Options{Truth: asM, Readers: ms, Split: splitFiles, Limits: prove.Limits{MaxStates: fixMaxStates}, KeyName: keyName})
	if err != nil {
		return errJSON(err)
	}
	type key struct {
		Key       string     `json:"key"`
		KeyLen    int        `json:"key_len"`
		InValue   bool       `json:"key_in_value,omitempty"`
		Status    string     `json:"status"`
		Reason    string     `json:"reason,omitempty"`
		Conflicts [][]string `json:"conflicts,omitempty"`
	}
	type file struct {
		Suffix   string   `json:"suffix"`
		Readers  []string `json:"readers"`
		B64      string   `json:"b64"`
		Lines    []string `json:"lines"` // escaped, split at LF
		Keys     []key    `json:"keys"`
		Problems []string `json:"problems"`
	}
	doc := struct {
		Files   []file   `json:"files"`
		Minimal bool     `json:"minimal"`
		Why     []string `json:"why"` // split: why no layout with fewer files works
	}{Minimal: res.Layout.Minimal || !splitFiles}
	for _, f := range res.Files {
		ff := file{Suffix: f.Suffix, Readers: names(f.Readers), B64: b64(string(f.Bytes)), Problems: f.Problems}
		if ff.Problems == nil {
			ff.Problems = []string{}
		}
		for _, l := range strings.SplitAfter(string(f.Bytes), "\n") {
			if l != "" {
				ff.Lines = append(ff.Lines, report.Escape(strings.TrimSuffix(l, "\n")))
			}
		}
		for _, k := range f.Keys {
			ff.Keys = append(ff.Keys, key{Key: report.Escape(k.Key), KeyLen: len(k.Key), InValue: hidden[k.Key], Status: k.Status.String(), Reason: k.Reason, Conflicts: k.Conflicts})
		}
		doc.Files = append(doc.Files, ff)
	}
	if splitFiles && res.Layout.Minimal && len(res.Layout.Groups) > 1 {
		set := func(idx []int) string { return strings.Join(names(pick(res.Facts.Readers, idx)), " ") }
		for _, bl := range res.Layout.Blocks {
			if bl.Set != nil {
				doc.Why = append(doc.Why, fmt.Sprintf("%s: {%s} have no common spelling (certificate checked)", keyName(bl.Key), set(bl.Set)))
			} else {
				doc.Why = append(doc.Why, fmt.Sprintf("%s: {%s} can never hold the value (certificate checked), {%s} can", keyName(bl.Key), set(bl.Cannot), set(bl.Can)))
			}
		}
	}
	return toJSON(doc)
}

// explainKey is exactly `rashomon explain PATH --key K --json --show-values`
// over every model (package explain, shared with the CLI). arg is
// {"key_b64", "path"}; the page decides whether a value is shown.
func explainKey(src []byte, arg string) string {
	var o struct {
		KeyB64 string `json:"key_b64"`
		Path   string `json:"path"`
	}
	if err := json.Unmarshal([]byte(arg), &o); err != nil {
		return errJSON(err)
	}
	k, err := base64.StdEncoding.DecodeString(o.KeyB64)
	if err != nil || len(k) == 0 {
		return errJSON(fmt.Errorf("bad key_b64 %q", o.KeyB64))
	}
	key := string(k)
	var ex []explain.Explained
	for _, m := range reader.All() {
		ex = append(ex, explain.Key(m, src, key))
	}
	verdict, _ := explain.Verdict(ex)
	var b bytes.Buffer
	if err := explain.WriteJSON(&b, o.Path, key, verdict, ex, true, report.NewFPKey()); err != nil {
		return errJSON(err)
	}
	return b.String()
}
