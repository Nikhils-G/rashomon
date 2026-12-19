// Tests of Expand, the OpBytes-to-OpByte expansion the shared checks use.
package modeltest

import (
	"reflect"
	"testing"

	"github.com/Nikhils-G/rashomon/reader"
)

func TestExpand(t *testing.T) {
	in := []reader.Event{
		{Op: reader.OpBegin, Key: "K", Rule: "r/a"},
		{Op: reader.OpBytes, Key: "xy", Rule: "r/b"},
		{Op: reader.OpByte, B: 'z', Rule: "r/c"},
		{Op: reader.OpBytes, Rule: "r/d"},
		{Op: reader.OpCommit, Kind: reader.Value, Rule: "r/e"},
	}
	want := []reader.Event{
		{Op: reader.OpBegin, Key: "K", Rule: "r/a"},
		{Op: reader.OpByte, B: 'x', Rule: "r/b"},
		{Op: reader.OpByte, B: 'y', Rule: "r/b"},
		{Op: reader.OpByte, B: 'z', Rule: "r/c"},
		{Op: reader.OpCommit, Kind: reader.Value, Rule: "r/e"},
	}
	if got := Expand(in); !reflect.DeepEqual(got, want) {
		t.Fatalf("Expand = %v, want %v", got, want)
	}
}
