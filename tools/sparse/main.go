// Command sparse cuts full record files of a digest-only range down to the
// sparse records that corpus.Replay needs to check every case offline: per
// case, only the real readings of the readers whose model (today's
// models/all) abstains on the case or reads it differently.
//
//	go run ./tools/sparse -out DIR work/len5/A-0168000-0968000.jsonl.gz ...
//
// Each input <family>-<from>-<to>.jsonl.gz gives DIR/sparse-<family>-<from>-<to>.jsonl.gz
// (corpus.SparseName), in case order, with deterministic bytes. Only the
// generated families (A, A2, B, C, E) can be cut: the case bytes come from
// corpus.Sources. Rerun it after every model change, because the set of
// cases a model abstains on or gets wrong changes with the model.
package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"

	"github.com/Nikhils-G/rashomon/corpus"
	_ "github.com/Nikhils-G/rashomon/models/all"
	"github.com/Nikhils-G/rashomon/reader"
)

func main() { os.Exit(run(os.Args[1:], reader.All(), os.Stdout, os.Stderr)) }

func run(args []string, models []reader.Machine, stdout, stderr io.Writer) int {
	fl := flag.NewFlagSet("sparse", flag.ContinueOnError)
	fl.SetOutput(stderr)
	out := fl.String("out", "", "directory for the sparse files (required)")
	if err := fl.Parse(args); err != nil {
		return 2
	}
	if *out == "" || fl.NArg() == 0 || len(models) == 0 {
		fmt.Fprintln(stderr, "usage: sparse -out DIR RECORDS.jsonl.gz ... (and the models must be registered)")
		return 2
	}
	for _, in := range fl.Args() {
		if err := cut(in, *out, models, stdout); err != nil {
			fmt.Fprintln(stderr, "sparse:", err)
			return 1
		}
	}
	return 0
}

type item struct {
	rec  corpus.Record
	file []byte
}

// cut writes the sparse file of one record file.
func cut(in, outDir string, models []reader.Machine, stdout io.Writer) error {
	fam, from, to, err := rangeOf(in)
	if err != nil {
		return err
	}
	path := filepath.Join(outDir, corpus.SparseName(fam, from, to))
	w, err := corpus.CreateRecords(path)
	if err != nil {
		return err
	}
	kept := map[string]int{}
	cases, records := 0, 0
	var batch []item
	flush := func() error {
		for _, s := range sparseAll(batch, models) {
			if len(s.Out) == 0 {
				continue
			}
			records++
			for n := range s.Out {
				kept[n]++
			}
			if err := w.Write(s); err != nil {
				return err
			}
		}
		batch = batch[:0]
		return nil
	}
	last := from - 1
	err = corpus.ReadRecords(in, func(_ int, rec corpus.Record) error {
		f, i, _ := corpus.ParseCaseID(rec.Case)
		if f != fam || i <= last || i >= to {
			return fmt.Errorf("case %s is out of order or outside the file's range", rec.Case)
		}
		last = i
		file, err := corpus.Sources{}.File(f, i)
		if err != nil {
			return err
		}
		cases++
		batch = append(batch, item{rec, file})
		if len(batch) == corpus.ChunkSize {
			return flush()
		}
		return nil
	})
	if err == nil {
		err = flush()
	}
	if err != nil {
		w.Abort()
		return err
	}
	if err := w.Close(); err != nil {
		return err
	}
	fi, err := os.Stat(path)
	if err != nil {
		return err
	}
	fmt.Fprintf(stdout, "%s: %d cases, %d sparse records, %d bytes\n", path, cases, records, fi.Size())
	for _, n := range reader.Names {
		if kept[n] > 0 {
			fmt.Fprintf(stdout, "  %-14s %d readings kept\n", n, kept[n])
		}
	}
	return nil
}

// rangeOf parses <family>-<from>-<to>.jsonl.gz.
func rangeOf(path string) (string, int, int, error) {
	parts := strings.Split(strings.TrimSuffix(filepath.Base(path), ".jsonl.gz"), "-")
	if len(parts) == 3 && len(parts[1]) == 7 && len(parts[2]) == 7 {
		from, err1 := strconv.Atoi(parts[1])
		to, err2 := strconv.Atoi(parts[2])
		if err1 == nil && err2 == nil && from < to {
			return parts[0], from, to, nil
		}
	}
	return "", 0, 0, fmt.Errorf("%s: want a record file named <family>-<from>-<to>.jsonl.gz", path)
}

// sparseAll runs corpus.Sparse over the batch on every core, keeping order.
// Models are values with pure Step functions, safe to share.
func sparseAll(batch []item, models []reader.Machine) []corpus.Record {
	out := make([]corpus.Record, len(batch))
	var wg sync.WaitGroup
	workers := runtime.GOMAXPROCS(0)
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			for i := w; i < len(batch); i += workers {
				out[i] = corpus.Sparse(batch[i].rec, batch[i].file, models)
			}
		}(w)
	}
	wg.Wait()
	return out
}
