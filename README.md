# Rashomon

**One .env file. Seven programs. They do not agree.** Rashomon shows what seven pinned programs read from a `.env` file, and finds one spelling of a value that a chosen set of them read the same way, or proves, under its models of them, that none exists, with a certificate that a checker independent of the search re-verifies. The models are checked against the real programs only. All 3,368,421 <!-- claim:family-a-size --> values of up to five hostile characters were read by all seven, and the models disagree with 0 <!-- claim:models-all-mismatches --> of those readings; where a model cannot follow a file, it says unknown instead of guessing. On a sample of 2,131 <!-- claim:prover-real-values --> values and 13 <!-- claim:prover-real-sets --> reader sets, the 24,543 <!-- claim:prover-real-witnesses --> lines the prover found were read back by the real programs, and 0 <!-- claim:prover-real-mismatches --> differed.

Code Olympics Winter 2026, Precision lane. Go 1.22 or newer, standard library only in the root module. Test command: `go test ./...` (offline).

**Live page:** https://nikhils-g.github.io/rashomon/ (one HTML file of about 2 MB: the table shows at once, and editing works once the module has loaded; it makes no network request after it loads). The same file is also served at https://188.245.251.229/rashomon/, with its Content-Security-Policy also sent as a header, plus `frame-ancestors 'none'`. Its npm dotenv, compose and docker run columns run the real upstream parser code in the page (npm dotenv 18.0.10 `parse()`, compose-go v2.9.1, and docker/cli v29.1.3 `pkg/kvfile` with runc's NUL check, compiled to WebAssembly), next to our model of each, and a badge says whether the two agree; the python-dotenv, node --env-file, bash and systemd columns are our models only. Its explain panel is `rashomon explain` in the page: each reader's rule text and upstream permalink.

## The judge path (a few minutes)

```sh
go test -short ./...                       # 1 to 2 minutes with a warm build cache; about 4 minutes cold in golang:1.27 with --cpus 1
go run ./cmd/rashomon selftest             # the models against the real readings embedded in the binary (a few seconds)
go run ./cmd/rashomon check --show-values demo.env   # the five lines below, as the seven readers see them; exits 1 on purpose: they differ
go run ./cmd/rashomon prove demo.env --key PASSWORD --as python-dotenv --for docker-run,npm-dotenv --cert pw.cert.json   # IMPOSSIBLE: no line gives docker run and npm dotenv the same password; writes a certificate (exits 1)
go run ./cmd/rashomon verify-cert demo.env --key PASSWORD --cert pw.cert.json   # certcheck, which does not import the search (prove), re-verifies it: valid (prove never writes over a file: delete pw.cert.json to run it again)
go test ./internal/claims/ledgercheck     # replays all committed real readings and recomputes ledger.json, the source of every README number (about 5 minutes on one CPU, up to 8 on a busy one)
go run ./cmd/rashomon spot --n 100         # optional: re-read 100 committed cases with the real programs; needs Linux x86_64, Docker, the pinned images and more (see spot)
```

**No Go?** Binaries for Linux, macOS and Windows (amd64, and arm64 for Linux and macOS) with `SHA256SUMS` are on the [v1.0 release](https://github.com/Nikhils-G/rashomon/releases/tag/v1.0); `rashomon selftest` checks a binary against the real readings it carries.

The full `go test ./...` takes longer: about 27 minutes on one CPU, where it needs `go test -timeout 30m ./...` (see [How long the tests take](#test-times)).

**Contents:** [the five lines](#the-five-lines) · [why the name](#why-the-name) · [what it does](#what-it-does) · [how we know it is correct](#how-we-know-it-is-correct) · [what this does NOT prove](#the-theorem-and-what-this-does-not-prove) · [threat model](#threat-model) · [edge cases](#edge-cases) and [not handled](#not-handled) · [existing tools](#existing-tools) · [key decisions](#key-decisions) · [how AI tools were used](#how-ai-tools-were-used)

## The five lines

Every cell is what the real program read, from the committed records in `testdata/real/F-*.jsonl.gz`. The table is generated from those records, not typed: `go test ./internal/claims -run HeadlineTable -args -update` rewrites it, and the test fails if it drifts.

<!-- headline:begin -->
| line in `.env` | python-dotenv | npm-dotenv | node-env-file | compose | docker-run | bash | systemd |
|---|---|---|---|---|---|---|---|
| `PASSWORD=p@ss#word$1` | `p@ss#word$1` | `p@ss` | `p@ss` | `p@ss#word$1` | `p@ss#word$1` | depends on the environment | `p@ss#word$1` |
| `PRIVATE_KEY="line1\nline2"` | `line1` *newline* `line2` | `line1` *newline* `line2` | `line1` *newline* `line2` | `line1` *newline* `line2` | `"line1\nline2"` | `line1\nline2` | `line1\nline2` |
| `QUOTED="abc"` | `abc` | `abc` | `abc` | `abc` | `"abc"` | `abc` | `abc` |
| `CMD=$(whoami)` | `$(whoami)` | `$(whoami)` | `$(whoami)` | `$(whoami)` | `$(whoami)` | **runs the command** | `$(whoami)` |
| `NOTE=hello # comment` | `hello` | `hello` | `hello` | `hello` | `hello # comment` | `hello` | `hello # comment` |
<!-- headline:end -->

*newline* is a real line break inside the value; `\n` is a backslash followed by `n`. bash reads `$1` in `PASSWORD` as a positional parameter, so its reading depends on how the shell was started. Versions: python-dotenv 1.2.4, npm dotenv 18.0.10, Node 24.19.0, Compose 2.40.3 (compose-go v2.9.1), Docker 29.1.3 (docker/cli `pkg/kvfile`), bash 5.2.21, systemd 255. Image digests and package hashes are in `oracle/images.lock`.

## Why the name

In Kurosawa's 1950 film *Rashomon*, four people describe the same event. Each account is believable, and no two of them agree.

A `.env` file gets the same treatment. Python, Node, Docker Compose, `docker run`, bash and systemd each read the same bytes and come away with a different story about what is inside. For example, `PASSWORD=p@ss#word$1` gets three different readings:

| reader | value |
|---|---|
| python-dotenv, Compose, `docker run`, systemd | `p@ss#word$1` |
| npm dotenv, `node --env-file` | `p@ss` |
| bash | depends on the environment: bash reads `$1` as the shell's first positional parameter, so the value depends on how the shell was started (the record shows it differs between the two environments) |

## What it does

`rashomon` below is `go run ./cmd/rashomon`, or the binary from `go build ./cmd/rashomon` (`go run` reports every exit status other than 0 as 1; build the binary to see the exit codes below) (add `-buildvcs=false` when git refuses the checkout, as it does for a bind mount owned by another user inside a container). Values are hidden by default in every subcommand that reads a file (`check`, `explain`, `prove`, `verify-cert`, `split`, `fix`), on stdout and stderr: a value prints as its length and a fingerprint that is random per run, so equal values can be matched within one output and nowhere else. So does a key name that may be bytes of a secret: a name some reader does not have as a key that occurs inside another key's value, such as the continuation line of a multi-line value, which docker run reads as a key of its own; a name no reader gives a value, such as a line without `=`; and any name on a line between `-----BEGIN ` and `-----END `, so the body of an unquoted multi-line PEM key never prints (`cmd/rashomon TestKeyNamesInsideValuesMasked`, `TestPEMBodyMasked`). `--show-values` prints them, escaped. `fix --stdout` prints the fixed file itself, because that is what it was asked for. Values are only ever read from the file, never from the command line.

Every `console` block below is the output of the current binary, run in a directory holding only `demo.env`: `go test ./internal/claims -run ReadmeDemo` re-runs each command and fails if the output drifted (fingerprints and times aside). The two `text` blocks need Docker and the real programs, so they are recorded output and are not re-run by the test.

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
  value len=9 fp=946d38  python-dotenv npm-dotenv node-env-file compose docker-run systemd
  runs a command         bash
NOTE: differs
  value len=5 fp=da6d0b   python-dotenv npm-dotenv node-env-file compose bash
  value len=15 fp=a5e13a  docker-run systemd
PASSWORD: differs
  value len=11 fp=9b3f26      python-dotenv compose docker-run systemd
  value len=4 fp=4b5527       npm-dotenv node-env-file
  depends on the environment  bash
PRIVATE_KEY: differs
  value len=11 fp=5e85cd  python-dotenv npm-dotenv node-env-file compose
  value len=14 fp=1cc77e  docker-run
  value len=12 fp=4ebff0  bash systemd
QUOTED: differs
  value len=3 fp=c51752  python-dotenv npm-dotenv node-env-file compose bash systemd
  value len=5 fp=4e832d  docker-run

5 keys: 0 match, 5 differ, 0 unknown
```

Exit 0 only when every selected reader reads every key as the same fixed value (the same bytes, or all "no value"), and no selected reader runs a command, refuses the file in any environment, or is unknown; otherwise 1. So `check --readers bash` on `X=$(curl ...)` exits 1 although bash is the only reader. 2 is unreadable input or not a regular file, 3 over `--max-bytes` (8 MiB by default), 4 a usage error. `--json` prints the same as a JSON document, and `--readers a,b` limits the readers.

### explain

For one key, says what each reader model reads, in the same words and masking as `check`, and why: the rule of each model event that built the reading, with the rule's sentence and its permalink into the upstream source at the pinned version. For a value it lists which byte ranges (counted from the start of the value) came from which rule, then the rule that ended the value; for a skipped line, a refusal, a command or an abstention, the rule of that event. Here npm dotenv and node cut `PASSWORD` at `#`, and the lines below name the upstream rule that does it.

```console
$ rashomon explain demo.env --key PASSWORD --readers python-dotenv,npm-dotenv,node-env-file
explain: demo.env
key: PASSWORD
values: hidden; len is the length in bytes, fp matches equal values in this output only (--show-values prints them); byte ranges count from the start of the value

python-dotenv: value len=11 fp=a330f6
  starts     python-dotenv/key (line 2)
             A key is a run of characters other than '=', '#' and whitespace (or a single-quoted run), after an optional 'export ' prefix.
             https://github.com/theskumar/python-dotenv/blob/v1.2.4/src/dotenv/parser.py#L21-L23
  bytes 0-8  python-dotenv/unquoted
             An unquoted value is the rest of the line, cut at whitespace followed by '#', then right-stripped.
             https://github.com/theskumar/python-dotenv/blob/v1.2.4/src/dotenv/parser.py#L125-L127
  byte 9     python-dotenv/interp-literal
             Only ${NAME} and ${NAME:-default} are expanded; anything else with '$' is literal.
             https://github.com/theskumar/python-dotenv/blob/v1.2.4/src/dotenv/variables.py#L5-L15
  byte 10    python-dotenv/unquoted
  ends       python-dotenv/commit
             The binding ends at an optional comment and the end of the line; '=' then blanks then '#' gives an empty value.
             https://github.com/theskumar/python-dotenv/blob/v1.2.4/src/dotenv/parser.py#L164-L171

npm-dotenv: value len=4 fp=7d7699
  starts     npm-dotenv/key (line 2)
             LINE's key ([\w.-]+) is a run of ASCII letters, digits, _ . or -, after a line start and \s* (which may cross lines); (?:\s*=\s*?|:\s+?) then needs '=' or ':' plus one whitespace character to begin the assignment. A line LINE does not match is skipped silently.
             https://github.com/motdotla/dotenv/blob/v18.0.10/lib/main.js#L8
  bytes 0-3  npm-dotenv/unquoted
             LINE's unquoted alternative [^#\r\n]+ takes every character up to the first '#' or line feed; surrounding whitespace is trimmed (L37), and a value that starts and ends with the same quote loses that pair (L43).
             https://github.com/motdotla/dotenv/blob/v18.0.10/lib/main.js#L8
  ends       npm-dotenv/hash
             [^#\r\n]+ cannot take a '#', so an unquoted value ends at its first '#', with or without a space before it, and \s*(?:#.*)? reads the rest of the line as a comment.
             https://github.com/motdotla/dotenv/blob/v18.0.10/lib/main.js#L8

node-env-file: value len=4 fp=7d7699
  starts     node-env-file/key (line 2)
             The key is every byte before the first '=', trimmed; there is no key grammar.
             https://github.com/nodejs/node/blob/v24.19.0/src/node_dotenv.cc#L172-L175
  bytes 0-3  node-env-file/unquoted
             An unquoted value runs to the end of its line.
             https://github.com/nodejs/node/blob/v24.19.0/src/node_dotenv.cc#L273-L300
  ends       node-env-file/hash
             An unquoted value ends at its first '#', with or without a space before it.
             https://github.com/nodejs/node/blob/v24.19.0/src/node_dotenv.cc#L280-L286

PASSWORD: differs
```

The rules are the models' own, so an explanation is as precise as the model's rule ids: a model that ends a value with a general rule (npm dotenv's `unquoted` covers the `#` cut and the end of line alike) names that general rule. Byte ranges never print bytes without `--show-values`. Exit 0 only when every selected reader reads the key as the same fixed value (the same bytes, or all "no value"); otherwise 1, as `check`. `--json` prints the same as a JSON document.

### prove and verify-cert

Takes the value one reader (`--as`) reads for a key, and searches for one line that every reader in `--for` reads as exactly that value. The answer is SAT with the shortest such line within the fragment (below), IMPOSSIBLE with the smallest sets of readers that conflict, or UNDECIDED when `--max-states` or `--timeout` is hit (exit 0, 1 and 5; 2 when `--as` does not read the key as a plain value, as below, or when `--cert` names a file that exists).

```console
$ rashomon prove demo.env --key PASSWORD --as python-dotenv --for python-dotenv,npm-dotenv,node-env-file,compose,bash,systemd --show-values --timeout 2m
prove: demo.env
key: PASSWORD, as python-dotenv reads it (len=11 fp=af077f)
readers: python-dotenv npm-dotenv node-env-file compose bash systemd

SAT: every reader reads this line as that value
  line "PASSWORD='p@ss#word$1'"
  shortest within the fragment, over all 256 bytes; 11581 states searched
$ rashomon prove demo.env --key PASSWORD --as python-dotenv --for docker-run,npm-dotenv --cert pw.cert.json
prove: demo.env
key: PASSWORD, as python-dotenv reads it (len=11 fp=516d55)
readers: npm-dotenv docker-run

IMPOSSIBLE: no single line works for all these readers; the smallest such sets:
    no single line works for {npm-dotenv docker-run}
  certificate: pw.cert.json (one per minimal set, each checked by certcheck)
  the certificate reveals the value: keep it private (written with mode 0600)
$ rashomon verify-cert demo.env --key PASSWORD --cert pw.cert.json
verify-cert: pw.cert.json
file: demo.env
key: PASSWORD

  {npm-dotenv docker-run}: valid (the value as python-dotenv compose docker-run systemd read it)
```

docker run keeps every byte after `=`, so the only lines it reads as `p@ss#word$1` are the value itself and the value plus a trailing CR; npm dotenv cuts both at `#`. Every SAT line is read back by the models before it is printed. `prove` checks every certificate with `certcheck` before it reports IMPOSSIBLE, and `verify-cert` checks a written one again, against the value in the file. A certificate holds the key, a random salt and an HMAC-SHA256 of the value, the readers with a digest of each model's source, and the explored states. Those states spell the bytes of the value up to where the readers part, so a certificate is a secret: it is written with mode 0600, never over an existing file.

`prove` refuses an `--as` reading that is not the file's to give: a key whose reader runs a command, or a model that is unknown.

```console
$ rashomon prove demo.env --key CMD --as bash
rashomon prove: demo.env: bash runs a command while reading the file, so its value of CMD is not the file's to give
```

### split

Finds the fewest files that give every reader the intended value of every key, and why fewer is impossible (each reason is a checked IMPOSSIBLE certificate). A group of readers shares a file only if the whole file reads back for each of them, so a line that is not an assignment counts too.

```console
$ rashomon split demo.env --as python-dotenv
split: demo.env
as: python-dotenv (its reading is the intended value)
readers: python-dotenv npm-dotenv node-env-file compose docker-run bash systemd

minimum: 2 file(s)
  demo.env: python-dotenv npm-dotenv node-env-file compose bash systemd
  demo.env.docker-run: docker-run
    omitted (no reader of this file can hold the value): PRIVATE_KEY

why not fewer files: every layout with fewer than 2 puts one of these in one file
  CMD: no single line works for {docker-run bash} (certificate checked)
  PASSWORD: no single line works for {npm-dotenv docker-run} (certificate checked)
  PASSWORD: no single line works for {node-env-file docker-run} (certificate checked)
  PASSWORD: no single line works for {docker-run bash} (certificate checked)
  PRIVATE_KEY: {docker-run} can never hold the value (certificate checked), {python-dotenv npm-dotenv node-env-file compose bash systemd} can
```

### fix

Rewrites the values that must change, with spellings from `prove`, and keeps every other byte (comments, order, blank lines, line endings), except that an inline comment on a rewritten line moves to its own line just above it. Every file is read back by the models before it can be written; the default is a dry run, `--write` writes, `--stdout` prints. `--write` replaces FILE only if it still holds the bytes that were read, gives every file it writes FILE's mode, owner and group (or writes nothing when it may not), and refuses to replace an existing sibling such as `demo.env.docker-run`, or a FILE with other hard links, unless `--force` is given; a new sibling is created with a link that fails if the name appeared in the meantime (`fix TestWriteFilesKeepsGroup`, `TestWriteFilesHardLinks`, `TestWriteFilesFreshNeverReplaces`). On a CR LF file bash keeps each CR in the value, so fix leaves bash's keys UNDECIDED and says so; `--lf` (fix and split) reads and writes the file with LF line endings instead (`cmd/rashomon TestFixLF`). Without `--split` an IMPOSSIBLE key stops it:

```console
$ rashomon fix demo.env --as python-dotenv
fix: demo.env
as: python-dotenv (its reading is the intended value)
readers: python-dotenv npm-dotenv node-env-file compose docker-run bash systemd
values: hidden (--show-values prints the new lines)

file demo.env: python-dotenv npm-dotenv node-env-file compose docker-run bash systemd
  CMD          IMPOSSIBLE  no single line works for {docker-run bash} (--split gives them separate files)
  NOTE         REWRITTEN   line len=20 fp=624264
  PASSWORD     IMPOSSIBLE  no single line works for {npm-dotenv docker-run}, {node-env-file docker-run}, {docker-run bash} (--split gives them separate files)
  PRIVATE_KEY  IMPOSSIBLE  no single line works for {docker-run} (--split gives them separate files)
  QUOTED       REWRITTEN   line len=10 fp=be4989
  not fixable as one file: an IMPOSSIBLE key stays as it is
nothing written
$ rashomon fix demo.env --as python-dotenv --split
fix: demo.env
as: python-dotenv (its reading is the intended value)
readers: python-dotenv npm-dotenv node-env-file compose docker-run bash systemd
values: hidden (--show-values prints the new lines)
layout: 2 file(s), the minimum

file demo.env: python-dotenv npm-dotenv node-env-file compose bash systemd
  CMD          REWRITTEN   line len=15 fp=85c347
  NOTE         REWRITTEN   line len=20 fp=cb2d60
  PASSWORD     REWRITTEN   line len=22 fp=c05e36
  PRIVATE_KEY  REWRITTEN   line len=25 fp=d760ab
  QUOTED       KEPT
  model read-back: every reader reads every key as intended
  wire it in:
    python-dotenv  dotenv.load_dotenv("demo.env", override=True)
    npm-dotenv     require("dotenv").config({ path: "demo.env", override: true })
    node-env-file  node --env-file=demo.env app.js
    compose        env_file: demo.env
    bash           set -a; . ./demo.env; set +a
    systemd        EnvironmentFile=/srv/app/demo.env

file demo.env.docker-run: docker-run
  CMD          KEPT
  NOTE         REWRITTEN   line len=20 fp=cb2d60
  PASSWORD     KEPT
  PRIVATE_KEY  OMITTED     no reader of this file can hold the value (a one-reader proof each, certificate checked); pass it another way (docker run -e, or base64)
  QUOTED       REWRITTEN   line len=10 fp=b03018
  model read-back: every reader reads every key as intended
  wire it in:
    docker-run     docker run --env-file demo.env.docker-run IMAGE

why not fewer files: every layout with fewer than 2 puts one of these in one file
  CMD: no single line works for {docker-run bash} (certificate checked)
  PASSWORD: no single line works for {npm-dotenv docker-run} (certificate checked)
  PASSWORD: no single line works for {node-env-file docker-run} (certificate checked)
  PASSWORD: no single line works for {docker-run bash} (certificate checked)
  PRIVATE_KEY: {docker-run} can never hold the value (certificate checked), {python-dotenv npm-dotenv node-env-file compose bash systemd} can
dry run: nothing written (--write writes demo.env and demo.env.docker-run)
```

`--real` also reads every file back with the real programs, through the same harnesses the records come from, so it needs what `spot` needs (below). A reader whose program is not available is reported, never counted as verified, and a mismatch writes nothing. Recorded output (Docker, the pinned images, Linux, run from the repo root on a copy of `demo.env`); the model part is the block above:

```text
$ rashomon fix demo.env --as python-dotenv --split --real
...
real read-back of demo.env:
  python-dotenv  REAL_OK
  npm-dotenv     REAL_OK
  node-env-file  REAL_OK
  compose        REAL_OK
  bash           REAL_OK
  systemd        REAL_OK

real read-back of demo.env.docker-run:
  docker-run     REAL_OK
dry run: nothing written (--write writes demo.env and demo.env.docker-run)
```

### selftest

Replays a copy of part of the committed real readings (families F, A up to length 3, and D) that is embedded in the binary, with every model of this build. It needs no repository, Go, Docker or network.

```console
$ rashomon selftest
replay embedded copy of testdata/real (F, A up to length 3, D): 3 record files, 0 digest files, 8631 recorded cases
reader            matched mismatched    unknown unknown% not-recorded
python-dotenv        8631          0          0    0.00%            0
npm-dotenv           8628          0          3    0.03%            0
node-env-file        8631          0          0    0.00%            0
compose              8629          0          2    0.02%            0
docker-run           8631          0          0    0.00%            0
bash                 8577          0         54    0.63%            0
systemd              8631          0          0    0.00%            0
mismatches: 0
PASS: no model disagrees with a real reading (59 readings abstained) (2.3 s)
```

### spot

Re-reads a seeded random sample of the committed cases with the real programs and compares them with the records, to show that the records still describe the programs installed here.

**What `spot` and `fix --real` need.** They run the harness scripts in `oracle/harness` of the checkout the binary was built from, so they need that checkout, and:

- Linux on x86_64, and Docker that your user can run;
- the pinned images: `bash:5.2.21` (pulled by digest on first use), `rashomon/py:1` (python-dotenv; the python-dotenv harness builds it from `oracle/py` when it is missing) and `rashomon/js:1` (npm dotenv and Node; nothing builds it for you: run `docker build -t rashomon/js:1 oracle/js` once). Building them needs the network once, for the base images and the hash-checked packages;
- a Go toolchain: the compose and docker-run harnesses build `oracle/goreal`, a module of its own that fetches compose-go v2.9.1 and docker/cli v29.1.3 on its first build (the network once, unless your module cache has them), and the bash harness builds its worker;
- for systemd, the host's `/usr/bin/python3` and `/usr/lib/x86_64-linux-gnu/systemd/libsystemd-shared-255.so`, where Ubuntu 24.04 installs systemd 255's shared library: `oracle/systemd/harness.py` loads that exact file.

Recorded output, from the repo root:

```text
$ rashomon spot --n 100 --seed 1
spot: 100 of 174631 committed cases, seed 1 (again: rashomon spot --n 100 --seed 1)
reader          matched   differ  not-recorded
python-dotenv       100        0             0
npm-dotenv          100        0             0
node-env-file       100        0             0
compose             100        0             0
docker-run          100        0             0
bash                100        0             0
systemd             100        0             0
PASS: every real program read every sampled case as recorded (5.7 s)
```

## How we know it is correct

The models are checked against the real programs, never against other models or their own output. Every number below that carries a claim tag in the source of this file is in `ledger.json`, generated by `go run ./cmd/ledger`, and [CLAIMS.md](CLAIMS.md) names the command that measures it and the test that checks it. `go test ./internal/claims` fails if a number here differs from the ledger.

**Two tiers of "real".**
- **Real parser code, called directly:** compose-go and docker/cli `pkg/kvfile` are called in-process from Go, npm dotenv and `util.parseEnv` inside the pinned Node image, python-dotenv inside the pinned Python image, and systemd's own `load_env_file` through its shared library. That is the real parser code, not the whole program.
- **Real programs:** bash is the real bash in a container, and Node falls back to the real `node --env-file` for files that are not clean UTF-8.
- **The two tiers agree:** The in-process readers were compared with the full programs on 2,210 <!-- claim:fullprog-compose-cases --> cases: every D fixture, the F cases and 2,000 A values up to length 4 (`nice -n 15 go run ./tools/fullprog`, claim `inprocess-vs-full`). In env0 and env1, `docker compose config` read 2,210 <!-- claim:fullprog-compose-same --> of them as compose-go does, a real `docker run --env-file` 2,210 <!-- claim:fullprog-docker-run-same --> as the harness does, and `systemd-run -p EnvironmentFile=` 2,210 <!-- claim:fullprog-systemd-same --> as the library call does.
- **node, where loading is not parsing:** The full `node --env-file` read 2,210 <!-- claim:fullprog-env0-node-env-file-same --> of 2,210 <!-- claim:fullprog-env0-node-env-file-cases --> as `util.parseEnv` does in the empty environment; with the file's variables already set (env1) it read 2,198 <!-- claim:fullprog-node-env-file-differ --> of them differently, because `node --env-file` never replaces a variable the environment already has, so the environment's value wins. That is how the file is loaded, not how it is parsed, which Rashomon does not model (see "Not handled").
- **docker run, one step past the parser:** kvfile reads a NUL byte, but the container runtime (runc 1.3.4, which Docker 29.1.3 uses) refuses to start when the entry it keeps for a name holds a NUL, so the harness and the model read such a file as refused, as the full `docker run` does ([runc `prepareEnv`](https://github.com/opencontainers/runc/blob/v1.3.4/libcontainer/env.go#L47-L53)).

**Committed records.** Family A holds every value of length 0 to 5 over 20 hostile symbols (the letters a, n and r, space, tab, LF, CR, and `` # $ { } ( ) ' " ` \ = ; ~ ``), 3,368,421 <!-- claim:family-a-size --> values. Records are committed for every value up to length 4 <!-- claim:real-a-max-len -->, for the 204 <!-- claim:hostile-fixtures --> hostile fixtures (family D), for the five lines of `demo.env` (family F), and for three samples of 2,000 <!-- claim:real-r-cases --> realistic files each (families R, S and T, below), and `go test` replays the models against all of them:

| measured on the committed records | value |
|---|---|
| cases read by the seven real programs, each in two environments | 174,631 <!-- claim:real-cases --> |
| model readings compared with the real readings | 1,222,417 <!-- claim:models-real-readings --> |
| readings where a model disagrees with the real program | 0 <!-- claim:models-real-mismatches --> |
| readings where a model said "unknown" instead of guessing for some key (counted; every key it was sure of is still compared) | 1,534 <!-- claim:models-real-abstentions --> |
| families recorded twice, with the two runs compared case by case | 6 <!-- claim:real-families-twice --> |
| cases quarantined because the two runs, or the two environments, disagreed | 0 <!-- claim:real-quarantined --> |

`go run ./tools/replay` prints the same comparison with every mismatch, shortest file first.

**Out of sample.** The families above were in hand while the models were built, so they cannot show that the models were not fitted to them. Families R, S and T can. Each is 2,000 <!-- claim:real-t-cases --> realistic application `.env` files from one generator with a different seed (`corpus/familyr.go`: comments, `export`, URLs with query strings and `#` fragments, database URLs with `@ : / ? # $ %` in the password, JSON, base64, JWTs, PEM keys with `\n` escapes and as real multi-line values, `${NAME}` and `${NAME:-default}` references, Unicode, tabs, CRLF, a BOM, no final newline), read by the seven real programs in both environments, twice.

- **R** was generated after the models were built. The bash model then said unknown on many of its files, so it was taught, from answers recorded with real bash, the constructs R showed: an unquoted `&` in a URL (bash runs the line so far as a background job), `${NAME:-default}`, and `export` of a word that is not a name (`export server.port=8080`: bash says "not a valid identifier" and sets nothing). For bash, R is no longer out of sample.
- **S** was generated and recorded after the first of those changes (`&` and `${NAME:-default}`). The later model changes were made from R and from red-team cases (bash's own `PS1` and `PS2`, and those under [Edge cases](#edge-cases)), never from S; nothing in the repository can prove that, which is what T is for.
- **T** is out of sample by construction. Its seed is the first 8 bytes of the SHA-256 of the code that decides its numbers (`corpus.SeedT`): the models in `reader/` and `models/` with their tests, the file generator `corpus/familyr.go`, the comparison `corpus/replay.go` and the second environment `oracle/run/wire`. `internal/claims TestFamilyTSeed` fails when any of it changes. Change one byte and T is a different set of files, which must be recorded again, so none of that code can have been changed after seeing T. The harness scripts are outside the seed and pinned by image digest instead (`oracle/images.lock`), and T comes from R's generator: it tests files of R's kinds that no one has seen, not constructs the generator never writes.

No model disagrees with any reading of the three (`go run ./tools/replay -only-family T`; claims `family-r`, `family-s` and `family-t`; `internal/claims TestFamilyROutOfSample` and `TestFamilyTSeed`). Each cell is mismatched / said unknown:

| reader | R | S | T |
|---|---|---|---|
| python-dotenv | 0 <!-- claim:r-python-dotenv-mismatched --> / 0 <!-- claim:r-python-dotenv-abstained --> | 0 <!-- claim:s-python-dotenv-mismatched --> / 0 <!-- claim:s-python-dotenv-abstained --> | 0 <!-- claim:t-python-dotenv-mismatched --> / 0 <!-- claim:t-python-dotenv-abstained --> |
| npm-dotenv | 0 <!-- claim:r-npm-dotenv-mismatched --> / 0 <!-- claim:r-npm-dotenv-abstained --> | 0 <!-- claim:s-npm-dotenv-mismatched --> / 0 <!-- claim:s-npm-dotenv-abstained --> | 0 <!-- claim:t-npm-dotenv-mismatched --> / 0 <!-- claim:t-npm-dotenv-abstained --> |
| node-env-file | 0 <!-- claim:r-node-env-file-mismatched --> / 0 <!-- claim:r-node-env-file-abstained --> | 0 <!-- claim:s-node-env-file-mismatched --> / 0 <!-- claim:s-node-env-file-abstained --> | 0 <!-- claim:t-node-env-file-mismatched --> / 0 <!-- claim:t-node-env-file-abstained --> |
| compose | 0 <!-- claim:r-compose-mismatched --> / 0 <!-- claim:r-compose-abstained --> | 0 <!-- claim:s-compose-mismatched --> / 0 <!-- claim:s-compose-abstained --> | 0 <!-- claim:t-compose-mismatched --> / 0 <!-- claim:t-compose-abstained --> |
| docker-run | 0 <!-- claim:r-docker-run-mismatched --> / 0 <!-- claim:r-docker-run-abstained --> | 0 <!-- claim:s-docker-run-mismatched --> / 0 <!-- claim:s-docker-run-abstained --> | 0 <!-- claim:t-docker-run-mismatched --> / 0 <!-- claim:t-docker-run-abstained --> |
| bash | 0 <!-- claim:r-bash-mismatched --> / 59 <!-- claim:r-bash-abstained --> | 0 <!-- claim:s-bash-mismatched --> / 54 <!-- claim:s-bash-abstained --> | 0 <!-- claim:t-bash-mismatched --> / 66 <!-- claim:t-bash-abstained --> |
| systemd | 0 <!-- claim:r-systemd-mismatched --> / 0 <!-- claim:r-systemd-abstained --> | 0 <!-- claim:s-systemd-mismatched --> / 0 <!-- claim:s-systemd-abstained --> | 0 <!-- claim:t-systemd-mismatched --> / 0 <!-- claim:t-systemd-abstained --> |

The bash model says unknown for 66 <!-- claim:t-bash-abstained --> files of T. Where the model says unknown for one key only, such as a value copied with `$NAME` from a key whose value depends on the environment, the other keys of the file are still compared (`corpus TestCompareOutcome`). What T does not rule out: someone could try many versions of the models, record T for each (about a minute and a half with the real programs) and commit only one that passes; nothing in the repository can show that this was not done.

**Values of length 5.** These are too many to commit as records, so they are recorded in ranges of 800,000 cases from index 168,000, whose first 421 cases are the last values of length 4 (`make len5`). For each finished range the repo keeps one ledger fragment (`ledger/len5/<range>/A.json`, with the driver's case-by-case comparison of every model with the real reading) and the per-reader digests of every chunk of 4,000 cases (`testdata/real/digests-A.json`). The full records stay out of the repo; instead it keeps sparse records (`testdata/real/sparse-A-*.jsonl.gz`, about 130 KB for all of length 5): for each case, the real reading of only those readers whose model abstains on it or reads it differently. `go test` rebuilds every chunk from the model readings and the sparse readings, hashes it and compares the hash with the committed digest, so a match means every case of that reader in the chunk was compared with its real reading. All of length 5 is recorded: 5 <!-- claim:real-a5-ranges --> ranges, 3,200,421 <!-- claim:real-a5-cases --> cases (the 3,200,000 values of length 5, and the last 421 of length 4 at the start of the first range) read in two environments, 320,421 <!-- claim:real-a5-twice-cases --> of them run twice, 0 <!-- claim:real-a5-quarantined --> quarantined.

| reader | matched | mismatched | abstained |
|---|---|---|---|
| python-dotenv | 3,200,421 <!-- claim:len5-python-dotenv-matched --> | 0 <!-- claim:len5-python-dotenv-mismatched --> | 0 <!-- claim:len5-python-dotenv-abstained --> |
| npm-dotenv | 3,200,421 <!-- claim:len5-npm-dotenv-matched --> | 0 <!-- claim:len5-npm-dotenv-mismatched --> | 0 <!-- claim:len5-npm-dotenv-abstained --> |
| node-env-file | 3,200,421 <!-- claim:len5-node-env-file-matched --> | 0 <!-- claim:len5-node-env-file-mismatched --> | 0 <!-- claim:len5-node-env-file-abstained --> |
| compose | 3,199,791 <!-- claim:len5-compose-matched --> | 0 <!-- claim:len5-compose-mismatched --> | 630 <!-- claim:len5-compose-abstained --> |
| docker-run | 3,200,421 <!-- claim:len5-docker-run-matched --> | 0 <!-- claim:len5-docker-run-mismatched --> | 0 <!-- claim:len5-docker-run-abstained --> |
| bash | 3,161,194 <!-- claim:len5-bash-matched --> | 0 <!-- claim:len5-bash-mismatched --> | 39,227 <!-- claim:len5-bash-abstained --> |
| systemd | 3,200,421 <!-- claim:len5-systemd-matched --> | 0 <!-- claim:len5-systemd-mismatched --> | 0 <!-- claim:len5-systemd-abstained --> |

The table is this build's models, as `go test` checks them (claim `a5-bash-today`, `internal/claims TestLen5AllChecked`). At record time the driver compared the models it was built with and counted 254 <!-- claim:a5-bash-mismatched --> bash mismatches, from two sources. Values holding `$$`, the shell's process id: within one pass, env0 and env1 can be read by shells with the same process id, so the real reading looked fixed while the model correctly said the value depends on the environment; sandbox v2 gives every env1 shell a new process id, and `tools/dollar5` read all 30,782 cases of the length-5 ranges holding `$$` again (30,781 of length 5, and `~~$$` of length 4) with it, twice, and replaced bash's reading in the 198 where it changed. And errors of the bash model of that time (syntax errors next to a parenthesis, such as `K=$( (}`), fixed since. `internal/claims TestLen5OnlyBashMismatches` checks that only bash had record-time mismatches. The digests, which `go test` recomputes with the models of this build: 5,607 <!-- claim:real-digests-matched --> reader digests match, 0 <!-- claim:real-digests-undecided --> are undecided because the model said unknown somewhere in the chunk, 0 <!-- claim:real-digests-differ-bash --> bash digests differ, and 0 <!-- claim:real-digests-differ-other --> of the other readers' digests differ.

**spot** (above) re-reads a random sample of the committed records with the real programs, so a judge with Docker can check that the records are what the pinned programs read today.

**The prover.** On small test readers, every SAT and IMPOSSIBLE answer is checked against a brute-force search (`prove TestSAT`, `TestImpossible`, `TestMinimalConflicts`), and split's minimum against a brute force over every partition of the readers (`split TestSplitMatchesBruteForce`). On the real models, the headline answers for `PASSWORD` are tests (`prove TestG1`). Every SAT line is read back by the models before it is printed, and `fix --real` reads the rewritten files back with the real programs (recorded above). In a sample, every SAT answer was also read back by the real programs: the prover ran on 2,131 <!-- claim:prover-real-values --> values (every fourth family A value up to length 3, the `demo.env` values and 20 secret-shaped values) for 13 <!-- claim:prover-real-sets --> reader sets (all seven, the six without docker-run, each reader alone and four pairs), and each of its 24,543 <!-- claim:prover-real-witnesses --> SAT lines, written as a file, was read by every real program of its set in both environments: 0 <!-- claim:prover-real-mismatches --> read it differently (`nice -n 15 go run ./tools/provereal -every 4 -timeout 2s`, claim `prover-vs-real`, `internal/claims TestProveRealNoMismatches`). Of all its answers, 2,164 <!-- claim:prover-real-impossible --> were IMPOSSIBLE, which have no line to read back (their certificates are checked by `certcheck`), and 996 <!-- claim:prover-real-undecided --> were UNDECIDED within the limits of that run (500,000 states, 2 s). A second sample takes 300 <!-- claim:prover-realistic-values --> seeded values shaped like real secrets (JWTs, base64, passwords over every printable character, `$NAME` and `${NAME}`, both quotes, backslashes, `#`, blanks, emoji, NBSP, U+2028, CR and LF, Postgres URLs) for 6 <!-- claim:prover-realistic-sets --> reader sets: each of its 1,387 <!-- claim:prover-realistic-witnesses --> SAT lines was read back by the real programs and 0 <!-- claim:prover-realistic-mismatches --> differed; 280 <!-- claim:prover-realistic-impossible --> answers were IMPOSSIBLE, and for 224 <!-- claim:prover-realistic-certified --> of them every minimal reader set was found in time and got a certificate certcheck accepts (for the rest that search ran out of time, so no certificate was written; none was rejected); 133 <!-- claim:prover-realistic-undecided --> were UNDECIDED (`tools/provereal -sample realistic`, claim `prover-realistic-vs-real`). Both samples were measured on the code of commit 1864cab: each fragment records the hash of the library code it ran on, and `TestProveRealNoMismatches` fails if that code has changed since.

**Certificates.** An IMPOSSIBLE answer comes with a certificate that `certcheck` re-checks by stepping the models itself. `certcheck` does not import the prover, and its tests reject tampered certificates: a dropped state, a redirected parent, a changed byte or digest, an injected accepting state. `verify-cert` runs the same check on a certificate file.

**Fuzzing.** Every fuzz target (the 7 models, the prover, split and fix: 10 <!-- claim:fuzz-targets-run --> targets, `internal/claims TestFuzzTargetsExist`) ran for at least 240 <!-- claim:fuzz-min-seconds --> seconds at `-parallel 2`: 18,045,497 <!-- claim:fuzz-execs --> executions in all and 0 <!-- claim:fuzz-crashers --> crashers (`go run ./tools/fuzzrun -fuzztime 4m`, one fragment per target in `ledger/fuzz/`, claim `fuzz`, `internal/claims TestFuzzCampaign`). Measured on the code of commit 1864cab; each fragment records the hash of the library code, and `TestFuzzCampaign` fails if that code has changed since. FuzzProve ran for 900 seconds; it runs a whole search per input, so it made only 12,340 of those executions; it gives each prover call an 800 ms deadline, so a slow input ends undecided instead of tripping the fuzzer's hang limit, and two such inputs are kept as seeds.

**Mutation testing.** `go run ./tools/mutate` changes one thing at a time in `reader/`, `prove/` and `certcheck/` (a swapped comparison or logic operator, + and - in integer arithmetic, ++ and --, true and false, an integer literal plus one, a negated if or for condition) and runs that package's own `-short` tests on the changed copy (`go test -overlay`: the tree is never edited). Measured on the code of commit 1864cab, with its tests (each fragment records the hash of the library code, and `TestMutation` fails if it has changed since) (a mutant that runs past the 2-minute limit counts as killed; 6 did): of 373 <!-- claim:mutation-mutants --> mutants (all of `reader/` and `certcheck/`, every second one of `prove/`), 352 <!-- claim:mutation-killed --> are killed, 3 <!-- claim:mutation-invalid --> do not build, and 18 <!-- claim:mutation-survived --> survive, each with its reason in `ledger/mutation/survivors.json`: it cannot change any output, or why no short test reaches it (claim `mutation`, `internal/claims TestMutation`).

<a id="test-times"></a>**How long the tests take.** The full `go test ./...` also replays every committed real reading and recomputes the 5,607 length-5 digests from the models (`internal/claims/ledgercheck`, about 5 minutes on one CPU, up to 8 on a busy one; a package of its own, so that it has its own test timeout), and runs the slow memory, hostile-input and brute-force tests (`models/all`, `cmd/rashomon`, `prove`). From a fresh clone of commit d537854 in `golang:1.27` (go1.27.5) with `--cpus 1`, `--network none` and a space in the path, `go test -timeout 50m ./...` passed every package in 27 minutes. On one CPU `go test` runs several packages at once, so each one's wall time grows: the slowest were `cmd/rashomon` (11 minutes), `internal/claims/ledgercheck` (10 minutes) and `models/all` (8 minutes), past or near `go test`'s 10-minute default for one package. On one CPU, use `go test -timeout 30m ./...`.

## The theorem, and what this does NOT prove

**What IMPOSSIBLE means.** Fix a key `K`, a value `V` and a set of reader models. `prove` answers IMPOSSIBLE only when there is no byte string `s` such that every model, reading the file `K=` `s` LF `Z=end` LF, stays on the clean path:

- every value byte it emits for `K` is the next byte of `V`. No wrong byte, even one the reader would drop later;
- it commits `K` once, with the value `V` and nothing else. No wrong commit, so a spelling that sets `K` and then sets it again is outside, and with it any self-reference such as `K=a` LF `K=${K}${K}`;
- it commits no other key than the sentinel `Z=end` (`Z0=end` when `K` is `Z`, so any key can be proved; `certcheck` works the sentinel out again from the certificate's key);
- it runs no command, does not stop, and does not refuse the file, in any environment;
- every assignment and the file stay within the line and file limits a model declares (`reader.LineLimited`). Only systemd has them: an assignment of at most 131,071 bytes and a file under 64 MiB. Past them systemd's real reading depends on the stack size of the process, and systemd's `Canon` forgets both counters, so the search could not see that unknown. When the key and value themselves cannot fit, `prove` answers UNDECIDED before searching and `certcheck` rejects the certificate (`prove TestLongKeyIsUndecided`, `certcheck TestLineLimitRejects`).

A model that says unknown on the way kills that path too, but turns the answer into UNDECIDED, never IMPOSSIBLE. The certificate is a finite set of tuples of model states that contains the start, is closed under all 256 next bytes, and holds no tuple where every reader accepts and no unknown. It is finite because each model caps the buffers it holds back (`Canon`, `reader.Bounded`). Three models (docker run, systemd, python-dotenv) also merge a pending key that can no longer become `K` or the sentinel's key with every other key of its kind (`CanonKeys`, `reader.KeyBounded`); that can only add readings, never remove one, so an IMPOSSIBLE still holds, and every SAT line is read back with the exact models before it is printed. SAT's "shortest" means shortest within the same fragment.

**What this does not prove:**

- **IMPOSSIBLE is relative to our models of the readers**, not to the programs themselves. The models, and each model's `Canon`, are part of the trusted base; `certcheck` is independent of the search, not of the models. `prove TestCanonDifferential` runs every spelling of at most 4 bytes over the bytes tab, LF, CR, space, `"`, `#`, `$`, `'`, `\`, the backtick, `=`, `{`, `}`, `a` and `K` through each model with and without `Canon`, and checks that `Canon` keeps the exact model's verdict or turns it into unknown (which costs an answer, never makes one wrong). `prove TestCanonKeysDifferential` does the same for `CanonKeys`, over about 386,000 spellings per model (keys `K` and `Z`, later lines that start with a prefix of either). For longer spellings, `Canon`'s soundness rests on the argument in `reader.Bounded`, not on a test. The models are checked against the real programs (the numbers above). The proof covers every spelling of any length under those models, and nothing beyond them.
- **The fragment.** Spellings outside it are not searched, so a shorter or working spelling of that kind may exist (`prove TestSelfReferenceIsOutsideFragment`). That covers a wrong byte later dropped, a key set twice, and a self-reference. It also covers a spelling that commits another key, such as one that sets `Z=end` itself on an earlier line. And it covers a spelling with a line or file past systemd's limits, for example a later line of another key over 131,071 bytes, which systemd may drop depending on its stack size.
- **The exhaustive check is bounded:** every value up to length 5 over 20 symbols (up to length 4 as committed records, length 5 as digests), and the hostile fixtures. Bytes outside the 20 symbols are covered by the fixtures only.
- **Only the pinned versions** (`oracle/images.lock`), and only on Linux.
- **"Fixed" means fixed in the two recorded environments** ([docs/PROTOCOL.md](docs/PROTOCOL.md): env0, and env1 with every identifier word of the file set, in the pinned images). A name env1 never sets, or a user the bash image does not have, reads as fixed although a real host may hold it (see [Not handled](#not-handled)).
- **bash is measured in a sandbox where no program can start.** A preloaded library refuses every `exec` in bash and in every child, by name or by path, and marks the attempt; builtins (`export`, `readonly`, `unset`, `echo` and the rest) run as in real bash, except five that could reach the harness itself. Families D and F are recorded with this sandbox (v2). Family A and the length-5 digests were recorded with its predecessor, which disabled the builtins too; v2 reads family A up to length 3 byte for byte the same (`go test -tags real ./oracle/sh2`, Docker), and family A holds no command by path and no builtin name. A line that would run a program is reported as running a command; what the program would have printed is not modelled. See [docs/PROTOCOL.md](docs/PROTOCOL.md#sandbox-bash-only).

## Threat model

Who gets hurt, and what Rashomon checks:

| situation | what goes wrong | check | exit code |
|---|---|---|---|
| A pull request edits `.env` (or `.env.example`, which CI copies to `.env`), and CI or a deploy script runs `set -a; . .env` | A line like `X=$(curl ...)` or `curl ... \| sh` runs a command on the build machine (CWE-78) | `check` marks the line as runs-a-command for bash, or unknown when the model loses track of the line | 1, also with `--readers bash` alone |
| A password or token contains `#` | npm dotenv and `node --env-file` cut it at the `#`. The service starts with a shorter secret, or fails to authenticate in one environment only | `check` shows the readers that disagree; `fix` rewrites it | 1 |
| Quotes are copied from a dotenv file to `docker run --env-file` | The container gets the quote characters as part of the value | `check` shows the literal quotes; `fix --split` gives docker run its own file | 1 |
| A private key with `\n` escapes | Some readers turn `\n` into a newline and others keep the backslash. TLS or JWT fails in one place only | `check`; `prove` shows when no spelling works | 1 |
| One `.env` file feeds both Compose and an app | Compose expands `$VAR` or refuses `${C:?msg}`, the app does not | `check` shows "depends on the environment" or "refused in some environments" | 1 |

What Rashomon does **not** defend against:
- secrets stored in the file at all;
- a reader we don't model;
- a version of a reader other than the pinned one;
- behaviour that depends on how the file is loaded rather than how it is parsed (for example, a value that is already set in the environment winning over the file: `node --env-file` always does this, as measured above, and so do python-dotenv's `load_dotenv` and npm dotenv's `config()` unless they are given `override=True` or `override: true`, which is why `fix` prints them that way).

## Edge cases

**Covered:** [EDGE_CASES.md](EDGE_CASES.md) lists all 204 <!-- claim:hostile-fixtures --> hostile fixtures in `testdata/hostile` in 7 <!-- claim:hostile-categories --> categories (ambiguous quoting and expansion, malformed lines, commands, Unicode, CRLF, empty files, size limits), each with its reason and what the seven real programs read; the real programs do not all agree on 170 <!-- claim:edge-cases-differ --> of them. It is generated from the committed records, and `go test ./internal/claims` fails when it is stale.

**Also covered, with known answers from real bash** (`oracle/kat/bash-v2-extra.jsonl`, checked by `models/bash TestKATv2Extra` and `TestSpecialVariables`)::
- **Variables bash sets itself:** `UID` and `EUID` are readonly in a fresh shell, so `UID=1000` from a compose `.env` reads as depending on the environment for bash and `check` exits 1; `PPID`, `SHELLOPTS`, `BASHOPTS` and `BASH_VERSINFO` are never set; `GROUPS`, `RANDOM` and the other arrays and dynamic names ignore the assignment; `$IFS`, `$BASH_VERSION`, `$OPTIND` and `${10}` read exactly.
- **`PS1` and `PS2`:** A shell that is not interactive unsets `PS1` and `PS2` at start, imported ones too, so `${PS1-x}` reads `x` and `$PS1` is empty in every environment.
- **A NUL inside a name:** Bash deletes a NUL byte before it parses, so `$P` NUL `ATH` reads `$PATH` and `A` NUL `B=1` sets `AB`, and the model says unknown where the joined name may be one the second environment never sets (`models/bash TestNULInName`).
- **Unknown on purpose:** Values that vary (`$RANDOM`, `$LINENO`, `$PPID`, `SHLVL`) and mode switches (`POSIXLY_CORRECT`, `BASH_COMPAT`, an assignment to `IFS`) read as unknown.
- **Builtins:** The builtins people write in `.env` files read exactly: `export KEY=value` (also several names in one export, and `export KEY` alone), `declare` and `typeset` without options, `readonly` and a later assignment to that name (which fails), `export` of a word that is not a name (`export server.port=8080`: bash says "not a valid identifier", sets nothing for that word and goes on), `unset` of a name the file has not assigned, `:`, `true`, `false` and `echo`; `unset` of a name the file assigned, and any other builtin use, is unknown, and so is brace expansion in an export value (real bash turns `export A={a,b}` into `A=b`) (`models/bash TestBuiltins`).

**Also covered, from red-team cases read by the real programs.** After the corpus families, small cases were written against the edges of each model's code and read by the real programs; the cases are kept as known answers (`rt-*` in `oracle/kat/<reader>.jsonl` and `r2-*` in `oracle/kat/bash-v2-extra.jsonl`, checked by `models/pydotenv TestKAT`, `models/systemd TestKAT`, `models/all TestKATNoExpansion` and `models/bash TestKATv2Extra`). They found six things the corpus had missed, all fixed: python-dotenv starts again on the line after a value's opening quote that never closes, also after a single-quoted key that spans lines, so `'a⏎b'="x⏎Z=end` sets only `Z`; and in a file that is not clean UTF-8, `node --env-file` sets the variables before it starts and then reads some of them as its own settings, so `NODE_OPTIONS` and `NODE_CHANNEL_FD` make the whole node reading unknown (an option can `--require` code that changes any key, and a bad channel stops node) and `NODE_V8_COVERAGE` is unknown (node rewrites it to an absolute path; `models/nodeenv TestStartupNames`; these node known answers are unknown on purpose); and two bash constructs, now unknown: brace expansion in a command word (real bash runs the builtin `true` for `{true,x}`, nothing for `{,}`, and sets `A` for `{export,A=1}`), and a line continuation inside a key, which joins it as a NUL does (`A\⏎B=1` sets `AB`); and two compose constructs, now unknown: in double quotes compose-go expands `\0ddd` escapes before it fills in variables, so `"$\0103"` reads `$C`, a name that may be no word of the file, and a `${NAME?e}` after a part of a value the model cannot follow refuses the file only where `NAME` is unset, which makes every key depend on the environment (`models/all TestKATEnvPairs`, `rt-*` in `oracle/kat/compose.jsonl`). The docker run cases found no difference. The systemd and npm dotenv cases (`\v` and `\f` are not blanks for systemd, backslash-CR, UTF-8 split across quotes and line continuations, read-buffer edges; npm's `\s` across U+2028, `__proto__`, failed multi-line quotes that make later lines be read again) found no difference.

<a id="not-handled"></a>**Not handled**, each with the test that shows what happens instead:

| not handled | what happens instead | test |
|---|---|---|
| input a model does not cover (outside its fragment), such as a pipe or a subshell for bash | the model says unknown, `check` prints unknown and exits 1, never a guess | `cmd/rashomon TestCheckRealModels`, `models/bash TestUnknownRateFamilyA` |
| files larger than `--max-bytes` (8 MiB by default) | refused from the size alone, exit 3 | `cmd/rashomon TestMaxBytes`, `cmd/rashomon TestHuge100MB` |
| a systemd assignment longer than 131,071 bytes | systemd keeps or drops it depending on the stack size of the process, so the model reads it as unknown and `check` exits 1 (a file over about 64 MiB is refused, as systemd refuses it) | `models/systemd TestSizeLimits`, `models/systemd TestFileLimit` |
| memory and time on large hostile files: the models keep per-byte state, so both grow with the file | bounded by the 8 MiB default; raising `--max-bytes` raises the cost, which the test logs | `cmd/rashomon TestHostileHugeInputs`, `cmd/rashomon TestHuge100MB` |
| a prove, split or fix question too big for the limits | prove: UNDECIDED at `--max-states` (500,000 by default) or `--timeout` (20 s), exit 5, with progress on stderr. split and fix: one `--timeout` for the whole command (60 s by default); the keys it cut short are undecided, exit 5 | `cmd/rashomon TestProveUndecided`, `cmd/rashomon TestProveTimeout`, `cmd/rashomon TestSplitFixTimeout` |
| a secret that holds both `$` and `'`, for a set with bash and a dotenv reader | bash keeps a quote open across later lines, so the search for such a value may not close: `JWT_SECRET="abc$def'ghi"` for {python-dotenv, bash} is UNDECIDED at the time limit (`TestMixedQuoteSecret` uses 2 s). `fix --split` still writes files that every reader reads back (two for that file), but spends its whole `--timeout` and exits 5, because the layout is not proven the smallest | `cmd/rashomon TestMixedQuoteSecret` |
| a name longer than 1,024 bytes | our env1 never sets one (with a 64 KiB name the bash sandbox could not start), so the recorded readings treat it as unset, while the python-dotenv, compose, bash and docker run models read a reference to it, or docker run's bare line of it, as depending on the environment, as a real environment allows. No committed case holds such a name, and spot or fix --real on one would report the difference | `models/all TestLongNames` |
| a variable name or user that neither recorded environment holds: a `${db.pass}` reference for python-dotenv, a bare `server.port` line for docker run (our env1 sets only identifier words of the file), `~runner` for bash (the pinned bash image has no such user) | the model reads a fixed value (`""`, no key, `~runner/cache`) and `check` can exit 0, while a host that holds such a variable or user (GitHub-hosted runners have a `runner` user) gives the real program another value; quote the value (`'~runner/cache'`) or use an identifier name | `cmd/rashomon TestOutsideRecordedEnvironments` |
| a value with a CR or LF whose search cannot finish in time | SAT with the double-quoted spelling that escapes them as `\r` and `\n`, read back by the models and marked as maybe not the shortest | `prove TestEscapedFallback` |
| `$$` in a length-5 range read in one pass (before sandbox v2) | the recorded real reading could look fixed while the model said it depends on the environment; these record-time mismatches, and those of the bash model of that time, are kept in the ledger fragments and counted, not hidden; the `$$` cases were read again with sandbox v2 and the model was fixed, so today's table shows none | `internal/claims TestLen5OnlyBashMismatches`, `internal/claims TestLen5AllChecked` |
| secrets in certificates | a certificate spells part of the value; it is written with mode 0600, never over an existing file, and its value check is a salted HMAC | `cmd/rashomon TestCertificateFileIsPrivate`, `certcheck TestValueMACIsSalted` |
| what a command in a bash line would have printed | the line is reported as running a command | `models/bash TestVerifiedFacts` |
| a file a reader refuses in some environments only (`${C:?msg}`) | "refused in some environments", and every key "depends on the environment" | `cmd/rashomon TestCheckRealModels` |
| directories, FIFOs, devices, symlink loops | exit 2 | `cmd/rashomon TestNonRegularFiles`, `cmd/rashomon TestFIFO` |

## Existing tools

| tool | what it does well | what Rashomon adds |
|---|---|---|
| [EnvDrift](https://github.com/dhjohan/EnvDrift) | Go CLI and GitHub Action; links compose-go and kvfile as Go code, with adapters for Node and Python dotenv certified against oracles; text, JSON and SARIF output | bash and systemd as readers; a spelling that works for a set of readers, or a checked proof that none exists; the fewest files when none exists |
| [env-twinread](https://github.com/wsx5031060310guy/env-twinread) | runs the real installed parsers (python-dotenv, `util.parseEnv`, npm dotenv, `docker compose config`, kubectl) on your own file and labels each kind of difference | bash, `docker run` and systemd, and a proof of impossibility where env-twinread only states it. env-twinread runs the real programs on your file; Rashomon runs models on your file, checked against the real programs on its own corpus, and `fix --real` reads its output back with the real programs |
| [adotenv](https://github.com/zeropier/adotenv) | Rust library, linter and language server with five dialect presets, lossless edits, and an encoder that proves a value cannot be written for one dialect | an answer for a set of readers at once, with an independently checked certificate; models checked against the real programs rather than against its own dialect models |
| [MySmartCoPilot .env converter](https://mysmartcopilot.com/tools/env-file-converter) | web tool that converts between many formats and writes a file quoted for one chosen target | pinned versions, a published comparison with the real programs, and an answer for several readers at once |

Rashomon has no SARIF output, editor integration or format conversion.

## How it is built

```
                      .env bytes
                          |
                          v
   models/<reader>: one byte state machine per program (reader.Machine)
                          |
                reader.Run -> one Outcome per reader
               |                     |                         |
               v                     v                         v
      report/ -> check      prove/ -> certcheck/       split/, fix/ -> realrun/ (real read-back)

   corpus/ (inputs) -> oracle/run (driver) -> oracle/harness/<reader> (the real programs, sandboxed)
                              |
                              v
                testdata/real, ledger/ -> corpus.Replay, cmd/ledger, rashomon selftest and spot
```

Package by package: [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md). How the real programs are run and compared: [docs/PROTOCOL.md](docs/PROTOCOL.md).

**Size.** About 20,000 <!-- claim:code-lines --> lines of Go, not counting tests, in the root module outside `oracle/`, and 15,000 <!-- claim:code-test-lines --> lines of tests. The part an IMPOSSIBLE answer rests on besides the models, `reader/`, `prove/` and `certcheck/`, is about 1,700 <!-- claim:code-trusted-lines --> lines. [docs/WALKTHROUGH.md](docs/WALKTHROUGH.md) goes through that part file by file, in reading order, with the invariant each piece keeps and the test that pins it, then one model, `split/` and `fix/`.

Regenerating the generated files, and re-recording:

```sh
go run ./cmd/ledger        # ledger.json, from ledger/, testdata/real and a replay of the models
go run ./cmd/edgecases     # EDGE_CASES.md
go test ./internal/claims -run HeadlineTable -args -update   # the table of the five lines in this README
make kat                   # every real harness against its known answers (Docker and the pinned images)
make slice                 # re-record A up to length 3, D and F (Docker; slow)
make len5                  # A values of length 5, range by range (Docker; hours)
```

## Key decisions

- **Go, not Rust.** compose-go and docker/cli's `kvfile` are Go, so the real parsers run in-process from the same language (and in the browser, compiled to WebAssembly), and the `docker run` model is diffed against a verbatim copy of kvfile inside `go test`. The root module uses only the standard library, builds one static binary, and the suite runs offline.
- **Models as byte state machines.** Each reader is a `Step(state, byte)` function over a comparable state. `check` folds its events, and the prover uses the same states as map keys to search every spelling. One model serves both, so what `check` shows and what `prove` proves come from the same code.
- **The real programs are the oracle.** Pinned versions, run by harnesses in containers, read in two environments, and run twice. A model is only ever compared with a real program's reading.
- **bash in a sandbox where no program can start.** No network, a read-only root, an empty `PATH`, and a preloaded library that refuses every exec in bash and its children, by name or by path. Each attempt is marked and the program never runs. Builtins such as `export` run as in real bash, so `export KEY=value` is read as the assignment it is. `.env` input is never executed on the host.
- **Values masked.** Length and a per-run fingerprint by default in the output of every subcommand that reads a file (`fix --stdout` prints the fixed file, by request), values never taken from argv, every key and value escaped before it reaches the terminal.
- **Certificates are secrets.** They spell part of the value, so they are written only when asked (`--cert`), with mode 0600, never over an existing file, and bind the value with a salted HMAC rather than a plain hash.

## How AI tools were used

AI coding agents wrote most of the code and documentation, working from the upstream sources at the pinned versions. Nothing they wrote is trusted on its word: each model is compared only with the recorded readings of the real programs, `go test ./internal/claims` recomputes every tagged number in this file, and `certcheck`, which does not import the search, re-checks every IMPOSSIBLE answer. The author reviewed the code. Agents acting as simulated judges and red teams reviewed the repository and wrote cases against each model, read by the real programs; each finding was fixed or is listed under [Not handled](#not-handled).

## Third-party code

Code and fixtures copied from upstream projects, with their licences, are listed in [THIRD_PARTY_NOTICES](THIRD_PARTY_NOTICES). In short: `models/dockerrun/kvfile_ref_test.go` holds docker/cli v29.1.3 `parseKeyValueFile` (Apache-2.0), used only in tests; `models/npmdotenv/testdata` holds the motdotla/dotenv v18.0.10 test fixtures (BSD-2-Clause); `models/nodeenv/testdata/valid.env` is from Node.js v24.19.0 (MIT); `oracle/goreal` and `oracle/web` link compose-go v2.9.1 and docker/cli v29.1.3 (Apache-2.0) as pinned Go modules; the live page includes npm dotenv 18.0.10 `parse()` (BSD-2-Clause).
