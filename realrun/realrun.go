// Package realrun reads a file back with the real programs, through the
// harness scripts of oracle/harness (docs/PROTOCOL.md "Harness wire format"):
// a shard is read in env0 and env1, the two readings are merged as the driver
// merges them, and (Check, one file) the result is compared with the model's
// reading of the same file, or (Batch, many files) returned as it is. The harnesses only parse; bash runs in its sandbox
// container. Nothing here executes the file on the host.
package realrun

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"time"

	"github.com/Nikhils-G/rashomon/corpus"
	"github.com/Nikhils-G/rashomon/oracle/run/wire"
	"github.com/Nikhils-G/rashomon/reader"
)

// Status is the read-back verdict for one reader, ordered from best to worst
// (rashomon fix keeps the maximum).
type Status uint8

const (
	RealOK   Status = iota // the real program read the file exactly as the model does
	ModelOK                // the real program is not available here; only the model read it
	Mismatch               // the real program read it differently, or its harness failed
)

func (s Status) String() string { return [...]string{"REAL_OK", "MODEL_OK", "MISMATCH"}[s] }

// Result is one reader's verdict. Detail says why (no value bytes); Diff lists
// the differences and may hold value bytes, so callers print it only on request.
type Result struct {
	Reader string
	Status Status
	Detail string
	Diff   []string
}

// Timeout bounds each harness call (a container start included).
var Timeout = 2 * time.Minute

// Check reads file with the harness of every reader in ms, found in dir as
// dir/<reader name>. A reader whose harness is missing or whose --version
// fails is MODEL_OK; any other harness failure is a MISMATCH.
func Check(dir string, file []byte, ms []reader.Machine) []Result {
	var out []Result
	shard, cleanup, err := makeShard("fix", [][]byte{file})
	defer cleanup()
	for _, m := range ms {
		r := Result{Reader: m.Name()}
		h := filepath.Join(dir, m.Name())
		switch {
		case err != nil:
			r.Status, r.Detail = Mismatch, "cannot build the shard: "+err.Error()
		case !Available(h):
			r.Status, r.Detail = ModelOK, "the real program is not available here (harness "+h+")"
		default:
			real, err := read(h, shard, 1, m.Name() == "bash")
			if err != nil {
				r.Status, r.Detail = Mismatch, "harness failed: "+err.Error()
				break
			}
			r.Diff = corpus.DiffOutcomes(real[0], reader.Run(m, file))
			if len(r.Diff) > 0 {
				r.Status, r.Detail = Mismatch, "the real program reads the file differently from the model"
			}
		}
		out = append(out, r)
	}
	return out
}

// Batch reads every file with the one harness h, all in one shard: one call
// in env0 and one in env1, merged as the driver merges them. Outcome i is the
// real reading of files[i]. allowX is true only for bash. Any harness failure
// is an error; check Available first to tell a missing program apart.
func Batch(h string, files [][]byte, allowX bool) ([]reader.Outcome, error) {
	shard, cleanup, err := makeShard("batch", files)
	defer cleanup()
	if err != nil {
		return nil, err
	}
	return read(h, shard, len(files), allowX)
}

// BatchEnv0 is Batch in env0 alone: outcome i is files[i] read in the empty
// environment, with no env1 reading and no merge. tools/fullprog -env0 uses
// it where a full program lets the environment win over the file.
func BatchEnv0(h string, files [][]byte, allowX bool) ([]reader.Outcome, error) {
	shard, cleanup, err := makeShard("batch", files)
	defer cleanup()
	if err != nil {
		return nil, err
	}
	return readEnvs(h, shard, len(files), allowX, "env0")
}

// makeShard writes a shard of files (case ids prefix/0, prefix/1, ...) under
// /dev/shm (or the temp dir). The parent is 0700, so only this user reaches
// the case bytes on the host; the shard itself is 0755 so harness containers
// running as another user can read it through their bind mount.
func makeShard(prefix string, files [][]byte) (string, func(), error) {
	base := "/dev/shm"
	if fi, err := os.Stat(base); err != nil || !fi.IsDir() {
		base = os.TempDir()
	}
	parent, err := os.MkdirTemp(base, "rashomon-real-")
	if err != nil {
		return "", func() {}, err
	}
	cleanup := func() { os.RemoveAll(parent) }
	shard := filepath.Join(parent, "shard")
	if err := os.Mkdir(shard, 0o755); err != nil {
		return "", cleanup, err
	}
	cases := make([]wire.Case, len(files))
	for i, f := range files {
		cases[i] = wire.Case{ID: prefix + "/" + strconv.Itoa(i), File: f, Env1: wire.Env1(f)}
	}
	err = wire.WriteShard(shard, cases)
	return shard, cleanup, err
}

// Available reports whether harness h exists, is executable and answers
// --version.
func Available(h string) bool {
	if fi, err := os.Stat(h); err != nil || fi.Mode()&0o111 == 0 {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), Timeout)
	defer cancel()
	return exec.CommandContext(ctx, h, "--version").Run() == nil
}

// read runs harness h on a shard of n cases in env0 and env1 and merges each
// case. Each call gets Timeout plus 100 ms per case after the first (bulk
// harnesses read about 100 files a second).
func read(h, shard string, n int, allowX bool) ([]reader.Outcome, error) {
	return readEnvs(h, shard, n, allowX, "env0", "env1")
}

// readEnvs reads the shard once per environment and merges the first reading
// with the last: with env0 alone that is env0's reading as it is.
func readEnvs(h, shard string, n int, allowX bool, envs ...string) ([]reader.Outcome, error) {
	rs := make([][]wire.Result, len(envs))
	for i, env := range envs {
		ctx, cancel := context.WithTimeout(context.Background(), Timeout+time.Duration(n-1)*100*time.Millisecond)
		got, err := wire.Run(ctx, h, shard, env, n, allowX)
		cancel()
		if err != nil {
			return nil, err
		}
		rs[i] = got
	}
	out := make([]reader.Outcome, n)
	for i := range out {
		out[i] = merge(rs[0][i], rs[len(rs)-1][i])
	}
	return out, nil
}

// merge is oracle/run's merge of env0 and env1 (docs/PROTOCOL.md): a key with
// the same reading in both is a value or no-value, any difference is Env.
func merge(e0, e1 wire.Result) reader.Outcome {
	o := reader.Outcome{OK: e0.OK || e1.OK, Exec: e0.X || e1.X}
	keys := map[string]bool{}
	for k := range e0.Vars {
		keys[k] = true
	}
	for k := range e1.Vars {
		keys[k] = true
	}
	for k := range keys {
		v0, in0 := e0.Vars[k]
		v1, in1 := e1.Vars[k]
		v := reader.Var{Key: k, Kind: reader.Env}
		switch {
		case e0.OK != e1.OK:
		case in0 && in1 && v0 == nil && v1 == nil:
			v.Kind = reader.NoValue
		case in0 && in1 && v0 != nil && v1 != nil && *v0 == *v1:
			v.Kind, v.Val = reader.Value, *v0
		}
		o.Vars = append(o.Vars, v)
	}
	reader.SortVars(o.Vars)
	return o
}
