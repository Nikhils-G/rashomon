// The value one reader reads for a key: the rule prove --as, verify-cert and
// the page share, so the CLI and the page cannot drift apart again.
package report

import (
	"fmt"

	"github.com/Nikhils-G/rashomon/reader"
)

// TargetValue is what m reads for key in src, for prove --as, verify-cert and
// the page: it must be a plain value, read without running a command, without
// refusing the file and with the model following the whole file. A reading
// that runs a command (bash's sandbox output) is not the file's to give.
func TargetValue(m reader.Machine, src []byte, key string) ([]byte, error) {
	o := reader.Run(m, src)
	switch {
	case !o.OK:
		return nil, fmt.Errorf("%s refuses the whole file", m.Name())
	case o.Exec:
		return nil, fmt.Errorf("%s runs a command while reading the file, so its value of %s is not the file's to give", m.Name(), KeyText(key))
	case o.Unknown:
		return nil, fmt.Errorf("the %s model cannot follow the whole file (it abstains)", m.Name())
	}
	for _, v := range o.Vars {
		if v.Key == key {
			if v.Kind != reader.Value {
				return nil, fmt.Errorf("%s reads %s as %s, not as a value", m.Name(), KeyText(key), v.Kind)
			}
			return []byte(v.Val), nil
		}
	}
	return nil, fmt.Errorf("%s does not set %s", m.Name(), KeyText(key))
}
