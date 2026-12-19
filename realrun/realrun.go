// Package realrun reads a file back with the real programs, through the
// harness scripts of oracle/harness (docs/PROTOCOL.md "Harness wire format"):
// a one-case shard is read in env0 and env1, the two readings are merged as
// the driver merges them, and the result is compared with the model's reading
// of the same file. The harnesses only parse; bash runs in its sandbox
// container. Nothing here executes the file on the host.
package realrun

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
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
	shard, cleanup, err := makeShard(file)
	defer cleanup()
	for _, m := range ms {
		r := Result{Reader: m.Name()}
		h := filepath.Join(dir, m.Name())
		switch {
		case err != nil:
			r.Status, r.Detail = Mismatch, "cannot build the shard: "+err.Error()
		case !available(h):
			r.Status, r.Detail = ModelOK, "the real program is not available here (harness "+h+")"
		default:
			real, err := read(h, shard, m.Name() == "bash")
			if err != nil {
				r.Status, r.Detail = Mismatch, "harness failed: "+err.Error()
				break
			}
			r.Diff = corpus.DiffOutcomes(real, reader.Run(m, file))
			if len(r.Diff) > 0 {
				r.Status, r.Detail = Mismatch, "the real program reads the file differently from the model"
			}
		}
		out = append(out, r)
	}
	return out
}

// makeShard writes a one-case shard under /dev/shm (or the temp dir). The
// parent is 0700, so only this user reaches the case bytes on the host; the
// shard itself is 0755 so harness containers running as another user can read
// it through their bind mount.
func makeShard(file []byte) (string, func(), error) {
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
	err = wire.WriteShard(shard, []wire.Case{{ID: "fix/0", File: file, Env1: wire.Env1(file)}})
	return shard, cleanup, err
}

func available(h string) bool {
	if fi, err := os.Stat(h); err != nil || fi.Mode()&0o111 == 0 {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), Timeout)
	defer cancel()
	return exec.CommandContext(ctx, h, "--version").Run() == nil
}

func read(h, shard string, allowX bool) (reader.Outcome, error) {
	var rs [2]wire.Result
	for i, env := range []string{"env0", "env1"} {
		ctx, cancel := context.WithTimeout(context.Background(), Timeout)
		got, err := wire.Run(ctx, h, shard, env, 1, allowX)
		cancel()
		if err != nil {
			return reader.Outcome{}, err
		}
		rs[i] = got[0]
	}
	return merge(rs[0], rs[1]), nil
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
