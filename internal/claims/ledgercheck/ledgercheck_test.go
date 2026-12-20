// TestLedgerCurrent, in a package of its own: it replays every committed real
// reading and recomputes the 5,607 length-5 digests from the models (about
// 4 CPU-minutes), so it gets its own go test timeout and internal/claims
// stays quick. ledger.json is written by go run ./cmd/ledger.
package ledgercheck

import (
	"testing"

	"github.com/Nikhils-G/rashomon/internal/claims"
	_ "github.com/Nikhils-G/rashomon/models/all"
	"github.com/Nikhils-G/rashomon/reader"
)

const root = "../../.."

// claim: real-cases, real-a-cases, real-a-max-len, real-d-cases, real-families, real-families-twice, real-quarantined, models-real-readings, models-real-mismatches, models-real-abstentions, hostile-fixtures, hostile-categories, edge-cases-differ, real-digests-matched, real-digests-undecided, real-digests-differ-bash, real-digests-differ-other, real-a5-ranges, real-a5-cases, real-a5-twice-cases, real-a5-quarantined, a5-python-dotenv-matched, a5-python-dotenv-mismatched, a5-python-dotenv-abstained, a5-npm-dotenv-matched, a5-npm-dotenv-mismatched, a5-npm-dotenv-abstained, a5-node-env-file-matched, a5-node-env-file-mismatched, a5-node-env-file-abstained, a5-compose-matched, a5-compose-mismatched, a5-compose-abstained, a5-docker-run-matched, a5-docker-run-mismatched, a5-docker-run-abstained, a5-bash-matched, a5-bash-mismatched, a5-bash-abstained, a5-systemd-matched, a5-systemd-mismatched, a5-systemd-abstained, len5-python-dotenv-matched, len5-python-dotenv-mismatched, len5-python-dotenv-abstained, len5-npm-dotenv-matched, len5-npm-dotenv-mismatched, len5-npm-dotenv-abstained, len5-node-env-file-matched, len5-node-env-file-mismatched, len5-node-env-file-abstained, len5-compose-matched, len5-compose-mismatched, len5-compose-abstained, len5-docker-run-matched, len5-docker-run-mismatched, len5-docker-run-abstained, len5-bash-matched, len5-bash-mismatched, len5-bash-abstained, len5-systemd-matched, len5-systemd-mismatched, len5-systemd-abstained, fuzz-targets-run, fuzz-execs, fuzz-seconds, fuzz-min-seconds, fuzz-crashers, fullprog-compose-cases, fullprog-compose-same, fullprog-compose-differ, fullprog-docker-run-cases, fullprog-docker-run-same, fullprog-docker-run-differ, fullprog-systemd-cases, fullprog-systemd-same, fullprog-systemd-differ, fullprog-node-env-file-cases, fullprog-node-env-file-same, fullprog-node-env-file-differ, fullprog-env0-node-env-file-cases, fullprog-env0-node-env-file-same, fullprog-env0-node-env-file-differ, mutation-mutants, mutation-killed, mutation-survived, mutation-invalid, prover-real-values, prover-real-sets, prover-real-witnesses, prover-real-mismatches, models-real-abstentions-python-dotenv, models-real-abstentions-npm-dotenv, models-real-abstentions-node-env-file, models-real-abstentions-compose, models-real-abstentions-docker-run, models-real-abstentions-bash, models-real-abstentions-systemd, prover-real-impossible, prover-real-undecided, models-all-mismatches, real-r-cases, r-python-dotenv-mismatched, r-python-dotenv-abstained, r-npm-dotenv-mismatched, r-npm-dotenv-abstained, r-node-env-file-mismatched, r-node-env-file-abstained, r-compose-mismatched, r-compose-abstained, r-docker-run-mismatched, r-docker-run-abstained, r-bash-mismatched, r-bash-abstained, r-systemd-mismatched, r-systemd-abstained, real-s-cases, s-python-dotenv-mismatched, s-python-dotenv-abstained, s-npm-dotenv-mismatched, s-npm-dotenv-abstained, s-node-env-file-mismatched, s-node-env-file-abstained, s-compose-mismatched, s-compose-abstained, s-docker-run-mismatched, s-docker-run-abstained, s-bash-mismatched, s-bash-abstained, s-systemd-mismatched, s-systemd-abstained, real-t-cases, t-python-dotenv-mismatched, t-python-dotenv-abstained, t-npm-dotenv-mismatched, t-npm-dotenv-abstained, t-node-env-file-mismatched, t-node-env-file-abstained, t-compose-mismatched, t-compose-abstained, t-docker-run-mismatched, t-docker-run-abstained, t-bash-mismatched, t-bash-abstained, t-systemd-mismatched, t-systemd-abstained, prover-realistic-values, prover-realistic-sets, prover-realistic-witnesses, prover-realistic-mismatches, prover-realistic-impossible, prover-realistic-certified, prover-realistic-undecided
func TestLedgerCurrent(t *testing.T) {
	if testing.Short() {
		t.Skip("replays every committed real reading and recomputes every length-5 digest (about 4 minutes on one core)")
	}
	got, err := claims.Measure(root, reader.All())
	if err != nil {
		t.Fatal(err)
	}
	want, err := claims.LoadLedger(root + "/ledger.json")
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range got {
		if w, ok := want[k]; !ok || w != v {
			t.Errorf("%s: measured %d, ledger.json has %d (present: %v)", k, v, w, ok)
		}
	}
	for k := range want {
		if _, ok := got[k]; !ok {
			t.Errorf("%s: in ledger.json but no longer measured", k)
		}
	}
	if t.Failed() {
		t.Log("run go run ./cmd/ledger, then fix the README numbers internal/claims TestClaims names")
	}
}
