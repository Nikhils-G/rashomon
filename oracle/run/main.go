// Command run is the corpus driver (docs/PROTOCOL.md "Harness wire format",
// "Canonical record" and "Determinism"). For one family and index range it
// writes shards of up to 20,000 cases into /dev/shm, runs the seven harnesses
// in env0 and env1 with a pool of workers under nice, merges the two readings
// of each reader into a reader.Outcome and writes:
//
//	testdata/real/<family>-<from>-<to>.jsonl.gz  canonical records, case order
//	testdata/real/digests-<family>.json          corpus.Digest per 4000-case chunk and reader
//	testdata/real/quarantine-<family>.json       cases that could not be recorded
//	ledger/<family>.json                         counts, versions, images, time
//
// Usage: go run ./oracle/run -family A -from 0 -to 8421 -twice
package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	_ "github.com/Nikhils-G/rashomon/models/all" // for -compare-models
	"github.com/Nikhils-G/rashomon/reader"
)

type config struct {
	family        string
	from, to      int // to < 0: the end of the family
	twice         bool
	twiceEvery    int    // > 0: run every Nth shard twice (a -twice sample)
	compareModels bool   // run the models on every case, counts into the ledger
	recordsDir    string // records go here instead of -out
	harnessDir    string
	outDir        string
	ledgerDir     string
	shmDir        string
	demo          string // demo.env, for family F
	hostileDir    string // family D
	lockFile      string
	imagesLock    string
	workers       int
	shardSize     int
	readers       []string
}

// errQuarantine: everything was written, but some cases are in quarantine.
var errQuarantine = errors.New("quarantine is not empty")

func main() {
	var c config
	var readers string
	flag.StringVar(&c.family, "family", "", "A, A2, B, C, E, R, S, T, D or F")
	flag.IntVar(&c.from, "from", 0, "first case index (a multiple of 4000)")
	flag.IntVar(&c.to, "to", -1, "end case index, exclusive (default: the whole family)")
	flag.BoolVar(&c.twice, "twice", false, "run everything twice; differing cases go to quarantine")
	flag.IntVar(&c.twiceEvery, "twice-every", 0, "run only every Nth shard twice (a spread -twice sample; 0 = off)")
	flag.BoolVar(&c.compareModels, "compare-models", false, "compare the 7 models with every recorded reading; counts and the first 50 mismatches go into the ledger")
	flag.StringVar(&c.recordsDir, "records", "", "directory for the record file (default: -out, next to the digests)")
	flag.StringVar(&c.harnessDir, "harness", "oracle/harness", "directory of harness scripts")
	flag.StringVar(&c.outDir, "out", "testdata/real", "records, digests and quarantine")
	flag.StringVar(&c.ledgerDir, "ledger", "ledger", "ledger fragments")
	flag.StringVar(&c.shmDir, "shm", "/dev/shm", "where shards are written")
	flag.StringVar(&c.demo, "demo", "demo.env", "demo file (family F)")
	flag.StringVar(&c.hostileDir, "hostile", "testdata/hostile", "hostile fixtures (family D)")
	flag.StringVar(&c.imagesLock, "images", "oracle/images.lock", "image lock file copied into the ledger")
	flag.IntVar(&c.workers, "workers", 8, "harness processes at once")
	flag.IntVar(&c.shardSize, "shard", 20000, "cases per shard")
	flag.StringVar(&readers, "readers", strings.Join(reader.Names, ","), "readers to run, comma-separated")
	flag.Parse()
	c.readers = strings.Split(readers, ",")
	c.lockFile = c.shmDir + "/rashomon-driver.lock"

	t0 := time.Now()
	err := run(c)
	if err != nil {
		fmt.Fprintln(os.Stderr, "run:", err)
		if errors.Is(err, errQuarantine) {
			os.Exit(2)
		}
		os.Exit(1)
	}
	fmt.Fprintf(os.Stderr, "run: family %s done in %s\n", c.family, time.Since(t0).Round(time.Millisecond))
}
