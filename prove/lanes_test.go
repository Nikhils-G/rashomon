// A measurement helper, not a regression test: it runs Search on the values
// named in RASHOMON_LANES, over every nonempty subset of the readers named,
// and prints the answer, the time and, per reader, the number of distinct
// slots with a sample of the newest one, to see which state component grows.
//
//	RASHOMON_LANES="it's|docker-run,bash" go test -run TestLaneSizes -v ./prove/
//
// With RASHOMON_SOLVE set it runs Solve with rashomon prove's defaults instead;
// with RASHOMON_WHOLE set, only the whole reader set; RASHOMON_KEY sets the
// key (default K).
package prove

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Nikhils-G/rashomon/reader"
)

func TestLaneSizes(t *testing.T) {
	spec := os.Getenv("RASHOMON_LANES") // cases "value|r1,r2" joined by ";;"; \r \n \\ escapes in the value
	if spec == "" {
		t.Skip("set RASHOMON_LANES")
	}
	defer func() { onFinish = nil }()
	key := os.Getenv("RASHOMON_KEY")
	if key == "" {
		key = "K"
	}
	for _, c := range strings.Split(spec, ";;") {
		v, names, _ := strings.Cut(c, "|")
		v = strings.NewReplacer(`\r`, "\r", `\n`, "\n", `\\`, `\`).Replace(v)
		var all []reader.Machine
		for _, n := range strings.Split(names, ",") {
			m, ok := reader.Get(n)
			if !ok {
				t.Fatalf("no reader %q", n)
			}
			all = append(all, m)
		}
		first := 1
		if os.Getenv("RASHOMON_WHOLE") != "" { // only the whole reader set
			first = 1<<len(all) - 1
		}
		for mask := first; mask < 1<<len(all); mask++ {
			var ms []reader.Machine
			var ns []string
			for i, m := range all {
				if mask&(1<<i) != 0 {
					ms, ns = append(ms, m), append(ns, m.Name())
				}
			}
			var sizes []string
			onFinish = func(lanes []*lane) {
				for _, l := range lanes {
					sizes = append(sizes, fmt.Sprintf("%s=%d", l.m.Name(), len(l.slots)))
					if len(l.slots) > 5000 {
						sizes = append(sizes, "\n      newest "+l.m.Name()+" slot: "+fmt.Sprintf("%+q", fmt.Sprintf("%+v", l.slots[len(l.slots)-1])))
					}
				}
			}
			t0 := time.Now()
			lim := Limits{MaxStates: 200_000, Deadline: time.Now().Add(10 * time.Second)}
			r := Search(key, []byte(v), ms, lim)
			if os.Getenv("RASHOMON_SOLVE") != "" { // the CLI's path: rashomon prove's defaults
				r = Solve(key, []byte(v), ms, Limits{MaxStates: 500_000, Deadline: time.Now().Add(20 * time.Second)})
			}
			fmt.Printf("%q %s: %v %q %v, %d tuples [%s] %s\n", v, strings.Join(ns, "+"), r.Status, r.Spelling,
				time.Since(t0).Round(time.Millisecond), len(r.Tree.Parent), strings.Join(sizes, " "), r.Reason)
		}
	}
}

// TestLaneDump prints every RASHOMON_DUMP-th slot of the reader RASHOMON_DUMP_READER
// for the first case of RASHOMON_LANES with all its readers.
func TestLaneDump(t *testing.T) {
	spec, who := os.Getenv("RASHOMON_LANES"), os.Getenv("RASHOMON_DUMP_READER")
	if spec == "" || who == "" {
		t.Skip("set RASHOMON_LANES and RASHOMON_DUMP_READER")
	}
	defer func() { onFinish = nil }()
	v, names, _ := strings.Cut(strings.Split(spec, ";;")[0], "|")
	v = strings.NewReplacer(`\r`, "\r", `\n`, "\n", `\\`, `\`).Replace(v)
	var ms []reader.Machine
	for _, n := range strings.Split(names, ",") {
		m, _ := reader.Get(n)
		ms = append(ms, m)
	}
	onFinish = func(lanes []*lane) {
		for _, l := range lanes {
			if l.m.Name() != who {
				continue
			}
			step := max(1, len(l.slots)/40)
			for i := 0; i < len(l.slots); i += step {
				fmt.Printf("%q\n", fmt.Sprintf("%+v", l.slots[i]))
			}
		}
	}
	Search("K", []byte(v), ms, Limits{MaxStates: 100_000, Deadline: time.Now().Add(10 * time.Second)})
}
