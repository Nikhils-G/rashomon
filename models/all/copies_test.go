// Tests that the helper files each model package keeps its own copy of have
// not drifted apart, and that constants copied from the driver still equal it.
package all_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/Nikhils-G/rashomon/oracle/run/wire"
)

// body is a file of ../<path> after its package line: the header comment and
// the package name may differ between copies, nothing else may.
func body(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", filepath.FromSlash(path)))
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	i := strings.Index(s, "\npackage ")
	if strings.HasPrefix(s, "package ") {
		i = 0
	}
	if i < 0 {
		t.Fatalf("%s: no package line", path)
	}
	nl := strings.IndexByte(s[i+1:], '\n')
	return s[i+1+nl+1:]
}

// TestCopiesAgree: the copies are kept per package on purpose (certcheck's
// digest of a model covers only its own directory), so they must stay equal.
func TestCopiesAgree(t *testing.T) {
	groups := [][]string{
		{"systemd/text.go", "dockerrun/text.go", "npmdotenv/text.go", "nodeenv/text.go", "pydotenv/text.go"},
		{"compose/text.go", "bash/text.go"}, // text plus the set helpers
		{"nodeenv/joiner.go", "npmdotenv/joiner.go"},
	}
	for _, g := range groups {
		want := body(t, g[0])
		for _, p := range g[1:] {
			if body(t, p) != want {
				t.Errorf("%s differs from %s", p, g[0])
			}
		}
	}
	// Across the two text groups: the text type and its methods, up to and
	// including plain, are the same apart from the comment on idx.
	core := func(path string) string {
		s := body(t, path)
		a := strings.Index(s, "// text is a string")
		b := strings.Index(s, "func (t text) plain()")
		if a < 0 || b < a {
			t.Fatalf("%s: text type not found", path)
		}
		b += strings.IndexByte(s[b:], '}') + 1
		var keep []string
		for _, line := range strings.Split(s[a:b], "\n") {
			if !strings.Contains(line, "idx map[string]int") {
				keep = append(keep, line)
			}
		}
		return strings.Join(keep, "\n")
	}
	if core("systemd/text.go") != core("compose/text.go") {
		t.Error("the text type in compose/text.go differs from systemd/text.go")
	}
}

// TestMaxNameIsWire: compose and bash cap an expanded name at maxName, which
// must be the driver's wire.MaxEnv1Name (env1 sets no longer name). The
// constants are unexported, so they are read from the source.
func TestMaxNameIsWire(t *testing.T) {
	for _, path := range []string{"compose/machine.go", "bash/machine.go"} {
		f, err := parser.ParseFile(token.NewFileSet(), filepath.Join("..", path), nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		got := -1
		ast.Inspect(f, func(n ast.Node) bool {
			if v, ok := n.(*ast.ValueSpec); ok && len(v.Names) == 1 && v.Names[0].Name == "maxName" && len(v.Values) == 1 {
				if lit, ok := v.Values[0].(*ast.BasicLit); ok {
					got, _ = strconv.Atoi(lit.Value)
				}
			}
			return true
		})
		if got != wire.MaxEnv1Name {
			t.Errorf("%s: maxName = %d, want wire.MaxEnv1Name = %d", path, got, wire.MaxEnv1Name)
		}
	}
}
