// JSON output of a Report. Field order and names are fixed by the structs
// below, so the document is stable; fp changes every run by design. Keys come
// escaped (for reading) and in base64 (exact bytes). Values appear only with
// ShowValues. Mirrors no upstream code.
package report

import (
	"encoding/base64"
	"encoding/json"
	"io"
)

type jsonDoc struct {
	Path    string      `json:"path"` // escaped
	Readers []string    `json:"readers"`
	Values  string      `json:"values"` // "hidden" or "shown"
	Agree   bool        `json:"agree"`
	File    jsonRow     `json:"file"`
	Keys    []jsonKey   `json:"keys"`
	Summary jsonSummary `json:"summary"`
}

type jsonRow struct {
	Verdict  string        `json:"verdict"`
	Readings []jsonReading `json:"readings"`
}

type jsonKey struct {
	Key    *string `json:"key,omitempty"` // escaped; left out for a masked InValue name
	KeyB64 *string `json:"key_b64,omitempty"`
	// InValue rows: the name may be bytes of a secret (report.Row.InValue);
	// with values hidden only its length and fingerprint are written.
	InValue bool   `json:"key_in_value,omitempty"`
	KeyLen  *int   `json:"key_len,omitempty"`
	KeyFP   string `json:"key_fp,omitempty"`
	jsonRow
}

type jsonReading struct {
	Status   string   `json:"status"`
	Len      *int     `json:"len,omitempty"`
	FP       string   `json:"fp,omitempty"`
	Value    *string  `json:"value,omitempty"`     // escaped
	ValueB64 *string  `json:"value_b64,omitempty"` // exact bytes
	Readers  []string `json:"readers"`
}

type jsonSummary struct {
	Keys    int `json:"keys"`
	Match   int `json:"match"`
	Differ  int `json:"differ"`
	Unknown int `json:"unknown"`
}

// WriteJSON writes the report as one indented JSON document.
func WriteJSON(w io.Writer, r Report, o Options) error {
	doc := jsonDoc{Path: Escape(r.Path), Readers: r.Readers, Values: "hidden", Agree: r.Agree(),
		File: toJSONRow(r.File, &o), Keys: make([]jsonKey, 0, len(r.Keys))}
	if doc.Readers == nil {
		doc.Readers = []string{}
	}
	if o.ShowValues {
		doc.Values = "shown"
	}
	for _, k := range r.Keys {
		jk := jsonKey{InValue: k.InValue, jsonRow: toJSONRow(k, &o)}
		if k.InValue && !o.ShowValues {
			n := len(k.Key)
			jk.KeyLen, jk.KeyFP = &n, o.fp(k.Key)
		} else {
			e, b := Escape(k.Key), base64.StdEncoding.EncodeToString([]byte(k.Key))
			jk.Key, jk.KeyB64 = &e, &b
		}
		doc.Keys = append(doc.Keys, jk)
		switch k.Verdict {
		case Match:
			doc.Summary.Match++
		case Differ:
			doc.Summary.Differ++
		default:
			doc.Summary.Unknown++
		}
	}
	doc.Summary.Keys = len(r.Keys)
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(doc)
}

func toJSONRow(row Row, o *Options) jsonRow {
	jr := jsonRow{Verdict: row.Verdict.String(), Readings: make([]jsonReading, 0, len(row.Groups))}
	for _, g := range row.Groups {
		rd := jsonReading{Status: g.Status.Code(), Readers: g.Readers}
		if g.Status == Value {
			n := len(g.Val)
			rd.Len = &n
			if o.ShowValues {
				esc, b64 := Escape(g.Val), base64.StdEncoding.EncodeToString([]byte(g.Val))
				rd.Value, rd.ValueB64 = &esc, &b64
			} else {
				rd.FP = o.fp(g.Val)
			}
		}
		jr.Readings = append(jr.Readings, rd)
	}
	return jr
}
