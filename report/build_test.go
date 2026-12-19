// Tests that Build equals a plain reference fold over reader.Run, and that
// readAll (its copy of the fold) is reader.Run.
package report

import (
	"math/rand"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"testing"

	"github.com/Nikhils-G/rashomon/corpus"
	_ "github.com/Nikhils-G/rashomon/models/all"
	"github.com/Nikhils-G/rashomon/reader"
	"github.com/Nikhils-G/rashomon/report/reporttest"
)

// refBuild is Build as it was before readAll: reader.Run per machine, a map
// per reader, one sort of all keys. Build must give exactly this report.
func refBuild(src []byte, ms []reader.Machine) Report {
	rep := Report{Readers: make([]string, len(ms)), Keys: []Row{}}
	outs := make([]reader.Outcome, len(ms))
	vars := make([]map[string]reader.Var, len(ms))
	execs := make([]map[string]bool, len(ms))
	keys := map[string]bool{}
	for i, m := range ms {
		rep.Readers[i] = m.Name()
		outs[i] = reader.Run(m, src)
		vars[i] = map[string]reader.Var{}
		for _, v := range outs[i].Vars {
			vars[i][v.Key] = v
			keys[v.Key] = true
		}
		if outs[i].Exec {
			execs[i] = execKeys(m, src)
			for k := range execs[i] {
				keys[k] = true
			}
		}
	}
	file := make([]Reading, len(ms))
	for i, o := range outs {
		switch {
		case o.Exec:
			file[i] = Reading{Status: Exec}
		case o.Unknown:
			file[i] = Reading{Status: Unknown}
		case !o.OK:
			file[i] = Reading{Status: Refused}
		case envRefused(ms[i], src):
			file[i] = Reading{Status: EnvRefused}
		default:
			file[i] = Reading{Status: Read}
		}
	}
	rep.File = group("", rep.Readers, file)
	var sorted []string
	for k := range keys {
		sorted = append(sorted, k)
	}
	sort.Strings(sorted)
	per := make([]Reading, len(ms))
	for _, k := range sorted {
		for i, o := range outs {
			switch v, ok := vars[i][k]; {
			case execs[i][k]:
				per[i] = Reading{Status: Exec}
			case !o.OK:
				per[i] = Reading{Status: Refused}
			case o.Unknown:
				per[i] = Reading{Status: Unknown}
			case !ok:
				per[i] = Reading{Status: NotSet}
			case v.Kind == reader.Value:
				per[i] = Reading{Status: Value, Val: v.Val}
			case v.Kind == reader.NoValue:
				per[i] = Reading{Status: NoValue}
			case v.Kind == reader.Env:
				per[i] = Reading{Status: Env}
			default:
				per[i] = Reading{Status: Unknown}
			}
		}
		rep.Keys = append(rep.Keys, group(k, rep.Readers, per))
	}
	markInValue(rep.Keys) // a pure step over the rows, the same in both builders
	return rep
}

// envRefused: an OpEnvRefuse before any OpStop, read from reader.Trace with
// reader.Run's rule that nothing after OpStop counts.
func envRefused(m reader.Machine, src []byte) bool {
	_, evs := reader.Trace(m, src)
	for _, e := range evs {
		switch e.Op {
		case reader.OpStop:
			return false
		case reader.OpEnvRefuse:
			return true
		}
	}
	return false
}

// sample is about 500 files from every family, every hostile fixture,
// demo.env, and random files of syntax bytes with repeated keys.
func sample(t *testing.T) [][]byte {
	var files [][]byte
	for _, f := range corpus.Families() {
		step := max(1, f.Count/500)
		for i := 0; i < f.Count; i += step {
			files = append(files, f.File(i))
		}
	}
	root := filepath.Join("..", "testdata", "hostile")
	d, paths, err := corpus.FamilyD(root)
	if err != nil {
		t.Fatal(err)
	}
	for i := range paths {
		files = append(files, d.File(i))
	}
	demo, err := os.ReadFile(filepath.Join("..", "demo.env"))
	if err != nil {
		t.Fatal(err)
	}
	files = append(files, demo)
	rng := rand.New(rand.NewSource(20261219))
	const alpha = "AAB=== \t\n\n\r#'\"\\$(){}`;!?xexport "
	for i := 0; i < 500; i++ {
		b := make([]byte, rng.Intn(80))
		for j := range b {
			b[j] = alpha[rng.Intn(len(alpha))]
		}
		files = append(files, b)
	}
	// over reader.Run's 64 KiB chunk, with keys set again and again
	big := make([]byte, 150_000)
	for j := range big {
		big[j] = alpha[rng.Intn(len(alpha))]
	}
	return append(files, big)
}

func TestBuildIsReference(t *testing.T) {
	sets := [][]reader.Machine{reader.All(), reporttest.Seven()}
	if len(sets[0]) != len(reader.Names) {
		t.Fatalf("%d models registered, want %d", len(sets[0]), len(reader.Names))
	}
	for _, src := range sample(t) {
		for _, ms := range sets {
			if len(src) > 4096 && ms[0] != sets[0][0] {
				continue // the toys are quadratic per line; small files cover them
			}
			if got, want := Build(src, ms), refBuild(src, ms); !reflect.DeepEqual(got, want) {
				t.Fatalf("Build differs from the reference on %q with %v", src, want.Readers)
			}
		}
	}
}

// TestReadAllIsRun: readAll, deduplicated and sorted, is reader.Run.
func TestReadAllIsRun(t *testing.T) {
	models, toys := reader.All(), reporttest.Seven()
	for _, src := range sample(t) {
		ms := models
		if len(src) <= 4096 {
			ms = append(ms[:len(ms):len(ms)], toys...) // the toys are quadratic per line
		}
		for _, m := range ms {
			r := readAll(m, src)
			got := reader.Outcome{OK: r.ok, Exec: r.exec, Unknown: r.unknown}
			if r.ok {
				last := map[string]reader.Var{}
				for _, v := range r.commits {
					if r.envRef && v.Kind != reader.Unknown {
						v = reader.Var{Key: v.Key, Kind: reader.Env}
					}
					last[v.Key] = v
				}
				got.Vars = []reader.Var{}
				for _, v := range last {
					got.Vars = append(got.Vars, v)
				}
				reader.SortVars(got.Vars)
			}
			if want := reader.Run(m, src); !got.Equal(want) {
				t.Fatalf("%s on %q: readAll gives %+v, reader.Run %+v", m.Name(), src, got, want)
			}
		}
	}
}
