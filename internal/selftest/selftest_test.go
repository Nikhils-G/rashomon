// Tests of the embedded copy of the real readings: byte-identical to
// testdata/real, replayed without a mismatch, and able to report one.
package selftest

import (
	"bytes"
	"compress/gzip"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	_ "github.com/Nikhils-G/rashomon/models/all"
	"github.com/Nikhils-G/rashomon/reader"
)

var update = flag.Bool("update", false, "copy the records, fixtures and demo.env from the repository again")

const refresh = "go test ./internal/selftest/ -run EmbeddedCopies -args -update"

// wanted maps each embedded file (under data/) other than the records to its
// source in the repository.
func wanted(t *testing.T) map[string]string {
	t.Helper()
	want := map[string]string{"demo.env": filepath.Join(root, "demo.env")}
	hostile := filepath.Join(root, "testdata", "hostile")
	err := filepath.WalkDir(hostile, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.Type().IsRegular() && strings.HasSuffix(p, ".env") {
			rel, _ := filepath.Rel(hostile, p)
			want["hostile/"+filepath.ToSlash(rel)] = p
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return want
}

var root = filepath.Join("..", "..")

// committed returns the lines that embedded record file name (<fam>-0000000-<to>.jsonl.gz)
// must hold: the first <to> lines of the one committed record file of that
// family that starts at case 0. A family re-recorded over a longer range still
// matches, because records are in case order.
func committed(name string) ([]byte, error) {
	fam, to, _ := strings.Cut(strings.TrimSuffix(name, ".jsonl.gz"), "-0000000-")
	n, err := strconv.Atoi(to)
	if err != nil {
		return nil, err
	}
	srcs, _ := filepath.Glob(filepath.Join(root, "testdata", "real", fam+"-0000000-*.jsonl.gz"))
	if len(srcs) != 1 {
		return nil, fmt.Errorf("want one testdata/real/%s-0000000-*.jsonl.gz, found %d", fam, len(srcs))
	}
	all, err := gunzip(srcs[0])
	if err != nil {
		return nil, err
	}
	end := 0
	for i := 0; i < n; i++ {
		j := bytes.IndexByte(all[end:], '\n')
		if j < 0 {
			return nil, fmt.Errorf("%s holds fewer than %d records", srcs[0], n)
		}
		end += j + 1
	}
	return all[:end], nil
}

func gunzip(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	z, err := gzip.NewReader(f)
	if err != nil {
		return nil, err
	}
	return io.ReadAll(z)
}

func TestEmbeddedCopiesAreCurrent(t *testing.T) {
	want := wanted(t)
	if *update {
		if err := os.RemoveAll("data"); err != nil {
			t.Fatal(err)
		}
		write := func(dst string, b []byte) {
			p := filepath.Join("data", filepath.FromSlash(dst))
			if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(p, b, 0o644); err != nil {
				t.Fatal(err)
			}
		}
		for dst, src := range want {
			b, err := os.ReadFile(src)
			if err != nil {
				t.Fatal(err)
			}
			write(dst, b)
		}
		for _, r := range Records {
			lines, err := committed(r)
			if err != nil {
				t.Fatal(err)
			}
			var gz bytes.Buffer
			z, _ := gzip.NewWriterLevel(&gz, gzip.BestCompression)
			z.Write(lines)
			z.Close()
			write("real/"+r, gz.Bytes())
		}
		t.Log("copied; rebuild the binary to embed the new copy")
		return
	}
	for _, r := range Records {
		want["real/"+r] = ""
	}
	var have []string
	err := fs.WalkDir(data, "data", func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			have = append(have, strings.TrimPrefix(p, "data/"))
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(have)
	for _, h := range have {
		src, ok := want[h]
		if !ok {
			t.Errorf("embedded %s has no source in the repository any more: %s", h, refresh)
			continue
		}
		delete(want, h)
		var a, b []byte
		if strings.HasPrefix(h, "real/") {
			if a, err = gunzip(filepath.Join("data", h)); err == nil {
				b, err = committed(strings.TrimPrefix(h, "real/"))
			}
		} else if a, err = data.ReadFile("data/" + h); err == nil {
			b, err = os.ReadFile(src)
		}
		if err != nil {
			t.Errorf("%s: %v: %s", h, err, refresh)
			continue
		}
		if !bytes.Equal(a, b) {
			t.Errorf("embedded %s differs from the committed copy: %s", h, refresh)
		}
	}
	for h := range want {
		t.Errorf("%s is not embedded: %s", h, refresh)
	}
}

func TestRunMatchesTheModels(t *testing.T) {
	t0 := time.Now()
	rep, err := Run(reader.All())
	if err != nil {
		t.Fatal(err)
	}
	d := time.Since(t0)
	var b strings.Builder
	rep.WriteReport(&b)
	t.Logf("%v\n%s", d, b.String())
	if rep.Mismatches != 0 {
		t.Errorf("%d mismatches", rep.Mismatches)
	}
	if rep.Cases != 6+8421+204 {
		t.Errorf("%d cases replayed, want %d", rep.Cases, 6+8421+204)
	}
	for _, n := range reader.Names {
		if c := rep.Readers[n]; c == nil || c.Matched == 0 {
			t.Errorf("%s: nothing matched", n)
		}
	}
	// A wall-clock bound flakes on a slow or shared machine, so it is opt-in,
	// like models/all TestLinearTime: RASHOMON_PERF=1 go test ./internal/selftest
	if os.Getenv("RASHOMON_PERF") == "1" && d > 30*time.Second {
		t.Errorf("selftest took %v, over 30 s", d)
	}
}

// silent reads nothing, so every recorded key is a mismatch.
type silent struct{}

func (silent) Name() string        { return "python-dotenv" }
func (silent) Start() reader.State { return 0 }
func (silent) Step(s reader.State, _ byte, out []reader.Event) (reader.State, []reader.Event) {
	return s, out
}
func (silent) End(_ reader.State, out []reader.Event) []reader.Event { return out }

func TestRunReportsMismatches(t *testing.T) {
	rep, err := Run([]reader.Machine{silent{}})
	if err != nil {
		t.Fatal(err)
	}
	if !rep.Failed() || rep.Readers["python-dotenv"].Mismatched == 0 {
		t.Fatalf("a model that reads nothing passed: %+v", rep.Readers["python-dotenv"])
	}
}
