# Architecture

One Go module, standard library only (`go 1.22`). The real programs live behind harnesses under `oracle/`; everything a user or `go test` runs is in the root module and needs no network. `oracle/goreal` and `oracle/web` are separate modules, because they link compose-go and docker/cli.

## Data flow

```
 corpus/ (generated inputs A, A2, B, C, E)   testdata/hostile/ (family D)   demo.env (family F)
        \___________________________|_______________________________/
                                    v
            oracle/run (driver): shards of case bytes, env0 and env1, run twice (or every Nth shard twice)
                                    v
            oracle/harness/<reader>: the seven real programs, pinned, in containers
                                    v
   testdata/real/*.jsonl.gz + digests + quarantine      ledger/<family>.json, ledger/len5/<range>/A.json
                  |                                                    |
                  v                                                    v
   corpus.Replay (go test, tools/replay): models vs real      cmd/ledger -> ledger.json
   internal/selftest (embedded copy) -> rashomon selftest     cmd/edgecases -> EDGE_CASES.md
   rashomon spot: a sample re-read by the real programs

 a user's .env -> models/<reader> -> report.readAll (a copy of reader.Run's fold) -> report/ -> rashomon check
                                 -> reader.Run, prove/  -> certcheck/ -> rashomon prove, verify-cert
                                 -> split/, fix/ -> realrun/ -> rashomon split, fix (--real)
```

## Packages

| package | role |
|---|---|
| `reader/` | The contract: `Machine` (`Start`, `Step(state, byte)`, `End`), events (`OpBegin`, `OpByte`, `OpCommit`, `OpDrop`, `OpExec`, `OpStop`, `OpReject`, `OpEnvRefuse`, `OpUnknown`, ...), `Outcome`, `Run`, `Bounded` (`Canon`, which caps held-back buffers for the prover), the rule registry and the canonical reader order. States must be comparable values. |
| `models/<reader>/` | One byte state machine per real program: `models/pydotenv`, `models/npmdotenv`, `models/nodeenv`, `models/compose`, `models/dockerrun`, `models/bash`, `models/systemd`. Each mirrors the upstream parser at the pinned version, names the upstream lines of each rule in its `rules.go` (checked by the model tests and printed by `rashomon explain`), and commits Unknown outside the part it models. Each has a fuzz target. `models/all` registers all seven. |
| `models/internal/modeltest/` | Test helpers every model's tests share: `StepAll` must produce exactly the events of `Step` byte by byte, and reading is deterministic. Not used outside tests. |
| `corpus/` | The input families, the canonical record format and chunk digests, family D and F loaders, and `Replay`, which compares the models with the committed real readings and recomputes the digests of chunks kept only as digests. |
| `report/` | Folds the seven readings of a file into per-key and file-level groups, and the exit rule of `check` (`Safe`); escaping, value masking (length and a per-run HMAC fingerprint), text and JSON output. It does not call `reader.Run`: `readAll` is a copy of `Run`'s fold that keeps every commit in order and leaves the per-key map and the sort to `Build`, which does them once for all readers (on a file of a million keys they were most of the time of `check`). `TestReadAllIsRun` holds `readAll` to `reader.Run`. |
| `report/reporttest/` | Test-only toy readers (`KEY=VALUE` lines with switches that reproduce the kinds of disagreement real readers have), for the report and CLI tests. They model no real program. |
| `explain/` | The core of `rashomon explain`, shared by the CLI and the browser page (`oracle/web`): for one key, each reader's reading (the same order and words as `report.Build`) and the model events behind it, each with its rule text and upstream permalink (`reader.RuleFor`); text and JSON output. |
| `prove/` | Breadth-first search over tuples of model states for the shortest line every chosen reader reads as one value (`Search`, `Solve`, with a quick path for the plain and quoted spellings), the smallest conflicting reader sets (`MinimalConflicts`), read-back (`ReadsBack`), limits (`MaxStates`, `Deadline`) and certificates. Its package comment states the fragment. |
| `certcheck/` | Re-checks an IMPOSSIBLE certificate by stepping the models itself. It does not import `prove/`. It holds a digest of each model's source, so a certificate is bound to the models it was made with, and binds the value with a salted HMAC. |
| `split/` | The fewest files that give every reader its intended values: dynamic programming over every subset of the readers, from the prover's answers per key (`Analyze`), and the IMPOSSIBLE certificates that rule out fewer files. `MinimumFits` takes a `fits` callback that may refuse a group; split itself reads no file back (`Minimum`, which is `MinimumFits` with `fits` nil, does none). |
| `fix/` | Rewrites only the values that must change, with spellings from `prove/`, keeps every other byte, and reads every file back with the models before it may be written. With `Split`, one file per group from `split/`: its `fits` callback builds the whole file for a group and reads it back for every member, so a group shares a file only when the whole file reads back, a line that is not an assignment included. `rashomon split` runs this path too. |
| `realrun/` | Reads one file back with the real programs through the harnesses (a one-case shard in env0 and env1, merged as the driver merges them) and compares with the model. A missing program is reported, never counted as verified. Used by `fix --real`. |
| `cmd/rashomon/` | The CLI: `check`, `explain`, `prove`, `verify-cert`, `split`, `fix`, `selftest`, `spot`. Exit codes 0 to 5, values masked unless `--show-values`, values never from argv, input must be a regular file under `--max-bytes` (8 MiB by default). |
| `internal/mask/` | Which key names the outputs hide like values (check, fix, split and the page): a name inside another key's value, a name no reader gives a value, and any name on a line between `-----BEGIN ` and `-----END ` (`cmd/rashomon TestKeyNamesInsideValuesMasked`, `TestPEMBodyMasked`). |
| `internal/selftest/` | A copy of part of `testdata/real` (F, A up to length 3, D, with the D fixtures and `demo.env`) embedded in the binary, for `rashomon selftest`. A test keeps it byte-identical to `testdata/real`. |
| `internal/claims/`, `cmd/ledger/`, `cmd/edgecases/` | `ledger.json`, `EDGE_CASES.md` and the README headline table, generated from the records, the ledger fragments and the fixtures; the tests that hold README.md and CLAIMS.md to them. |
| `internal/claims/ledgercheck/` | TestLedgerCurrent alone: `claims.Measure` against `ledger.json`. It replays every committed real reading and recomputes every length-5 digest (about 5 minutes on one CPU, up to 8 on a busy one), so it has a package, and a go test timeout, of its own. |
| `tools/replay/` | `go run ./tools/replay`: the replay as a command, with every mismatch and differing digest shown. |
| `tools/provereal/` | `go run ./tools/provereal`: reads prover answers back with the real programs (claims `prover-vs-real` and `prover-realistic-vs-real`), through the harnesses. |
| `tools/sparse/` | `go run ./tools/sparse`: cuts sparse record files from full length-5 records: per case, only the real readings where today's model abstains or disagrees, so replay can check every case of a digest-only chunk. |
| `tools/dollar5/` | `go run ./tools/dollar5`: re-reads every length-5 case whose value holds `$$` with sandbox v2 (a new process id for every env1 shell) and rewrites those readings and the digests of the chunks they touch. |
| `tools/fullprog/` | `go run ./tools/fullprog`: reads a sample (every D fixture, F, and spread A cases) with the in-process harnesses and with the full programs in `oracle/fullprog/` (`docker compose config`, `docker run --env-file`, `node --env-file`, `systemd-run`), and counts where they differ (claim `inprocess-vs-full`). |
| `tools/fuzzrun/` | `go run ./tools/fuzzrun -fuzztime 4m`: runs every fuzz target of the module one at a time (`-parallel 2`, nice 10) and writes one fragment per target to `ledger/fuzz/<pkg>.<Target>.json`: execs, new inputs, crashers, corpus sizes (claim `fuzz`). |
| `tools/mutate/` | `go run ./tools/mutate`: mutation testing of `reader/`, `prove/` and `certcheck/`. One change at a time (a swapped operator, a flipped boolean, an integer literal plus one, a negated condition) in a copy of one non-test file, applied with `go test -overlay` so the tree is never edited, then that package's own `-short` tests. Writes `ledger/mutation/<pkg>.json`: mutants killed, timed out, survived and invalid, and every survivor with its reason from `ledger/mutation/survivors.json` (claim `mutation`). |
| `oracle/run/`, `oracle/run/wire` | The driver: writes shards (wire format in `oracle/run/wire`), runs the harnesses in env0 and env1 with a pool of workers, merges the readings into canonical records, compares the runs, and writes records, digests, quarantine lists and ledger fragments. With `-compare-models` it also compares every model with every case as it records. |
| `oracle/harness/` | One script per reader with the same interface (`harness <shard> env0\|env1`, `--version`). They call `oracle/py` (python-dotenv), `oracle/js` (npm dotenv, `util.parseEnv`, `node --env-file`), `oracle/goreal` (compose-go and kvfile, its own module), `oracle/systemd` (`load_env_file` through libsystemd-shared) and `oracle/sh` (bash: the shared shard layout and effect rule; `oracle/sh2/worker` runs in the sandbox container, `oracle/sh/effect` turns its frames into harness lines on the host). |
| `oracle/sh2/` | Sandbox v2 for bash: `noexec/noexec.c` (an LD_PRELOAD library that refuses and marks every exec in bash and its children), its pinned reproducible build (`noexec/build`, `oracle/sandbox2.lock`), the v2 worker (`oracle/sh2/worker`), and tests under `-tags real` (known answers, byte-identity with the committed records). |
| `oracle/kat/`, `oracle/katrun/` | Hand-written known answers for each real program, and the test that runs every harness against them (`make kat`, Docker). |
| `oracle/web/` | The live page's Go side, compiled to WebAssembly: `check`, `prove`, `fix` and `split` on the models, plus the real compose-go and docker/cli kvfile parsers called on the bytes in memory. Its own module. |
| `web/` | The live page: one HTML file built by `web/build.sh` (the wasm gzipped and inlined, and npm dotenv's real `parse()` vendored in `web/vendor`), and its tests (`web/test.sh`, a headless check). Columns are labelled REAL CODE or MODEL. |
| `oracle/images.lock` | Every pin the records depend on: image digests, package hashes, module sums, the host systemd library, and each harness's `--version` line. The driver copies it into every ledger fragment. |

## Invariants

- A model is only ever compared with a real program's reading, never with another model.
- The same model code serves `check`, `prove`, `split` and `fix`: `reader.Run` (and its copy `report.readAll`, held to it by a test) folds the events, and the prover uses the states as map keys. The prover and `certcheck` each fold events their own way too, to kill a path the moment it leaves the fragment; `certcheck` keeps its own copy on purpose, so it does not share code with the search it checks.
- Every Go package directory of the root module is named in this file (`internal/claims TestArchitectureNamesEveryPackage`).
- Generated input is never executed on the host; bash runs only in its sandbox container (PROTOCOL.md, "Sandbox").
- Every number in README.md comes from `ledger.json` through a claim marker (CLAIMS.md).
