package prove

import (
	"fmt"
	"os"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/Nikhils-G/rashomon/reader"
)

// measureSecrets are 50 realistic secrets: letters, digits and -_.@/+=, 8 to 40
// bytes, the last 15 with # $ ' " \ or a space. The token-shaped ones are
// joined at run time so that no secret scanner sees a whole token in the source.
var measureSecrets = []string{
	"hunter2-zz9", "S3cr3tP4ss", "correcthorsebattery", "aB3dE5gH7jK9",
	"AKIA" + "IOSFODNN7EXAMPLE", "wJalrXUtnFEMI/K7MDENG" + "/bPxRfiCYEXAMPLEKEY",
	"gh" + "p_" + "16C7e42F292c6912E7710c838347Ae178B4a", "sk" + "_live_" + "4eC39HqLyjWDarjtT1zdp7dc",
	"xo" + "xb-" + "123456789012-abcdefABCDEF", "dGhpcyBpcyBhIHNlY3JldA==", "user@example.com",
	"p4ss.w0rd", "Tr0ub4dor-3", "a1b2c3d4e5f6g7h8", "postgres_pw_2026",
	"Zm9vYmFyYmF6cXV4+/==", "9f86d081884c7d659a2feaa0c55ad015", "release-2026.12.19",
	"root/password", "admin_admin_1", "QWERTYuiop1234", "letmein2026",
	"x-api-key-7f3a9b", "base64+slash/eq=", "mongodb_r3pl1ca", "_underscore_first",
	"-dash-first-123", ".dotfirst99", "eyJhbGciOiJIUzI1NiJ9" + ".e30.abc_def-ghi",
	"1234567890123456", "MixedCASE.with-All_Of+Them=/@", "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA",
	"redis@pass_77", "s.3cr3t", "zz9-plural-z-alpha",
	"p@ss#word$1", "it's-a-secret", `say"cheese"`, `back\slash99`, "two words here",
	"cost$100usd", "#hashfirst123", "$dollarfirst", "trailing-space ", "mix'd\"quote$#",
	"a b#c$d'e\"f\\g", "price=$5 #off", "C:\\Users\\admin", "o'reilly@books", "pa$$w0rd!",
}

func TestMeasureSecrets(t *testing.T) {
	if len(measureSecrets) != 50 {
		t.Fatalf("%d secrets", len(measureSecrets))
	}
	mode := os.Getenv("RASHOMON_MEASURE") // "before" (Search, then the restricted alphabet) or "after" (Solve)
	if mode == "" {
		t.Skip("set RASHOMON_MEASURE=before|after (and optionally MEASURE_EVERY, MEASURE_STATES)")
	}
	every, _ := strconv.Atoi(os.Getenv("MEASURE_EVERY"))
	every = max(every, 1)
	states, _ := strconv.Atoi(os.Getenv("MEASURE_STATES"))
	lim := Limits{MaxStates: max(states, 20_000)}
	all := reader.All()
	type job struct {
		v    string
		mask int
	}
	var jobs []job
	for i := 0; i < len(measureSecrets); i += every {
		for mask := 1; mask < 1<<len(all); mask++ {
			jobs = append(jobs, job{measureSecrets[i], mask})
		}
	}
	type outcome struct {
		st Status
		d  time.Duration
	}
	res := make([]outcome, len(jobs))
	var wg sync.WaitGroup
	next := make(chan int)
	for w := 0; w < 2; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range next {
				var ms []reader.Machine
				for j, m := range all {
					if jobs[i].mask&(1<<j) != 0 {
						ms = append(ms, m)
					}
				}
				t0 := time.Now()
				var r Result
				if mode == "before" {
					r = solveBefore("K", []byte(jobs[i].v), ms, lim)
				} else {
					r = Solve("K", []byte(jobs[i].v), ms, lim)
				}
				res[i] = outcome{r.Status, time.Since(t0)}
				if r.Status == SAT && !ReadsBack("K", []byte(jobs[i].v), r.Spelling, ms) {
					t.Errorf("%q %v: SAT spelling %q does not read back", jobs[i].v, names(ms), r.Spelling)
				}
			}
		}()
	}
	for i := range jobs {
		next <- i
	}
	close(next)
	wg.Wait()

	summary := func(label string, keep func(job) bool) {
		var n [3]int
		var ds []time.Duration
		for i, j := range jobs {
			if keep(j) {
				n[res[i].st]++
				ds = append(ds, res[i].d)
			}
		}
		if len(ds) == 0 {
			return
		}
		slices.Sort(ds)
		fmt.Printf("%-28s cases=%5d sat=%5d impossible=%5d undecided=%5d median=%v max=%v\n",
			label, len(ds), n[SAT], n[Impossible], n[Undecided], ds[len(ds)/2], ds[len(ds)-1])
	}
	plain := func(v string) bool {
		for i := 0; i < len(v); i++ {
			c := v[i]
			if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9') {
				return false
			}
		}
		return true
	}
	fmt.Printf("mode=%s every=%d max-states=%d\n", mode, every, lim.MaxStates)
	summary("all", func(job) bool { return true })
	summary("alphanumeric only", func(j job) bool { return plain(j.v) })
	summary("letters digits -_.@/+=", func(j job) bool { return slices.Index(measureSecrets, j.v) < 35 })
	summary("with # $ ' \" \\ or space", func(j job) bool { return slices.Index(measureSecrets, j.v) >= 35 })
	for i, j := range jobs {
		if res[i].st == Undecided || res[i].d > time.Second {
			fmt.Printf("%v in %v: %q mask=%#x\n", res[i].st, res[i].d.Round(time.Millisecond), j.v, j.mask)
		}
	}
}

// solveBefore is Solve as it was before the quick path: the exact search, then
// the restricted alphabet after the state limit.
func solveBefore(key string, value []byte, readers []reader.Machine, lim Limits) Result {
	r := Search(key, value, readers, lim)
	if r.Status != Undecided || r.Reason != fmt.Sprintf("state limit %d reached", lim.MaxStates) {
		return r
	}
	lim.Alphabet = Restricted(value)
	if r2 := Search(key, value, readers, lim); r2.Status == SAT {
		return r2
	}
	return r
}
