// Package corpus holds the test inputs (families A, A2, B, C, D, E), the
// canonical record of what every reader did with each input, and the chunk
// digests that let `go test` check millions of real readings offline.
package corpus

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/Nikhils-G/rashomon/reader"
)

// ChunkSize is the number of cases per digest chunk.
const ChunkSize = 4000

// Record is what each reader did with one case. Out is keyed by reader name.
type Record struct {
	Case string
	Out  map[string]reader.Outcome
}

// CaseID is the stable name of case i of a family, for example "A/0000123".
func CaseID(family string, i int) string { return fmt.Sprintf("%s/%07d", family, i) }

// ParseCaseID splits a case ID into family and index.
func ParseCaseID(id string) (string, int, error) {
	f, n, ok := strings.Cut(id, "/")
	if !ok || f == "" {
		return "", 0, fmt.Errorf("bad case id %q", id)
	}
	i, err := strconv.Atoi(n)
	if err != nil || i < 0 || len(n) != 7 {
		return "", 0, fmt.Errorf("bad case id %q", id)
	}
	return f, i, nil
}

var b64 = base64.StdEncoding

// Canonical encodes a record as one JSON line (no trailing newline). The bytes
// are deterministic: readers in reader.Names order, vars sorted by key bytes,
// keys and values base64-encoded (they may hold any bytes).
//
//	{"case":"A/0000123","r":{"bash":{"ok":1,"x":0,"v":[["Sw==","v","YWJj"]]}}}
func (r Record) Canonical() []byte {
	var b bytes.Buffer
	b.WriteString(`{"case":`)
	writeJSONString(&b, r.Case)
	b.WriteString(`,"r":{`)
	first := true
	for _, name := range reader.Names {
		o, ok := r.Out[name]
		if !ok {
			continue
		}
		if !first {
			b.WriteByte(',')
		}
		first = false
		writeJSONString(&b, name)
		b.WriteString(`:{"ok":`)
		b.WriteString(boolDigit(o.OK))
		b.WriteString(`,"x":`)
		b.WriteString(boolDigit(o.Exec))
		b.WriteString(`,"v":[`)
		vars := append([]reader.Var(nil), o.Vars...)
		reader.SortVars(vars)
		for i, v := range vars {
			if i > 0 {
				b.WriteByte(',')
			}
			b.WriteString(`["`)
			b.WriteString(b64.EncodeToString([]byte(v.Key)))
			b.WriteString(`","`)
			b.WriteByte(v.Kind.Letter())
			b.WriteString(`","`)
			b.WriteString(b64.EncodeToString([]byte(v.Val)))
			b.WriteString(`"]`)
		}
		b.WriteString(`]}`)
	}
	b.WriteString(`}}`)
	return b.Bytes()
}

// appendReaderLine appends exactly ReaderLine(name) of the record
// {Case: id, Out: {name: o}} (or of {Case: id} when has is false), without
// the map, the buffer and the copies Canonical makes: the replay of length 5
// writes 22 million such lines. TestAppendReaderLine pins it to Canonical.
func appendReaderLine(b []byte, id, name string, o reader.Outcome, has bool) []byte {
	b = append(b, `{"case":`...)
	b = appendJSONString(b, id)
	b = append(b, `,"r":{`...)
	if has {
		b = appendJSONString(b, name)
		b = append(b, `:{"ok":`...)
		b = append(b, boolDigit(o.OK)...)
		b = append(b, `,"x":`...)
		b = append(b, boolDigit(o.Exec)...)
		b = append(b, `,"v":[`...)
		vars := o.Vars
		if !slices.IsSortedFunc(vars, func(a, b reader.Var) int { return strings.Compare(a.Key, b.Key) }) {
			vars = append([]reader.Var(nil), vars...)
			reader.SortVars(vars)
		}
		for i, v := range vars {
			if i > 0 {
				b = append(b, ',')
			}
			b = append(b, `["`...)
			b = b64.AppendEncode(b, []byte(v.Key))
			b = append(b, `","`...)
			b = append(b, v.Kind.Letter())
			b = append(b, `","`...)
			b = b64.AppendEncode(b, []byte(v.Val))
			b = append(b, `"]`...)
		}
		b = append(b, `]}`...)
	}
	return append(b, `}}`...)
}

// appendJSONString appends s as writeJSONString writes it: quoted as is when
// every byte is printable ASCII that json.Marshal leaves alone, else through
// json.Marshal.
func appendJSONString(b []byte, s string) []byte {
	for i := 0; i < len(s); i++ {
		if c := s[i]; c < 0x20 || c > 0x7e || c == '"' || c == '\\' || c == '<' || c == '>' || c == '&' {
			enc, _ := json.Marshal(s)
			return append(b, enc...)
		}
	}
	b = append(b, '"')
	b = append(b, s...)
	return append(b, '"')
}

func boolDigit(v bool) string {
	if v {
		return "1"
	}
	return "0"
}

func writeJSONString(b *bytes.Buffer, s string) {
	enc, _ := json.Marshal(s) // case IDs and reader names are ASCII
	b.Write(enc)
}

type wireOutcome struct {
	OK *int        `json:"ok"`
	X  *int        `json:"x"`
	V  [][3]string `json:"v"`
}

type wireRecord struct {
	Case string                 `json:"case"`
	R    map[string]wireOutcome `json:"r"`
}

// ParseRecord decodes one canonical line. It is strict: unknown readers, bad
// base64, unknown kinds and missing fields are errors.
func ParseRecord(line []byte) (Record, error) {
	var w wireRecord
	dec := json.NewDecoder(bytes.NewReader(line))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&w); err != nil {
		return Record{}, fmt.Errorf("record: %w", err)
	}
	if _, _, err := ParseCaseID(w.Case); err != nil {
		return Record{}, err
	}
	rec := Record{Case: w.Case, Out: map[string]reader.Outcome{}}
	for name, wo := range w.R {
		if !knownReader(name) {
			return Record{}, fmt.Errorf("record %s: unknown reader %q", w.Case, name)
		}
		if wo.OK == nil || wo.X == nil {
			return Record{}, fmt.Errorf("record %s/%s: missing ok or x", w.Case, name)
		}
		o := reader.Outcome{OK: *wo.OK == 1, Exec: *wo.X == 1}
		for _, v := range wo.V {
			k, err := b64.DecodeString(v[0])
			if err != nil {
				return Record{}, fmt.Errorf("record %s/%s: key: %w", w.Case, name, err)
			}
			val, err := b64.DecodeString(v[2])
			if err != nil {
				return Record{}, fmt.Errorf("record %s/%s: value: %w", w.Case, name, err)
			}
			if len(v[1]) != 1 {
				return Record{}, fmt.Errorf("record %s/%s: bad kind %q", w.Case, name, v[1])
			}
			kind, ok := reader.KindFromLetter(v[1][0])
			if !ok {
				return Record{}, fmt.Errorf("record %s/%s: bad kind %q", w.Case, name, v[1])
			}
			o.Vars = append(o.Vars, reader.Var{Key: string(k), Kind: kind, Val: string(val)})
		}
		reader.SortVars(o.Vars)
		rec.Out[name] = o
	}
	return rec, nil
}

func knownReader(name string) bool {
	for _, n := range reader.Names {
		if n == name {
			return true
		}
	}
	return false
}

// Digest is the SHA-256 of one reader's readings over one chunk of one family
// (docs/PROTOCOL.md "Chunk digest"): the lines ReaderLine(Reader) of the cases
// [Chunk*ChunkSize, Chunk*ChunkSize+Cases), in case-index order, each followed
// by "\n" (DigestLines). One digest per (family, chunk, reader), so a model
// that abstains on one case leaves only its own reader's chunk undecided.
type Digest struct {
	Family string `json:"family"`
	Chunk  int    `json:"chunk"` // case index / ChunkSize
	Reader string `json:"reader"`
	Cases  int    `json:"cases"`
	SHA256 string `json:"sha256"`
}

// ReaderLine is the canonical line of the record cut down to one reader:
// Record{Case, Out: {name: Out[name]}}.Canonical(), for example
// {"case":"A/0000123","r":{"bash":{"ok":1,"x":0,"v":[["Sw==","v","YQ=="]]}}}.
// A reader without a reading in the record (quarantined) gives
// {"case":"A/0000123","r":{}}.
func (r Record) ReaderLine(name string) []byte {
	one := Record{Case: r.Case, Out: map[string]reader.Outcome{}}
	if o, ok := r.Out[name]; ok {
		one.Out[name] = o
	}
	return one.Canonical()
}

// DigestLines hashes canonical lines, each followed by "\n", in the order given.
// Callers pass one reader's lines of one chunk in case-index order.
func DigestLines(lines [][]byte) string {
	h := sha256.New()
	for _, l := range lines {
		h.Write(l)
		h.Write([]byte{'\n'})
	}
	return hex.EncodeToString(h.Sum(nil))
}

// ChunkDigests returns one Digest per reader in readers for recs, the records
// of one chunk of family in case-index order.
func ChunkDigests(family string, chunk int, readers []string, recs []Record) []Digest {
	var ds []Digest
	for _, name := range readers {
		lines := make([][]byte, len(recs))
		for i, r := range recs {
			lines[i] = r.ReaderLine(name)
		}
		ds = append(ds, Digest{Family: family, Chunk: chunk, Reader: name, Cases: len(recs), SHA256: DigestLines(lines)})
	}
	return ds
}
