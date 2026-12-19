// Where fix --real and spot find the harness scripts they run. Never in the
// current directory, where a planted oracle/harness would run: by default
// they use the checkout this binary was built from, and they refuse any
// directory that users other than the owner (or the owner's own group) can
// write to.
package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// modulePath is what a Rashomon checkout's go.mod declares.
const modulePath = "github.com/Nikhils-G/rashomon"

// builtRoot is the checkout this binary was compiled from (this file sits in
// cmd/rashomon), or "" when the build does not record it (go build -trimpath)
// or the checkout has moved since.
var builtRoot = func() string {
	_, file, _, ok := runtime.Caller(0)
	if !ok || !filepath.IsAbs(file) {
		return ""
	}
	root := filepath.Dir(filepath.Dir(filepath.Dir(file)))
	if !isRashomonRoot(root) {
		return ""
	}
	return root
}()

// harnessDir returns the harness directory to run: explicit, which must be an
// absolute path, or else oracle/harness of checkout(repo). Either way it must
// pass trusted.
func harnessDir(explicit, repo string) (string, error) {
	dir := explicit
	if dir != "" {
		if !filepath.IsAbs(dir) {
			return "", fmt.Errorf("the harness directory %s is not an absolute path", dir)
		}
	} else {
		root, err := checkout(repo)
		if err != nil {
			return "", err
		}
		dir = filepath.Join(root, "oracle", "harness")
	}
	fi, err := os.Stat(dir)
	switch {
	case err != nil:
		return "", fmt.Errorf("the harness directory %s: %v", dir, plainErr(err))
	case !fi.IsDir():
		return "", fmt.Errorf("the harness directory %s is not a directory", dir)
	case !trusted(fi):
		return "", fmt.Errorf("the harness directory %s can be written by other users (mode %o); refusing to run its scripts (chmod go-w '%s')", dir, fi.Mode().Perm(), dir)
	}
	return dir, nil
}

// checkout is repo when given (it must be a Rashomon checkout), else builtRoot.
func checkout(repo string) (string, error) {
	if repo == "" {
		if builtRoot == "" {
			return "", errors.New("this binary does not know the checkout it was built from; name the harness directory as an absolute path")
		}
		return builtRoot, nil
	}
	abs, err := filepath.Abs(repo)
	if err == nil && isRashomonRoot(abs) {
		return abs, nil
	}
	return "", fmt.Errorf("%s is not a Rashomon checkout (its go.mod does not declare module %s)", repo, modulePath)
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
			return strings.Trim(f[1], `"`) == modulePath
		}
	}
	return false
}
