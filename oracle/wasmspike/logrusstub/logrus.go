// Package logrus is a no-op stand-in for github.com/sirupsen/logrus, used
// only by go.stub.mod to measure the .wasm size without the real logger.
// It covers the two symbols this build reaches: compose-go template.go#L209
// (https://github.com/compose-spec/compose-go/blob/v2.9.1/template/template.go#L209)
// and SetOutput in main.go. Warnings never change a parse result.
package logrus

import "io"

func Warnf(string, ...any) {}

func SetOutput(io.Writer) {}
