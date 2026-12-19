// Command goreal reads every case of a shard with one of the two real Go
// parsers and prints one JSON line per case (wire format: docs/PROTOCOL.md).
//
//   - compose: compose-go v2.9.1 types.Project.WithServicesEnvironmentResolved,
//     the call loader/loader.go#L603 makes for every service. It runs
//     loadEnvFile -> dotenv.ParseWithFormat(".env") -> dotenv/parser.go plus
//     template.Substitute, with the project environment as the lookup
//     (types/project.go#L676-L708).
//   - docker-run: docker/cli v29.1.3 pkg/kvfile.Parse, which docker run
//     --env-file reaches via opts.ReadKVEnvStrings (opts/parse.go#L22-L39,
//     cli/command/container/opts.go#L507), with os.LookupEnv as the lookup,
//     then the NUL check runc applies to the entry kept for each name.
//
// Usage: goreal -reader compose|docker-run <shard-dir> env0|env1
//
// It only parses: case bytes are never executed.
package main

import (
	"bufio"
	"bytes"
	"encoding/base64"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/compose-spec/compose-go/v2/types"
	"github.com/docker/cli/pkg/kvfile"
	"github.com/sirupsen/logrus"
)

// line is one harness output line.
type line struct {
	N    int                `json:"n"`
	OK   bool               `json:"ok"`
	X    bool               `json:"x"`
	Vars map[string]*string `json:"vars"`
	Err  string             `json:"err,omitempty"`
}

// readers maps a reader name to a function that reads one file with lookup env.
// Returned vars are raw bytes; a nil value means "present without value"
// (neither parser produces one, the type just matches the wire format).
var readers = map[string]func(path string, env map[string]string) (map[string]*string, error){
	"compose":    readCompose,
	"docker-run": readDockerRun,
}

func readCompose(path string, env map[string]string) (map[string]*string, error) {
	// One service with one required env_file and no environment: entries, so
	// the lookup is exactly the project environment (env0 empty, env1 the map).
	p := types.Project{
		Environment: types.Mapping(env),
		Services: types.Services{"s": types.ServiceConfig{
			Name:     "s",
			EnvFiles: []types.EnvFile{{Path: path, Required: true}},
		}},
	}
	np, err := p.WithServicesEnvironmentResolved(false)
	if err != nil {
		return nil, err
	}
	return np.Services["s"].Environment, nil
}

func readDockerRun(path string, env map[string]string) (map[string]*string, error) {
	lines, err := kvfile.Parse(path, func(k string) (string, bool) { v, ok := env[k]; return v, ok })
	if err != nil {
		return nil, err
	}
	out := map[string]*string{}
	for _, l := range lines {
		// The CLI sends duplicates as an ordered list; the container sees the last
		// one (checked 19 Dec, docker 29.1.3: FOO=1, FOO=2 -> env holds only FOO=2).
		k, v, _ := strings.Cut(l, "=")
		out[k] = &v
	}
	// The container runtime then refuses to start when the entry it keeps for
	// a name (the last one) holds a NUL, in its name or its value: runc v1.3.4
	// prepareEnv, the runc docker 29.1.3 ships,
	// https://github.com/opencontainers/runc/blob/v1.3.4/libcontainer/env.go#L47-L53
	for k, v := range out {
		if strings.IndexByte(k, 0) >= 0 || strings.IndexByte(*v, 0) >= 0 {
			return nil, fmt.Errorf("invalid environment variable %q: contains nul byte (\\x00)", k)
		}
	}
	return out, nil
}

// readEnv1 parses an env1 file: NAME=VALUE entries separated by NUL.
func readEnv1(path string) (map[string]string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	env := map[string]string{}
	for _, e := range bytes.Split(b, []byte{0}) {
		if len(e) == 0 {
			continue
		}
		k, v, ok := strings.Cut(string(e), "=")
		if !ok {
			return nil, fmt.Errorf("%s: entry without '=': %q", path, e)
		}
		env[k] = v
	}
	return env, nil
}

// runShard reads every case in manifest order and writes one JSON line each.
// An error means an infrastructure failure (missing file, bad manifest).
func runShard(w io.Writer, reader, shard, envName string) error {
	read, ok := readers[reader]
	if !ok {
		return fmt.Errorf("unknown reader %q", reader)
	}
	if envName != "env0" && envName != "env1" {
		return fmt.Errorf("env must be env0 or env1, got %q", envName)
	}
	man, err := os.ReadFile(filepath.Join(shard, "manifest.tsv"))
	if err != nil {
		return err
	}
	bw := bufio.NewWriter(w)
	enc := json.NewEncoder(bw)
	enc.SetEscapeHTML(false)
	for _, row := range strings.Split(strings.TrimSuffix(string(man), "\n"), "\n") {
		if row == "" {
			continue
		}
		ns, _, _ := strings.Cut(row, "\t")
		n, err := strconv.Atoi(ns)
		if err != nil {
			return fmt.Errorf("manifest row %q: %v", row, err)
		}
		path := filepath.Join(shard, "cases", ns+".env")
		// Both parsers report a missing file as a parse error; check first so a
		// broken shard is an infrastructure failure, not ok:false.
		if st, err := os.Stat(path); err != nil {
			return err
		} else if !st.Mode().IsRegular() {
			return fmt.Errorf("%s: not a regular file", path)
		}
		env := map[string]string{}
		if envName == "env1" {
			if env, err = readEnv1(filepath.Join(shard, "env1", ns+".env1")); err != nil {
				return err
			}
		}
		out := line{N: n, Vars: map[string]*string{}}
		vars, err := read(path, env)
		if err != nil {
			out.Err = err.Error()
		} else {
			out.OK = true
			for k, v := range vars {
				var bv *string
				if v != nil {
					s := base64.StdEncoding.EncodeToString([]byte(*v))
					bv = &s
				}
				out.Vars[base64.StdEncoding.EncodeToString([]byte(k))] = bv
			}
		}
		if err := enc.Encode(out); err != nil {
			return err
		}
	}
	return bw.Flush()
}

func main() {
	reader := flag.String("reader", "", "compose or docker-run")
	flag.Parse()
	if flag.NArg() != 2 {
		fmt.Fprintln(os.Stderr, "usage: goreal -reader compose|docker-run <shard-dir> env0|env1")
		os.Exit(2)
	}
	// compose-go warns on stderr for every unset variable; the warning does not
	// change the result, and millions of lines would only slow the run.
	logrus.SetOutput(io.Discard)
	if err := runShard(os.Stdout, *reader, flag.Arg(0), flag.Arg(1)); err != nil {
		fmt.Fprintln(os.Stderr, "goreal:", err)
		os.Exit(1)
	}
}
