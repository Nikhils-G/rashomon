// rashomon selftest: replay the real readings embedded in the binary
// (internal/selftest) with every model of this build. It needs no repository,
// toolchain, Docker or network.
package main

import (
	"fmt"
	"io"
	"time"

	"github.com/Nikhils-G/rashomon/internal/selftest"
	"github.com/Nikhils-G/rashomon/reader"
)

const selftestUsage = `usage: rashomon selftest
`

func runSelftest(args []string, stdout, stderr io.Writer) int {
	if len(args) != 0 {
		fmt.Fprint(stderr, selftestUsage)
		return exitUsage
	}
	ms := reader.All()
	if len(ms) == 0 {
		fmt.Fprintln(stderr, "rashomon selftest: no reader model is registered in this build")
		return exitUsage
	}
	t0 := time.Now()
	rep, err := selftest.Run(ms)
	if err != nil {
		fmt.Fprintf(stderr, "rashomon selftest: %v\n", err)
		return exitInput
	}
	rep.WriteReport(stdout)
	abstained := 0
	for _, c := range rep.Readers {
		abstained += c.Unknown
	}
	verdict := fmt.Sprintf("PASS: no model disagrees with a real reading (%d readings abstained)", abstained)
	code := exitAgree
	if rep.Failed() {
		verdict, code = "FAIL: a model disagrees with a real reading", exitDiffer
	}
	fmt.Fprintf(stdout, "%s (%.1f s)\n", verdict, time.Since(t0).Seconds())
	return code
}
