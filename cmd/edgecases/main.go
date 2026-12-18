// Command edgecases writes EDGE_CASES.md from testdata/hostile and the
// committed family D real readings (internal/claims.EdgeCases). Run it from
// the repo root: go run ./cmd/edgecases
package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"github.com/Nikhils-G/rashomon/internal/claims"
)

func main() {
	root := flag.String("root", ".", "the repo root")
	flag.Parse()
	b, err := claims.EdgeCases(*root)
	if err == nil {
		err = os.WriteFile(filepath.Join(*root, "EDGE_CASES.md"), b, 0o644)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "edgecases:", err)
		os.Exit(1)
	}
}
