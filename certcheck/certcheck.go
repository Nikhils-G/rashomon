// Package certcheck checks an IMPOSSIBLE certificate of the prover without
// trusting the search: it does not import package prove, and it re-expands
// every state through the reader models itself. It is independent of the
// search, not of the models: it applies the same models and Canon.
//
// A certificate lists states as a tree: node 0 is the tuple of reader states
// after "KEY=", node i > 0 is node Parent[i] stepped by Byte[i]. Check accepts
// when the set of node tuples contains the start, is closed under all 256 next
// bytes (each successor is listed or dead), and holds no tuple that accepts
// and no Unknown. Then no spelling s makes every reader read
// "KEY=" + s + "\n" + the sentinel line as exactly KEY=value and the sentinel
// (corpus.Sentinel, Z=end; for the key Z itself, Z0=end), within
// the fragment the prover's package comment states: a tuple dies as soon as a
// reader emits a wrong value byte, commits the key wrongly, commits another
// key, or emits Exec, Stop, Reject or EnvRefuse. An Unknown commit or an
// OpUnknown (the model lost track of the file) makes Check fail: a certificate
// never proves anything through an Unknown. The closure argument also relies
// on each model's Canon (reader.Bounded) and CanonKeys (reader.KeyBounded).
//
// A model may forget a length counter in Canon only for a limit it declares
// (reader.LineLimited: systemd's 131,071-byte assignment and 64 MiB file,
// past which the real reading depends on the process). So a certificate
// covers only spellings whose lines and file stay within those limits, and
// Check rejects one whose key and value cannot fit them (the assignment
// key=value over MaxLine, or the smallest witness file over MaxFile): there
// every spelling is Unknown for that model.
//
// Mirrors no upstream code.
package certcheck

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"

	"github.com/Nikhils-G/rashomon/corpus"
	"github.com/Nikhils-G/rashomon/reader"
)

// Version is the certificate format. Version 2 binds the value with a salted
// HMAC; version 1 stored its length and bare SHA-256.
const Version = 2

// Reader names one model and the SHA-256 of its source (see Digest).
type Reader struct {
	Name   string `json:"name"`
	Digest string `json:"digest"`
}

// Cert is a certificate. Key, Salt and Byte are base64 in JSON. The value is
// never stored: ValueMAC binds it, so a certificate is checked only against the
// value it was made for. A guessable value can still be guessed offline, one
// salted HMAC per guess; equal values in two certificates do not match.
type Cert struct {
	Version  int      `json:"version"`
	Key      []byte   `json:"key"`
	Salt     []byte   `json:"salt"`
	ValueMAC string   `json:"value_hmac_sha256"` // hex, ValueMAC(Salt, value)
	Readers  []Reader `json:"readers"`
	Parent   []int32  `json:"parent"`
	Byte     []byte   `json:"byte"`
}

// ValueMAC is hex(HMAC-SHA256(salt, value)).
func ValueMAC(salt, value []byte) string {
	h := hmac.New(sha256.New, salt)
	h.Write(value)
	return hex.EncodeToString(h.Sum(nil))
}

// Digest returns the source digest of the model named name, as compiled into
// this checker (digests.go, kept current by TestDigestsCurrent).
func Digest(name string) (string, bool) { d, ok := digests[name]; return d, ok }

// maxLanes matches the prover's tuple width.
const maxLanes = 8

// Check verifies c for the value (which the caller reads from the user's
// file). nil means the certificate proves IMPOSSIBLE.
func Check(c Cert, value []byte) error {
	switch {
	case c.Version != Version:
		return fmt.Errorf("format version %d, want %d", c.Version, Version)
	case len(c.Salt) < 16:
		return errors.New("the salt is missing or shorter than 16 bytes")
	case !hmac.Equal([]byte(c.ValueMAC), []byte(ValueMAC(c.Salt, value))):
		return errors.New("the value does not match the certificate's HMAC")
	case len(c.Readers) == 0 || len(c.Readers) > maxLanes:
		return fmt.Errorf("%d readers, want 1 to %d", len(c.Readers), maxLanes)
	case len(c.Parent) != len(c.Byte):
		return errors.New("parent and byte lists differ in length")
	}
	key := string(c.Key)
	lanes := make([]*lane, len(c.Readers))
	for i, r := range c.Readers {
		m, ok := reader.Get(r.Name)
		if !ok {
			return fmt.Errorf("no model for reader %q in this build", r.Name)
		}
		if d, ok := digests[r.Name]; !ok || d != r.Digest {
			return fmt.Errorf("reader %s: model digest %q, this build has %q", r.Name, r.Digest, d)
		}
		if err := fits(m, key, value); err != nil {
			return err
		}
		lanes[i] = newLane(m, key, string(value))
	}

	// A prefix that kills a reader proves the claim by itself.
	start, v := startTuple(lanes, key)
	switch v {
	case dead:
		return nil
	case unknownV:
		return errors.New("a model answers unknown on the prefix")
	}
	if len(c.Parent) == 0 || c.Parent[0] != -1 {
		return errors.New("node 0 must be the start, with parent -1")
	}

	// Rebuild every node from its parent; each must be a live tuple.
	nodes := make([]tuple, len(c.Parent))
	index := make(map[tuple]int, len(nodes))
	nodes[0] = start
	for i := range nodes {
		if i > 0 {
			p := int(c.Parent[i])
			if p < 0 || p >= i {
				return fmt.Errorf("node %d: parent %d is not an earlier node", i, p)
			}
			t, v := next(lanes, nodes[p], c.Byte[i])
			if v != alive {
				return fmt.Errorf("node %d is %s", i, v)
			}
			nodes[i] = t
		}
		index[nodes[i]] = i
	}
	for i, t := range nodes {
		if v := acceptsAny(lanes, t); v != dead {
			return fmt.Errorf("node %d (spelled %q) %s", i, spelling(c, i), map[verdict]string{alive: "accepts", unknownV: "may accept: a model answers unknown"}[v])
		}
	}
	for i, t := range nodes {
		for b := 0; b < 256; b++ {
			u, v := next(lanes, t, byte(b))
			if v == dead {
				continue
			}
			if v == unknownV {
				return fmt.Errorf("node %d, byte 0x%02x: a model answers unknown", i, b)
			}
			if _, ok := index[u]; !ok {
				return fmt.Errorf("node %d, byte 0x%02x: the successor is live and not listed", i, b)
			}
		}
	}
	return nil
}

// fits rejects a key and value that cannot fit a limit m declares
// (reader.LineLimited). A clean reading reads the assignment key=value exactly;
// the witness file holds key "=", a spelling of at least len(value) bytes less
// 2 per U+FFFD (UTF-8 repair turns one byte into those three), and the tail
// "\n" + the sentinel line.
func fits(m reader.Machine, key string, value []byte) error {
	ll, ok := m.(reader.LineLimited)
	if !ok {
		return nil
	}
	if n := len(key) + 1 + len(value); n > ll.MaxLine() {
		return fmt.Errorf("reader %s: the assignment is %d bytes, over its line limit of %d, past which its reading depends on the process", m.Name(), n, ll.MaxLine())
	}
	spell := max(len(value)-2*strings.Count(string(value), "\uFFFD"), 0)
	if n := len(key) + 1 + spell + len("\n"+sentinelKey(key)+"="+sentVal+"\n"); n > ll.MaxFile() {
		return fmt.Errorf("reader %s: every witness file is at least %d bytes, over its file limit of %d, past which its reading depends on the process", m.Name(), n, ll.MaxFile())
	}
	return nil
}

// startTuple feeds key + "=" to every reader.
func startTuple(lanes []*lane, key string) (tuple, verdict) {
	var start tuple
	worst := alive
	for i, l := range lanes {
		s, v := slot{st: l.m.Start()}, alive
		for _, b := range []byte(key + "=") {
			if s, v = l.step(s, b, false); v != alive {
				break
			}
		}
		if v == dead {
			return start, dead
		}
		if v == unknownV {
			worst = unknownV
		}
		start[i] = s
	}
	return start, worst
}

func spelling(c Cert, i int) []byte {
	var out []byte
	for ; i > 0; i = int(c.Parent[i]) {
		out = append([]byte{c.Byte[i]}, out...)
	}
	return out
}

var sentKey, sentVal, _ = strings.Cut(strings.TrimSuffix(corpus.Sentinel, "\n"), "=")

// sentinelKey is the sentinel's key in the witness file of key: sentKey, or
// sentKey + "0" when key is sentKey. Re-derived here, not taken from the prover.
func sentinelKey(key string) string {
	if key == sentKey {
		return sentKey + "0"
	}
	return sentKey
}

type verdict uint8

const (
	alive verdict = iota
	dead
	unknownV
)

func (v verdict) String() string { return [...]string{"live", "dead", "unknown"}[v] }

// Where a reader is: no assignment open, assigning the key, assigning another
// key, or (in the tail) assigning the sentinel.
const (
	atNone uint8 = iota
	atKey
	atOther
	atSent
)

type slot struct {
	st       reader.State
	at       uint8
	n        int  // target bytes matched
	keyOK    bool // the key was committed as exactly the value
	sentinel bool // the sentinel was committed as exactly sentVal
}

type tuple [maxLanes]slot

type lane struct {
	m        reader.Machine
	canon    reader.Bounded
	keyed    reader.KeyBounded // used in place of canon when set
	keys     []string          // for CanonKeys: the key and the sentinel's key, in that order
	key, val string
	sent     string // the sentinel's key, sentinelKey(key)
	evs      []reader.Event
}

func newLane(m reader.Machine, key, val string) *lane {
	l := &lane{m: m, key: key, val: val, sent: sentinelKey(key)}
	l.canon, _ = m.(reader.Bounded)
	l.keyed, _ = m.(reader.KeyBounded)
	l.keys = []string{key, l.sent}
	return l
}

// step feeds byte b to one reader and applies the events. Outside the tail a
// live state is canonicalised with the room the prover documents: the value
// bytes still to come (all of them outside the key), at least len(sentVal).
// A reader.KeyBounded model gets CanonKeys instead, with the keys the search
// tells apart: the key and the sentinel's key, in that order.
func (l *lane) step(s slot, b byte, tail bool) (slot, verdict) {
	s.st, l.evs = l.m.Step(s.st, b, l.evs[:0])
	s, v := l.apply(s, l.evs, tail)
	if v == alive && !tail && (l.canon != nil || l.keyed != nil) {
		room := len(l.val)
		if s.at == atKey {
			room -= s.n
		}
		room = max(room, len(sentVal))
		if l.keyed != nil {
			s.st = l.keyed.CanonKeys(s.st, room, l.keys)
		} else {
			s.st = l.canon.Canon(s.st, room)
		}
	}
	return s, v
}

func (l *lane) apply(s slot, evs []reader.Event, tail bool) (slot, verdict) {
	for _, e := range evs {
		target := l.val
		if s.at == atSent {
			target = sentVal
		}
		switch e.Op {
		case reader.OpBegin:
			s.n = 0
			switch {
			case e.Key == l.key:
				s.at = atKey
			case tail && e.Key == l.sent:
				s.at = atSent
			default:
				s.at = atOther
			}
		case reader.OpByte:
			if s.at != atKey && s.at != atSent {
				continue
			}
			if s.n >= len(target) || target[s.n] != e.B {
				return s, dead
			}
			s.n++
		case reader.OpBytes: // exactly a run of OpByte
			if s.at != atKey && s.at != atSent {
				continue
			}
			if len(e.Key) > len(target)-s.n || target[s.n:s.n+len(e.Key)] != e.Key {
				return s, dead
			}
			s.n += len(e.Key)
		case reader.OpCommit:
			if s.at == atNone {
				continue // reader.Run ignores a commit with nothing open
			}
			if e.Kind == reader.Unknown {
				return s, unknownV
			}
			if s.at == atOther || e.Kind != reader.Value || s.n != len(target) {
				return s, dead
			}
			if s.at == atKey {
				s.keyOK = true
			} else {
				s.sentinel = true
			}
			s.at, s.n = atNone, 0
		case reader.OpDrop:
			s.at, s.n = atNone, 0
		case reader.OpExec, reader.OpStop, reader.OpReject, reader.OpEnvRefuse:
			return s, dead
		case reader.OpUnknown:
			return s, unknownV
		}
	}
	return s, alive
}

// next steps every reader; dead wins over unknown, which wins over live.
func next(lanes []*lane, t tuple, b byte) (tuple, verdict) {
	out, worst := tuple{}, alive
	for i, l := range lanes {
		s, v := l.step(t[i], b, false)
		if v == dead {
			return out, dead
		}
		if v == unknownV {
			worst = unknownV
		}
		out[i] = s
	}
	return out, worst
}

// acceptsAny feeds "\n" + the sentinel line and End to every reader: dead if
// some reader rejects the ending, unknown if some cannot tell, live if all accept.
func acceptsAny(lanes []*lane, t tuple) verdict {
	worst := alive
	for i, l := range lanes {
		s, v := t[i], alive
		for _, b := range []byte("\n" + l.sent + "=" + sentVal + "\n") {
			if s, v = l.step(s, b, true); v != alive {
				break
			}
		}
		if v == alive {
			s, v = l.apply(s, l.m.End(s.st, l.evs[:0]), true)
		}
		if v == alive && !(s.keyOK && s.sentinel) {
			v = dead
		}
		if v == dead {
			return dead
		}
		if v == unknownV {
			worst = unknownV
		}
	}
	return worst
}
