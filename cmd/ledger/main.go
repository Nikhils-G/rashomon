// Command ledger writes ledger.json: every number README.md may state, measured
// from the committed real readings (internal/claims.Measure). Run it from the
// repo root after the records change: go run ./cmd/ledger
package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"github.com/Nikhils-G/rashomon/internal/claims"
	_ "github.com/Nikhils-G/rashomon/models/all"
	"github.com/Nikhils-G/rashomon/reader"
)

func main() {
	root := flag.String("root", ".", "the repo root")
	flag.Parse()
	m, err := claims.Measure(*root, reader.All())
	if err != nil {
		fmt.Fprintln(os.Stderr, "ledger:", err)
		os.Exit(1)
	}
	if err := os.WriteFile(filepath.Join(*root, "ledger.json"), claims.LedgerJSON(m), 0o644); err != nil {
		fmt.Fprintln(os.Stderr, "ledger:", err)
		os.Exit(1)
	}
}
