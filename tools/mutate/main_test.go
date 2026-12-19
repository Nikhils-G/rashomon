// Tests for mutate's site finder (every operator class, string + left alone,
// one change per mutant) and its reading of go test output.
package main

import (
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"reflect"
	"testing"
)

const src = `package p

func f(a, b int, s string) (int, bool) {
	if a < b && s != "x" {
		a++
	}
	for i := 0; i <= 2; i += 1 {
		s = s + "y"
	}
	return a - 7, true
}
`

func TestSites(t *testing.T) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "p/p.go", src, 0)
	if err != nil {
		t.Fatal(err)
	}
	info := &types.Info{Types: map[ast.Expr]types.TypeAndValue{}, Uses: map[*ast.Ident]types.Object{}}
	if _, err := (&types.Config{}).Check("p", fset, []*ast.File{f}, info); err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, m := range sites(fset, f, []byte(src), info) {
		got = append(got, m.Key()+" "+m.Op)
		if mutated := src[:m.off] + m.text + src[m.end:]; mutated == src {
			t.Errorf("%s changes nothing", m.Key())
		}
	}
	want := []string{
		"p/p.go:4:5:a < b && s != \"x\":!(a < b && s != \"x\") cond",
		"p/p.go:4:7:<:<= compare",
		"p/p.go:4:11:&&:|| logic",
		"p/p.go:4:16:!=:== compare",
		"p/p.go:5:4:++:-- incdec",
		"p/p.go:7:11:0:1 int",
		"p/p.go:7:14:i <= 2:!(i <= 2) cond",
		"p/p.go:7:16:<=:< compare",
		"p/p.go:7:19:2:3 int",
		"p/p.go:7:24:+=:-= arith",
		"p/p.go:7:27:1:2 int",
		"p/p.go:10:11:-:+ arith",
		"p/p.go:10:13:7:8 int",
		"p/p.go:10:16:true:false bool",
	} // s + "y" is string concatenation: no mutant
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got\n%q\nwant\n%q", got, want)
	}
}

func TestOutcome(t *testing.T) {
	const ip = "example.com/m/p"
	fail := errors.New("exit status 1")
	for _, c := range []struct {
		out      string
		err      error
		timedOut bool
		want     string
	}{
		{"ok  \texample.com/m/p\t0.1s\n", nil, false, "survived"},
		{"--- FAIL: TestX (0.00s)\nFAIL\nFAIL\texample.com/m/p\t0.2s\nFAIL\n", fail, false, "killed"},
		{"# example.com/m/p\np/p.go:3:9: invalid operation\nFAIL\texample.com/m/p [build failed]\n", fail, false, "invalid"},
		{"", fail, true, "timeout"},
		{"go: cannot find GOROOT\n", fail, false, ""}, // no failing test: not a kill
	} {
		if got := outcome([]byte(c.out), c.err, c.timedOut, ip); got != c.want {
			t.Errorf("%q: got %q, want %q", c.out, got, c.want)
		}
	}
}
