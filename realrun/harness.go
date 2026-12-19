// Where the real-program harness scripts are found (fix --real, spot,
// tools/provereal). Never in the current directory, where a planted
// oracle/harness would run: by default the checkout the binary was built
// from, and any directory that users other than the owner (or the owner's own
// group) can write to is refused.
package realrun

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// ModulePath is what a Rashomon checkout's go.mod declares.
const ModulePath = "github.com/Nikhils-G/rashomon"

// BuiltRoot is the checkout this binary was compiled from (this file sits in
// realrun/), or "" when the build does not record it (go build -trimpath) or
// the checkout has moved since. Tests may replace it.
var BuiltRoot = func() string {
	_, file, _, ok := runtime.Caller(0)
	if !ok || !filepath.IsAbs(file) {
		return ""
	}
	root := filepath.Dir(filepath.Dir(file))
	if !isRashomonRoot(root) {
		return ""
	}
	return root
}()

// HarnessDir returns the harness directory to run: explicit, which must be an
// absolute path, or else oracle/harness of Checkout(repo). Either way it must
// pass trusted.
func HarnessDir(explicit, repo string) (string, error) {
	dir := explicit
	if dir != "" {
		if !filepath.IsAbs(dir) {
			return "", fmt.Errorf("the harness directory %s is not an absolute path", dir)
		}
	} else {
		root, err := Checkout(repo)
		if err != nil {
			return "", err
		}
		dir = filepath.Join(root, "oracle", "harness")
	}
	fi, err := os.Stat(dir)
	switch {
	case err != nil:
		return "", fmt.Errorf("the harness directory %s: %v", dir, pathErr(err))
	case !fi.IsDir():
		return "", fmt.Errorf("the harness directory %s is not a directory", dir)
	case !trusted(fi):
		return "", fmt.Errorf("the harness directory %s can be written by other users (mode %o); refusing to run its scripts (chmod go-w '%s')", dir, fi.Mode().Perm(), dir)
	}
	return dir, nil
}

// Checkout is repo when given (it must be a Rashomon checkout), else BuiltRoot.
func Checkout(repo string) (string, error) {
	if repo == "" {
		if BuiltRoot == "" {
			return "", errors.New("this binary does not know the checkout it was built from; name the harness directory as an absolute path")
		}
		return BuiltRoot, nil
	}
	abs, err := filepath.Abs(repo)
	if err == nil && isRashomonRoot(abs) {
		return abs, nil
	}
	return "", fmt.Errorf("%s is not a Rashomon checkout (its go.mod does not declare module %s)", repo, ModulePath)
}

func isRashomonRoot(dir string) bool {
	f, err := os.Open(filepath.Join(dir, "go.mod"))
	if err != nil {
		return false
	}
	defer f.Close()
	sc := bufio.NewScanner(io.LimitReader(f, 64<<10))
	for sc.Scan() {
		if f := strings.Fields(sc.Text()); len(f) >= 2 && f[0] == "module" {
			return strings.Trim(f[1], `"`) == ModulePath
		}
	}
	return false
}

// pathErr drops the path a *fs.PathError repeats, since the message names it.
func pathErr(err error) error {
	var pe *fs.PathError
	if errors.As(err, &pe) {
		return pe.Err
	}
	return err
}
