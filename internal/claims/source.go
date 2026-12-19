// SourceHash: which library code a measurement ran on. tools/fuzzrun and
// tools/mutate write it into their fragments, and TestFuzzCampaign and
// TestMutation fail when it no longer matches, so a fuzz or mutation number
// in the README is always about the code in the repository.
package claims

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// sourceDirs are the library packages a fuzz or mutation run exercises: the
// models, the prover and checker, split, fix, report, corpus and explain,
// with their tests (the fuzz targets and the mutant-killing tests live there).
var sourceDirs = []string{"reader", "models", "prove", "certcheck", "split", "fix", "report", "corpus", "explain"}

// SourceHash is the SHA-256 over every .go file under sourceDirs (testdata
// skipped), each as "path NUL length NUL bytes", in path order.
func SourceHash(root string) (string, error) { return hashDirs(root, sourceDirs) }

// ModelHash is the same hash over the models alone (reader/ and models/,
// tests included): family T's seed is taken from it (corpus.SeedT).
func ModelHash(root string) (string, error) {
	return hashDirs(root, []string{"reader", "models"})
}

func hashDirs(root string, dirs []string) (string, error) {
	var paths []string
	for _, d := range dirs {
		if _, err := os.Stat(filepath.Join(root, d)); errors.Is(err, fs.ErrNotExist) {
			continue
		}
		err := filepath.WalkDir(filepath.Join(root, d), func(p string, e fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if e.IsDir() && e.Name() == "testdata" {
				return filepath.SkipDir
			}
			if !e.IsDir() && strings.HasSuffix(p, ".go") {
				rel, _ := filepath.Rel(root, p)
				paths = append(paths, filepath.ToSlash(rel))
			}
			return nil
		})
		if err != nil {
			return "", err
		}
	}
	sort.Strings(paths)
	h := sha256.New()
	for _, p := range paths {
		b, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(p)))
		if err != nil {
			return "", err
		}
		fmt.Fprintf(h, "%s\x00%d\x00", p, len(b))
		h.Write(b)
	}
	return fmt.Sprintf("%x", h.Sum(nil)), nil
}
