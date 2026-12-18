# Claims

Every claim README.md makes is a row here: an id, the claim in one sentence, the command that measures it, and the test that checks it.

- **number**: the value is in `ledger.json`, which `go run ./cmd/ledger` writes from the driver's fragments in `ledger/*.json`, the records in `testdata/real`, the fixtures in `testdata/hostile` and a replay of the models. A number in README.md carries the marker `<!-- claim:ID -->` right after it.
- **fact**: a statement without a number, checked by the named test.
- **pending**: not measured yet. A pending claim has no value in `ledger.json`, and README.md must not state a number for it.

`go test ./internal/claims` (TestClaims) fails if a README number differs from `ledger.json`, if a README marker names a pending or unknown claim, if a number or fact row names no test or a test that does not exist, or if a test tagged `// claim: ID` has no row naming it. TestLedgerCurrent fails if `ledger.json` is not what `cmd/ledger` measures now.

| id | kind | claim | measured by | checked by |
|---|---|---|---|---|
| `real-families` | number | Families of inputs read by the real programs and committed to `testdata/real`. | `make slice` | `internal/claims TestLedgerCurrent` |
| `real-families-twice` | number | Families whose real readings were taken twice, with the two runs compared case by case. | `make slice` | `internal/claims TestLedgerCurrent` |
| `real-quarantined` | number | Cases whose two real runs differed, or that a real program refused in one environment only (listed in `testdata/real/quarantine-*.json`). | `make slice` | `internal/claims TestLedgerCurrent` |
| `real-cases` | number | Cases whose real readings are committed, each read by the seven real programs in two environments. | `make slice` | `internal/claims TestLedgerCurrent` |
| `real-a-cases` | number | Cases of family A (one value per file) with committed real readings. | `make slice` | `internal/claims TestLedgerCurrent` |
| `real-a-max-len` | number | Every family A value up to this many characters has a committed real reading. | `make slice` | `internal/claims TestLedgerCurrent` |
| `family-a-size` | number | Family A has this many values: every value of length 0 to 5 over 20 symbols. | `go test ./corpus -run FamilyCounts` | `corpus TestFamilyCounts` |
| `real-d-cases` | number | Hostile fixtures with committed real readings. | `make slice` | `internal/claims TestLedgerCurrent` |
| `hostile-fixtures` | number | Named hostile fixtures in `testdata/hostile`, each with a one-line reason. | `go run ./cmd/ledger` | `corpus TestFamilyDFixtures`, `internal/claims TestLedgerCurrent` |
| `hostile-categories` | number | Categories of hostile fixtures. | `go run ./cmd/ledger` | `internal/claims TestLedgerCurrent` |
| `edge-cases-differ` | number | Hostile fixtures that the real programs do not all read the same way. | `go run ./cmd/ledger` | `internal/claims TestLedgerCurrent` |
| `models-real-readings` | number | Reader readings the models were compared with: committed cases times the readers recorded for each. | `go run ./tools/replay` | `internal/claims TestLedgerCurrent` |
| `models-real-mismatches` | number | Readings where a model disagrees with the real program, on the committed records. | `go run ./tools/replay` | `internal/claims TestLedgerCurrent` |
| `models-real-abstentions` | number | Readings where a model said Unknown instead of guessing; they are counted, not compared. | `go run ./tools/replay` | `internal/claims TestLedgerCurrent` |
| `headline-table` | fact | The README headline table is what the real programs read in the committed family F records, generated, never typed. | `make slice` | `internal/claims TestHeadlineTable` |
| `edge-cases-file` | fact | EDGE_CASES.md is generated from the fixtures and the committed family D records, and is current. | `go run ./cmd/edgecases` | `internal/claims TestEdgeCasesCurrent` |
| `claims-ledger` | fact | Every README number equals ledger.json, and every claim row names a test that exists. | `go test ./internal/claims` | `internal/claims TestClaims`, `internal/claims TestClaimsCatchesDrift` |
| `readme-console` | fact | Docs-drift check, not rigour: the README console blocks are what the current binary prints for those commands (fingerprints aside, they are random per run). | `go test ./internal/claims -run ReadmeDemo` | `internal/claims TestReadmeDemo` |
| `models-facts` | fact | Each model reads the five headline lines, and demo.env, as its real program did. | `go test ./models/...` | `models/pydotenv TestFacts`, `models/npmdotenv TestFacts`, `models/nodeenv TestVerifiedFacts`, `models/compose TestFacts`, `models/dockerrun TestDemoFile`, `models/bash TestVerifiedFacts`, `models/systemd TestFacts` |
| `models-kat` | fact | The models agree with the hand-written known answers of the real programs. | `make kat` | `models/pydotenv TestKAT`, `models/systemd TestKAT` |
| `dockerrun-vs-kvfile` | fact | The docker run model equals docker/cli's own kvfile parser (copied for the test) on the generated families. | `go test ./models/dockerrun` | `models/dockerrun TestFamiliesVsKvfile` |
| `prover-brute-force` | fact | On small test readers, every prover answer equals a brute-force search. | `go test ./prove` | `prove TestSAT`, `prove TestImpossible`, `prove TestMinimalConflicts` |
| `g1-password` | fact | PASSWORD=p@ss#word$1 can be written as 'p@ss#word$1' for the six readers other than docker-run, and {docker-run, npm-dotenv} is IMPOSSIBLE with a certificate certcheck accepts. | `go test ./prove -run G1` | `prove TestG1`, `cmd/rashomon TestProveImpossible` |
| `cert-tamper` | fact | certcheck rejects every tampered certificate in its test set, including one with an accepting state injected. | `go test ./certcheck` | `certcheck TestHonestAndTampered`, `certcheck TestInjectedAcceptingState` |
| `certcheck-independent` | fact | certcheck does not import the prover. | `go test ./internal/claims -run Certcheck` | `internal/claims TestCertcheckIndependent` |
| `values-masked` | fact | Without --show-values, no value bytes appear in the output, in any encoding. | `go test ./cmd/rashomon` | `cmd/rashomon TestNoValueBytesWithoutShowValues` |
| `terminal-safe` | fact | Hostile keys, values and file names cannot put control characters on the terminal. | `go test ./cmd/rashomon` | `cmd/rashomon TestTerminalInjection` |
| `models-real-full` | pending | Every generated family (A, A2, B, C, E) has real readings and the models match them. | `make certify` | none yet |
| `prover-vs-real` | pending | Prover answers agree with the real readings for every short value and every set of readers. | not built | none yet |
| `inprocess-vs-full` | pending | The in-process readers (compose-go, kvfile, util.parseEnv, the systemd library call) read the same as the full programs. | not built | none yet |
| `fuzz` | pending | Fuzzing of the models and the prover finds no open crasher. | not built | none yet |
| `mutation` | pending | Mutation testing: share of model mutants the tests kill. | not built | none yet |
| `split-minimal` | pending | split writes the fewest files, checked against brute force over every partition of the readers. | not built | none yet |
| `fix-readback` | pending | Every file fix writes is read back by the seven real programs exactly. | not built | none yet |
| `spot` | pending | `make spot` re-reads a random sample with the real programs and compares it with the records. | not built | none yet |
