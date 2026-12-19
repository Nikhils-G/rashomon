// appendBytes and joiner, which batch value bytes into OpBytes events. This
// file is copied on purpose into models/nodeenv and models/npmdotenv: certcheck's
// digest of a model covers only that model's own directory, so a shared package
// would be outside it. TestCopiesAgree in models/all fails if the copies drift apart.
package npmdotenv

import "github.com/Nikhils-G/rashomon/reader"

// appendBytes emits s as value bytes: one OpBytes for a run, OpByte for one byte.
func appendBytes(out []reader.Event, s string, rule reader.RuleID) []reader.Event {
	switch len(s) {
	case 0:
		return out
	case 1:
		return append(out, reader.Event{Op: reader.OpByte, B: s[0], Rule: rule})
	}
	return append(out, reader.Event{Op: reader.OpBytes, Key: s, Rule: rule})
}

// joiner joins the value bytes of one burst (a held value released at once, or
// text read again in one call) into one OpBytes per run with the same rule, so
// a 2 MB value is one event, not two million. Each step's events go into ev,
// then add moves them to out.
type joiner struct {
	out, ev []reader.Event
	b       []byte
	rule    reader.RuleID
}

func (j *joiner) add() {
	for _, e := range j.ev {
		switch {
		case e.Op != reader.OpByte && e.Op != reader.OpBytes:
			j.out = append(j.flush(), e)
			continue
		case len(j.b) > 0 && e.Rule != j.rule:
			j.flush()
		}
		j.rule = e.Rule
		if e.Op == reader.OpByte {
			j.b = append(j.b, e.B)
		} else {
			j.b = append(j.b, e.Key...)
		}
	}
}

func (j *joiner) flush() []reader.Event {
	j.out, j.b = appendBytes(j.out, string(j.b), j.rule), j.b[:0]
	return j.out
}
