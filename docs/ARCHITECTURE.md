# Architecture

One Go module, standard library only (`go 1.22`). The real programs live behind harnesses under `oracle/`; everything a user or `go test` runs is in the root module and needs no network.

## Data flow

```
 corpus/ (generated inputs A, A2, B, C, E)   testdata/hostile/ (family D)   demo.env (family F)
        \___________________________|_______________________________/
                                    v
            oracle/run (driver): shards of case bytes, env0 and env1, each run twice
                                    v
            oracle/harness/<reader>: the seven real programs, pinned, in containers
                                    v
            testdata/real/*.jsonl.gz + digests + quarantine     ledger/<family>.json
                  |                                                    |
                  v                                                    v
   corpus.Replay (go test, tools/replay): models vs real      cmd/ledger -> ledger.json
                                                              cmd/edgecases -> EDGE_CASES.md

 a user's .env -> models/<reader> -> reader.Run -> report/ -> rashomon check
                                                -> prove/  -> certcheck/ -> rashomon prove
```

## Packages

| package | role |
|---|---|
| `reader/` | The contract: `Machine` (`Start`, `Step(state, byte)`, `End`), events (`Begin`, `Byte`, `Commit`, `Exec`, `Reject`, ...), `Outcome`, `Run`, the rule registry and the canonical reader order. States must be comparable values. |
| `models/<reader>/` | One byte state machine per real program: `pydotenv`, `npmdotenv`, `nodeenv`, `compose`, `dockerrun`, `bash`, `systemd`. Each mirrors the upstream parser at the pinned version, names the upstream lines of each rule, and commits Unknown outside the part it models. `models/all` registers all seven. |
| `corpus/` | The input families, the canonical record format and chunk digests, family D and F loaders, and `Replay`, which compares the models with the committed real readings. |
| `report/` | Folds the seven outcomes of a file into per-key groups; escaping, value masking (length and a per-run HMAC fingerprint), text and JSON output. |
| `prove/` | Breadth-first search over tuples of model states for the shortest line every chosen reader reads as one value (`Search`, `Solve`), the smallest conflicting reader sets (`MinimalConflicts`), read-back (`ReadsBack`) and certificates. |
| `certcheck/` | Re-checks an IMPOSSIBLE certificate by stepping the models itself. It does not import `prove/`. Holds a digest of each model's source, so a certificate is bound to the models it was made with. |
| `cmd/rashomon/` | The CLI: `check` and `prove`. Exit codes 0 to 5, values masked unless `--show-values`, values never from argv, input must be a regular file under `--max-bytes`. |
| `tools/replay/` | `go run ./tools/replay`: the replay as a command, with every mismatch shown. |
| `internal/claims/`, `cmd/ledger/`, `cmd/edgecases/` | `ledger.json`, `EDGE_CASES.md` and the README headline table, generated from the records; the tests that hold README.md and CLAIMS.md to them. |
| `oracle/` | Not used by `check` or `prove`. The driver (`oracle/run`, with the wire format in `oracle/run/wire`), the harnesses (`oracle/harness`, `py/`, `js/`, `sh/`, `systemd/`, `goreal/` as its own module), known-answer files (`oracle/kat`) and the pinned images (`oracle/images.lock`). See [PROTOCOL.md](PROTOCOL.md). |

## Invariants

- A model is only ever compared with a real program's reading, never with another model.
- The same model code serves `check` and `prove`: `reader.Run` folds the events, and the prover uses the states as map keys.
- Generated input is never executed on the host; bash runs only in a container where every command is unavailable.
- Every number in README.md comes from `ledger.json` through a claim marker (CLAIMS.md).
