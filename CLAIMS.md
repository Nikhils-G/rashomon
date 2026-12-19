# Claims

Every claim README.md makes is a row here: an id, the claim in one sentence, the command that measures it, and the test that checks it.

- **number**: the value is in `ledger.json`, which `go run ./cmd/ledger` writes from the driver's fragments in `ledger/*.json` and `ledger/len5/*/A.json`, the records in `testdata/real`, the fixtures in `testdata/hostile` and a replay of the models. A number in README.md carries the marker `<!-- claim:ID -->` right after it.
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
| `real-a5-ranges` | number | Finished ranges of family A values of length 5 (one ledger fragment each in `ledger/len5/`; their records are kept out of the repo). | `make len5` | `internal/claims TestLedgerCurrent` |
| `real-a5-cases` | number | Family A cases of length 5 read by the seven real programs in two environments, summed over the finished ranges. | `make len5` | `internal/claims TestLedgerCurrent` |
| `real-a5-twice-cases` | number | Of those, the cases whose shards were run twice (every tenth shard) and compared run with run. | `make len5` | `internal/claims TestLedgerCurrent` |
| `real-a5-quarantined` | number | Length-5 cases quarantined because two runs or two environments disagreed. | `make len5` | `internal/claims TestLedgerCurrent` |
| `a5-python-dotenv-matched` | number | Length-5 cases where the python-dotenv model read exactly what the real program read (the driver's record-time comparison). | `make len5` | `internal/claims TestLedgerCurrent` |
| `a5-python-dotenv-mismatched` | number | Length-5 cases where the python-dotenv model and the real program differ. | `make len5` | `internal/claims TestLedgerCurrent` |
| `a5-python-dotenv-abstained` | number | Length-5 cases where the python-dotenv model said Unknown; counted, not compared. | `make len5` | `internal/claims TestLedgerCurrent` |
| `a5-npm-dotenv-matched` | number | Length-5 cases where the npm-dotenv model read exactly what the real program read (the driver's record-time comparison). | `make len5` | `internal/claims TestLedgerCurrent` |
| `a5-npm-dotenv-mismatched` | number | Length-5 cases where the npm-dotenv model and the real program differ. | `make len5` | `internal/claims TestLedgerCurrent` |
| `a5-npm-dotenv-abstained` | number | Length-5 cases where the npm-dotenv model said Unknown; counted, not compared. | `make len5` | `internal/claims TestLedgerCurrent` |
| `a5-node-env-file-matched` | number | Length-5 cases where the node-env-file model read exactly what the real program read (the driver's record-time comparison). | `make len5` | `internal/claims TestLedgerCurrent` |
| `a5-node-env-file-mismatched` | number | Length-5 cases where the node-env-file model and the real program differ. | `make len5` | `internal/claims TestLedgerCurrent` |
| `a5-node-env-file-abstained` | number | Length-5 cases where the node-env-file model said Unknown; counted, not compared. | `make len5` | `internal/claims TestLedgerCurrent` |
| `a5-compose-matched` | number | Length-5 cases where the compose model read exactly what the real program read (the driver's record-time comparison). | `make len5` | `internal/claims TestLedgerCurrent` |
| `a5-compose-mismatched` | number | Length-5 cases where the compose model and the real program differ. | `make len5` | `internal/claims TestLedgerCurrent` |
| `a5-compose-abstained` | number | Length-5 cases where the compose model said Unknown; counted, not compared. | `make len5` | `internal/claims TestLedgerCurrent` |
| `a5-docker-run-matched` | number | Length-5 cases where the docker-run model read exactly what the real program read (the driver's record-time comparison). | `make len5` | `internal/claims TestLedgerCurrent` |
| `a5-docker-run-mismatched` | number | Length-5 cases where the docker-run model and the real program differ. | `make len5` | `internal/claims TestLedgerCurrent` |
| `a5-docker-run-abstained` | number | Length-5 cases where the docker-run model said Unknown; counted, not compared. | `make len5` | `internal/claims TestLedgerCurrent` |
| `a5-bash-matched` | number | Length-5 cases where the bash model read exactly what the real program read (the driver's record-time comparison). | `make len5` | `internal/claims TestLedgerCurrent` |
| `a5-bash-mismatched` | number | Length-5 cases where the bash model and the real program differ. | `make len5` | `internal/claims TestLedgerCurrent` |
| `a5-bash-abstained` | number | Length-5 cases where the bash model said Unknown; counted, not compared. | `make len5` | `internal/claims TestLedgerCurrent` |
| `a5-systemd-matched` | number | Length-5 cases where the systemd model read exactly what the real program read (the driver's record-time comparison). | `make len5` | `internal/claims TestLedgerCurrent` |
| `a5-systemd-mismatched` | number | Length-5 cases where the systemd model and the real program differ. | `make len5` | `internal/claims TestLedgerCurrent` |
| `a5-systemd-abstained` | number | Length-5 cases where the systemd model said Unknown; counted, not compared. | `make len5` | `internal/claims TestLedgerCurrent` |
| `a5-only-bash` | fact | Only bash has length-5 mismatches at record time (the comparison the driver makes with the models it was built with), and each fragment lists its first 50 as cases of its own range. | `make len5` | `internal/claims TestLen5OnlyBashMismatches` |
| `a5-bash-today` | pending | This build's bash model compared with every length-5 real reading. The records stay outside the repo, so `go test` cannot make this comparison yet. | `go run ./tools/replay -dir work/len5 -reader bash` | none yet |
| `real-digests-matched` | number | Digest-only chunk digests (one per family, chunk of 4,000 cases and reader) that the models recompute exactly, inside `go test`. | `go run ./tools/replay` | `internal/claims TestLedgerCurrent` |
| `real-digests-undecided` | number | Digest-only chunk digests left undecided because that reader's model said Unknown in some case of the chunk. | `go run ./tools/replay` | `internal/claims TestLedgerCurrent` |
| `real-digests-differ-bash` | number | bash chunk digests the bash model does not reproduce. | `go run ./tools/replay` | `internal/claims TestLedgerCurrent` |
| `real-digests-differ-other` | number | Chunk digests of the other six readers that their models do not reproduce. | `go run ./tools/replay` | `internal/claims TestLedgerCurrent` |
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
| `prover-fragment` | fact | The prover's fragment is as stated: an Unknown never lets a spelling through and turns IMPOSSIBLE into UNDECIDED, a self-referencing spelling (K=${K}) is outside it, and each model's Canon never changes a verdict on short spellings. | `go test ./prove` | `prove TestOpUnknownNeverSAT`, `prove TestSelfReferenceIsOutsideFragment`, `prove TestCanonDifferential` |
| `prove-limits` | fact | prove stops with UNDECIDED (exit 5) at --max-states or --timeout, and prints progress on stderr for a long search. | `go test ./cmd/rashomon` | `cmd/rashomon TestProveUndecided`, `cmd/rashomon TestProveTimeout`, `prove TestDeadline` |
| `prove-exec` | fact | prove refuses a --as reading in which that reader runs a command, or reads Unknown. | `go test ./cmd/rashomon` | `cmd/rashomon TestProveExecAndUnknown` |
| `verify-cert` | fact | verify-cert re-checks the certificates prove --cert wrote against the value in the file, and rejects a tampered one. | `go test ./cmd/rashomon` | `cmd/rashomon TestVerifyCertTampered` |
| `cert-secret` | fact | A certificate stores a salted HMAC of the value, never the value, and is written with mode 0600 to a path that must not exist. | `go test ./certcheck ./cmd/rashomon` | `certcheck TestValueMACIsSalted`, `cmd/rashomon TestCertificateFileIsPrivate` |
| `check-exit` | fact | check exits 0 only when every selected reader reads every key as the same fixed value and none runs a command, refuses the file in any environment, or abstains. | `go test ./cmd/rashomon ./report` | `cmd/rashomon TestCheckRealModels`, `report TestUnknownAndEnvRefusedRows` |
| `split-minimal` | fact | split gives the fewest files: its dynamic programming equals a brute force over every partition of the readers, on generated files. | `go test ./split` | `split TestSplitMatchesBruteForce`, `split TestPartitionCount` |
| `split-whole-file` | fact | split counts a line that is not an assignment: a group shares a file only if the whole file reads back for every member. | `go test ./split ./cmd/rashomon` | `split TestSplitRealModels`, `cmd/rashomon TestSplitBlockingLine` |
| `fix-readback` | fact | fix reads every file back with the models before it may write it, keeps every other byte, and is idempotent. With --real it also reads each file back with the real programs, and writes nothing on a mismatch or when a program is missing (tested with fake harnesses). | `go test ./fix ./cmd/rashomon ./realrun` | `fix TestProperties`, `fix TestWriteFiles`, `cmd/rashomon TestFixReal`, `realrun TestCheck`, `realrun TestMerge` |
| `spot` | fact | `rashomon spot` re-reads a seeded sample of the committed cases with the real programs and fails on any difference from the records (tested with fake harnesses; the real run needs Docker). | `rashomon spot --n 100` | `cmd/rashomon TestSpot`, `cmd/rashomon TestSampleRecords` |
| `selftest` | fact | `rashomon selftest` replays the copy of the real readings embedded in the binary, and that copy is byte-identical to `testdata/real`. | `rashomon selftest` | `cmd/rashomon TestSelftest`, `internal/selftest TestEmbeddedCopiesAreCurrent`, `internal/selftest TestRunReportsMismatches` |
| `input-limit` | fact | Files over --max-bytes (8 MiB by default) are refused from their size alone (exit 3), before any model runs. | `go test ./cmd/rashomon` | `cmd/rashomon TestMaxBytes`, `cmd/rashomon TestHuge100MB` |
| `bash-sandbox-v2` | fact | In sandbox v2 no program can start: every exec attempt, by name or by path, is refused and marked, and v2 reads the committed A records up to length 3, F and every D fixture exactly as v1 did. Needs Docker: `go test -tags real ./oracle/sh2`. | `go test -tags real ./oracle/sh2` | `oracle/sh2 TestKAT`, `oracle/sh2 TestRecords`, `oracle/sh2 TestFamilyD` |
| `fuzz-targets` | fact | Fuzz targets exist for every model, prove, split and fix. No fuzzing campaign is claimed. | `go test -fuzz FuzzRead ./models/bash` (for example) | `internal/claims TestFuzzTargetsExist` |
| `models-real-full` | pending | Every generated family (A to length 5, A2, B, C, E) has real readings and the models match them. | `make certify`, `make len5` | none yet |
| `prover-vs-real` | pending | Every SAT witness the prover finds for the measured values and reader sets is read back exactly by every real program of its set, in both environments: each reads K as exactly the value and Z=end, refuses nothing and runs nothing; every witness was checked. | `nice -n 15 go run ./tools/provereal` | `internal/claims TestProveRealNoMismatches` |
| `prover-real-values` | pending | Values in the prover-vs-real measurement: every family A value up to length 3, the demo.env values as python-dotenv reads them, and 20 secret-shaped values. | `nice -n 15 go run ./tools/provereal` | `internal/claims TestLedgerCurrent` |
| `prover-real-sets` | pending | Reader sets in that measurement: all seven, the six without docker-run, each reader alone, and four pairs. | `nice -n 15 go run ./tools/provereal` | `internal/claims TestLedgerCurrent` |
| `prover-real-witnesses` | pending | SAT witness files of that measurement read back by every real program of their set, in env0 and env1. | `nice -n 15 go run ./tools/provereal` | `internal/claims TestLedgerCurrent` |
| `prover-real-mismatches` | pending | Of those witnesses, the ones some real program read differently from the value the prover targeted. | `nice -n 15 go run ./tools/provereal` | `internal/claims TestLedgerCurrent` |
| `inprocess-vs-full` | pending | The in-process readers (compose-go, kvfile, util.parseEnv, the systemd library call) read the same as the full programs. | not built | none yet |
| `fuzz` | pending | A measured fuzzing campaign of the models, the prover, split and fix finds no open crasher. | not run | none yet |
| `mutation` | pending | Mutation testing: share of model mutants the tests kill. | not built | none yet |
| `fix-real-corpus` | pending | Every file fix writes for a corpus of inputs reads back exactly with the seven real programs. | not built | none yet |
