// Package mask decides which key names the outputs hide like values, for the
// CLI (check, fix, split) and the page alike. A name is hidden when it may be
// bytes of a secret:
//   - report marks one that occurs inside another key's value (report.Row.InValue);
//   - a name no reader gives a value, such as a line without "=": the body of
//     an unquoted multi-line key, which every reader cuts at the first line;
//   - any name on a line between "-----BEGIN " and "-----END ": a PEM body
//     line that ends in "=" padding, which readers do give a value.
//
// Deciding over every reader keeps --readers from unmasking a name.
package mask

import (
	"bytes"
	"strings"

	"github.com/Nikhils-G/rashomon/reader"
	"github.com/Nikhils-G/rashomon/report"
)

// Names returns the key names of src to hide.
func Names(src []byte) map[string]bool {
	rep := report.Build(src, reader.All())
	hidden := rep.InValueKeys()
	for _, k := range rep.Keys {
		if !someValue(k) {
			hidden[k.Key] = true
		}
	}
	pem := false
	for _, line := range bytes.Split(src, []byte("\n")) {
		switch {
		case bytes.Contains(line, []byte("-----BEGIN ")):
			pem = true
		case bytes.Contains(line, []byte("-----END ")):
			pem = false
		case pem:
			name, _, _ := bytes.Cut(line, []byte("="))
			hidden[string(name)] = true
			hidden[strings.TrimSpace(string(name))] = true // readers trim blanks around a key
		}
	}
	return hidden
}

func someValue(k report.Row) bool {
	for _, g := range k.Groups {
		if g.Status == report.Value {
			return true
		}
	}
	return false
}
