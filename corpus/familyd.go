// FamilyD: the named hostile fixtures in testdata/hostile/<category>/<name>.env
// (docs/PROTOCOL.md "Inputs"). Same enumeration as oracle/run/families.go
// familyD and tools/replay familyD (regular *.env files, sorted path order),
// so case D/000000i here is the same file the driver recorded.
package corpus

import (
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// FamilyD reads every regular *.env file under root. Case i is the i-th path
// in sorted order; paths are returned relative to root with '/' separators.
// Files are read once, so later edits to the tree do not change the family.
func FamilyD(root string) (Family, []string, error) {
	var paths []string
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.Type().IsRegular() && strings.HasSuffix(p, ".env") {
			rel, err := filepath.Rel(root, p)
			if err != nil {
				return err
			}
			paths = append(paths, filepath.ToSlash(rel))
		}
		return nil
	})
	if err != nil {
		return Family{}, nil, err
	}
	// Sorting relative paths gives the driver's full-path order: they share the root prefix.
	sort.Strings(paths)
	files := make([][]byte, len(paths))
	for i, p := range paths {
		if files[i], err = os.ReadFile(filepath.Join(root, filepath.FromSlash(p))); err != nil {
			return Family{}, nil, err
		}
	}
	return Family{Name: "D", Count: len(files), File: func(i int) []byte { return files[i] }}, paths, nil
}
