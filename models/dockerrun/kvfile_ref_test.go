// A test-only reference: parseKeyValueFile copied verbatim from docker/cli
// v29.1.3 pkg/kvfile/kvfile.go#L79-L130 (Apache-2.0, Copyright Docker, Inc.),
// plus the oracle harness around it (oracle/goreal readDockerRun, the env1
// names of oracle/run/wire, the env0/env1 merge of docs/PROTOCOL.md). kvfile
// imports only the standard library, so the model is checked against the real
// parsing code inside the zero-dependency root module.
package dockerrun

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/Nikhils-G/rashomon/reader"
)

// SPDX-SnippetBegin
// SPDX-License-Identifier: Apache-2.0
// SPDX-SnippetCopyrightText: Docker, Inc.
// whiteSpaces and parseKeyValueFile: docker/cli v29.1.3 pkg/kvfile/kvfile.go,
// unmodified. See THIRD_PARTY_NOTICES.

const whiteSpaces = " \t"

func parseKeyValueFile(r io.Reader, lookupFn func(string) (string, bool)) ([]string, error) {
	lines := []string{}
	scanner := bufio.NewScanner(r)
	utf8bom := []byte{0xEF, 0xBB, 0xBF}
	for currentLine := 1; scanner.Scan(); currentLine++ {
		scannedBytes := scanner.Bytes()
		if !utf8.Valid(scannedBytes) {
			return []string{}, fmt.Errorf("invalid utf8 bytes at line %d: %v", currentLine, scannedBytes)
		}
		// We trim UTF8 BOM
		if currentLine == 1 {
			scannedBytes = bytes.TrimPrefix(scannedBytes, utf8bom)
		}
		// trim the line from all leading whitespace first. trailing whitespace
		// is part of the value, and is kept unmodified.
		line := strings.TrimLeftFunc(string(scannedBytes), unicode.IsSpace)

		if len(line) == 0 || line[0] == '#' {
			// skip empty lines and comments (lines starting with '#')
			continue
		}

		key, _, hasValue := strings.Cut(line, "=")
		if len(key) == 0 {
			return []string{}, fmt.Errorf("no variable name on line '%s'", line)
		}

		// leading whitespace was already removed from the line, but
		// variables are not allowed to contain whitespace or have
		// trailing whitespace.
		if strings.ContainsAny(key, whiteSpaces) {
			return []string{}, fmt.Errorf("variable '%s' contains whitespaces", key)
		}

		if hasValue {
			// key/value pair is valid and has a value; add the line as-is.
			lines = append(lines, line)
			continue
		}

		if lookupFn != nil {
			// No value given; try to look up the value. The value may be
			// empty but if no value is found, the key is omitted.
			if value, found := lookupFn(line); found {
				lines = append(lines, key+"="+value)
			}
		}
	}
	return lines, scanner.Err()
}

// SPDX-SnippetEnd

var identWord = regexp.MustCompile(`[A-Za-z_][A-Za-z0-9_]*`)

// env1Base holds the names every case's env1 sets (oracle/run/wire baseNames).
var env1Base = func() map[string]bool {
	m := map[string]bool{}
	words := []string{""}
	for l := 1; l <= 5; l++ {
		var next []string
		for _, w := range words {
			for _, c := range "anr" {
				next = append(next, w+string(c))
			}
		}
		for _, w := range next {
			m[w] = true
		}
		words = next
	}
	for _, w := range []string{"K", "Z", "x", "K1", "K2", "A", "B", "HOME"} {
		m[w] = true
	}
	return m
}()

// env1For is the env1 lookup of a case file, as oracle/run/wire.Env1 builds it:
// the base names plus every identifier-like word of the file, each set to v1_<name>.
func env1For(file []byte) func(string) (string, bool) {
	words := map[string]bool{}
	for _, w := range identWord.FindAll(file, -1) {
		words[string(w)] = true
	}
	return func(k string) (string, bool) { return "v1_" + k, env1Base[k] || words[k] }
}

// realRead is one harness run: last duplicate wins and a kept NUL refuses, like readDockerRun.
func realRead(file []byte, lookup func(string) (string, bool)) (map[string]string, bool) {
	lines, err := parseKeyValueFile(bytes.NewReader(file), lookup)
	if err != nil {
		return nil, false
	}
	out := map[string]string{}
	for _, l := range lines {
		k, v, _ := strings.Cut(l, "=")
		out[k] = v
	}
	for k, v := range out { // runc refuses a kept entry holding a NUL (readDockerRun)
		if strings.IndexByte(k, 0) >= 0 || strings.IndexByte(v, 0) >= 0 {
			return nil, false
		}
	}
	return out, true
}

// realOutcome merges the env0 and env1 readings into one record, as the driver does.
func realOutcome(file []byte) reader.Outcome {
	r0, ok0 := realRead(file, func(string) (string, bool) { return "", false })
	r1, ok1 := realRead(file, env1For(file))
	if !ok0 && !ok1 {
		return reader.Outcome{}
	}
	if ok0 != ok1 { // refused in one environment only: every key is Env
		o := reader.Outcome{OK: true}
		for k := range r0 {
			o.Vars = append(o.Vars, reader.Var{Key: k, Kind: reader.Env})
		}
		for k := range r1 {
			o.Vars = append(o.Vars, reader.Var{Key: k, Kind: reader.Env})
		}
		reader.SortVars(o.Vars)
		return o
	}
	o := reader.Outcome{OK: true}
	for k, v := range r0 {
		if w, ok := r1[k]; ok && w == v {
			o.Vars = append(o.Vars, reader.Var{Key: k, Kind: reader.Value, Val: v})
		} else {
			o.Vars = append(o.Vars, reader.Var{Key: k, Kind: reader.Env})
		}
	}
	for k := range r1 {
		if _, ok := r0[k]; !ok {
			o.Vars = append(o.Vars, reader.Var{Key: k, Kind: reader.Env})
		}
	}
	reader.SortVars(o.Vars)
	return o
}
