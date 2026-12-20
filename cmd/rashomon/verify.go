// rashomon verify-cert: re-check the certificates prove --cert wrote, against
// the value FILE holds for --key (package certcheck). The certificate binds
// the value with a salted HMAC, so the value is whichever plain reading of
// --key by some model matches it; the value itself is never printed.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"strings"

	"github.com/Nikhils-G/rashomon/certcheck"
	"github.com/Nikhils-G/rashomon/reader"
	"github.com/Nikhils-G/rashomon/report"
)

// certHint words a certcheck error for the user. The value already matched the
// HMAC, so an error in the node lists means the lists were changed after prove
// wrote them; the other errors (version, digest, readers) already say what differs.
func certHint(err error) string {
	msg := report.Escape(err.Error())
	if strings.HasPrefix(msg, "node ") || strings.HasPrefix(msg, "parent and byte") {
		return "the certificate's search tree was changed after prove wrote it, so it proves nothing (" + msg + "); run rashomon prove --cert again"
	}
	return msg
}

const verifyUsage = `usage: rashomon verify-cert FILE --key K --cert PATH [--max-bytes N]
exit: 0 every certificate is valid, 1 one is not, 2 bad input, 3 over --max-bytes, 4 usage
`

// maxCertBytes bounds the certificate file: a 500,000-state tree is about 6 MB of JSON.
const maxCertBytes = 256 << 20

func runVerifyCert(args []string, stdout, stderr io.Writer) int {
	fl := flag.NewFlagSet("verify-cert", flag.ContinueOnError)
	key := fl.String("key", "", "the key the certificate is about (required)")
	certPath := fl.String("cert", "", "the certificate file prove --cert wrote (required)")
	maxBytes := fl.Int64("max-bytes", defaultMaxBytes, "refuse a FILE larger than this many bytes")
	files, code := parseFlags(fl, args, verifyUsage, stderr)
	if code >= 0 {
		return code
	}
	fail := func(code int, format string, a ...any) int {
		fmt.Fprintf(stderr, "rashomon verify-cert: "+format+"\n", a...)
		return code
	}
	switch {
	case len(files) != 1:
		return fail(exitUsage, "want exactly one FILE, got %d\n%s", len(files), verifyUsage)
	case *key == "" || *certPath == "":
		return fail(exitUsage, "--key and --cert are required\n%s", verifyUsage)
	case *maxBytes <= 0:
		return fail(exitUsage, "--max-bytes must be positive")
	}
	src, code, err := readInput(files[0], *maxBytes)
	if err != nil {
		return fail(code, "%s: %v", report.Escape(files[0]), err)
	}
	body, code, err := readInput(*certPath, maxCertBytes)
	if err != nil {
		return fail(code, "%s: %v", report.Escape(*certPath), err)
	}
	var certs []certcheck.Cert
	if err := json.Unmarshal(body, &certs); err != nil || len(certs) == 0 {
		return fail(exitInput, "%s: not a certificate list written by rashomon prove --cert", report.Escape(*certPath))
	}
	// Every plain reading of the key, with the readers that give it.
	var values [][]byte
	by := map[string][]string{}
	for _, m := range reader.All() {
		if v, err := report.TargetValue(m, src, *key); err == nil {
			if by[string(v)] == nil {
				values = append(values, v)
			}
			by[string(v)] = append(by[string(v)], m.Name())
		}
	}
	if len(values) == 0 {
		return fail(exitInput, "%s: no reader reads %s as a plain value", report.Escape(files[0]), report.KeyText(*key))
	}
	var b strings.Builder
	fmt.Fprintf(&b, "verify-cert: %s\nfile: %s\nkey: %s\n\n", report.Escape(*certPath), report.Escape(files[0]), report.KeyText(*key))
	exit := exitAgree
	for _, c := range certs {
		var rs []string
		for _, r := range c.Readers {
			rs = append(rs, report.Escape(r.Name))
		}
		verdict := "INVALID: the value in the file does not match the certificate's HMAC"
		if string(c.Key) != *key {
			verdict = "INVALID: the certificate is about the key " + report.KeyText(string(c.Key))
		} else {
			for _, v := range values {
				if c.ValueMAC != certcheck.ValueMAC(c.Salt, v) {
					continue
				}
				if err := certcheck.Check(c, v); err != nil {
					verdict = "INVALID: " + certHint(err)
				} else {
					verdict = "valid (the value as " + strings.Join(by[string(v)], " ") + " read it)"
				}
				break
			}
		}
		if !strings.HasPrefix(verdict, "valid") {
			exit = exitDiffer
		}
		fmt.Fprintf(&b, "  {%s}: %s\n", strings.Join(rs, " "), verdict)
	}
	if _, err := io.WriteString(stdout, b.String()); err != nil {
		return exitInput
	}
	return exit
}
