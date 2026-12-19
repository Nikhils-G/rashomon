// Family F: the five headline lines of demo.env, one case each, plus the
// whole file.
package corpus

import (
	"fmt"
	"os"
	"strings"
)

// FactLines are the five headline lines of the README table. Their readings
// were first measured by hand on the real programs on 17 Dec; demo.env holds
// them under one comment line.
var FactLines = []string{
	`PASSWORD=p@ss#word$1`,
	`PRIVATE_KEY="line1\nline2"`,
	`QUOTED="abc"`,
	`CMD=$(echo ran-a-command)`,
	`NOTE=hello # comment`,
}

// FamilyF is the facts family: cases 0-4 are each fact line alone as
// "<line>\n", and case 5 is the whole demo file. It fails if the demo file no
// longer holds every fact line, so the README table and the file cannot drift.
func FamilyF(demoPath string) (Family, error) {
	whole, err := os.ReadFile(demoPath)
	if err != nil {
		return Family{}, err
	}
	files := make([][]byte, 0, len(FactLines)+1)
	for _, l := range FactLines {
		if !strings.Contains(string(whole), l+"\n") {
			return Family{}, fmt.Errorf("%s no longer holds the line %q", demoPath, l)
		}
		files = append(files, []byte(l+"\n"))
	}
	files = append(files, whole)
	return Family{Name: "F", Count: len(files), File: func(i int) []byte { return files[i] }}, nil
}
