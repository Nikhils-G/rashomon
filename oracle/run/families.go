// Families the driver adds to corpus.Families: F (the headline facts of the
// README table, corpus.FamilyF) and D (testdata/hostile/**/*.env,
// corpus.FamilyD), so the driver and tools/replay enumerate the same cases.
package main

import (
	"fmt"

	"github.com/Nikhils-G/rashomon/corpus"
)

// family returns the family named in c, plus the D file paths (relative to -hostile).
func family(c config) (corpus.Family, []string, error) {
	switch c.family {
	case "F":
		f, err := corpus.FamilyF(c.demo)
		return f, nil, err
	case "D":
		return corpus.FamilyD(c.hostileDir)
	}
	if f, ok := corpus.FamilyByName(c.family); ok {
		return f, nil, nil
	}
	return corpus.Family{}, nil, fmt.Errorf("unknown family %q (want A, A2, B, C, E, R, S, T, D or F)", c.family)
}
