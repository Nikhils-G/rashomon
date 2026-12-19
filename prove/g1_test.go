// Gate G1 on the real models: the PASSWORD example of the README. Every SAT
// spelling is read back with reader.Run, every IMPOSSIBLE certificate goes
// through certcheck, and the state counts and times are logged (go test -v).
package prove

import (
	"reflect"
	"testing"
	"time"

	"github.com/Nikhils-G/rashomon/certcheck"
	_ "github.com/Nikhils-G/rashomon/models/all"
	"github.com/Nikhils-G/rashomon/reader"
)

const g1Value = "p@ss#word$1"

func models(t *testing.T, names ...string) []reader.Machine {
	t.Helper()
	var ms []reader.Machine
	for _, n := range names {
		m, ok := reader.Get(n)
		if !ok {
			t.Fatalf("no model %s", n)
		}
		ms = append(ms, m)
	}
	return ms
}

// certified proves IMPOSSIBLE for ms and checks the certificate.
func certified(t *testing.T, value string, ms []reader.Machine) {
	t.Helper()
	t0 := time.Now()
	r := Search("PASSWORD", []byte(value), ms, Limits{})
	t.Logf("%v: %v, %d states, %v", names(ms), r.Status, len(r.Tree.Parent), time.Since(t0))
	if r.Status != Impossible {
		t.Fatalf("%v: got %v (%s), want impossible", names(ms), r.Status, r.Reason)
	}
	c, ok := Certificate("PASSWORD", []byte(value), ms, r)
	if !ok {
		t.Fatal("no certificate")
	}
	if err := certcheck.Check(c, []byte(value)); err != nil {
		t.Fatalf("certcheck rejects the prover's certificate: %v", err)
	}
}

func TestG1(t *testing.T) {
	if testing.Short() {
		t.Skip("about 5 s")
	}
	six := models(t, "python-dotenv", "npm-dotenv", "node-env-file", "compose", "bash", "systemd")
	t0 := time.Now()
	r := Solve("PASSWORD", []byte(g1Value), six, Limits{MaxStates: 100_000})
	t.Logf("six readers: %v %q over %d-byte alphabet (0 = all), %d states, %v", r.Status, r.Spelling, len(r.Alphabet), len(r.Tree.Parent), time.Since(t0))
	if r.Status != SAT || r.Alphabet != nil || string(r.Spelling) != "'"+g1Value+"'" {
		t.Fatalf("six readers: got %v %q (%s)", r.Status, r.Spelling, r.Reason)
	}
	for _, m := range six {
		if !ReadsBack("PASSWORD", []byte(g1Value), r.Spelling, []reader.Machine{m}) {
			t.Errorf("%s does not read the spelling back", m.Name())
		}
	}

	// docker-run reads both v and v+"\r" as v (bufio drops one '\r' before
	// '\n'), and npm-dotenv reads neither as v: that is the whole conflict.
	dr, npm := models(t, "docker-run")[0], models(t, "npm-dotenv")[0]
	for _, s := range []string{g1Value, g1Value + "\r"} {
		if !ReadsBack("PASSWORD", []byte(g1Value), []byte(s), []reader.Machine{dr}) {
			t.Errorf("docker-run does not read %q as the value", s)
		}
		if ReadsBack("PASSWORD", []byte(g1Value), []byte(s), []reader.Machine{npm}) {
			t.Errorf("npm-dotenv reads %q as the value", s)
		}
	}
	certified(t, g1Value, []reader.Machine{dr, npm})
	certified(t, g1Value, reader.All())

	t0 = time.Now()
	c := MinimalConflicts("PASSWORD", []byte(g1Value), reader.All(), Limits{MaxStates: 100_000})
	var sets [][]string
	for _, s := range c.Minimal {
		sets = append(sets, names(pick(reader.All(), s)))
	}
	t.Logf("all seven: minimal conflicts %v, undecided %v, %v", sets, c.Undecided, time.Since(t0))
	if len(c.Undecided) != 0 || len(c.Minimal) == 0 {
		t.Fatalf("minimal conflicts: %v, undecided %v", sets, c.Undecided)
	}
	for i, s := range c.Minimal {
		ms := pick(reader.All(), s)
		cert, _ := Certificate("PASSWORD", []byte(g1Value), ms, c.Proofs[i])
		if err := certcheck.Check(cert, []byte(g1Value)); err != nil {
			t.Errorf("%v: %v", names(ms), err)
		}
	}
	want := [][]string{{"npm-dotenv", "docker-run"}, {"node-env-file", "docker-run"}, {"docker-run", "bash"}}
	if !reflect.DeepEqual(sets, want) {
		t.Errorf("minimal conflicts %v, want %v", sets, want)
	}
}

func pick(ms []reader.Machine, idx []int) []reader.Machine {
	var out []reader.Machine
	for _, i := range idx {
		out = append(out, ms[i])
	}
	return out
}

// envRefuser is raw, except that a '?' refuses the file in some environments.
type envRefuser struct{ tm }

func (m envRefuser) Step(s reader.State, b byte, out []reader.Event) (reader.State, []reader.Event) {
	st, out := m.tm.Step(s, b, out)
	if b == '?' {
		out = append(out, reader.Event{Op: reader.OpEnvRefuse})
	}
	return st, out
}

func TestEnvRefuseKills(t *testing.T) {
	m := envRefuser{mRaw}
	if r := Search(testKey, []byte("a?"), []reader.Machine{m}, Limits{}); r.Status != Impossible {
		t.Errorf("a?: got %v (%s), want impossible", r.Status, r.Reason)
	}
	if !reflect.DeepEqual(reader.Run(m, []byte("K=a?\nZ=end\n")).Vars, []reader.Var{{Key: "K", Kind: reader.Env}, {Key: "Z", Kind: reader.Env}}) {
		t.Error("reader.Run does not make every key Env")
	}
	if r := Search(testKey, []byte("ab"), []reader.Machine{m}, Limits{}); r.Status != SAT || string(r.Spelling) != "ab" {
		t.Errorf("ab: got %v %q", r.Status, r.Spelling)
	}
}

// TestRealisticSecrets: red-team secrets, one per answer kind, all read back by the real programs.
func TestRealisticSecrets(t *testing.T) {
	all := reader.Names
	for _, c := range []struct {
		value   string
		readers []string
		want    Status
	}{
		{"eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9.eyJzdWIiOiIxMjM0In0.Xk3_9a-Qw", all, SAT},
		{"caf\u00e9-secret-\U0001F511 x", all[:4], SAT},
		{"p@ss#w0rd!%^&*()_+-={}[]|:;<>,.?/~", []string{"npm-dotenv", "docker-run"}, Impossible},
		{"trailing-blank-value ", []string{"compose", "docker-run"}, Impossible},
		{"OOb3zo\u2028hA3MLb\u00dfMq", all, Undecided}, // the npm dotenv model abstains on a bare U+2028
	} {
		ms, v := models(t, c.readers...), []byte(c.value)
		r := Solve("APP_SECRET", v, ms, Limits{MaxStates: 200_000})
		cert, _ := Certificate("APP_SECRET", v, ms, r)
		if r.Status != c.want || (r.Status == SAT && !ReadsBack("APP_SECRET", v, r.Spelling, ms)) || (r.Status == Impossible && certcheck.Check(cert, v) != nil) {
			t.Errorf("%q for %v: %v (%s), want %v", c.value, c.readers, r.Status, r.Reason, c.want)
		}
	}
}
