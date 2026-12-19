# Rashomon

**One .env file. Seven programs. Seven different truths.**

Code Olympics Winter 2026, Precision lane. Test command: `go test ./...` (offline, standard library only).

Python, Node, Docker Compose, `docker run`, bash and systemd all load `.env` files, and they do not read them the same way. Rashomon shows what each of seven pinned programs reads from a file. For one key, it either finds a single spelling that every chosen program reads as the intended value, or proves that no such spelling exists and writes a certificate that an independent checker re-verifies.

## The 60-second judge path

```sh
go test -short ./...                   # the offline suite without the slow replays
go run ./cmd/rashomon check demo.env   # the five lines below, as the seven readers see them
```

`make spot` (re-read a random sample with the real programs and compare it with the committed records) is planned and does not exist yet.

## The five lines

Every cell is what the real program read, from the committed records in `testdata/real/F-*.jsonl.gz`. The table is generated from those records, not typed: `go test ./internal/claims -run HeadlineTable -update` rewrites it, and the test fails if it drifts.

<!-- headline:begin -->
| line in `.env` | python-dotenv | npm-dotenv | node-env-file | compose | docker-run | bash | systemd |
|---|---|---|---|---|---|---|---|
| `PASSWORD=p@ss#word$1` | `p@ss#word$1` | `p@ss` | `p@ss` | `p@ss#word$1` | `p@ss#word$1` | depends on the environment | `p@ss#word$1` |
| `PRIVATE_KEY="line1\nline2"` | `line1` *newline* `line2` | `line1` *newline* `line2` | `line1` *newline* `line2` | `line1` *newline* `line2` | `"line1\nline2"` | `line1\nline2` | `line1\nline2` |
| `QUOTED="abc"` | `abc` | `abc` | `abc` | `abc` | `"abc"` | `abc` | `abc` |
| `CMD=$(echo ran-a-command)` | `$(echo ran-a-command)` | `$(echo ran-a-command)` | `$(echo ran-a-command)` | `$(echo ran-a-command)` | `$(echo ran-a-command)` | **runs the command** | `$(echo ran-a-command)` |
| `NOTE=hello # comment` | `hello` | `hello` | `hello` | `hello` | `hello # comment` | `hello` | `hello # comment` |
<!-- headline:end -->

*newline* is a real line break inside the value; `\n` is a backslash followed by `n`. bash reads `$1` in `PASSWORD` as a positional parameter, which is empty in a fresh shell, so its reading depends on how the shell was started. Versions: python-dotenv 1.2.4, npm dotenv 18.0.10, Node 24.19.0, Compose 2.40.3 (compose-go v2.9.1), Docker 29.1.3 (docker/cli `pkg/kvfile`), bash 5.2.21, systemd 255. Image digests and package hashes are in `oracle/images.lock`.

## What it does

`rashomon` below is `go run ./cmd/rashomon`, or the binary from `go build ./cmd/rashomon`. Values are hidden by default: a value prints as its length and a fingerprint that is random per run, so equal values can be matched within one output and nowhere else. `--show-values` prints them, escaped. Values are only ever read from the file, never from the command line.

### check

Runs the seven reader models on a file and groups the readers by what they read, key by key.

```console
$ rashomon check demo.env
check: demo.env
readers: python-dotenv npm-dotenv node-env-file compose docker-run bash systemd
values: hidden; len is the length in bytes, fp matches equal values in this output only (--show-values prints them)

file: differs
  reads it        python-dotenv npm-dotenv node-env-file compose docker-run systemd
  runs a command  bash
CMD: differs
  value len=21 fp=c11811  python-dotenv npm-dotenv node-env-file compose docker-run systemd
  runs a command          bash
NOTE: differs
  value len=5 fp=09ac34   python-dotenv npm-dotenv node-env-file compose bash
  value len=15 fp=21abf6  docker-run systemd
PASSWORD: differs
  value len=11 fp=0cb1a3      python-dotenv compose docker-run systemd
  value len=4 fp=48d2b6       npm-dotenv node-env-file
  depends on the environment  bash
PRIVATE_KEY: differs
  value len=11 fp=ebe149  python-dotenv npm-dotenv node-env-file compose
  value len=14 fp=8143dd  docker-run
  value len=12 fp=9e6540  bash systemd
QUOTED: differs
  value len=3 fp=9f70a8  python-dotenv npm-dotenv node-env-file compose bash systemd
  value len=5 fp=51d1f4  docker-run

5 keys: 0 match, 5 differ, 0 unknown
```

Exit codes: 0 all readers agree, 1 some differ, 2 unreadable input or not a regular file, 3 over `--max-bytes`, 4 usage error. `--json` prints the same as a JSON document, and `--readers a,b` limits the readers.

### prove

Takes the value one reader (`--as`) reads for a key, and searches for one line that every reader in `--for` reads as exactly that value. The answer is SAT with the shortest such line, IMPOSSIBLE with the smallest sets of readers that conflict, or UNDECIDED when a limit is hit (exit 0, 1 and 5).

```console
$ rashomon prove demo.env --key PASSWORD --as python-dotenv --for docker-run,npm-dotenv
prove: demo.env
key: PASSWORD, as python-dotenv reads it (len=11 fp=11e84c)
readers: npm-dotenv docker-run

IMPOSSIBLE: no single line works for all these readers
  minimal conflicting sets:
    npm-dotenv docker-run
  certificate: rashomon.cert.json (one per minimal set, each checked by certcheck)
$ rashomon prove demo.env --key PASSWORD --as python-dotenv --for python-dotenv,npm-dotenv,node-env-file,compose,bash,systemd --show-values
prove: demo.env
key: PASSWORD, as python-dotenv reads it (len=11 fp=bc378d)
readers: python-dotenv npm-dotenv node-env-file compose bash systemd

SAT: every reader reads this line as that value
  line "PASSWORD='p@ss#word$1'"
  shortest over all 256 bytes; 11581 states searched
```

docker run keeps every byte after `=`, so the only lines it reads as `p@ss#word$1` are the value itself and the value plus a trailing CR; npm dotenv cuts both at `#`. The certificate holds the key, the value's length and SHA-256 (never the value), the readers with a digest of each model's source, and the explored states. `prove` re-checks every certificate with `certcheck` before writing it. There is no separate `verify-cert` command yet.

### split and fix

Not built yet. `split` is meant to compute the fewest files that give every reader the intended values, and `fix` to rewrite a file and read it back with the real programs. Neither exists in this version, and nothing else in this README depends on them.

## Why the name

In Kurosawa's 1950 film *Rashomon*, four people describe the same event. Each account is believable, and no two of them agree.

A `.env` file gets the same treatment. Python, Node, Docker Compose, `docker run`, bash and systemd each read the same bytes and come away with a different story about what is inside. For example, `PASSWORD=p@ss#word$1` is read as three different passwords:

| reader | value |
|---|---|
| python-dotenv, Compose, `docker run`, systemd | `p@ss#word$1` |
| npm dotenv, `node --env-file` | `p@ss` |
| bash | `p@ss#word` in a fresh shell, where `$1` is empty |

## How it works

```
                      .env bytes
                          |
                          v
   models/<reader>: one byte state machine per program (reader.Machine)
                          |
                reader.Run -> one Outcome per reader
       (refused? runs a command? each key: value, no value,
        depends on the environment, or unknown)
               |                               |
               v                               v
      report/ -> rashomon check      prove/: search over tuples of model states
                                               |
                                               v
                                     certcheck/: re-checks IMPOSSIBLE -> rashomon prove

   corpus/ (inputs) -> oracle/run (driver) -> oracle/harness/<reader> (the real programs, sandboxed)
                              |
                              v
                      testdata/real (records) -> corpus.Replay: models vs real programs, inside go test
```

Package by package: [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md). How the real programs are run and compared: [docs/PROTOCOL.md](docs/PROTOCOL.md).

## How we know it is correct

The models are checked against the real programs, never against other models or their own output. Every number below is in `ledger.json`, and [CLAIMS.md](CLAIMS.md) names the command that measures it and the test that checks it.

| measured on the committed records | value |
|---|---|
| cases read by the seven real programs, each in two environments | 168,631 <!-- claim:real-cases --> |
| model readings compared with the real readings | 1,180,417 <!-- claim:models-real-readings --> |
| readings where a model disagrees with the real program | 0 <!-- claim:models-real-mismatches --> |
| readings where a model said "unknown" instead of guessing (counted, not compared) | 1,322 <!-- claim:models-real-abstentions --> |
| families recorded twice, with the two runs compared case by case | 3 <!-- claim:real-families-twice --> |
| cases quarantined because the two runs, or the two environments, disagreed | 0 <!-- claim:real-quarantined --> |

`go run ./tools/replay` prints the same comparison with every mismatch, shortest file first.

**Two tiers of "real".** compose-go and docker/cli `pkg/kvfile` are called in-process from Go, npm dotenv and `util.parseEnv` inside the pinned Node image, python-dotenv inside the pinned Python image, and systemd's own `load_env_file` through its shared library. That is the real parser code, not the whole program. bash is the real bash in a container, and Node falls back to the real `node --env-file` for files that are not clean UTF-8. A comparison of the in-process readers with the full programs (`docker compose config`, `docker run`, `node --env-file`, `systemd-run`) is planned and not measured (claim `inprocess-vs-full`, pending).

**The exhaustive bound.** Family A holds every value of length 0 to 5 over 20 hostile symbols. Real readings are committed for every value up to 4 <!-- claim:real-a-max-len --> characters; the full families are pending (claim `models-real-full`).

**The prover.** On small test readers, every SAT and IMPOSSIBLE answer is checked against a brute-force search (`prove TestSAT`, `TestImpossible`). Every SAT line is read back by the models before it is printed. Checking prover answers against the real readings is pending (claim `prover-vs-real`).

**Certificates.** An IMPOSSIBLE answer comes with a certificate that `certcheck` re-checks by stepping the models itself. `certcheck` does not import the prover, and its tests reject tampered certificates: a dropped state, a redirected parent, a changed byte or digest, an injected accepting state.

**Fuzzing and mutation testing** are pending (claims `fuzz` and `mutation`): no numbers until they are measured.

## Threat model

Who gets hurt, and what Rashomon checks:

| situation | what goes wrong | check | exit code |
|---|---|---|---|
| A pull request edits `.env.example`, and CI or a deploy script runs `set -a; . .env` | A line like `X=$(curl ...)` runs a command on the build machine (CWE-78) | `check` marks the line as runs-a-command for bash | 1 |
| A password or token contains `#` | npm dotenv and `node --env-file` cut it at the `#`. The service starts with a shorter secret, or fails to authenticate in one environment only | `check` shows the readers that disagree | 1 |
| Quotes are copied from a dotenv file to `docker run --env-file` | The container gets the quote characters as part of the value | `check` shows the literal quotes | 1 |
| A private key with `\n` escapes | Some readers turn `\n` into a newline and others keep the backslash. TLS or JWT fails in one place only | `check` (`fix --as <reader>` is planned) | 1 |
| One `.env` file feeds both Compose and an app | Compose expands `$VAR`, the app does not | `check` shows "depends on the environment" | 1 |

What Rashomon does **not** defend against:
- secrets stored in the file at all;
- a reader we don't model;
- a version of a reader other than the pinned one;
- behaviour that depends on how the file is loaded rather than how it is parsed (for example, a value that is already set in the environment winning over the file).

## The theorem, and what this does NOT prove

**What IMPOSSIBLE means.** For a key `K`, a value `V` and a set of reader models, `prove` answers IMPOSSIBLE only when there is no byte string `s` such that every model reads the file `K=s`, a line break, `Z=end`, a line break, as exactly `K=V` and `Z=end`, without refusing the file, running a command, stopping, or setting any other key. The certificate is a finite set of tuples of model states that contains the start, is closed under all 256 possible next bytes, and holds no tuple where every reader accepts and no model answer of "unknown". Each model caps the buffers it holds back (`reader.Bounded`), which keeps that set finite.

What this does not prove:

- **IMPOSSIBLE is relative to our models of the readers**, not to the programs themselves. The models are checked against the real programs (counts in the ledger). The proof covers every spelling of any length under those models, and nothing beyond them.
- **IMPOSSIBLE covers spellings where no reader sets the key wrong and then sets it again on a later line.** A spelling in which some reader first reads a wrong value for the key, and a later line overwrites it, is outside the search.
- **The exhaustive check is bounded:** the committed real readings cover every value up to 4 <!-- claim:real-a-max-len --> characters over 20 symbols, plus the hostile fixtures. Longer inputs are covered by the fixtures only, not by exhaustion.
- **Only the pinned versions** (listed in `oracle/images.lock`), and only on Linux.
- **bash is measured in a sandbox where every command is unavailable.** A line that would run a command is reported as running one. We don't model what that command would have printed.

## Edge cases

**Covered:** [EDGE_CASES.md](EDGE_CASES.md) lists all 204 <!-- claim:hostile-fixtures --> hostile fixtures in `testdata/hostile` (ambiguous quoting and expansion, malformed lines, commands, Unicode, CRLF, empty files, size limits), each with its reason and what the seven real programs read. It is generated from the committed records, and `go test ./internal/claims` fails when it is stale.

<a id="not-handled"></a>**Not handled**, each with the test that shows the clean refusal:

| not handled | what happens instead | test |
|---|---|---|
| input a model does not cover (outside its fragment) | the model says "unknown" and `check` prints unknown, never a guess | `report TestBuildGroups`, `models/bash TestUnknownRateFamilyA` |
| a prove question too big for the state limit | UNDECIDED, exit 5 | `cmd/rashomon TestProveUndecided` |
| a file a reader refuses in some environments only (`${C:?msg}`) | every key is "depends on the environment" | `reader TestRunFoldsEvents` |
| what a command in a bash line would have printed | the line is reported as running a command | `models/bash TestVerifiedFacts` |
| files larger than `--max-bytes` (64 MiB by default) | exit 3 | `cmd/rashomon TestMaxBytes` |
| directories, FIFOs, devices, symlink loops | exit 2 | `cmd/rashomon TestNonRegularFiles`, `cmd/rashomon TestFIFO` |

## Existing tools

| tool | what it does well | what Rashomon adds |
|---|---|---|
| [EnvDrift](https://github.com/dhjohan/EnvDrift) | Go CLI and GitHub Action; links compose-go and kvfile as Go code, with adapters for Node and Python dotenv certified against oracles; text, JSON and SARIF output | bash and systemd as readers; a spelling that works for a set of readers, or a checked proof that none exists |
| [env-twinread](https://github.com/wsx5031060310guy/env-twinread) | runs the real installed parsers (python-dotenv, `util.parseEnv`, npm dotenv, `docker compose config`, kubectl) on your own file and labels each kind of difference | bash, `docker run` and systemd, and a proof of impossibility where env-twinread only states it. env-twinread runs the real programs on your file; Rashomon runs models on your file, checked against the real programs on its own corpus |
| [adotenv](https://github.com/zeropier/adotenv) | Rust library, linter and language server with five dialect presets, lossless edits, and an encoder that proves a value cannot be written for one dialect | an answer for a set of readers at once, with an independently checked certificate; models checked against the real programs rather than against its own dialect models |
| [MySmartCoPilot .env converter](https://mysmartcopilot.com/tools/env-file-converter) | web tool that converts between many formats and writes a file quoted for one chosen target | pinned versions, a published comparison with the real programs, and an answer for several readers at once |

Rashomon has no SARIF output, editor integration or format conversion.

## How to run

```sh
go test ./...                                  # everything, offline
go test -short ./...                           # without the slow replays
go run ./cmd/rashomon check demo.env           # or: go build ./cmd/rashomon && ./rashomon check demo.env
go run ./cmd/rashomon prove demo.env --key PASSWORD --as python-dotenv
docker run --rm --network none -v "$PWD":/src -w /src golang:1.27 go test ./...   # no Go on the host, no network
```

Regenerating the generated files:

```sh
go run ./cmd/ledger        # ledger.json, from ledger/*.json, testdata/real and a replay of the models
go run ./cmd/edgecases     # EDGE_CASES.md
go test ./internal/claims -run HeadlineTable -update   # the table of the five lines in this README
make kat                   # every real harness against its known answers (needs Docker and the pinned images)
make slice                 # re-record the committed real readings (Docker; slow)
```

## Key decisions

- **Go, not Rust.** compose-go and docker/cli's `kvfile` are Go, so the real parsers run in-process from the same language, and the `docker run` model is diffed against a verbatim copy of kvfile inside `go test`. The root module uses only the standard library, builds one static binary, and the suite runs offline.
- **Models as byte state machines.** Each reader is a `Step(state, byte)` function over a comparable state. `check` folds its events, and the prover uses the same states as map keys to search every spelling. One model serves both, so what `check` shows and what `prove` proves come from the same code.
- **The real programs are the oracle.** Pinned versions, run by harnesses in containers, recorded twice in two environments. A model is only ever compared with a real program's reading.
- **bash in a sandbox where every command is unavailable.** No network, a read-only root, an empty `PATH`, and every builtin the harness does not need disabled. A command is detected when bash tries to run it, and it never runs. `.env` input is never executed on the host.
- **Values masked.** Length and a per-run fingerprint by default, values never taken from argv, every key and value escaped before it reaches the terminal.

## How AI tools were used

AI coding agents wrote most of the code, working from the upstream sources at the pinned versions and from written specs. Every model is checked against the real programs, never against model output. The author reviewed the code. The private working notes are not in the repository.

## Licence note for upstream code

- `models/dockerrun/kvfile_ref_test.go` contains `parseKeyValueFile` copied verbatim from docker/cli v29.1.3 `pkg/kvfile/kvfile.go` (Apache-2.0, Copyright Docker, Inc.), used only in tests.
- `models/npmdotenv/testdata/upstream.env` and `upstream-multiline.env` are the test fixtures of motdotla/dotenv v18.0.10 (BSD-2-Clause).
- `models/nodeenv/testdata/valid.env` is Node.js v24.19.0 `test/fixtures/dotenv/valid.env` (MIT).
- `oracle/goreal` links compose-go v2.9.1 and docker/cli v29.1.3 (both Apache-2.0) as Go modules pinned by `go.sum`; they are not vendored.
