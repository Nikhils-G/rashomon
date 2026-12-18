// Command wasmspike exposes the REAL compose-go v2.9.1 env_file parser and
// docker/cli v29.1.3 pkg/kvfile to JavaScript when built for GOOS=js
// GOARCH=wasm. Upstream code is used verbatim from the module cache; only
// the file is replaced by an in-memory reader.
//
//   - rashomonCompose(bytes Uint8Array, envJSON string) -> JSON string.
//     Same steps as types.Project.WithServicesEnvironmentResolved for one
//     service with one env_file and no environment: entries
//     (https://github.com/compose-spec/compose-go/blob/v2.9.1/types/project.go#L676-L708):
//     dotenv.ParseWithFormat(".env") into an empty map, lookup = project env
//     (project.go#L769-L777 opens the file and calls exactly this).
//   - rashomonDockerRun(bytes Uint8Array, envJSON string) -> JSON string.
//     kvfile.ParseFromReader, the reader half of kvfile.Parse
//     (https://github.com/docker/cli/blob/v29.1.3/pkg/kvfile/kvfile.go#L58-L79),
//     last duplicate wins as in the daemon (see oracle/goreal/main.go).
//
// Result: {"ok":bool,"vars":{b64key:b64value},"err":string}, the goreal wire
// format, base64 so non-UTF-8 bytes survive the JS string boundary.
// It only parses: input bytes are never executed.
package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"io"
	"strings"
	"syscall/js"

	"github.com/compose-spec/compose-go/v2/dotenv"
	"github.com/docker/cli/pkg/kvfile"
	"github.com/sirupsen/logrus"
)

type result struct {
	OK   bool              `json:"ok"`
	Vars map[string]string `json:"vars"`
	Err  string            `json:"err,omitempty"`
}

func readCompose(src []byte, env map[string]string) (map[string]string, error) {
	vars := map[string]string{}
	err := dotenv.ParseWithFormat(bytes.NewReader(src), ".env", vars, func(k string) (string, bool) {
		v, ok := env[k]
		return v, ok
	}, "")
	return vars, err
}

func readDockerRun(src []byte, env map[string]string) (map[string]string, error) {
	lines, err := kvfile.ParseFromReader(bytes.NewReader(src), func(k string) (string, bool) {
		v, ok := env[k]
		return v, ok
	})
	if err != nil {
		return nil, err
	}
	vars := map[string]string{}
	for _, l := range lines {
		k, v, _ := strings.Cut(l, "=")
		vars[k] = v
	}
	return vars, nil
}

// encode runs read and returns the JSON result; bad arguments are reported
// as ok:false with err rather than a JS exception, so callers see one shape.
func encode(read func([]byte, map[string]string) (map[string]string, error), args []js.Value) string {
	out := result{Vars: map[string]string{}}
	if len(args) < 1 || args[0].Type() != js.TypeObject {
		out.Err = "wasmspike: first argument must be a Uint8Array"
	} else {
		src := make([]byte, args[0].Get("length").Int())
		js.CopyBytesToGo(src, args[0])
		env := map[string]string{}
		if len(args) > 1 && args[1].Type() == js.TypeString {
			if err := json.Unmarshal([]byte(args[1].String()), &env); err != nil {
				out.Err = "wasmspike: env: " + err.Error()
			}
		}
		if out.Err == "" {
			vars, err := read(src, env)
			if err != nil {
				out.Err = err.Error()
			} else {
				out.OK = true
				for k, v := range vars {
					out.Vars[base64.StdEncoding.EncodeToString([]byte(k))] = base64.StdEncoding.EncodeToString([]byte(v))
				}
			}
		}
	}
	b, _ := json.Marshal(out)
	return string(b)
}

func main() {
	// compose-go warns per unset variable; the warning never changes the result.
	logrus.SetOutput(io.Discard)
	js.Global().Set("rashomonCompose", js.FuncOf(func(_ js.Value, a []js.Value) any { return encode(readCompose, a) }))
	js.Global().Set("rashomonDockerRun", js.FuncOf(func(_ js.Value, a []js.Value) any { return encode(readDockerRun, a) }))
	select {} // keep the Go runtime alive for JS callers
}
