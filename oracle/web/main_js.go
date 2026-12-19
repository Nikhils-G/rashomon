//go:build js && wasm

// Command web is the wasm half of the browser playground (web/): the
// seven reader models, explain, the prover, split and fix from the root module, plus
// the REAL compose-go and docker/cli kvfile parsers (real.go). It sets one JS
// global, rashomon, whose functions take (Uint8Array, string) and return a
// JSON string (api.go). Bad arguments come back as {"error":...}, never as
// a JS exception.
package main

import (
	"errors"
	"io"
	"syscall/js"

	_ "github.com/Nikhils-G/rashomon/models/all"
	"github.com/sirupsen/logrus"
)

// export wraps f(bytes, text) as a JS function.
func export(f func(src []byte, arg string) string) js.Func {
	return js.FuncOf(func(_ js.Value, args []js.Value) any {
		if len(args) < 1 || args[0].Type() != js.TypeObject {
			return errJSON(errors.New("first argument must be a Uint8Array"))
		}
		src := make([]byte, args[0].Get("length").Int())
		js.CopyBytesToGo(src, args[0])
		arg := ""
		if len(args) > 1 && args[1].Type() == js.TypeString {
			arg = args[1].String()
		}
		return f(src, arg)
	})
}

func main() {
	// compose-go warns once per unset variable; the warning never changes the result.
	logrus.SetOutput(io.Discard)
	api := js.Global().Get("Object").New()
	api.Set("check", export(check))
	api.Set("realCompose", export(func(src []byte, _ string) string { return real(readCompose, src) }))
	api.Set("realDockerRun", export(func(src []byte, _ string) string { return real(readDockerRun, src) }))
	api.Set("compare", export(compare))
	api.Set("prove", export(proveKey))
	api.Set("explain", export(explainKey))
	api.Set("fix", export(func(src []byte, o string) string { return fixFile(src, o, false) }))
	api.Set("split", export(func(src []byte, o string) string { return fixFile(src, o, true) }))
	js.Global().Set("rashomon", api)
	select {} // keep the Go runtime alive for JS callers
}
