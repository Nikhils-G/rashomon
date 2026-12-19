// Tests of certcheck on certificates the prover made (prove.Search and
// prove.Certificate): an honest one passes, so the two agree, and every kind
// of tampering fails. certcheck's own TestHonestAndTampered builds its honest
// certificate with the checker's step function; these live here, in an
// external test package, because no file under certcheck/ may import the prover.
package prove_test

import (
	"strings"
	"testing"

	"github.com/Nikhils-G/rashomon/certcheck"
	_ "github.com/Nikhils-G/rashomon/models/all"
	"github.com/Nikhils-G/rashomon/prove"
	"github.com/Nikhils-G/rashomon/reader"
)

const password = "p@ss#word$1"

// proverCert is the prover's certificate that no spelling of value works for
// the readers named.
func proverCert(t *testing.T, key, value string, names ...string) certcheck.Cert {
	t.Helper()
	var ms []reader.Machine
	for _, n := range names {
		m, ok := reader.Get(n)
		if !ok {
			t.Fatalf("no model %s", n)
		}
		ms = append(ms, m)
	}
	r := prove.Search(key, []byte(value), ms, prove.Limits{MaxStates: 100_000})
	c, ok := prove.Certificate(key, []byte(value), ms, r)
	if !ok {
		t.Fatalf("%s=%q %v: %v %s, no certificate", key, value, names, r.Status, r.Reason)
	}
	return c
}

func clone(c certcheck.Cert) certcheck.Cert {
	c.Parent = append([]int32(nil), c.Parent...)
	c.Byte = append([]byte(nil), c.Byte...)
	c.Readers = append([]certcheck.Reader(nil), c.Readers...)
	c.Salt = append([]byte(nil), c.Salt...)
	return c
}

func TestProverCertTampered(t *testing.T) {
	good := proverCert(t, "PASSWORD", password, "docker-run", "npm-dotenv")
	if err := certcheck.Check(good, []byte(password)); err != nil {
		t.Fatalf("honest certificate rejected: %v", err)
	}
	if len(good.Parent) < 3 {
		t.Fatalf("certificate too small to tamper with: %d nodes", len(good.Parent))
	}
	last := len(good.Parent) - 1
	tamper := map[string]func(c *certcheck.Cert){
		"drop a state": func(c *certcheck.Cert) { c.Parent, c.Byte = c.Parent[:last], c.Byte[:last] },
		"redirect a parent": func(c *certcheck.Cert) {
			c.Parent[last] = (c.Parent[last] + 1) % int32(last)
		},
		"change a byte":   func(c *certcheck.Cert) { c.Byte[last] ^= 1 },
		"change a digest": func(c *certcheck.Cert) { c.Readers[1].Digest = strings.Repeat("0", 64) },
		"unknown reader":  func(c *certcheck.Cert) { c.Readers[1].Name = "zsh" },
		"forward parent":  func(c *certcheck.Cert) { c.Parent[1] = int32(last) },
		"no root":         func(c *certcheck.Cert) { c.Parent[0] = 0 },
		"wrong value hmac": func(c *certcheck.Cert) {
			c.ValueMAC = strings.Repeat("a", 64)
		},
		"change the salt": func(c *certcheck.Cert) { c.Salt[0] ^= 1 },
		"short salt": func(c *certcheck.Cert) {
			c.Salt = c.Salt[:8]
			c.ValueMAC = certcheck.ValueMAC(c.Salt, []byte(password))
		},
		"no salt": func(c *certcheck.Cert) {
			c.Salt = nil
			c.ValueMAC = certcheck.ValueMAC(nil, []byte(password))
		},
		"wrong version":     func(c *certcheck.Cert) { c.Version = 1 },
		"lengths differ":    func(c *certcheck.Cert) { c.Byte = c.Byte[:1] },
		"drop every reader": func(c *certcheck.Cert) { c.Readers = nil },
	}
	for name, f := range tamper {
		c := clone(good)
		f(&c)
		if err := certcheck.Check(c, []byte(password)); err == nil {
			t.Errorf("%s: accepted", name)
		} else {
			t.Logf("%s: %v", name, err)
		}
	}
	if err := certcheck.Check(good, []byte("p@ss#word$2")); err == nil {
		t.Error("another value: accepted")
	}
}

// TestProverCertKeyZ: for the key Z (the usual sentinel's) the prover and the
// checker derive the same sentinel, Z0=end, so the prover's certificate passes.
func TestProverCertKeyZ(t *testing.T) {
	c := proverCert(t, "Z", "a b#c", "docker-run", "bash")
	if err := certcheck.Check(c, []byte("a b#c")); err != nil {
		t.Errorf("prover's certificate for Z rejected: %v", err)
	}
}

// TestMeasuredCertificates: the slow cases the prover-vs-real run and the
// judges measured that are IMPOSSIBLE give certificates certcheck accepts,
// with CanonKeys (reader.KeyBounded) on both sides.
func TestMeasuredCertificates(t *testing.T) {
	six := []string{"python-dotenv", "npm-dotenv", "node-env-file", "compose", "bash", "systemd"}
	cases := []struct {
		value string
		names []string
	}{
		{`\`, six},
		{`\`, []string{"python-dotenv", "node-env-file", "compose", "systemd"}},
		{`\`, []string{"node-env-file", "compose", "systemd"}},
		{"a\nb", []string{"docker-run", "systemd"}},
		{password, []string{"docker-run", "npm-dotenv"}},
	}
	for _, c := range cases {
		cert := proverCert(t, "K", c.value, c.names...)
		if err := certcheck.Check(cert, []byte(c.value)); err != nil {
			t.Errorf("%q %v: %d nodes, certcheck says %v", c.value, c.names, len(cert.Parent), err)
		}
	}
}
