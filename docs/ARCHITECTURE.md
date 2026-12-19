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

 a user's .env -> models/<reader> -> reader.Run -> report/ -> rashomon check
                                                -> prove/  -> certcheck/ -> rashomon prove, verify-cert
                                                -> split/, fix/ -> realrun/ -> rashomon split, fix (--real)
```

## Packages

| package | role |
|---|---|
| `reader/` | The contract: `Machine` (`Start`, `Step(state, byte)`, `End`), events (`OpBegin`, `OpByte`, `OpCommit`, `OpDrop`, `OpExec`, `OpStop`, `OpReject`, `OpEnvRefuse`, `OpUnknown`, ...), `Outcome`, `Run`, `Bounded` (`Canon`, which caps held-back buffers for the prover), the rule registry and the canonical reader order. States must be comparable values. |
| `models/<reader>/` | One byte state machine per real program: `pydotenv`, `npmdotenv`, `nodeenv`, `compose`, `dockerrun`, `bash`, `systemd`. Each mirrors the upstream parser at the pinned version, names the upstream lines of each rule, and commits Unknown outside the part it models. Each has a fuzz target. `models/all` registers all seven. |
| `corpus/` | The input families, the canonical record format and chunk digests, family D and F loaders, and `Replay`, which compares the models with the committed real readings and recomputes the digests of chunks kept only as digests. |
| `report/` | Folds the seven outcomes of a file into per-key and file-level groups, and the exit rule of `check` (`Safe`); escaping, value masking (length and a per-run HMAC fingerprint), text and JSON output. |
| `prove/` | Breadth-first search over tuples of model states for the shortest line every chosen reader reads as one value (`Search`, `Solve`, with a quick path for the plain and quoted spellings), the smallest conflicting reader sets (`MinimalConflicts`), read-back (`ReadsBack`), limits (`MaxStates`, `Deadline`) and certificates. Its package comment states the fragment. |
| `certcheck/` | Re-checks an IMPOSSIBLE certificate by stepping the models itself. It does not import `prove/`. It holds a digest of each model's source, so a certificate is bound to the models it was made with, and binds the value with a salted HMAC. |
| `split/` | The fewest files that give every reader its intended values: dynamic programming over every subset of the readers, a group sharing a file only when the whole file reads back for each member, and the IMPOSSIBLE certificates that rule out fewer files. |
| `fix/` | Rewrites only the values that must change, with spellings from `prove/`, keeps every other byte, and reads every file back with the models before it may be written. With `Split`, one file per group from `split/`. |
| `realrun/` | Reads one file back with the real programs through the harnesses (a one-case shard in env0 and env1, merged as the driver merges them) and compares with the model. A missing program is reported, never counted as verified. Used by `fix --real`. |
| `cmd/rashomon/` | The CLI: `check`, `prove`, `verify-cert`, `split`, `fix`, `selftest`, `spot`. Exit codes 0 to 5, values masked unless `--show-values`, values never from argv, input must be a regular file under `--max-bytes` (8 MiB by default). |
| `internal/selftest/` | A copy of part of `testdata/real` (F, A up to length 3, D, with the D fixtures and `demo.env`) embedded in the binary, for `rashomon selftest`. A test keeps it byte-identical to `testdata/real`. |
| `internal/claims/`, `cmd/ledger/`, `cmd/edgecases/` | `ledger.json`, `EDGE_CASES.md` and the README headline table, generated from the records, the ledger fragments and the fixtures; the tests that hold README.md and CLAIMS.md to them. |
| `tools/replay/` | `go run ./tools/replay`: the replay as a command, with every mismatch and differing digest shown. |
| `oracle/run/` | The driver: writes shards (wire format in `oracle/run/wire`), runs the harnesses in env0 and env1 with a pool of workers, merges the readings into canonical records, compares the runs, and writes records, digests, quarantine lists and ledger fragments. With `-compare-models` it also compares every model with every case as it records. |
| `oracle/harness/` | One script per reader with the same interface (`harness <shard> env0\|env1`, `--version`). They call `oracle/py` (python-dotenv), `oracle/js` (npm dotenv, `util.parseEnv`, `node --env-file`), `oracle/goreal` (compose-go and kvfile, its own module), `oracle/systemd` (`load_env_file` through libsystemd-shared) and `oracle/sh` (bash: the worker and the effect reader, run in the sandbox container). `bash-v2` is the bash harness with sandbox v2. |
| `oracle/sh2/` | Sandbox v2 for bash: `noexec/noexec.c` (an LD_PRELOAD library that refuses and marks every exec in bash and its children), its pinned reproducible build (`noexec/build`, `oracle/sandbox2.lock`), the v2 worker, and tests under `-tags real` (known answers, byte-identity with the committed records). |
| `oracle/kat/`, `oracle/katrun/` | Hand-written known answers for each real program, and the test that runs every harness against them (`make kat`, Docker). |
| `oracle/web/` | The live page's Go side, compiled to WebAssembly: `check`, `prove`, `fix` and `split` on the models, plus the real compose-go and docker/cli kvfile parsers called on the bytes in memory. Its own module. |
| `web/` | The live page: one HTML file built by `web/build.sh` (the wasm gzipped and inlined, and npm dotenv's real `parse()` vendored in `web/vendor`), and its tests (`web/test.sh`, a headless check). Columns are labelled REAL CODE or MODEL. |
| `oracle/images.lock` | Every pin the records depend on: image digests, package hashes, module sums, the host systemd library, and each harness's `--version` line. The driver copies it into every ledger fragment. |

## Invariants

- A model is only ever compared with a real program's reading, never with another model.
- The same model code serves `check`, `prove`, `split` and `fix`: `reader.Run` folds the events, and the prover uses the states as map keys.
- Generated input is never executed on the host; bash runs only in its sandbox container (PROTOCOL.md, "Sandbox").
- Every number in README.md comes from `ledger.json` through a claim marker (CLAIMS.md).
