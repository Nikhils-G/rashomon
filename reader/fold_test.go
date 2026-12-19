// Tests of Run's fold on scripted events (a byte or a commit with no
// assignment open, a drop, a refusal at the end) and of its Batcher path,
// which must read every file exactly as Step does, in chunks of 64 KiB.
package reader

import (
	"strings"
	"testing"
)

// script is a test-only machine: each byte emits the events its table lists
// for it (none for a byte not listed), and End emits end.
type script struct {
	on  map[byte][]Event
	end []Event
}

func (script) Name() string { return "test-script" }
func (script) Start() State { return 0 }
func (m script) Step(s State, b byte, out []Event) (State, []Event) {
	return s, append(out, m.on[b]...)
}
func (m script) End(s State, out []Event) []Event { return append(out, m.end...) }

func TestRunFoldRules(t *testing.T) {
	on := map[byte][]Event{
		'k': {{Op: OpBegin, Key: "K"}},
		'a': {{Op: OpByte, B: 'a'}},
		'b': {{Op: OpBytes, Key: "bc"}},
		'c': {{Op: OpCommit, Kind: Value}},
		'n': {{Op: OpCommit, Kind: NoValue}},
		'd': {{Op: OpDrop}},
		'x': {{Op: OpExec}},
	}
	cases := []struct {
		name string
		src  string
		end  []Event
		want Outcome
	}{
		{"a run of bytes", "kabc", nil, Outcome{OK: true, Vars: []Var{{Key: "K", Val: "abc"}}}},
		{"a byte and a commit with no assignment open change nothing", "kacac", nil, Outcome{OK: true, Vars: []Var{{Key: "K", Val: "a"}}}},
		{"a commit after a drop does not revive it", "kadc", nil, Outcome{OK: true, Vars: []Var{}}},
		{"only a Value keeps its bytes", "kan", nil, Outcome{OK: true, Vars: []Var{{Key: "K", Kind: NoValue}}}},
		{"a refusal at the end keeps Exec and sets nothing", "xkac", []Event{{Op: OpReject}}, Outcome{OK: false, Exec: true}},
	}
	for _, c := range cases {
		if got := Run(script{on, c.end}, []byte(c.src)); !got.Equal(c.want) {
			t.Errorf("%s: got %+v, want %+v", c.name, got, c.want)
		}
	}
}

// stepAll gives a machine the Batcher fast path: StepAll is Step on each byte.
// stepped, when set, counts the bytes StepAll was given.
type stepAll struct {
	Machine
	stepped *int
}

func (m stepAll) StepAll(s State, src []byte, out []Event) (State, []Event) {
	if m.stepped != nil {
		*m.stepped += len(src)
	}
	for _, b := range src {
		s, out = m.Step(s, b, out)
	}
	return s, out
}

// TestBatcherReadsLikeStep: Run through StepAll gives exactly the Outcome of
// Step byte by byte, on files that span two chunks, leave one byte for the
// last chunk, end in a byte that matters, or are refused after a command ran.
func TestBatcherReadsLikeStep(t *testing.T) {
	long := strings.Repeat("A=1\n", 20000)  // 80,000 bytes: two chunks
	chunk := strings.Repeat("A=1\n", 16384) // 65,536 bytes: one full chunk
	for _, src := range []string{"", "@", "A=x", "B=2\nA=1\nB=3\n", "A=@1\n!\n", long + "B=2", long + "@\n!\nC=3\n", chunk + "@", "A=1\n~\n", "A=1\nB=?2\n"} {
		want := Run(lineMachine{}, []byte(src))
		if got := Run(stepAll{Machine: lineMachine{}}, []byte(src)); !got.Equal(want) {
			t.Errorf("%.12q... (%d bytes): StepAll gives %+v, Step gives %+v", src, len(src), got, want)
		}
	}
}

// TestRefusalStopsBatchEarly: a refusal on the first line of a 1 MiB file ends
// the read within the first 64 KiB chunk.
func TestRefusalStopsBatchEarly(t *testing.T) {
	n := 0
	src := "!\n" + strings.Repeat("A=1\n", 1<<18)
	if got := Run(stepAll{lineMachine{}, &n}, []byte(src)); got.OK {
		t.Fatalf("refused file read as %+v", got)
	}
	if n > 64<<10 {
		t.Errorf("stepped %d bytes after a refusal at byte 0, want at most one 64 KiB chunk", n)
	}
}
