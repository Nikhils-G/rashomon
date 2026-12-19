// Tests of the size limits: the ARG_MAX bound on one assignment and the
// read_full_file bound on the whole file.
package systemd

import (
	"strings"
	"testing"

	"github.com/Nikhils-G/rashomon/reader"
)

func unknown(k string) reader.Var { return reader.Var{Key: k, Kind: reader.Unknown} }

// assign is "K=" + 'a' bytes, total bytes in all, then the sentinel line.
func assign(total int) string { return "K=" + strings.Repeat("a", total-2) + "\nZ=end\n" }

// fileOf is the sentinel line, then one comment line, n bytes in all.
func fileOf(n int) string { return "Z=end\n#" + strings.Repeat("#", n-8) + "\n" }

// TestSizeLimits: the real readings in the comments were taken with
// oracle/harness/systemd (libsystemd-shared 255, 8 MiB stack, glibc x86_64).
func TestSizeLimits(t *testing.T) {
	cases := []struct {
		name, src string
		want      reader.Outcome
	}{
		{"assignment at the smallest ARG_MAX-1", assign(maxAssignment), ok(val("K", strings.Repeat("a", maxAssignment-2)), z)},
		{"assignment one byte longer", assign(maxAssignment + 1), ok(unknown("K"), z)},
		// real: K kept with 2,097,149 bytes
		{"assignment at ARG_MAX-1 for an 8 MiB stack", assign(2097151), ok(unknown("K"), z)},
		// real: K dropped, "dropped invalid assignment"
		{"assignment at ARG_MAX for an 8 MiB stack", assign(2097152), ok(unknown("K"), z)},
		{"2.2 MB value", "K=" + strings.Repeat("a", 2200000) + "\nZ=end\n", ok(unknown("K"), z)},
		{"trimmed whitespace does not count", "K=" + strings.Repeat("a", maxAssignment-2) + strings.Repeat(" ", 10) + "\n", ok(val("K", strings.Repeat("a", maxAssignment-2)))},
		{"inner whitespace counts", "K=" + strings.Repeat("a", maxAssignment-3) + "  b\n", ok(unknown("K"))},
		{"a long key counts", strings.Repeat("K", maxAssignment) + "=\n", ok(unknown(strings.Repeat("K", maxAssignment)))},
		{"an invalid name is dropped at any length", "export K=" + strings.Repeat("a", 200000) + "\nZ=end\n", ok(z)},
		{"a later short assignment wins", assign(200000) + "K=b\n", ok(val("K", "b"), z)},
		{"a later long assignment makes the key Unknown", "K=b\n" + assign(200000), ok(unknown("K"), z)},
		{"a NUL still refuses", assign(200000) + "\x00", rejected},
	}
	for _, c := range cases {
		got := reader.Run(m, []byte(c.src))
		if !got.Equal(c.want) {
			t.Errorf("%s: got %.200s, want %.200s", c.name, show(got), show(c.want))
		}
	}
}

// TestFileLimit steps the last bytes of long files from a state whose Size
// says how many bytes came before, so the edges cost no 64 MiB read. Real
// readings: 67,108,863 bytes (READ_FULL_BYTES_MAX) and 67,112,942 bytes are
// read, 67,112,943 bytes are refused (E2BIG).
func TestFileLimit(t *testing.T) {
	for _, c := range []struct {
		size int // file length
		want reader.Outcome
	}{
		{readFullBytesMax, ok(z)},
		{readFullBytesMax + 1, unknownFile(z)},
		{67112942, unknownFile(z)},
		{67112943, unknownFile(z)},
		{refuseFrom - 1, unknownFile(z)},
		{refuseFrom, rejected},
	} {
		tail := []byte("#\nZ=end\n")
		var s reader.State = State{Size: c.size - len(tail)}
		var evs []reader.Event
		for _, b := range tail {
			s, evs = m.Step(s, b, evs)
		}
		evs = m.End(s, evs)
		got := fold(evs)
		if !got.Equal(c.want) {
			t.Errorf("file of %d bytes: got %s, want %s", c.size, show(got), show(c.want))
		}
	}
	if testing.Short() {
		return
	}
	// One whole read, so Run's chunks and StepAll keep the count too.
	if got, want := reader.Run(m, []byte(fileOf(readFullBytesMax+1))), unknownFile(z); !got.Equal(want) {
		t.Errorf("64 MiB file: got %s, want %s", show(got), show(want))
	}
}

// fold is reader.Run's fold for the few events of TestFileLimit: one
// assignment at most, no Exec or Stop.
func fold(evs []reader.Event) reader.Outcome {
	o := reader.Outcome{OK: true}
	var cur reader.Var
	for _, e := range evs {
		switch e.Op {
		case reader.OpBegin:
			cur = reader.Var{Key: e.Key}
		case reader.OpByte:
			cur.Val += string(e.B)
		case reader.OpCommit:
			cur.Kind = e.Kind
			o.Vars = append(o.Vars, cur)
		case reader.OpReject:
			return rejected
		case reader.OpUnknown:
			o.Unknown = true
		}
	}
	return o
}

func unknownFile(vs ...reader.Var) reader.Outcome {
	o := ok(vs...)
	o.Unknown = true
	return o
}

// TestCanonZeroesLengths: the counters never reach the prover (see Canon).
func TestCanonZeroesLengths(t *testing.T) {
	s := State{St: stValue, Valid: true, Len: 7, Size: 99}
	if got := m.Canon(s, 10).(State); got != (State{St: stValue, Valid: true}) {
		t.Errorf("Canon kept a length: %+v", got)
	}
}

// TestDeclaresLimits: the limits the prover is told (reader.LineLimited) are
// the model's own: an assignment of MaxLine bytes is read, one more is Unknown.
func TestDeclaresLimits(t *testing.T) {
	var ll reader.LineLimited = Machine{}
	if ll.MaxLine() != maxAssignment || ll.MaxLine() != 131071 || ll.MaxFile() != readFullBytesMax {
		t.Fatalf("MaxLine %d, MaxFile %d", ll.MaxLine(), ll.MaxFile())
	}
	for _, n := range []int{ll.MaxLine(), ll.MaxLine() + 1} {
		v := strings.Repeat("v", n-len("K="))
		got := reader.Run(Machine{}, []byte("K="+v+"\n"))
		want := reader.Var{Key: "K", Kind: reader.Value, Val: v}
		if n > ll.MaxLine() {
			want = unknown("K")
		}
		if !got.OK || len(got.Vars) != 1 || got.Vars[0] != want {
			t.Errorf("assignment of %d bytes: %+v", n, got.Vars)
		}
	}
}
